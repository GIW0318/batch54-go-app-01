# batch54-go-app-coord-09 / coord_maintenance_window_arbiter

模块路径：`gsb/batch54-go-app-coord-09`
包名：`task`
实现文件：`coord_maintenance_window_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-09` 导入实现）

## 题面

每季度最后一个周五是结算库唯一的维护窗口。今年这张表上排了三份申请：主机组升级存储引擎，计费组重建分区，风控组回填索引。排期会开了两个小时也没定下来，因为没人说得清凭什么让其中一份获批，另外两份又该落到哪里。问题落在模块 gsb/batch54-go-app-coord-09 的 coord_maintenance_window_arbiter.go，包名 task，类型 CoordMaintenanceWindowArbiter，负责维护窗口提议的登记、按优先级与黑名单的裁决，以及落选提议的改期。关键方法签名保持如下：

NewCoordMaintenanceWindowArbiter(cfg ArbiterConfig) *CoordMaintenanceWindowArbiter
Config() ArbiterConfig
SetNow(now time.Time)
RegisterBlacklistEntry(resourceID, teamID string) error
SubmitProposal(proposalID, resourceID, teamID string, priority int, window Window) (Proposal, error)
Arbitrate(resourceID string, window Window) (WindowVerdict, error)
RescheduleProposal(proposalID string, window Window) (Proposal, error)
WithdrawProposal(proposalID, reason string) (Proposal, error)
CompleteProposal(proposalID string) (Proposal, error)
GetProposal(proposalID string) (Proposal, bool)
ProposalsFor(resourceID string, window Window) []Proposal
WindowState(resourceID string, window Window) (WindowAward, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交提议校验标识与窗口：空白标识分别返回 ErrInvalidProposalID、ErrInvalidResourceID、ErrInvalidTeamID；窗口起止为空或起点不早于终点返回 ErrInvalidWindow；优先级为负返回 ErrInvalidPriority；提议重复返回 ErrProposalExists；新提议为待裁决、版本一，提交序号从一递增，提交时刻取当前时钟。
2. 窗口已授出时不再接受新提议，返回 ErrWindowAwarded；单窗口提议数到顶返回 ErrProposalLimit，计数包含已裁决提议。
3. 裁决只处理该资源该窗口的待裁决提议；没有待裁决提议返回 ErrNoProposals，且不产生裁决记录。
4. 黑名单在裁决时生效：登记在被禁团队名下的提议直接落选，原因记为 blacklisted；黑名单在提交之后登记也照样生效，重复登记不报错。
5. 其余提议按优先级从高到低选出唯一获批者；优先级相同取提交时刻更早的一份；提交时刻也相同取提交序号更小的一份。
6. 落选提议按提交序号写入落选清单，原因区分 lower_priority 与 later_submission；同一资源同一窗口只允许一份获批；同一团队提交多份时每份独立参与裁决。
7. 已授出窗口再次裁决返回首次结果，赢家、落选清单与裁决时刻都不变，不重新评估任何提议；窗口状态查询返回获批提议与裁决时刻。
8. 改期只作用于落选提议，成功后备选窗口替换为新窗口、状态回到待裁决、版本加一、落选原因清空、提交时刻与序号刷新；目标窗口已授出时返回 ErrWindowAwarded，提议保持落选且版本不变；其余状态改期返回 ErrProposalState，提议不存在返回 ErrProposalNotFound。
9. 撤回只作用于待裁决或落选提议并记录原因，重复撤回返回 ErrProposalState；已获批提议不可撤回，已撤回提议不参与裁决。
10. 完成只作用于获批提议，成功后状态为已完成；对未获批提议或重复完成返回 ErrProposalState。
11. 获批提议完成后窗口保持已授出，落选提议不会因此重新进入裁决；落选提议改期到一个已授出的窗口返回 ErrWindowAwarded，保持落选，不会产生第二份获批。
12. 快照保存提议表、黑名单与裁决记录；恢复后已完成提议仍为已完成、已授出窗口仍返回同一赢家、待裁决提议仍待裁决；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：提交、裁决、改期、撤回与完成在同一临界区完成，同一窗口的并发裁决只能产生一份获批与一份裁决记录；裁决记录写入后不得被后续提交或改期改写；导出不得看到半裁决的提议表，恢复要么全成要么全不成；单窗口提议数与窗口跨度都是硬上限。

## 运行方式

```bash
go test ./...
```
