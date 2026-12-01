# batch54-go-app-job-02

模块路径 `gsb/batch54-go-app-job-02`，包名 `task`，核心文件 `job_cancel_scope_tree.go`，类型 `JobCancelScopeTree`。

## 题面

<!-- prompt:start -->
周二凌晨两点，值班同学在工单系统里连到三张单：财务说对账作业点了取消，半小时后仍有一批下游凭证写进核心账；仓库说面板已显示取消，某个子步骤却又启动了一轮；审计追问同一张凭证在取消前后各写一次，哪一笔算数。客服只能手工把这批凭证挑出来逐条核对，前后花了两天。排查发现取消只翻了根作业的状态位，副作用没有归属口径，收尾又在等全局安静信号。问题落在模块 gsb/batch54-go-app-job-02 的 job_cancel_scope_tree.go，包名 task，类型 JobCancelScopeTree，负责作业树的取消栅栏、栅栏下发、副作用台账与结算收尾。关键方法签名如下：

NewJobCancelScopeTree(cfg CancelConfig) *JobCancelScopeTree
RegisterJob(jobID, parentJobID string) (JobNode, error)
RegisterStep(jobID, stepID string) (StepState, error)
StartStep(jobID, stepID string) (StepState, error)
BeginCancel(rootJobID, reason string) (CancelFence, error)
Fence(jobID string) (CancelFence, bool)
Propagate(rootJobID string) ([]StepState, error)
RecordEffect(stepID, effectID string) (EffectRecord, error)
SettleStep(stepID, outcome string) (StepState, error)
MarkLost(stepID string) (StepState, error)
CompleteCancel(rootJobID string) (CancelReport, error)
Effects(stepID string) []EffectRecord
LateEffects(rootJobID string) []EffectRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记作业校验标识、父作业与树深；空标识、重复、父作业不存在、超作业数、超深度分别返回 ErrInvalidJob、ErrJobExists、ErrJobNotFound、ErrJobLimit、ErrJobDepth；新作业处于 running，根作业深度为零。
2. 登记步骤校验作业存在、标识唯一与步骤上限；新步骤为 not_started，启动后为 running；重复启动返回 ErrStepState，对不存在步骤的操作返回 ErrStepNotFound。
3. 取消只能从根作业发起，非根返回 ErrNotRootJob；子作业与孙作业看到根作业分配的同一个栅栏号，另一个根作业的取消拿到递增号；根作业随即进入 canceling。
4. 取消单向不可逆：重复发起返回 ErrAlreadyCanceling 且栅栏号不变；栅栏生效后未启动的步骤不得再启动，新步骤登记返回 ErrFenceActive。
5. 栅栏下发把树内 running 步骤置为 fence_seen 并带上栅栏号，未启动的保持原状；未取消就下发返回 ErrNotCanceling；返回树内全部步骤（含未启动），按步骤标识升序；下发是幂等的，同一根作业重复下发不改变已见栅栏的步骤。
6. 栅栏前登记的副作用留在台账，状态 committed，序号递增，栅栏号为零；此时迟到台账为空。
7. 栅栏后的写入一律拒绝并返回 ErrEffectRejectedLate，同时落一条 rejected_late 记录，带步骤、栅栏号与序号；迟到台账可按根作业查条数。
8. 副作用标识在同一步骤内唯一，重复返回 ErrEffectExists；条数超配置上限返回 ErrEffectLimit 且不写台账。
9. 结算只接受 committed 与 aborted，其余返回 ErrInvalidOutcome；状态分别为 settled_committed 与 settled_aborted；重复结算返回 ErrStepSettled。
10. 取消完成要求每个步骤都有回执或被标记失联；还差回执返回 ErrSettlementIncomplete，作业不得提前变已取消；报告里的提交、中止、失联三类计数要与台账对得上，不能只报一个总数。
11. 全部中止记为 canceled；有提交或失联记为 partial_cancel，失联步骤按标识单列在报告里，不阻塞其余步骤。
12. 导出与恢复保留作业状态、栅栏号、回执与台账；损坏数据返回 ErrBadSnapshot 且不破坏现有状态；恢复后新的取消从下一个号开始，不回收已用过的栅栏号。硬约束：栅栏号一次取消只分配一次，所有子作业看到同一号；副作用按栅栏号判归属，栅栏前提交保留、栅栏后写入拒绝并单独记账；取消完成只认回执，失联单独列出不等静默；登记与结算在同一临界区完成，导出看不到半更新。
<!-- prompt:end -->

## 运行方式

在包目录执行：

```
go test ./...
```

模块声明见 `go.mod`，测试位于 `tests/test_job_cancel_scope_tree_test.go`。
