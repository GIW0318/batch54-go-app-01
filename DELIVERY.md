# 交付说明：batch54-go-app-tenant-02 / tenant_suspension_holds

- 实现文件：`tenant_suspension_holds.go`（包名 `task`，类型 `TenantSuspensionHolds`），全部关键方法签名保持不变。
- 用例：`tests/test_tenant_suspension_holds_test.go` 原样未改，包内 15 个用例逐条通过；`go test -race ./...`、`go vet ./...`、`gofmt -l .` 均干净。
- 运行：在仓库根目录执行 `go test ./...`。若本机默认 `GOCACHE` 指向只读目录（本沙箱即如此），用 `GOCACHE=/tmp/gocache go test ./...`。

## 一、持有集合、版本与写准入的判定顺序

核心结构：`TenantSuspensionHolds` 内一把 `sync.Mutex`、一个可注入时钟，以及 `tenants map[string]*tenantLedger`；每个租户的 `tenantLedger` 在同一处保存 `TenantSuspension`（`State/Version/Holds/SuspendedAt/ActivatedAt/LastSuspendedFor`）、后台写 FIFO 队列 `queue` 和待确认票据 `ticket`。计费、法务等来源不再各管各的开关，而是同一份 `Holds` 里的 `(Source, HoldID)` 记录。

任何持有增删、状态切换、写/读准入、快照都遵循同一顺序，并在同一临界区内完成：

1. **定位租户**：`tenants[tenantID]` 不存在即返回 `ErrTenantNotFound`，不产生任何状态变化。
2. **同一临界区读取同一份集合**：一次性读取该租户的 `State`、`Version`、`Holds`、队列与恢复票据；判定与写入之间不释放锁，导出的切片一律是拷贝副本，外部看不到半个持有集合。
3. **先判生命周期状态，再枚举持有**：
   - `State == active`：写准入放行且 `BlockedBy` 为空；读准入恒放行（active 不受 `ReadAllowedWhileSuspended` 影响）。
   - `State == suspended`：写准入一律未放行，`BlockedBy` 为当前全部持有，按 `Source` 升序、再按 `HoldID` 升序稳定排序；读准入按 `HoldConfig.ReadAllowedWhileSuspended` 决定——允许时只给放行结论（阻塞列表为空），拒绝时同样带回全部排序持有。
4. **零持有暂停窗口**：最后一条持有被 `ClearHold` 点名清除后，持有集合已空，但 `State` 仍是 `suspended`，直到 `ConfirmRecovery` 成功。此窗口写准入与严格读仍拒绝、阻塞列表为空。即“能否写”由生命周期闸门裁决，持有列表负责“列出全部阻塞来源”。
5. **版本只随持有集合变化**：新增一条不重复持有 `Version+1`；清除一条存在持有 `Version+1`；重复 `(Source,HoldID)` 幂等返回首份记录，添加时刻与版本都不变；排队/释放后台写、读/写准入均不改版本；确认恢复是状态切换，不递增版本。任何路径版本只增不回退。
6. **恢复乐观协议**：`RequestRecovery` 要求租户处于 `suspended` 且持有为空——仍有持有返回 `*RecoveryError{Remaining: 排序后的全部持有, Cause: ErrHoldsRemain}`（`errors.Is` 可命中 `ErrHoldsRemain`）；已是 active 返回 `ErrTenantActive`；成功返回 `RecoveryTicket{Version: 当前版本, IssuedAt: 时钟时刻}`。`ConfirmRecovery(tenantID, version)`：无票据返回 `ErrRecoveryNotRequested`；`version != ticket.Version` 或 `rec.Version != ticket.Version`（请求后发生过增删）返回 `ErrRecoveryStale` 且状态不变；持有非空返回 `ErrHoldsRemain`；全部满足才切换 active、记录 `ActivatedAt`、冻结 `LastSuspendedFor = now - SuspendedAt`、清空票据。确认与新增持有并发时由互斥锁串行化，后提交的版本为准，输方收到 stale，恢复失败后 `Holds/AdmitWrite` 重新列出当前持有。
7. **暂停时长**：suspended 期间 `SuspensionDuration = 当前时钟 - 首次暂停时刻`，随时钟推进增长；确认恢复后冻结为 `LastSuspendedFor`，active 查询恒返回上一段时长；再次暂停以新持有加入时刻重新起算；从未暂停返回零。持有没有 TTL，不会随时间自动消失。
8. **快照原子性**：`Snapshot` 在锁内序列化全部租户、持有、版本与待处理写（含未决恢复票据）；`Restore` 先把载荷完整解析并校验到全新 map（格式头、状态枚举、版本非负、持有身份唯一、队列无重复、票据一致等），全部通过后才在锁内整体替换 `tenants`。载荷损坏返回包装了 `ErrBadSnapshot` 的错误，现有租户、版本与队列保持不变；恢复要么全成要么全不成。

