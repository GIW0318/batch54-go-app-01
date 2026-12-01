# batch54-go-app-tenant-07 / tenant_hierarchy_link

模块路径：`gsb/batch54-go-app-tenant-07`
包名：`task`
实现文件：`tenant_hierarchy_link.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-07` 导入实现）

## 题面

季度审计翻出两张互相矛盾的策略快照：同一集团下，两家子公司在同一周读到不同的保留期，一家说父公司改了策略所以跟着变，另一家说没收到通知所以还是旧值。审计还发现一次挂接把子公司挂到了自己的孙公司下面，关系表里出现了一个环。问题落在模块 gsb/batch54-go-app-tenant-07 的 tenant_hierarchy_link.go，包名 task，类型 TenantHierarchyLink，负责父子租户挂接、策略版本与快照继承。关键方法签名保持如下：

NewTenantHierarchyLink(cfg TenantLinkConfig) *TenantHierarchyLink
Config() TenantLinkConfig
SetNow(now time.Time)
RegisterTenant(tenantID string) (TenantNode, error)
RequestLink(tenantID, parentID string) (LinkRequest, error)
ApproveLink(tenantID string, approve bool) (TenantLink, error)
PublishPolicy(tenantID string, policy map[string]string) (PolicyVersion, error)
InheritedPolicy(tenantID string) (PolicyView, error)
RefreshSnapshot(tenantID string) (TenantLink, error)
SetLocalOverride(tenantID, key, value string) (TenantLink, error)
Unlink(tenantID string) (TenantLink, error)
WouldCycle(tenantID, parentID string) (bool, error)
Descendants(tenantID string) []string
TenantState(tenantID string) (TenantLink, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册租户校验标识与总数上限，空白返 ErrInvalidTenantID，重复返 ErrTenantExists，到顶返 ErrTenantLimit；新租户处于未挂接。
2. 申请挂接要求父子都登记，任一未知返 ErrTenantNotFound；自挂接或沿父链能回到本租户的申请返 ErrCycle；已有挂接或待审批返 ErrLinkExists。
3. 申请只进入待审批，不改变继承关系；审批通过前子租户仍读到自己的策略。
4. 审批通过时重新检查整条祖先链与直接子数上限，成环仍拒；超过父节点直接子数返 ErrChildLimit 并保持待审批；待审批申请不占用直接子数配额；拒绝审批把子租户退回未挂接且不建立关系。
5. 审批通过时把父策略当前版本冻结为子租户的只读快照并记录版本；父策略从未发布时快照版本为零、策略为空；快照是只读副本，本地覆盖只影响读取视图，不改写快照本身。
6. 父策略发布产生单调递增版本，只改父自己的策略，不自动影响任何子租户。
7. 继承策略读取返回快照版本、快照内容与合并后的本地覆盖；已挂接子租户只读快照，不实时透传父策略。
8. 刷新快照取父策略当前最新完整版本一次性原子替换，刷新后继承版本与父当前版本一致；若本地覆盖引用的键在新版本中不存在，刷新必须显式失败并保留旧快照。
9. 本地覆盖只允许引用当前快照中存在的键，未知键返 ErrUnknownPolicyKey；覆盖项数到顶返 ErrOverrideLimit。
10. 解绑只作用于已挂接租户，解绑后继承策略转为只读副本，版本停在解绑时的快照，父策略后续发布不再影响。
11. 子孙列表按标识排序并包含整棵子树；环路检查沿整条祖先链而不是只看直接父节点。
12. 导出包含租户、挂接、待审批申请、各版本策略与冻结副本；恢复后状态一致，损坏载荷返 ErrBadSnapshot 且不破坏现有层级；待审批申请保留原申请时刻。硬性约束：刷新与父策略发布互斥，子租户只能拿到一个完整版本，不能混合两个版本；版本号单调递增，刷新原子替换快照，刷新失败不得留下半份策略；解绑与未完成的刷新互斥，解绑后只读副本不可再被父版本改写；每父节点直接子数与单租户本地覆盖项都是硬上限。版本对照表请一并附上：挂接时读到 v1，父发布后仍是 v1，刷新后读到 v2，解绑后停在 v1。

## 运行方式

```bash
go test ./...
```
