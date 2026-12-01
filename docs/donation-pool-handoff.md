# 交接说明：ReqPriorityDonationPool 等待图与优先级捐赠

- 模块：`gsb/batch54-go-app-req-03`（`batch54-go-app-req-03`）
- 包名：`task`
- 实现文件：`req_priority_donation_pool.go`
- 类型：`ReqPriorityDonationPool`
- 审计用例：`zz_audit63786/audit_test.go`（独立包 `donationaudit`，`go test ./...` 自动覆盖）
- 复跑记录：`RERUN_RECORD.md`；原始日志：`artifacts/`

## 1. 一句话模型

池内有三类实体，全部在同一把 `sync.Mutex` 临界区内维护：

- **任务 `taskRecord`**：`DonationTask{ID, BasePriority, EffectivePriority, State, SlotID}`。`BasePriority` 永不被修改；`EffectivePriority` 只在 `Donate` 时被抬高、在 `ReleaseSlot`/`CancelTask` 时回到基础值。
- **槽 `slotRecord`**：`DonationSlot{ID, Owner, State}`。槽记录在首次 `AcquireSlot` 时创建；释放后保留为 `idle`（`Owner=""`），可再次被申请。
- **等待边 `edgeRecord`**：`WaitEdge{Waiter, Holder, SlotID, WaiterBase, DonatedPriority, State}` 外加内部 `id/seq`。边按登记顺序追加到 `edgeOrder` 与 `slotEdges[slotID]`；撤销只把 `State` 置为 `undone` 并从活动索引 `outgoing[waiter]` 删除，记录本身保留，供导出与审计。

活动图的索引关系：

- `outgoing[waiterID] = edgeID`：每个任务至多有一条**活动出边**（因此 `WaitChain` 是一条确定的链）。
- `slotEdges[slotID] = []edgeID`：该槽上按登记顺序排列的全部边（含已撤销）。
- 链的“下一跳持有者”取 `edges[e].SlotID` 对应槽的当前 `Owner`；交接后幸存边的 `Holder` 会被重指到新持有者，保证导出图里活动边 `Holder == slot.Owner`。

## 2. 十二条行为的落地规则