## 二、客户三通电话与 10:00 重试的拦截对照

下表把题面的后台事实（计费持有 09:02 清除、法务持有 09:08 补上、中途后台任务放出积压写）映射到修复后账本的同一套状态机。客户当时看到的“时写时停”是旧链路两条来源各管各、且后台释放绕过准入造成的；“修正后判定”一列是本模块对同一时刻的正式裁决。

| 时刻（周一） | 电话/事件 | 账本中的持有集合与版本 | 修正后 `AdmitWrite` 判定 | 拦下本次写的持有/闸门 |
| --- | --- | --- | --- | --- |
| 08:50 | 计费批次挂上欠费持有 | `billing/ARREARS-0713` 入册；v0→v1；active→suspended，`SuspendedAt=08:50` | 进入暂停，配置写开始被拒，积压写进入 FIFO 队列 | `billing` 欠费持有 |
| 09:00 | 第 1 通：客户称“九点整还能改配置” | `{billing/ARREARS-0713}`，v1，suspended（该持有 09:02 才清除） | 拒绝，`BlockedBy=[billing/ARREARS-0713]` | `billing/ARREARS-0713`（旧来源割裂导致漏放，修复后必拦） |
| 09:02 | 计费侧清掉欠费持有 | 点名 `ClearHold(billing, ARREARS-0713)` 成功；v1→v2；集合为空，State 仍 suspended，无恢复票据 | —（变更操作） | 状态停在“清除后待恢复确认”闸门 |
| 09:05 | 第 2 通：客户“改不动了” | 持有集合为空：billing 已逐个点名清除，`legal` 案件持有 09:08 才补；v2 | 拒绝，`BlockedBy=[]` | 恢复确认闸门：清掉最后一条持有不等于恢复，未 `RequestRecovery/ConfirmRecovery` 前写仍被拒 |
| 09:08 | 法务侧补上案件持有 | `legal/CASE-2026-0713` 入册；v2→v3；暂停片段未中断，`SuspendedAt` 仍为 08:50 | —（变更操作） | `legal` 案件持有进入同一集合 |
| 09:09–09:10 | 中途后台任务把积压的写放出一次 | 旧后台任务越权 flush；修复后 `ReleasePendingWrites` 在 suspended 下返回 `ErrTenantSuspended` 且队列保留，只有确认恢复后才按入队顺序一次性放行 | —（队列通道同样受闸门约束） | 后台放行通道被恢复闸门拦住 |
| 09:10 | 第 3 通：客户“又突然可以” | `{legal/CASE-2026-0713}`，v3，suspended；持有不会自动过期 | 交互式配置写拒绝，`BlockedBy=[legal/CASE-2026-0713]` | `legal/CASE-2026-0713`（客户感知的“可以”来自积压写被越权放出，不是交互写准入放行） |
| 10:00 | 再试第三次被拒 | `legal/CASE-2026-0713` 仍在册（期间无任何 `ClearHold`），v≥3 | 拒绝并列出全部阻塞持有（排序后即 legal 一条） | `legal/CASE-2026-0713`，与计费侧已无关 |

一句话对照：第 1 通（09:00）按修复后账本应被 `billing` 欠费持有拦下，客户看到的成功是旧系统漏判；第 2 通（09:05）被“billing 已清但恢复未确认”的 suspended 闸门拦下，阻塞列表为空；第 3 通（09:10）与 10:00 重试都被 09:08 补上的 `legal` 案件持有拦下，09:10 的“突然可以”只是后台积压写被违规放出的假象。该时间线已用独立回放程序按本实现逐步断言（临时验证程序，验证后已移出交付树）。

## 三、十二条行为与用例对应

