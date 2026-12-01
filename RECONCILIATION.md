# batch54-go-app-commerce-10 修复说明与日切对账样例

模块：`gsb/batch54-go-app-commerce-10`　包：`task`
核心类型：`CommercePreorderDeposit`
主文件：`commerce_preorder_deposit.go`
对账样例：`reconcile/main.go`（`package main`，可直接 `go run ./reconcile`）

## 1. 三张工单的同一根因

| 工单现象 | 旧账的问题 | 修复后的提交点 |
| --- | --- | --- |
| 窗口刚过 1 分钟，定金被记没收，银行回单却显示尾款扣款成功 | 尾款扣款、状态翻 paid、建单、没收判定分散在不同步骤，存在“已扣款未建单/已没收”的交错窗口 | `PayBalance` 在同一把互斥锁临界区内完成：校验（状态/重试硬顶/窗口/金额）→ 写正式订单 → 预售单置 `paid` → 写 `BalancePaidAt`、`OrderID`、处置 `applied`（金额=定金）。任一步失败不落任何中间状态 |
| 取消预售三天后，定金既没退也没没收，订单停在待付 | 取消、退还、逾期结算、处置没有统一状态机与唯一处置记录 | 取消只在 `balance_due` 且严格早于截止时生效；退还只接受 `canceled + disposition=none`；逾期结算只接受 `balance_due` 且 `now >= ExpiresAt`；处置字段只写一次，重复处置返回 `ErrDispositionDone` |
| 付完尾款页面显示已支付，正式订单没生成 | paid 状态与订单创建非原子，导出可能看到“已扣款未建单” | 订单 map 与预售单在同一临界区发布；`Snapshot`/`Restore` 也在锁内取一致快照；`ConvertToOrder` 只在 `paid` 时返回既有订单，重复调用同一张 |

并发安全：所有方法（含 `SetNow`、`Snapshot`、`Restore` 的最终替换）都在同一个 `sync.Mutex` 临界区内；两路并发 `PayBalance` 串行化，只有一路能通过 `balance_due` 状态闸门并提交，另一路得到 `ErrStateConflict`，不扣款、不建第二张订单。

## 2. 状态机与关键错误契约

状态：`awaiting_deposit`（待付定金）→ `balance_due`（尾款待付）→ `paid` / `canceled` / `forfeited`。
处置：`none` → `applied`（尾款成功，金额记定金）/ `refunded`（取消后退还）/ `forfeited`（逾期或主动没收）。处置为单次写入。

- 创建：`ID`/`UserID` 空白或 `DepositAmount`/`BalanceAmount <= 0` → `ErrInvalidPreorder`；`ID` 重复 → `ErrPreorderExists`；该用户单数（含已取消/已没收，全部在账）达到 `MaxPerUser` → `ErrUserPreorderLimit`；新单 `awaiting_deposit + disposition=none`。
- 定金：仅 `awaiting_deposit` 可付，金额必须等于 `DepositAmount`，否则 `ErrAmountMismatch` 且状态不变；成功后记 `DepositPaidAt=now`、`ExpiresAt=now+BalanceWindow`，进入 `balance_due`。重复付定金 → `ErrStateConflict`。
- 尾款查询：仅 `balance_due` 返回 `BalanceAmount`；其他状态 `ErrBalanceNotDue`。尾款金额独立，不与定金抵扣（订单金额恒为 `BalanceAmount`，抵扣处置金额恒为 `DepositAmount`）。
- 尾款支付闸门顺序：状态必须 `balance_due`（否则 `ErrStateConflict`）→ 窗口必须严格早于 `ExpiresAt`（到点/过点返回 `ErrWindowClosed`，状态与订单不变，该次不计重试）→ 金额校验。
- 重试计数：金额不符时 `BalanceAttempts++`；累加后达到 `MaxBalanceRetries` 即返回 `ErrBalanceRetryLimit`，未到顶返回 `ErrAmountMismatch`；金额恰好正确但 `BalanceAttempts` 已到硬顶时，仍返回 `ErrBalanceRetryLimit`。到顶后单子保持 `balance_due`，只能等待 `SettleOverdue`。
- 尾款成功（同一提交点）：`State=paid`、`BalancePaidAt=now`、`OrderID="ORD-<preorderID>"` 同时写入；订单 `Amount=BalanceAmount`、`CreatedAt=now`；处置 `applied/DispositionAmount=DepositAmount/DispositionAt=now`。重复支付或已取消/已没收/已支付再付 → `ErrStateConflict`，不会生成第二张订单。
- 取消：仅 `balance_due` 且 `now < ExpiresAt` 成功，记 `CanceledAt` 与 `CancelReason`，处置仍为 `none`；窗口已闭 → `ErrWindowClosed`（必须走逾期结算）；其他状态 → `ErrStateConflict`。
- 逾期结算：仅 `balance_due`；`now < ExpiresAt` → `ErrWindowOpen`；`now >= ExpiresAt`（截止时刻当日切边界即算到点）置 `forfeited + forfeited/DepositAmount`。已 `forfeited/canceled/paid` → `ErrStateConflict`。因此“尾款提交先于结算判定”时尾款已在同一临界区落为 `paid`，结算只能收到 `ErrStateConflict`，不会再没收。
- 主动没收 `ForfeitDeposit`：可由 `balance_due`（窗口内也允许，代表客服主动没收）或 `canceled + disposition=none` 发起；`paid` → `ErrStateConflict`；处置已非 `none`（含重复没收、已退还、已抵扣）→ `ErrDispositionDone`。
- 退还 `RefundDeposit`：见下节顺序说明。
- 转订单：`paid` 返回存储中的同一张 `FormalOrder`；`balance_due/awaiting_deposit` → `ErrOrderNotReady`；`canceled/forfeited` → `ErrStateConflict`；不存在 → `ErrPreorderNotFound`。
- 快照/恢复：快照为 `{version, preorders[], orders[]}`，含全部状态、金额、时刻与订单标识；恢复时先完整 `json.Unmarshal` 并做跨表一致性校验（订单↔预售单↔`OrderID` 互相匹配、状态/处置枚举合法、无重复主键），全部通过后才在锁内整体替换两个 map；任何损坏或不一致都返回包装了 `ErrBadSnapshot` 的错误，且 live 账本内容不变（全成或全不成）。恢复不改变目标账本的 `cfg` 与时钟。
- 所有以 ID 入参的方法，ID 不存在一律 `ErrPreorderNotFound`；`PreorderState` 不存在返回 `(Preorder{}, false)`，且返回值是副本，外部改写不影响账内状态。

