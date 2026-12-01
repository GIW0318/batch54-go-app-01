# batch54-go-app-coord-04 / coord_customer_merge_consent

模块路径：`gsb/batch54-go-app-coord-04`
包名：`task`
实现文件：`coord_customer_merge_consent.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-04` 导入实现）

## 题面

客服后台连续收到同一客户的重复工单：会员号 A0017 和 A0093 其实是同一个人，两边都还在下单和改收货地址，运营却打算直接在后台把两份档案拼成一份。上一次类似操作留下过残局：一方刚确认，另一方的客服改完地址，合并后新地址被旧值盖掉；两次点击合并后，订单归属挂接了两遍；确认页面停留太久，合并单过期，档案却一直冻结。问题落在模块 gsb/batch54-go-app-coord-04 的 coord_customer_merge_consent.go，包名 task，类型 CoordCustomerMergeConsent。关键方法签名保持如下：

NewCoordCustomerMergeConsent(cfg MergeConfig) *CoordCustomerMergeConsent
Config() MergeConfig
SetNow(now time.Time)
RegisterProfile(profileID, displayName string, relations int) (CustomerProfile, error)
OpenCase(caseID, keepProfileID, mergedProfileID string) (CustomerMergeCase, error)
Consent(caseID, profileID string) (MergeConsent, error)
Decline(caseID, profileID, reason string) (MergeConsent, error)
ExecuteMerge(caseID string) (MergeReceipt, error)
CancelCase(caseID, reason string) (CustomerMergeCase, error)
WriteProfile(profileID string) (string, error)
CaseState(caseID string) (CustomerMergeCase, bool)
ProfileState(profileID string) (CustomerProfile, bool)
Consents(caseID string) []MergeConsent
Receipt(caseID string) (MergeReceipt, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记档案标识为空返回 ErrInvalidProfileID，关系数为负返回 ErrInvalidRelations，重复登记返回 ErrProfileExists；新档案状态正常、版本为一。
2. 开单校验单号与双方档案：空单号 ErrInvalidCaseID、双方相同 ErrSameProfile、档案不存在 ErrProfileNotFound、档案非正常 ErrProfileNotActive；重复单号 ErrCaseExists，未终结合并单到顶 ErrCaseLimit。
3. 开单即冻结双方新写操作，合并单进入待双方确认，到期为开单时刻加确认窗口；冻结期间 WriteProfile 返回挡住的合并单号与 ErrProfileFrozen，读取不受影响。
4. 合并单不存在返回 ErrCaseNotFound；只有双方可确认，非当事返回 ErrConsentActor；重复回答 ErrDuplicateConsent；第一方确认后仍待双方确认、确认数为一，档案保持冻结。
5. 两方确认后进入可合并、确认数为二；确认记录按到达顺序返回，各自保留答案。
6. 未双方确认就合并返回 ErrNotBothConfirmed，档案保持原状；已拒绝或已取消时合并返回 ErrCaseTerminal；超过到期时刻时合并先转为已过期、解除冻结并返回 ErrCaseExpired。
7. 合并在一个事务里完成：保留档恢复正常、版本加一、关系数加上并入档关系数，并入档转已合并且关系清零，生成唯一回执，合并单转已合并。
8. 同一合并单重复执行返回同一回执，关系不再累加，保留档版本只推进一次。
9. 任一方拒绝转已拒绝，双方解除冻结并保持原版本与关系数；已确认答案保留但不产生档案变更；合并单已终结后拒绝或确认返回 ErrCaseTerminal。
10. 取消与拒绝同效，转已取消并解冻；对已终结合并单再次取消返回 ErrCaseTerminal。
11. 超过到期时刻后合并或确认，合并单当场转已过期并解冻，迟到确认返回 ErrConsentWindowClosed 且不改终态；过期与确认同时发生只能一方成功。
12. 快照保存档案、合并单、确认与回执，恢复后冻结仍拒绝写入、已合并重复执行仍返回同一回执；载荷损坏返回 ErrBadSnapshot 且内容不变。硬性约束：开单冻结、确认、合并与解冻原子完成，确认与过期并发只有一个终态；回执只在首次执行生成，重复执行命中回执；快照恢复要么全成要么全不成，冻结关系不丢；未终结合并单与确认窗口是硬上限。保留档在确认后被并发改写时必须检测版本并返回 ErrMergeConflict；并入档登录凭据一律失效，保留档凭据不变；手机号相同姓名不同时保留档姓名不动，差异写入回执备注。

## 运行方式

```bash
go test ./...
```