| 需求 | 实现要点 | 包内用例 |
| --- | --- | --- |
| 1 开通校验 | 空白标识 `ErrInvalidTenant`；重复 `ErrTenantExists`；新租户 active/v0/无持有/`ActivatedAt`=开通时刻 | `TestActiveTenantAdmitsWritesAndReads` |
| 2 唯一持有键 | `(Source,HoldID)` 去重返回首份；同源多号并存；清除逐一点名 | `TestDuplicateHoldIsIdempotent`、`TestClearUnknownHoldRejected` |
| 3 暂停时刻 | 首挂置 `SuspendedAt`；片段内加持有不改时刻只增版本；恢复后新持有重新起算；无 TTL | `TestAddHoldSuspendsTenantAndDeniesWrite`、`TestNewHoldAfterRecoverySuspendsAgain` |
| 4 写准入 | suspended 拒绝并全量列出、按来源+编号排序；active 放行且列表空 | `TestBlockedWriteListsEveryHold`、`TestAddHoldSuspendsTenantAndDeniesWrite` |
| 5 清除语义 | 不存在 `ErrHoldNotFound` 且版本不变；清完最后一条仍 suspended | `TestClearUnknownHoldRejected`、`TestClearingLastHoldKeepsSuspensionUntilRecovery` |
| 6 请求恢复 | 有持有 `ErrHoldsRemain`+`RecoveryError.Remaining`；active `ErrTenantActive`；票据带当前版本与请求时刻 | `TestRequestRecoveryRejectedWhileHoldsRemain`、`TestConfirmRecoveryActivatesAndRecordsDuration` |
| 7 确认恢复 | 无请求 `ErrRecoveryNotRequested`；版本落后 `ErrRecoveryStale`；并发以晚到版本为准 | `TestConfirmRecoveryRejectsStaleVersion`、`TestConfirmRecoveryActivatesAndRecordsDuration` |
| 8 暂停时长 | 首次暂停→确认恢复；暂停中随钟增长；确认冻结；active 返回上一段；未暂停为 0 | `TestConfirmRecoveryActivatesAndRecordsDuration` |
| 9 读准入 | 按配置放行/拒绝；拒绝列全部持有；放行只给结论；不改集合与版本 | `TestReadPolicyWhileSuspended` |
| 10 后台写排队 | suspended 入队返回 1 基位次；重复 `ErrWriteExists`；active `ErrTenantNotSuspended` | `TestBackgroundWritesQueueAndRelease` |
| 11 释放 | 恢复前 `ErrTenantSuspended` 且队列保留；确认后 FIFO 一次清空；重复释放空列表 | `TestBackgroundWritesQueueAndRelease` |
| 12 快照 | 保存租户/持有/版本/队列/票据；恢复后状态与队列一致；坏载荷 `ErrBadSnapshot` 且不破坏现网 | `TestSnapshotRestoreSuspensionState` |
| 硬顶 | `MaxHoldsPerTenant` 按当前持有数、`MaxSourcesPerTenant` 按去重来源数硬校验，重复键幂等优先 | `TestHoldLimitPerTenant`、`TestSourceLimitPerTenant` |

## 四、验证结果

```text
$ go test ./... -count=1
?   gsb/batch54-go-app-tenant-02                      [no test files]
ok  gsb/batch54-go-app-tenant-02/tests                0.002s

$ go test ./tests -count=1 -v   # 15/15 PASS
TestAddHoldSuspendsTenantAndDeniesWrite        PASS
TestActiveTenantAdmitsWritesAndReads           PASS
TestDuplicateHoldIsIdempotent                  PASS
TestClearingLastHoldKeepsSuspensionUntilRecovery PASS
TestRequestRecoveryRejectedWhileHoldsRemain    PASS
TestConfirmRecoveryActivatesAndRecordsDuration PASS
TestConfirmRecoveryRejectsStaleVersion         PASS
TestNewHoldAfterRecoverySuspendsAgain          PASS
TestBlockedWriteListsEveryHold                 PASS
TestReadPolicyWhileSuspended                   PASS
TestClearUnknownHoldRejected                    PASS
TestHoldLimitPerTenant                         PASS
TestSourceLimitPerTenant                       PASS
TestBackgroundWritesQueueAndRelease            PASS
TestSnapshotRestoreSuspensionState             PASS

$ go test -race ./...    # ok
$ go vet ./...           # clean
$ gofmt -l .             # no output
```

此外用临时并发/边界程序验证过：50 个并发 AddHold 与 20 个并发 Confirm 交错下无数据竞争、无 active 带持有、版本不回退；损坏快照的 7 种畸形载荷均返回 `ErrBadSnapshot` 且现网不变；含未决票据的快照可恢复并继续确认；这些临时文件验证后已删除，未改动 `tests/` 下任何用例。
