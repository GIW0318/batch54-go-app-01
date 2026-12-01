# batch54-go-app-job-10

模块路径：gsb/batch54-go-app-job-10
包名：task
源文件：job_stage_handoff_token.go
测试文件：tests/test_job_stage_handoff_token_test.go
核心类型：JobStageHandoffToken

## 题面

周三凌晨两点十七分，批处理作业的监控时间线被复盘：二号阶段在一点四十分进入运行，一号阶段的完成记录却到两点零五才出现；同一份交接证明在重试日志里用了两次，二号阶段因此跑了两遍；运维把整个作业重跑后，旧运行留下的证明又被拿去启动新阶段的运行。三段时间线指向一处：阶段顺序、证明代际与运行代际没有一起校验。问题落在模块 gsb/batch54-go-app-job-10 的 job_stage_handoff_token.go，包名 task，类型 JobStageHandoffToken。关键方法签名保持如下：

NewJobStageHandoffToken(cfg JobConfig) *JobStageHandoffToken
Config() JobConfig
SetNow(now time.Time)
RegisterStage(spec StageSpec) (Stage, error)
AddDependency(stageID, predecessorID string) error
CompleteStage(stageID string) (Stage, error)
IssueHandoffProof(predecessorID, successorID string) (StageHandoffProof, error)
StartStage(stageID, proofID string) (Stage, error)
FinishStageRun(stageID string, succeeded bool) (Stage, error)
ProofState(proofID string) (StageHandoffProof, bool)
StageState(stageID string) (Stage, bool)
StageTable() []Stage
BeginRun(generation int) error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册阶段校验标识与名称，空白返回 ErrInvalidStageID，重复标识返回 ErrStageExists；无前置的阶段进入可启动，有前置的进入等待前驱；初始运行代际为一，阶段总数到顶返回 ErrStageLimit。
2. 依赖只允许指向已登记阶段，未知前置返回 ErrStageNotFound，自依赖与重复声明返回 ErrInvalidDependency 或 ErrDependencyExists；形成环的声明返回 ErrDependencyCycle，且不留下新边。
3. 完成阶段把可启动或运行中的阶段置为已完成并记录完成时刻；对等待前驱或已完成阶段再次完成返回 ErrStageState，不改变原记录。
4. 签发交接证明要求后继阶段直接依赖前驱、前驱已完成且双方代际等于当前运行代际；不满足返回 ErrProofNotIssuable 或 ErrStaleGeneration；证明绑定前驱、后继与代际，记录签发时刻。同一前驱被两个后继依赖时，各后继各自签发一份证明，互不共用。
5. 启动同时校验：阶段可启动、全部直接前驱已完成、证明属于本阶段且未使用、当前无其他阶段运行；不满足分别返回 ErrStageState、ErrProofRequired、ErrProofNotFound、ErrProofUsed、ErrProofExpired 或 ErrStageBusy，且失败的启动不得消耗证明。
6. 无前置的阶段可以不带证明启动；有前置的阶段必须携带证明。启动成功后证明进入已使用并记录使用时刻，阶段进入运行，同一证明不能再次启动任何阶段。
7. 完成阶段运行时，成功把阶段推进到已完成，失败把阶段退回可启动或等待前驱；无论成败，已使用的证明都保持已使用。签发失败时前驱保持已完成，可补签；启动后立即失败，再次启动须重新签发。
8. 开始新一轮运行要求代际严格增大，否则返回 ErrInvalidGeneration；新一轮把阶段重置为等待前驱或可启动，把尚未使用的证明置为已过期，已使用的证明保留历史。
9. 旧代际的证明不能启动新代际的阶段，返回 ErrStaleGeneration；新代际必须重新完成前驱并重新签发证明。
10. 快照保存运行代际、阶段表、依赖关系、证明列表与正在运行的阶段；恢复后状态、代际和证明归属保持一致，载荷损坏返回 ErrBadSnapshot 且当前内容不变。
11. 同一证明两路并发只能一路成功，另一路返回已使用或状态冲突；阶段表、证明表与运行标记在同一临界区内更新。硬性约束：阶段启动、证明签发、阶段完成与代际切换在同一临界区完成，签发失败不留半个凭据；导出不能看到半更新的阶段表，恢复要么全成要么全不成；阶段数、依赖深度与单阶段证明数都是硬上限，超限必须拒绝。交付时按三段运行时间线复核：前驱完成、证明签发、后继启动须首尾相接；并排放重跑前后的阶段表，说明旧证明为何不能再启动。

## 运行方式

在本题目录下执行：

```bash
cd /mnt/d/CC-领域专项/工作区/batch54-go-app/batch54-go-app-job-10
go test ./... -count=1
```

go build ./... 与 go vet ./... 可用于检查编译与静态问题。
