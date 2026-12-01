# batch54-go-app-req-08 / req_overload_lifo_queue

模块路径：`gsb/batch54-go-app-req-08`
包名：`task`
实现文件：`req_overload_lifo_queue.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-08` 导入实现）

## 题面

交接班记录上有一段十七分钟的时间线。晚八点整，订单查询排队从四十涨到六百，值班同学打开过载开关；监控显示刚进来的两个请求先拿到了结果，更早入队的老请求一直没动；八点十七分关窗，队列里剩下的请求换了出队方向，老请求被排到当天最后；八点二十分，等待超过二十分钟的请求仍被放出，用户拿到早已过期的报价。几段记录都指向同一条队列：开关只改顺序、关窗要还原、等待上限是硬线。问题落在模块 gsb/batch54-go-app-req-08 的 req_overload_lifo_queue.go，包名 task，类型 ReqOverloadLifoQueue，负责过载窗口下的后进先出出队、关窗恢复先进先出与最迟等待剔除。关键方法签名保持如下：

NewReqOverloadLifoQueue(cfg QueueConfig) *ReqOverloadLifoQueue
Config() QueueConfig
SetNow(now time.Time)
Enqueue(reqID string) (OverloadEntry, error)
Dequeue() (DequeueResult, error)
PeekOrder() []string
Cancel(reqID string) (OverloadEntry, error)
PruneExpired() []OverloadEntry
EnterOverload(reason string) (OverloadWindow, error)
ExitOverload() (OverloadWindow, error)
FinishDrain() (OverloadWindow, error)
Window() OverloadWindow
Entries() []OverloadEntry
Len() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 请求标识空白入队返回 ErrInvalidRequestID；同一标识再次入队返回 ErrEntryExists；排队项达到 MaxEntries 后入队返回 ErrQueueFull，已有项保持可读可出队。
2. 新入队项为排队状态并记录入队时刻；Entries 按入队先后返回排队项，PeekOrder 按当前方向返回标识，Len 给出项数。
3. 正常与排空按入队正序出队，模式 fifo；过载按入队逆序，模式 lifo，最新入队项先出，其余顺序不变。
4. 过载窗口只能从正常状态打开，重复打开返回 ErrWindowState；打开时分配递增序号并记录进入时刻与原因。
5. 关窗只对过载状态执行，关窗后进入排空并立即恢复按入队正序出队；排空只在队列为空时回到正常，队列非空返回 ErrQueueNotEmpty，其余状态返回 ErrWindowState；关窗瞬间同时到达的入队与出队在同一临界区定序，不出现两项分别按新旧方向处理。
6. 窗口切换只改出队方向，不重写任何项的入队时刻；关窗后再查入队时刻仍是原值，排序仍以原入队时刻为准。
7. 最迟等待是硬上限：出队先剔除所有超限项再返回下一项；剔除项带过期状态、原因与入队时刻，列表按入队顺序。
8. 仅剩过期项时出队返回 ErrQueueEmpty，同时给出本次剔除的过期项；过期项不得作为正常项返回。
9. PruneExpired 显式剔除所有超限项并按入队顺序返回，未超限项保持原状态，再次调用不重复返回。
10. 过载状态下同样先剔除过期项；过期项不会因为关窗或开窗重新排队，窗口切换不能把它变回可出队。
11. Cancel 只作用于排队项，成功置为已取消并移出队列；不存在或已出队返回 ErrEntryNotFound，非排队返回 ErrEntryState；已取消项不参与出队与 PeekOrder；过期与取消同时命中同一项时只保留一个终态并返回对应原因。
12. 快照保存窗口状态、序号、进入与离开时刻、排队项及入队时刻、已见标识；恢复后出队方向、过期判定与重复入队判定都保持；载荷损坏返回 ErrBadSnapshot 且现有队列不被替换。硬性约束：入队、出队、开关窗与剔除在同一临界区完成，出队不能看到半个窗口切换，同一时刻只有一个出队能改写队首顺序；MaxEntries 与 MaxWait 都是硬上限，任何窗口下都不得突破；恢复要么全成要么全不成，窗口序号与入队时刻不得失真。

## 运行方式

```bash
go test ./...
```
