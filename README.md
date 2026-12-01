# batch54-go-app-job-03 / job_deadletter_quarantine

模块路径：`gsb/batch54-go-app-job-03`
包名：`task`
实现文件：`job_deadletter_quarantine.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-03` 导入实现）

## 题面

隔离区的巡检面板并排放着两行记录：左边是同一个作业四十二次失败的流水，右边是同一族两次尝试的主线。值班同学把两行并到一起才发现，同一个毒作业每失败一次就新建隔离记录，隔离区被刷满，根因反而埋在最下面。另一次，重放直接把原失败历史盖掉，事后只剩最后一次尝试可查。问题落在模块 gsb/batch54-go-app-job-03 的 job_deadletter_quarantine.go，包名 task，类型 JobDeadletterQuarantine。关键方法签名保持如下：

NewJobDeadletterQuarantine(cfg QuarantineConfig) *JobDeadletterQuarantine
Config() QuarantineConfig
SetNow(now time.Time)
FingerprintOf(errorClass, failedStep string) string
Quarantine(report FailureReport) (QuarantineFamily, error)
FamilyByFingerprint(fingerprint string) (QuarantineFamily, bool)
Family(familyID string) (QuarantineFamily, bool)
Families() []QuarantineFamily
Attempts(familyID string) ([]AttemptSnapshot, error)
StartReplay(familyID string) (ReplayTicket, error)
RecordReplayResult(familyID string, attemptNo int, succeeded bool, message string) (QuarantineFamily, error)
Resolve(familyID, note string) (QuarantineFamily, error)
Discard(familyID, note string) (QuarantineFamily, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. Quarantine 校验作业标识、错误类别与失败步骤，任一空白返回 ErrInvalidFailure；失败指纹由错误类别与失败步骤共同确定，FingerprintOf 必须与落库族一致；新族处于隔离中，首条快照尝试号一、状态已归档、来源失败、重放来源零。
2. 同一指纹再次失败并入已有族，只追加一条新快照，尝试号递增，不新建同指纹记录；不同指纹新建族；族总数到顶后只有新指纹返回 ErrFamilyLimit，已有族仍可追加。
3. 单族尝试数到顶后返回 ErrAttemptLimit；快照写入后不得改写；Attempts 与 Family 按尝试号升序返回，改动返回切片不得影响内部历史。
4. 重放从最新尝试派生：StartReplay 返回票据，尝试号为最新加一，BasedOn 指向最新尝试号，族进入重放中；开票据不写快照，结果只由记录落一条。
5. RecordReplayResult 只接受重放中的族，票据号必须等于下一条尝试号，否则返回 ErrFamilyState 或 ErrReplayMismatch；成功时追加成功快照、族转已解决，失败时追加失败快照、族回隔离中，原历史一条不改。
6. 每次 StartReplay 立即占用一次重放额度；用尽返回 ErrReplayLimit，族与尝试原样保留，不得清理或折叠历史来腾额度。
7. Resolve 只作用于隔离中族，记录说明并转已解决；Discard 只作用于隔离中族，转已丢弃；两者都保留全部尝试；已解决或已丢弃族再次解决、丢弃或开重放返回 ErrFamilyState。
8. 族标识、快照与票据的时间戳取当前时钟；同一族两次追加时刻可相同，尝试号必须严格递增，派生尝试不得沿用旧号。
9. 快照包含族状态、指纹、重放次数、解决说明、创建与更新时间及每条尝试的完整字段；恢复后一致，恢复后新建族编号不得与已有族冲突。
10. 载荷损坏返回 ErrBadSnapshot，当前族、尝试与编号序列不变，不得清空一半；恢复只在校验通过后整体替换。
11. 隔离、追加、开重放、记录结果、解决与丢弃在同一临界区完成；同一族并发追加只能得到连续且不重复的尝试号，查询侧看不到只写一半的族。
12. 族总数、单族尝试数与单族重放次数都是硬上限；上限判定先于写入，拒绝时不留半条快照或半张族记录。硬性约束：同一指纹的归族与追加必须原子，隔离区对外只呈现完整旧历史或完整新历史；导出不得看到半更新的族表，恢复要么全成要么全不成，重启后重放次数、尝试号与解决结论不得回退；三项上限均为硬顶，超限一律拒绝并保留原记录。

## 运行方式

```bash
go test ./...
```