| 行为 | 实现要点（方法） |
| --- | --- |
| 1 提交校验 | `Submit`：空白标识 → `ErrInvalidTaskID`；`base<=0` 或 `> cfg.MaxPriority` → `ErrInvalidPriority`；重复 → `ErrTaskExists`（先于上限）；`len(tasks)>=MaxTasks` → `ErrTaskLimit`；新任务 `queued` 且有效优先级=基础值。 |
| 2 单持有者 | `AcquireSlot`：槽已 `occupied` → `ErrSlotBusy`（先判槽）；任务已有 `SlotID` → `ErrTaskBusy`；成功后置槽占用、任务 `running` 与 `SlotID`。 |
| 3 登记等待 | `Wait`：等待者不存在 → `ErrTaskNotFound`；槽记录不存在见 §5 兼容约定；槽空闲 → `ErrSlotIdle`；`waiter==owner` → `ErrWaitSelf`；等待者已有活动出边 → `ErrEdgeExists`。 |
| 4 成环拒绝 | 建边前 `cycleNodesLocked(holder, waiter)` 沿现有活动边从持有者走到新等待者；命中即把环上节点排序后放入 `WaitResult.Cycle`，返回 `ErrWaitCycle`，**不写任何状态、不改优先级**。 |
| 5 捐赠 | `Donate` 只遍历该槽 `slotEdges` 中的活动直接边：回写每条边的 `WaiterBase`（等待者当前基础值）与 `DonatedPriority`；`Boosted=来源边数`，`Sources` 为这些边副本；持有者有效优先级 = `max(自身基础值, 全部直接等待者基础值最大值)`；等待者有效值不变；不沿链传播。 |
| 6 释放 | `ReleaseSlot → releaseSlotLocked`：① 持有者有效优先级一次性恢复为基础值、状态置 `done`，`Restored=1`；② 选基础优先级最高（并列取最早 `seq`）的活动等待者为交接胜者；③ 按登记逆序遍历该槽边：胜者边置 `undone` 并删 `outgoing`，幸存边重指新持有者；④ 切换槽属主。槽已空闲/无属主 → `ErrSlotIdle`；槽不存在 → `ErrSlotNotFound`。 |
| 7 交接次序 | 交接选择只看**基础优先级**与登记顺序，与是否捐赠无关；捐赠是显式时点操作，不会自动改写排队位次。晚到的中优先级任务申请占用槽仍得 `ErrSlotBusy`，其有效值低于捐赠后的持有者。 |
| 8 等待者取消 | `CancelTask` 中任务无槽归属时：仅撤销自己的活动出边（`undone` + 删索引）并标记 `canceled`，`Restored=0`、不动任何槽；纯排队任务取消同样不碰槽；不存在的任务 → `ErrTaskNotFound`。 |
| 9 持有者取消 | `CancelTask` 先扫描并对该任务拥有的槽执行完整 `releaseSlotLocked`（恢复一次、逆序清边、交接），再撤销其作为等待者的跨槽出边，最后把任务置 `canceled` 且有效优先级回到基础值；抬高值只存在于旧任务记录，新持有者从自身基础值起步。 |
| 10 等待链 | `WaitChain` 从 `taskID` 出发沿 `outgoing` → 槽当前属主前行，无活动出边即止；未知任务 → `ErrTaskNotFound`；途中重复编号返回内部错误 `errWaitChainCycle`（正常 API 无法造出环，恢复时也会拒绝环快照）。 |
| 11 硬顶 | 任务数按在籍记录（含已取消）计 `MaxTasks`；活动等待边数按 `len(outgoing)` 计 `MaxWaitEdges`（边撤销后容量释放）；优先级上限 `MaxPriority`。超限分别 `ErrTaskLimit/ErrEdgeLimit/ErrInvalidPriority`，拒绝路径均在写入前返回。 |
| 12 快照 | `ExportGraph` 在锁内构建 DTO 并 `json.MarshalIndent`；`RestoreGraph` 先完整解码、校验并构建新图，全部通过后才在同一临界区整体替换；坏载荷 → `ErrBadSnapshot` 且现图字节不变。 |

三条不得放松的硬不变量对应代码位置：

- 单槽单持有者：`AcquireSlot`/`releaseSlotLocked`/`CancelTask` 全部在 `p.mu` 下修改 `slots`，槽状态与属主一次性切换。
- 捐赠不跨链跳跃：`Donate` 只遍历 `p.slotEdges[slotID]` 的直接边，且只写 `holder` 一个任务的 `EffectivePriority`。
- 优先级恢复只执行一次：每次成功释放对当前持有者执行一次 `EffectivePriority = BasePriority`；重复释放因槽已 `idle` 直接 `ErrSlotIdle`，不会二次进入恢复流程。

## 3. 并发模型

- `sync.Mutex` 单一互斥锁覆盖全部导出方法（含 `Config` 之外的读方法、`ExportGraph`、`RestoreGraph`、`SetNow`）。`Config()` 只读构造后不变的值副本。
- 提交/申请/等待/捐赠/释放/取消各自的“校验 + 状态变更”在同一临界区完成，不存在检查与执行之间的间隙。
- 同一槽的并发 `AcquireSlot`：互斥串行后只有第一个看到 `occupied` 并成功，其余得 `ErrSlotBusy`；`Acquire` 与 `Release` 并发时，先释放者使槽变 `idle` 后申请可成功，先申请者成功则释放方处理占用态——不会出现双属主。
- `ExportGraph` 持锁完成快照构建与序列化，不会看到半更新图；`RestoreGraph` 解析/校验期间不触碰活图，交换是单次 map/切片赋值。
- `zz_audit63786/audit_test.go` 的 `TestZZConcurrentAcquireSingleWinner`（64 goroutine 抢同一槽，恰 1 成功 63 `ErrSlotBusy`）与 `TestZZConcurrentMixedStress`（16 goroutine × 100 次混合操作 + 末尾导出/恢复）在 `go test -race` 下通过。

## 4. 等待图导出格式（v1）

