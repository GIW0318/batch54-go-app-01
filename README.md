# batch54-go-app-req-10 / req_bulkhead_partition_pool

模块路径：`gsb/batch54-go-app-req-10`
包名：`task`
实现文件：`req_bulkhead_partition_pool.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-10` 导入实现）

## 题面

周一的容量复盘会上，值班同学把两条监控曲线并排投在屏幕上：租户 A 的批量导出把执行位占满后，租户 B 的实时查询也开始排队，排了四十多秒；而 B 所在的那组执行位还有一半空着。运维按流程缩掉 A 的舱壁后，已进场请求没有回执，重建同名舱壁又拿到旧舱位。说到底：容量没有按调用方类别切开，缩容也没有排空。问题落在模块 gsb/batch54-go-app-req-10 的 req_bulkhead_partition_pool.go，包名 task，类型 ReqBulkheadPartitionPool，负责为不同调用方类别维护固定舱壁、独立队列与排空缩容。关键方法签名保持如下：

NewReqBulkheadPartitionPool(cfg BulkheadPoolConfig) *ReqBulkheadPartitionPool
Config() BulkheadPoolConfig
SetNow(now time.Time)
RegisterCaller(callerID string, categories []string) (CallerProfile, error)
CreateBulkhead(category string, capacity int) (RequestBulkhead, error)
Admit(category, requestID string) (BulkheadSlot, error)
AdmitForCaller(callerID, requestID string) (BulkheadSlot, error)
Enqueue(category, requestID string) (QueuedRequest, error)
Complete(category, requestID string, succeeded bool) (CompletionResult, error)
BeginDrain(category string) (RequestBulkhead, error)
Shrink(category string) (ShrinkReceipt, error)
Remove(category string) (ShrinkReceipt, error)
BulkheadState(category string) (RequestBulkhead, bool)
Slots(category string) []BulkheadSlot
Pending(category string) []QueuedRequest
DrainedRequests(category string) []QueuedRequest
RemovedReceipts() []ShrinkReceipt
PoolStats() PoolStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 类别为空返回 ErrInvalidCategory、容量非正返回 ErrInvalidCapacity；同类别重复建舱返回 ErrBulkheadExists；总数到顶返回 ErrBulkheadLimit；新舱处于启用、代际为一、两账皆零。
2. 准入只在类别存在且未排空时进行：舱满返回 ErrBulkheadFull，标识为空返回 ErrInvalidRequestID、已在舱内返回 ErrRequestExists，类别不存在返回 ErrCategoryNotFound，已排空返回 ErrBulkheadDraining。
3. 准入占用最靠前的空闲舱位并记录序号与代际；占满转饱和，释放回启用。
4. 排队只进本类别队列，按先到先得给出位置号；深度到顶返回 ErrQueueFull；排空中的舱壁返回 ErrBulkheadDraining。
5. 完成释放舱位，成功与失败都释放并写回执；本类别队列非空时，队首在同一提交点占据刚释放舱位，其余前移。
6. 开始排空把启用或饱和舱壁转为排空中，新准入与新排队返回 ErrBulkheadDraining；在飞继续，等待队列清空并标记已排空。
7. 缩容从排空开始：首次只转入排空中；仍有在飞时给未移除回执与在飞数；清零后再缩容才移除并释放全部舱位。
8. 移除只接受排空中且在飞为零的舱壁；未排空时返回 ErrStateConflict，仍有在飞返回 ErrInFlightRemaining；移除保留代际、原因、时刻与释放舱位数。
9. 同名舱壁移除后可重建，代际递增并换用全新舱位表；历史移除回执保留，旧舱位不得复用。
10. 舱壁查询返回状态副本；舱位按序号、排队按位置返回；已排空队列单独可查；汇总给出总数、各状态、占用与排队计数。
11. 快照保存代际、状态、舱位、等待队列、已排空队列与移除回执；恢复后排空状态与排队位置不变；载荷损坏返回 ErrBadSnapshot 且内容不变。
12. 同类别占用与释放在同一临界区完成，并发抢最后一个舱位只能一个成功，占用不超过容量；舱壁间不共享不借用，在飞与排队上限都是硬顶。两条需写进说明的口径：同一调用方登记多个类别时，准入按最具体类别还是按登记顺序选舱；排空期间最后一个在飞请求以失败完成时，舱壁继续移除还是回到启用。硬性约束：建舱、准入、排队、完成、排空与移除串行提交，舱位账与排队账不得各自更新；导出不得看到半释放舱位，恢复要么全成要么全不成，重启后已移除代际不得回退；舱壁总数、单舱容量、单舱排队深度都是硬上限。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
