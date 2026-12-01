# batch54-go-app-job-05 / job_quorum_fanin

模块路径：`gsb/batch54-go-app-job-05`
包名：`task`
实现文件：`job_quorum_fanin.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-05` 导入实现）

## 题面

周四凌晨的批处理值班交接本上只有一行字：作业面板显示已全部完成，下游报表却缺了两个分片的数据。回看发现，成功上报来自同一个分片，计数被重复累加；定稿时刻早已过去，掉队分片的结果还在往里写；截止失败的那次，面板一片空白，说不清哪些分片其实已完成。问题落在模块 gsb/batch54-go-app-job-05 的 job_quorum_fanin.go，包名 task，类型 JobQuorumFanIn，负责建立扇入集合、按分片去重计数、完成唯一定稿，并保留截止失败时的部分结果。关键方法签名保持如下：

NewJobQuorumFanIn(cfg QuorumConfig) *JobQuorumFanIn
Config() QuorumConfig
SetNow(now time.Time)
OpenSet(setID string, shardIDs []string) (FanInSet, error)
ReportShard(setID, shardID string, report ShardReport) (ShardOutcome, error)
QuorumCount(setID string) (int, error)
TryFinalize(setID string) (FanInSet, error)
CancelShard(setID, shardID, reason string) (ShardOutcome, error)
DeadlineSweep(now time.Time) (int, error)
Results(setID string) ([]ShardOutcome, error)
LateReports(setID string) []ShardOutcome
SetState(setID string) (FanInSet, bool)
OpenSets() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建集校验集合标识与分片清单：空白标识返回 ErrInvalidSetID，重复建集返回 ErrSetExists，空清单返回 ErrNoShards，空白或重复分片返回 ErrInvalidShardID 或 ErrDuplicateShard，超过上限返回 ErrShardLimit；新集合处于收集中，截止时刻为当前时刻加配置时长。
2. 上报要求集合存在且分片属于集合，否则返回 ErrSetNotFound 或 ErrShardUnknown。成功按分片号幂等，重复成功只计一次并返回首次记录；失败不计成功数。
3. 成功数达到法定数时进入法定数达成；此前尝试定稿返回 ErrQuorumNotReached，集合保持收集中。
4. 尝试定稿只接受法定数已达成的集合，成功即置为已定稿并记下定稿时刻；已定稿集合再次尝试直接返回当前集合，不重新汇总，不改结果与定稿时刻。
5. 定稿后到达的结果一律拒绝并返回 ErrSetFinalized，同时按到达顺序追加迟到记录，保存分片号、成败、载荷与上报时刻；汇总不受影响。
6. 截止到达且成功数不足，截止扫描把集合置为失败并记录原因，已上报结果全部保留可查；成功数足够的集合在扫描时完成定稿，定稿时刻取扫描时刻。
7. 截止未到时扫描返回零且不改变集合；已定稿或已失败的集合不参与扫描。
8. 取消只对未上报分片生效，记为已取消、不计成功数并保留原因；已成功或已取消再次取消返回 ErrShardState；已定稿或已失败的集合取消返回 ErrSetFinalized 或 ErrSetFailed。
9. 结果按分片号升序返回已上报分片，未上报分片不出现；集合不存在返回 ErrSetNotFound。
10. 快照保存集合状态、分片结果、迟到记录与定稿时刻；恢复后已定稿集合不再接收结果，已失败集合保留部分结果，成功计数与截止时刻不重置；载荷损坏返回 ErrBadSnapshot 且不破坏当前集合。
11. 上报与定稿在同一临界区完成，定稿只发生一次；并发上报同一分片成功只计一次；定稿与上报交错时，结果要么计入汇总，要么进入迟到记录，不得两者都发生。
12. 成功上报但分片号不在建集时登记范围内的报告不计入法定数并转为失败；法定数达成时仍在运行的分片，其取消回执不影响已完成的定稿，也不回退成功计数。硬性约束：建集、上报、定稿、取消与扫描同临界区，定稿结果整体可见；成功计数按分片号幂等；定稿后新结果只进迟到记录；截止失败保留部分结果；快照恢复要么全成要么全不成。交付时写清法定数、定稿时刻与迟到记录的判定先后，并按分片号核对截止失败后的可查结果。

## 运行方式

```bash
go test ./...
```
