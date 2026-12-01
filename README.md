# batch54-go-app-job-07 / job_pause_resource_gate

模块路径：`gsb/batch54-go-app-job-07`
包名：`task`
实现文件：`job_pause_resource_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-07` 导入实现）

## 题面

周二凌晨的调度值班记录里，同一个批处理作业有三处对不上：面板显示已暂停，执行槽和配额却仍挂在作业名下，另一个作业排了四十分钟进不来；恢复后作业跑两步又停住，日志只有资源不足；进度条显示完成一百二十步，重启后从一百一十八步重算，中间两步的外部效果被重复提交。值班同学翻遍面板也说不清哪一项资源还被谁占着。问题落在模块 gsb/batch54-go-app-job-07 的 job_pause_resource_gate.go，包名 task，类型 JobPauseResourceGate，负责暂停释放、恢复重取与提交点水位。关键方法签名保持如下：

NewJobPauseResourceGate(cfg GateConfig) *JobPauseResourceGate
Config() GateConfig
SetNow(now time.Time)
StartJob(jobID string, slots, quotaUnits int) (JobRun, error)
BeginPause(jobID string) (PauseSession, error)
ReleaseHold(jobID, ref string) (ResourceHold, error)
ConfirmPause(jobID string) (PauseSession, error)
ResumeJob(jobID string) (PauseSession, error)
ReacquireHold(jobID, ref string) (ResourceHold, error)
ReacquireUnavailable(jobID, ref, reason string) (PauseSession, error)
StartStep(jobID, stepID string, seq int) (StepRecord, error)
CompleteStep(jobID, stepID string) (StepRecord, error)
CommitStep(jobID, stepID string) (StepRecord, error)
Watermark(jobID string) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 空白标识返回 ErrInvalidJobID，重复启动返回 ErrJobExists；槽位或配额非正、超过配置上限返回 ErrInvalidResource；新作业为运行态，资源按 slot-1、slot-2、quota-1 登记为已持有。
2. 暂停先拉栅栏：只接受运行中作业，进入暂停中后新步骤启动返回 ErrPauseBarrier，资源仍为已持有；只有暂停中作业能逐项释放，对已释放或未登记项返回 ErrStateConflict 或 ErrHoldNotFound，释放顺序不做要求，但每一项都要有确认结果。
3. 仍有持有项时 ConfirmPause 返回 ErrHoldsRemaining 并停在暂停中；全部释放后才进入已暂停，记录释放项数与暂停时刻。
4. 恢复只接受已暂停作业，其余状态返回 ErrStateConflict；进入恢复中后栅栏保持、水位不变，已释放资源转为重取中，不允许跳过任何已释放项。
5. 重取必须整批完成：未全部取回前停在恢复中且不启动步骤；任一项取不到时已重取资源重新释放，作业整体回到已暂停，水位保持。半套资源不足以支撑任何步骤，先标记运行再补资源的做法会被这里拒绝。
6. 运行中作业只能启动序号等于水位加一的步骤，跳号返回 ErrStepOrder，重复标识返回 ErrStepExists；启动后水位不动。
7. CompleteStep 只把运行中步骤置为已计算，水位不前进；未计算就提交返回 ErrStepState，未知步骤返回 ErrStepNotFound。
8. CommitStep 只接受已计算步骤，提交后水位改为该步骤序号并记录提交时刻；重复提交返回 ErrStepState，水位不得回退。
9. 暂停确认后到达的提交回执允许补记水位，但不得重新拉起步骤，补记后水位仍只增不减。
10. 暂停期间作业被取消：已释放资源不再重取，已重取资源按释放顺序归还，取消原因写入记录，不做补偿性二次申请。
11. 快照保存状态、栅栏、资源、步骤与水位；恢复后已提交步骤保持，未提交步骤回到待运行并重跑，损坏返回 ErrBadSnapshot 且不破坏现场。硬性约束：暂停、释放、确认、恢复与重取在同一临界区完成，栅栏拉起后不得有新步骤抢跑；导出不得看到半释放作业，恢复要么全成要么全不成，重启后水位不得回退；槽位数、配额数与步骤序号都是硬上限。值班同学要能凭一次导出还原暂停现场。

## 运行方式

```bash
go test ./...
```
