# batch54-go-app-coord-10 / coord_subscription_change_arbiter

模块路径：`gsb/batch54-go-app-coord-10`
包名：`task`
实现文件：`coord_subscription_change_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-10` 导入实现）

## 题面

周一的客服交接本上贴着三张同一订阅的工单：客户坚持降到入门版，销售已经答应升到旗舰版，财务还在核对上一个账期的差价，三张单子互相不认。值班记录显示变更没有排队，确认不分角色，到点就盖上最后一条提议。问题落在模块 gsb/batch54-go-app-coord-10 的 coord_subscription_change_arbiter.go，包名 task，类型 CoordSubscriptionChangeArbiter，负责串行受理同一订阅的变更提议。关键方法签名保持如下：

NewCoordSubscriptionChangeArbiter(cfg ArbiterConfig) *CoordSubscriptionChangeArbiter
Config() ArbiterConfig
SetNow(now time.Time)
RegisterSubscription(subscriptionID, plan string) (Subscription, error)
Propose(spec ProposalSpec) (SubscriptionChangeProposal, error)
CustomerConfirm(proposalID string) (SubscriptionChangeProposal, error)
BillingConfirm(proposalID string) (SubscriptionChangeProposal, error)
Schedule(proposalID string, effectiveAt time.Time) (SubscriptionChangeProposal, error)
Withdraw(proposalID, reason string) (SubscriptionChangeProposal, error)
ApplyDue(now time.Time) ([]AppliedChange, error)
ProposalState(proposalID string) (SubscriptionChangeProposal, bool)
Proposals(subscriptionID string) []SubscriptionChangeProposal
SubscriptionPlan(subscriptionID string) (Subscription, bool)
Approvals(proposalID string) (ChangeApprovalSet, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. RegisterSubscription 校验订阅标识与当前方案，空白返回 ErrInvalidSubscription，重复返回 ErrSubscriptionExists；新订阅处于 current、没有待生效提议；未注册订阅提议返回 ErrSubscriptionMissed。
2. Propose 校验提议标识、订阅、提议角色与目标方案，空白或目标方案等于当前方案返回 ErrInvalidProposal，角色不在客户、销售、财务三者内返回 ErrInvalidRole，重复提议标识返回 ErrProposalExists；每条提议按订阅内递增序号排队。
3. 同一订阅已有待确认或已排期提议时，新提议返回 ErrProposalPending，并带回占位提议的标识与序号；被拒提议不落库、不占序号；单订阅提议总数与全局提议总数都是硬顶，超限返回 ErrProposalLimit。
4. CustomerConfirm 只对待确认提议生效并记录确认时刻；BillingConfirm 独立记录计费确认；两者互不代替；同角色重复确认按幂等处理；对不存在的提议确认返回 ErrProposalNotFound。
5. Schedule 要求客户确认与计费确认同时具备，缺任一返回 ErrApprovalMissing，提议停在待确认、订阅不变；生效时刻必须晚于当前时刻，否则返回 ErrInvalidEffective。
6. 排期成功把提议推进到 scheduled，订阅进入 change_scheduled 并记下待生效提议；同一提议重复排期返回 ErrStateConflict；排期不改变当前计费方案。
7. Withdraw 只对待确认或已排期提议生效，置为 withdrawn 并记录原因，清空订阅的待生效指针；重复撤回返回 ErrStateConflict；已生效提议撤回返回 ErrStateConflict。
8. ApplyDue 只处理生效时刻已到、已排期、确认集完整且序号仍是订阅当前待生效序号的提议；应用时一次性把方案切到目标方案、订阅回到 current、清空待生效指针，并返回变更明细。
9. 到点生效重复调用不重复应用：同一提议第二次及以后返回空明细；撤回的提议过了生效时刻也不应用，订阅保持原方案。
10. ProposalState、Proposals、SubscriptionPlan、Approvals 分别给出单条提议、订阅内按序全部提议、当前方案与待生效指针、确认集；不存在的提议返回 false。
11. Snapshot 保存订阅、提议、确认集、序号与待生效指针；Restore 后待生效提议仍可按原生效时刻应用，载荷损坏返回 ErrBadSnapshot 且不破坏现有内容。
12. 建订阅、提议、确认、排期、撤回与到点生效在同一临界区完成；并发提议只有一个进入待确认，排期与撤回相撞只有一个结果。硬性约束：同一订阅同一时刻只能有一个待生效提议，新提议必须等前一个生效或撤回后排期；生效必须同时具备客户确认与计费确认，确认集与方案切换在同一提交点写入；导出不得看到半更新的提议表，恢复要么全成要么全不成，重启后已生效提议不得被再次应用；单订阅提议数、全局提议数与确认集完整性都是硬边界。并发重复提议、排期与撤回相撞、重启后再次到点各用一个小程序复跑，订阅、提议、确认的序号约定写进说明。

## 运行方式

```bash
go test ./...
```
