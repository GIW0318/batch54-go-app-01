# batch54-go-app-tenant-03 / tenant_handover_liability

模块路径：`gsb/batch54-go-app-tenant-03`
包名：`task`
实现文件：`tenant_handover_liability.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-03` 导入实现）

## 题面

并购交割后的第一张差错单送到财务桌面：新主人已经开始为租户续费，旧主人却还在为交割后新增的用量付款；另一位客户的租户在账期中间提交了交接，权限当天就换了，月底账单却按整月算给了新主人。差错单最后一行写着：责任要跟着账期边界切，不能跟着提交时刻切。问题落在模块 gsb/batch54-go-app-tenant-03 的 tenant_handover_liability.go，包名 task，类型 TenantHandoverLiability。关键方法签名保持如下：

NewTenantHandoverLiability(cfg HandoverConfig) *TenantHandoverLiability
Config() HandoverConfig
SetNow(now time.Time)
CreateTenant(tenantID, owner string, admins []string) (LiabilityState, error)
SyncAdmins(tenantID string, admins []string) error
FileHandover(handoverID, tenantID, initiator, successor string) (Handover, error)
Withdraw(handoverID, actor string) (Handover, error)
ExecuteDue(now time.Time) ([]Handover, error)
HandoverState(handoverID string) (Handover, bool)
PendingHandover(tenantID string) (Handover, bool)
History(tenantID string) []Handover
RecordUsage(tenantID string, at time.Time, units int64) (UsageRecord, error)
SplitUsage(handoverID string) (UsageSplit, error)
RecordArrears(tenantID string, amount int64) error
Liability(tenantID string) (LiabilityState, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建租户校验标识与所有者，空白返回 ErrInvalidTenant 或 ErrInvalidOwner，重复标识返回 ErrTenantExists；所有者自动进入管理员名单，初始付款人等于所有者。
2. 同步管理员名单整体替换该租户名单并去重；名单只用于判断继任资格，不改变当前所有者、付款人与历史欠款。
3. 提交交接校验交接标识、租户、发起人与继任：空白返回 ErrInvalidHandover，租户不存在返回 ErrTenantNotFound，重复交接标识返回 ErrHandoverExists。
4. 发起人必须是现任所有者，否则返回 ErrNotCurrentOwner；继任必须是本租户管理员，否则返回 ErrNotAdmin；继任不能是发起人本人。
5. 同一租户只允许一个在途交接，重复提交返回 ErrHandoverPending；交接提交后处于已排期，不接受继任确认步骤，也不能被同租户第二份交接顶替。
6. 生效时刻由账期日历决定，取提交时刻之后的最近账期边界；提交时刻正好落在边界上时排到下一个边界，不接受调用方自定义生效时刻。
7. 撤回只作用于已排期交接，且只能由现任所有者发起；交接不存在返回 ErrHandoverNotFound，生效后撤回返回 ErrHandoverEffective，已撤回或已失效再次撤回返回 ErrStateConflict。
8. 到边界执行生效时，所有者、管理员角色与付款责任在同一提交点切换；同一次执行对同一交接只生效一次，重复执行不重复切换，也不重复累计责任。
9. 生效不可回退；需要换回时只能再提交一份反向交接，反向交接同样排到下一个账期边界，并按新的边界切分用量。
10. 用量按记录时刻归边：边界之前的用量归旧所有者，边界及之后的用量归新所有者；补记用量同样按记录时刻归边，不按写入顺序；欠款按记账时的所有者归属，旧欠款不随所有权转移。
11. 历史交接按提交时刻与标识排序；快照保存租户、交接、用量与欠款，恢复后所有者、付款人、欠款归属和边界切分一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有账本。
12. 继任在边界前被移出管理员时交接自动失效而不是到点报错；服务停机跨过边界后恢复只补生效一次，不重复切分用量；边界时刻计量记录缺失时交接顺延到下一个边界，不按估算切分。硬性约束：同一租户同一时刻只有一个在途交接；提交、撤回、管理员同步与边界生效在同一临界区完成，生效与撤回不得交错；账期边界只由账期日历给出，权限与付款责任必须同点切换；导出不得看到半切换的租户，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
