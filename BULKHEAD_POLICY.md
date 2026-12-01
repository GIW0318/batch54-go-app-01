# ReqBulkheadPartitionPool 修复说明与口径

模块：`gsb/batch54-go-app-req-10`　包：`task`
实现：`req_bulkhead_partition_pool.go`　类型：`ReqBulkheadPartitionPool`

## 两条口径的最终选择

### 口径一：同一调用方登记多个类别时，按登记顺序选舱

`RegisterCaller(callerID, categories)` 保存的是**有序类别列表**（`CallerProfile.Categories`
即“ordered categories”）。`AdmitForCaller` 按切片顺序逐个查找：

1. 跳过尚未建舱的类别（该类别没有 `RequestBulkhead` 记录）；
2. 命中第一个已建舱的类别后，把本次准入**提交到该舱壁**，并原样返回该舱壁的准入结果；
3. 目标舱已满（`ErrBulkheadFull`）、排空中（`ErrBulkheadDraining`）或已移除
   （`ErrBulkheadRemoved`）时，直接把错误返回给调用方，**不继续尝试后续类别**。

选择“登记顺序”而不是“最具体类别”的原因：类别只是任意字符串，API 没有提供层级/深度/
匹配规则，“最具体”没有可确定性判定的标准；登记顺序是调用方显式给出的路由优先级，
可复现、可审计。同时这与“舱壁间不共享、不借用”的硬约束一致——多类别是同一调用方的
多个独立分区，路由一旦选定就不能在满舱时把流量泄到另一个分区，否则容量隔离会被
`AdmitForCaller` 旁路。

### 口径二：排空期间最后一个在飞请求以失败完成时，舱壁继续走向移除

`BeginDrain`（以及首次 `Shrink`）把舱壁从 `active/saturated` 提交为 `draining`，
等待队列在同一提交点整体移入 `DrainedRequests` 并标记 `drained`；此后不再有新准入、
新排队，也没有等待队首需要晋升。`Complete` 对成功与失败**一视同仁**：都释放槽位、
都返回带 `Reason=completed/failed` 的结果回执。

当最后一个在飞请求（无论成功还是失败）完成时，舱壁保持 `draining`、在飞数归零，
**不会回到 `active`**。理由：排空是运维缩容的已提交决策，状态机单向收敛到移除；
若一次失败就能把舱壁弹回启用，缩容流程会被失败请求逆转，重新开放准入，正是本次事故
“缩容没有排空”的同类缺陷。归零后由显式的 `Shrink`（末次调用）或 `Remove` 完成移除，
回执保留代际、原因、时刻与释放舱位数（等于该舱固定容量）。

## 状态机与生命周期

```text
active ──占满──> saturated ──释放且仍满──> saturated
  ▲                │
  └──释放后有空位───┘
active/saturated ── BeginDrain / 首次 Shrink ──> draining
draining + 在飞>0 ── Shrink ──> 未移除回执(InFlight=n)，继续 draining
draining + 在飞=0 ── Shrink / Remove ──> removed（墓碑记录 + 移除回执，释放整张槽表）
removed ── CreateBulkhead 同名重建 ──> active，Generation+1，全新槽表
```

- `Remove` 只接受 `draining` 且在飞为 0：其他活态返回 `ErrStateConflict`，
  仍有在飞返回 `ErrInFlightRemaining`。
- 移除后 `BulkheadState(category)` 仍返回 `State=removed` 的副本与 `RemovedAt`，
  历史回执在 `RemovedReceipts()` 中按移除顺序保留；同名重建代际递增，旧槽位不复用。
- 总数硬顶 `MaxBulkheads` 按在册舱壁记录计数（含 `removed` 墓碑；同名重建是原位替换，
  不增加计数）；单舱容量由定长槽表硬约束；单舱等待深度由 `MaxQueueDepth` 硬约束。

## 并发、原子性与快照

- 池内一把 `sync.Mutex` 串行化建舱、准入、排队、完成、排空、缩容/移除与快照/恢复；
  “抢最后一个槽位”的检查与占用在同一临界区完成，并发下成功数恰为容量，占用不超容量。
- 槽位账（定长 `slots` 表）与排队账（`waiting` FIFO）在同一临界区一起变更，
  计数器由源表派生（`syncCounters`），不存在两账各自更新或导出看到半释放舱位的窗口。
- `Complete` 的“释放刚占用槽位 → 队首在同一提交点占据该槽 → 其余前移并重排位置”
  是一次临界区内的连续提交；新 `Admit` 才选择最靠前的空闲槽。
- 所有查询返回结构体/切片的副本，调用方修改返回值不会回写池内状态。
- `Snapshot` 在锁内定格版本化 JSON（代际、状态、槽位、等待队列、已排空队列、
  调用方路由与移除回执）。`Restore` 先完整解码并校验、在局部构建新状态，全部通过后
  才在锁内整体替换：损坏载荷返回 `ErrBadSnapshot` 且现态不变（全成或全不成）。
  `removed` 墓碑与回执一并持久化，重启后已移除代际不会回退；恢复后排空状态与排队
  稠密位置（从 1 开始）保持不变。运行实例的构造配置与 `SetNow` 时钟不被快照覆盖。

## 验证

- `go build ./...`、`go vet ./...`、`gofmt -l` 均干净。
- `go test ./...`：`tests/` 中 15 条官方用例全部通过。
- `go test -race ./...` 与 `-count`/`-shuffle` 重复运行通过；另用临时契约测试验证了
  多调用方路由、128  goroutine 抢 8 槽、混合排空完成、失败末请求保持排空、
  快照后移除代际不回退、坏快照原子性、返回值副本隔离与各类哨兵错误（临时测试已移除，
  未改动官方用例）。