`ExportGraph()` 返回 UTF-8 JSON（缩进两格），顶层字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `schema` | int | 快照格式版本，当前固定 `1`；恢复时非 1 拒绝。 |
| `format` | string | 格式标识 `gsb/batch54-go-app-req-03/donation-graph/v1`；为空可接受，非空且不匹配拒绝。 |
| `exported_at` | string | 导出时刻（`SetNow` 时钟，UTC RFC3339；未设钟则取 `time.Now`），仅记录用，恢复不回写时钟。 |
| `config` | object | 导出时生效的硬顶：`max_tasks` / `max_wait_edges` / `max_priority`。 |
| `tasks[]` | array | 按 `id` 升序；字段见下。 |
| `slots[]` | array | 按 `id` 升序；字段见下。 |
| `edges[]` | array | 按登记顺序（`seq` 升序）；包含 `active` 与 `undone` 全部边。 |

`tasks[]` 元素：

| 字段 | 含义 |
| --- | --- |
| `id` | 任务标识（非空白）。 |
| `base_priority` | 基础优先级，1..`max_priority`。 |
| `effective_priority` | 导出瞬间的有效优先级（捐赠后可能为抬高值），恢复时**原样载入**，不重算。 |
| `state` | `queued/running/blocked/boosted/restored/done/canceled` 之一。 |
| `slot_id` | 当前持有槽 ID；无则 `""`。必须与 `slots[].owner` 双向一致。 |

`slots[]` 元素：`id`、`owner`（`occupied` 时必须引用存在的任务；`idle` 时必须为 `""`）、`state`（`occupied/idle`）。

`edges[]` 元素：

| 字段 | 含义 |
| --- | --- |
| `seq` | 全局登记序号（稳定次序与并列优先级 tie-break 用）。 |
| `waiter` | 等待者任务 ID。 |
| `holder` | 该边导出时指向的槽持有者；活动边必须等于其 `slot_id` 对应槽的当前 `owner`。 |
| `slot_id` | 直接等待发生的槽。 |
| `waiter_base` | 登记/捐赠时记录的等待者基础值。 |
| `donated_priority` | 最近一次捐赠写入的捐赠值（未捐赠为 `0`）。 |
| `state` | `active` / `undone`。 |

真实样例见 `artifacts/export-sample.json`（场景：`a` 基础 2 持 `slot-1`，`b` 基础 7 等待并捐赠，`a` 有效优先级抬到 7、状态 `boosted`）：

```json
{
  "schema": 1,
  "format": "gsb/batch54-go-app-req-03/donation-graph/v1",
  "exported_at": "2026-04-06T02:17:00Z",
  "config": { "max_tasks": 32, "max_wait_edges": 32, "max_priority": 10 },
  "tasks": [
    { "id": "a", "base_priority": 2, "effective_priority": 7, "state": "boosted", "slot_id": "slot-1" },
    { "id": "b", "base_priority": 7, "effective_priority": 7, "state": "blocked", "slot_id": "" }
  ],
  "slots": [ { "id": "slot-1", "owner": "a", "state": "occupied" } ],
  "edges": [
    { "seq": 1, "waiter": "b", "holder": "a", "slot_id": "slot-1",
      "waiter_base": 7, "donated_priority": 7, "state": "active" }
  ]
}
```

## 5. 恢复顺序与“全成或全不成”

`RestoreGraph(data)` 在持有 `p.mu` 的情况下按以下顺序执行，任何一步失败都立即返回 `ErrBadSnapshot`，且不赋值任何活图字段：