边界约定：支付/取消要求“严格早于截止”（`now.Before(ExpiresAt)`）；逾期结算要求“已到截止”（`!now.Before(ExpiresAt)`）。因此恰好在 `ExpiresAt` 这一刻：尾款与取消被拒（`ErrWindowClosed`），逾期结算与没收成立——与“窗口刚过一分钟”的对账口径一致。

## 3. 取消与退还顺序说明（客服操作规范）

定金退还必须遵循“先取消、后退还、处置只写一次”的固定顺序，状态机在代码里强制该顺序：

1. **前置：定金已支付且尾款窗口未结束。** 单子处于 `balance_due`，`ExpiresAt` 为定金支付时刻 + 固定窗口（样例配置 24h）。窗口一旦关闭（`now >= ExpiresAt`），`CancelPreorder` 返回 `ErrWindowClosed`，客服不能再走取消退款，必须改走 `SettleOverdue` 逾期没收。
2. **第一步 `CancelPreorder(preorderID, reason)`：** 窗口内成功后 `State=canceled`，记录 `CanceledAt`（账本当前时刻）与 `CancelReason`；此时 `Disposition` 仍为 `none`，定金仍在账上、既未退也未没收。取消后任何 `PayBalance` 都返回 `ErrStateConflict`，不会再扣款。
3. **第二步 `RefundDeposit(preorderID)`：** 仅对 `canceled + Disposition=none` 的单子生效；成功后 `Disposition=refunded`、`DispositionAmount=DepositAmount`、`DispositionAt=now`，状态保持 `canceled`。
4. **幂等与后续拦截：** 对同一单再次 `RefundDeposit` → `ErrDispositionDone`，不会重复退款；已退还单三天后再来迟到尾款，`PayBalance` 因状态为 `canceled` 返回 `ErrStateConflict`，不再次扣款、也不会把状态改回 `paid`；此时 `SettleOverdue` → `ErrStateConflict`，`ForfeitDeposit` → `ErrDispositionDone`，保证一笔定金只有一条处置记录。
5. **顺序颠倒会被拒绝：** 未调用 `CancelPreorder`（单子仍是 `balance_due` 或更早状态）就调用 `RefundDeposit` → `ErrStateConflict`。即“取消”是“退还”的必经前置提交点，不允许直接退款。
6. **取消后的另一条出路：** 若客服判断不应退款而应没收，可在取消后（处置仍 `none`）调用 `ForfeitDeposit`，单子置 `forfeited + forfeited`；此后退款返回 `ErrStateConflict`/`ErrDispositionDone`。无论选退款还是没收，处置写入都只有一次。

