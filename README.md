# batch54-go-app-config-04

- 模块路径：`gsb/batch54-go-app-config-04`
- 源文件：`config_change_approval_ledger.go`
- 包名：`task`
- 类型：`ConfigChangeApprovalLedger`

## 题面

审批流里最扎眼的一张单子是这样的：审批页上候选值写着 A，批准人签名齐全，上线后线上生效的却是 B；追查发现批准之后基线被别人改过，应用时把当前值与候选值合并成了一份谁都没审过的新内容。同一周还有两次：同一张审批单被点了两次应用，修订号连跳两格；提交人给自己批了单，理由是审批人出差。问题落在模块 gsb/batch54-go-app-config-04 的 config_change_approval_ledger.go，包名 task，类型 ConfigChangeApprovalLedger，负责配置变更的提交、审批、冻结候选、应用与作废。关键方法签名保持如下：

NewConfigChangeApprovalLedger(cfg ApprovalConfig) *ConfigChangeApprovalLedger
Config() ApprovalConfig
SetNow(now time.Time)
SubmitDraft(key, value, submitter string) (ChangeApproval, error)
EditDraft(approvalID, value, actor string) (ChangeApproval, error)
SubmitForApproval(approvalID string) (ChangeApproval, error)
Approve(approvalID, approver string) (ChangeApproval, error)
Reject(approvalID, approver, reason string) (ChangeApproval, error)
Apply(approvalID string) (ApplyResult, error)
GetApproval(approvalID string) (ChangeApproval, bool)
ListPending(key string) []ChangeApproval
CurrentRevision(key string) (int, error)
CurrentValue(key string) (string, bool)
ExpireApprovals(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交草稿校验键、候选值与提交人，空白键返回 ErrInvalidKey，空白候选返回 ErrInvalidValue，空白提交人返回 ErrInvalidSubmitter；草稿记录当前基线修订号与候选摘要。
2. 草稿只允许提交人修改候选值，其他人修改返回 ErrNotSubmitter；进入待审批后再修改返回 ErrStateConflict。
3. 提交审批把草稿推进到待审批，同一键最多五个待审批单，超出返回 ErrPendingLimit；待办列表按提交顺序返回。
4. 批准只作用于待审批单，草稿批准返回 ErrStateConflict，未知单号返回 ErrApprovalNotFound；提交人自批返回 ErrSelfApproval。
5. 批准时在同一次写入里冻结候选摘要与基线修订号，并记录批准时刻与七十二小时到期时刻；冻结之后候选与基线任一变化都不再沿用旧批准。
6. 驳回只作用于待审批单，记录审批人与驳回原因；提交人不能驳回自己的单，返回 ErrSelfApproval；已驳回的单不能再次批准或应用。
7. 应用只作用于已批准单，先比对候选摘要再比对当前基线修订；摘要不一致返回 ErrCandidateDrift，基线不一致返回 ErrBaselineDrift，两种情形都转已作废且不写新值；基线内容改回原值但修订号已前进，仍按基线漂移作废。
8. 应用成功把候选值整份写入，修订号加一并记录应用时刻；不做三方合并，不拼当前值与候选值。
9. 应用幂等，同一单重复应用返回首次结果并标记重复，修订号不再增加；已作废、已驳回、已过期单的应用返回明确错误。
10. 批准超过七十二小时未应用，应用时返回 ErrApprovalExpired 并转为已过期；到期清理按绝对到期时刻批量转过期并返回条数，已过期不可复活；到期清理与应用并发时以先落库的终态为准，另一方返回错误。
11. 同一键的修订号只增不减，首次应用为一；未应用键修订为零无值。
12. 导出保存审批单、冻结摘要、基线修订、当前值与修订号；恢复后到期时刻按绝对值保留，已应用与已作废状态不得回退，载荷损坏返回 ErrBadSnapshot 且不破坏现有账。硬性约束：批准冻结摘要与基线修订、应用比对与写入必须在同一临界区完成，同一审批单只能应用一次，重复点击与到期清理并发时只有一方落终态；导出不得看到半更新的审批账，恢复要么全成要么全不成；单键待审批数、到期时长与修订号单调性都是硬约束。交付时附一张作废原因表，列出候选漂移、基线漂移、超时未应用、自我审批四类原因与对应错误码。基线改回原内容、到期与应用相撞，各给一句结论即可。

## 运行方式

在本目录执行：

```bash
go test ./...
```
