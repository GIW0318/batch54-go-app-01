# batch54-go-app-cache-03 / cache_writeback_merger

模块路径：`gsb/batch54-go-app-cache-03`
包名：`task`
实现文件：`cache_writeback_merger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-03` 导入实现）

## 题面

月底的写回对账会上，两张表被并排投在幕布上：左边是合并链，右边是批次。运营指着三行差异：同一个键连续改了五次，批次里只有一条记录却写着合并五次；另一个键被拒后重新排队，位置跑到新提交的键后面；一批被整体退回，队列里只回来一半键。这些差异落在同一件事上：同键合并、批次退回与重排顺序没有统一口径。问题落在模块 gsb/batch54-go-app-cache-03 的 cache_writeback_merger.go，包名 task，类型 CacheWritebackMerger。关键方法签名保持如下：

NewCacheWritebackMerger(cfg MergerConfig) *CacheWritebackMerger
Config() MergerConfig
MarkDirty(key string, value []byte, submitSeq uint64) (MergeChain, error)
Chain(key string) (MergeChain, bool)
MergeCount(key string) int
SealBatch() (WriteBatch, error)
SendBatch(batchID string) (WriteBatch, error)
AcknowledgeBatch(batchID string) (WriteBatch, error)
RejectBatch(batchID string, retryKeys []string) (BatchRollback, error)
PendingEntries() []BatchEntry
BatchState(batchID string) (WriteBatch, bool)
QueueStats() QueueStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 标记脏写校验键、值与提交序号：空白键返回 ErrInvalidKey，提交序号为零或不大于已接受的最大序号返回 ErrInvalidSubmitSeq；被拒绝的标记不得推进序号水位。
2. 同一键连续写入只在合并链上保留最新值，合并次数与深度逐次加一，链的首次提交序号保持不变；查询合并次数返回当前开放链的计数，无开放链时为零。
3. 链深超过配置上限时先把旧链封口为待发条目，再用本次写入开一条新链；中间值不保留，旧链保留原值、合并次数与首次提交序号。
4. 待发条目数达到批次上限时，新键的标记返回 ErrBatchFull，已有链继续合并；单批最多容纳配置条数的链，超限不得丢弃已收条目。
5. 封口按首次提交序号升序收集所有开放链与待发条目，生成一个待发批次；没有可封口内容返回 ErrNothingToSeal，封口后开放链清空。
6. 发送只接受待发批次，成功后批次进入发送中并累加尝试次数；重复发送或对已确认、已退回批次发送返回 ErrBatchState，未知批次返回 ErrBatchNotFound。
7. 确认只接受发送中批次，成功后条目转为干净并释放占用的队列字节；重复确认返回 ErrBatchState，已退回批次不得被确认。
8. 目标拒绝时整批原子退回：所有条目回到待发，按原提交序号排列，合并次数与尝试次数保留；不得只退回部分键，退回失败的批次不得出现半退回。
9. 拒绝拆分出的重试子集按原提交序号排列，不受重试次数影响；未列入重试的条目进入延后子集，仍在队列中等待。
10. 退回后同一键的新写入进入新链，旧批条目保持原值与状态，两者按提交序号先后排列；旧批的后续确认或发送不得影响新链。
11. 队列字节达到上限时返回 ErrQueueFull 并拒绝新的脏标记，不丢弃已在批或待发条目；快照保存链、批次、尝试次数、序号水位与队列字节，恢复后顺序与计数一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有队列。
12. 拒绝只覆盖部分键时，未被覆盖的键同样整批退回并进入延后子集；批次发送期间同键新写入进入新链，旧批不吸收；队列接近上限时先封口再拒绝。硬性约束：合并深度为 8、单批 256 条、队列 64 MiB，三者都是硬上限；封口、发送、确认与整批退回在同一临界区完成，确认与退回不得交错；导出不得看到半退回的批次，恢复要么全成要么全不成，重排只认提交序号。

## 运行方式

```bash
go test ./...
```