对账口径：每个预售单最终至多有一条非 `none` 处置（`applied`/`refunded`/`forfeited` 三选一，带金额与时刻）；`paid` 必伴生一张同 `OrderID` 的正式订单；`forfeited/refunded/canceled` 不允许存在正式订单。

## 4. 日切前后对账样例（`reconcile/main.go`）

样例时钟：`t0 = 2026-07-01 09:00:00 +08:00`（早九点队列开始、定金支付），24h 窗口截止 `2026-07-02 09:00:00 +08:00`，中途经过 7 月 2 日 00:00 日切。配置与测试一致：`MaxPerUser=1000`（样例用多用户/多轮）、`MaxBalanceRetries=2`、`BalanceWindow=24h`。

- **样例 A（对应工单三“付完尾款没订单”）：** `RC-OK` 定金 1000、尾款 2000；时钟拨到 `2026-07-02 08:59`（日切后、截止前 1 分钟）付尾款 → 成功；断言 `paid`、`OrderID=ORD-RC-OK` 同点写入、订单金额 2000（非 1000）、处置 `applied/1000`；拨到 `09:01` 调 `SettleOverdue` → `ErrStateConflict`（尾款先提交，不得再没收）；重复付尾款 → `ErrStateConflict`，订单仍是同一张。
- **样例 B（对应工单一“窗口刚过一分钟被没收、银行回单成功”）：** `RC-LATE` 在 `09:01`（截止 +1 分钟）先付尾款 → `ErrWindowClosed`，状态仍 `balance_due`、无订单；随后 `SettleOverdue` 于同一时刻成功 → `forfeited/forfeited/1000@09:01`；重复结算 → `ErrStateConflict`，重复没收 → `ErrDispositionDone`，退款被拒；最终处置唯一且金额/时刻不变；转订单 → `ErrStateConflict`。
- **样例 C（对应工单二“取消三天后定金悬空”）：** `RC-CANCEL` 在 `2026-07-01 15:00`（窗口内）取消并记录原因；`15:02` 退款 → `refunded/1000@15:02`；重复退款 → `ErrDispositionDone`；时钟拨到取消三天后，迟到尾款/重复取消/逾期结算/再没收分别被 `ErrStateConflict`/`ErrDispositionDone` 拒绝；另设 `RC-ORDER` 验证未取消直接退款 → `ErrStateConflict`。
- **样例 D（并发硬约束）：** 32 轮，每轮对同一预售单起两路 goroutine 并发 `PayBalance(2000)`；每轮恰好 1 路成功、唯一 `OrderID`，终态 `paid` 且 `ConvertToOrder` 与赢家订单一致（32/32）。
- **样例 E（快照恢复）：** 对含 `paid/refunded/forfeited/balance_due` 四类单子的账本 `Snapshot`，在不同 cfg/时钟的新账本上 `Restore`；状态、处置、金额、`DepositPaidAt/ExpiresAt/BalancePaidAt/DispositionAt/CanceledAt` 与订单标识全部一致；损坏载荷 `{"preorders":[{"id":` → `ErrBadSnapshot` 且原 `RC-OK` 仍为 `paid`、订单仍可查。

最近一次实际运行结果（`go run ./reconcile`，退出码 0）：

```
对账样例复核完成：70 项检查，0 项失败
ALL RECONCILIATION CHECKS PASSED
```

其中 A 段 10 项、B 段 8 项、C 段 10 项、D 段 33 项（32 轮 + 汇总）、E 段 9 项全部 `[PASS]`。

## 5. 验证记录与运行方式

在题目目录（本仓库根）执行：

```bash
go test ./... -count=1          # 官方 15 个测试全部 PASS
go test -race ./tests -count=1   # 竞态检测通过（含并发尾款用例，另跑过 -count=3）
go build ./...                   # 含 reconcile 样例，编译通过
go vet ./...                     # 无告警
gofmt -l .                       # 无输出（格式规范）
go run ./reconcile               # 日切对账样例，70 项断言全过，退出码 0
```

官方测试文件 `tests/test_commerce_preorder_deposit_test.go` 的 15 个用例（初始状态、开窗、查询状态、建单、重试硬顶、窗口拒绝、重复支付、取消退款、窗口后取消、逾期没收、主动没收、处置与查询、快照恢复、损坏快照保持、并发单订单）全部通过。

> 沙箱提示：若默认 Go 构建缓存目录只读（例如 `~/.cache/go-build` 不可写），可先 `export GOCACHE=/tmp/gocache` 再执行上述命令；不影响代码与测试本身。