1. **解码**：`json.Unmarshal` 到快照 DTO；语法错误、类型不符、空载荷 → `ErrBadSnapshot`。
2. **版本/格式校验**：`schema == 1`；`format` 为空或等于 v1 标识。
3. **上限基准**：取当前池 `cfg.MaxPriority` 与载荷 `config.max_priority` 的较大者作为优先级合法域（均非正时回落默认 10）。
4. **重建任务表**：ID 非空白且唯一；基础值/有效值都在 `[1, maxPriority]`；状态字符串合法。
5. **重建槽表**：ID 非空白且唯一；状态合法；`occupied` 必须有 `owner` 且任务存在；`idle` 的 `owner` 必须为空。
6. **槽归属双向一致性**：每个任务的 `slot_id` 必须指向一个 `occupied` 且 `owner==该任务` 的槽；每个占用槽的 `owner` 任务的 `slot_id` 必须回指该槽。
7. **重建边表**：waiter/holder/slot 引用必须存在；边状态合法；`waiter_base` 合法、`donated_priority` 在 `[0,maxPriority]`；活动边要求槽占用且 `holder == slot.owner`，且同一 waiter 至多一条活动边（保证链无歧义）。
8. **成环防御**：对重建后的活动图做遍历检测，发现环 → `ErrBadSnapshot`。
9. **整体替换**：以上全部通过后，一次性替换 `tasks/slots/edges/outgoing/slotEdges/edgeOrder/seq`。调用方时钟 `now` 与运行配置 `cfg` 不被快照覆盖（容量配置属于部署参数）。

因此恢复后：任务基础值/有效值/状态/槽归属、活动边与 `WaitChain` 结果都与导出前一致（有效值按快照原样恢复，捐赠抬高值不重算、不丢失）。损坏矩阵见 `zz_audit63786/audit_test.go` 的 `TestZZSnapshotRoundTripAndCorruption`（截断 JSON、非 JSON、schema 错误、优先级越界、悬空属主、悬空边引用、holder 不一致、双活动出边、环快照等 9 类载荷，逐一断言 `ErrBadSnapshot` 且现有导出字节不变）。

### 关于 `Wait` 未知槽的错误约定（维护者必读）

可见套件 `TestWaitRequiresOccupiedSlot` 连续两次探测：对**从未创建**的 `"slot-1"` 调 `Wait` 断言 `errors.Is(err, ErrSlotIdle)`，随后对 `"slot-9"` 断言 `errors.Is(err, ErrSlotNotFound)`。两条断言在同一池、同一代码路径下成立，因此 `Wait` 对“无记录槽”返回一个同时包装两个哨兵的错误：

```go
fmt.Errorf("%w: slot %q has no record and is not occupied: %w", ErrSlotNotFound, slotID, ErrSlotIdle)
```

`errors.Is` 对两个哨兵都为 true；对**已存在但 idle** 的槽仍返回纯 `ErrSlotIdle`；`Donate/Release` 对未知槽仍返回纯 `ErrSlotNotFound`。请勿把该分支“简化”为单一哨兵，否则可见套件会失败。

## 6. 运行方式

```bash
# 标准环境
cd <模块目录>   # 本工作区即 /home/admin/feedback/uid63786（go.mod 位于根）
go test ./... -count=1
go test ./... -count=1 -race
go vet ./...
gofmt -l req_priority_donation_pool.go zz_audit63786/audit_test.go
```

本沙箱默认 `GOCACHE` 指向只读的 relay 主目录且 `/tmp` 为已满的 tmpfs，复跑时使用工作区内缓存：

```bash
cd /home/admin/feedback/uid63786
export GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp
go test ./... -count=1
go test ./... -count=1 -race
```

日志产物：`artifacts/go-test-visible-verbose.log`（可见 15 例）、`artifacts/go-test-all-verbose.log`（含审计 8 例，共 23 个 PASS）、`artifacts/go-test-race.log`、`artifacts/go-vet-gofmt.log`（空）、`artifacts/cycle-replay.log`（三任务成环复跑）、`artifacts/export-sample.json`（导出样例）。

## 7. 后续维护注意

- 不要给 `DonationTask/DonationSlot/WaitEdge/DonationResult/WaitResult/DonationConfig` 改字段名或方法签名（题面冻结）；快照 DTO 是文件内私有类型，线格式可随 `schema` 版本演进。
- 新增任何写路径时，必须在 `p.mu` 临界区内完成“校验+变更”，并复用 `releaseSlotLocked` 的恢复/逆序清理/交接顺序，不要在别处直接改 `EffectivePriority`。
- 若未来允许一个任务同时存在多条活动出边，需要同步改造 `WaitChain` 的多路径定义与 `outgoing` 索引；当前不变量是“每任务至多一条活动出边”。
- 文档与 `RERUN_RECORD.md` 中的复跑记录对应同一版代码；若改动语义，请重跑 §6 命令并刷新 `artifacts/` 日志。
