# batch54-go-app-share-03 / share_ownership_swap

模块路径：`gsb/batch54-go-app-share-03`
包名：`task`
实现文件：`share_ownership_swap.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-03` 导入实现）

## 题面

事故复盘的时间线从 14:02 开始：交换单显示资源归属已经指向新负责人，原负责人却打不开自己创建的资源，共享面板里他仍挂在所有者条目上，ACL 归属一栏也还是旧名字。运维想回滚，才发现没有取消入口，预检失败的单子还留下半套共享条目。问题落在模块 gsb/batch54-go-app-share-03 的 share_ownership_swap.go，包名 task，类型 ShareOwnershipSwap。关键方法签名保持如下：

NewShareOwnershipSwap(cfg SwapConfig) *ShareOwnershipSwap
Config() SwapConfig
SetNow(now time.Time)
AddMember(userID string) error
RemoveMember(userID string) error
IsMember(userID string) bool
SetQuota(userID string, maxResources int) error
SetOrgPolicy(policy OrgPolicy) error
RegisterResource(res Resource) error
ResourceByID(resourceID string) (Resource, bool)
AddShare(resourceID, userID, permission string) (ShareEntry, error)
AddACLEntry(resourceID, userID, permission string) (ACLEntry, error)
ListShares(resourceID string) ([]ShareEntry, error)
ListAclEntries(resourceID string) ([]ACLEntry, error)
ProposeSwap(req SwapRequest) (SwapOrder, error)
Precheck(swapID string) (Eligibility, error)
SubmitSwap(swapID string) (SwapOrder, error)
CancelSwap(swapID, reason string) (SwapOrder, error)
GetReceipt(swapID string) (SwapReceipt, error)
OriginalOwnerEntries(swapID string) ([]ShareEntry, error)

需要修好的行为：
1. RegisterResource 校验资源标识与所有者，空白返回 ErrInvalidResource，重复返回 ErrResourceExists，所有者不在组织返回 ErrMemberNotFound；注册时建立唯一所有者条目，资源归属与 ACL 归属指向该用户。
2. AddMember、RemoveMember、IsMember 维护组织成员，重复加入返回 ErrMemberExists，移除不存在的成员返回 ErrMemberNotFound；SetQuota 写单用户可持有资源上限，负值返回 ErrInvalidQuota。
3. AddShare 只允许组织成员，重复用户返回 ErrShareExists，条目数到顶返回 ErrShareLimit；AddACLEntry 记录当前归属快照，条目数到顶返回 ErrACLLimit；ListShares 与 ListAclEntries 按条目标识升序返回副本。
4. ProposeSwap 校验交换单号、资源、原所有者与新所有者，空白或两边相同返回 ErrInvalidSwap，重复单号返回 ErrSwapExists，资源不存在返回 ErrResourceNotFound，原所有者与资源归属不符返回 ErrNotOwner；新单处于预检中并记录发起时刻。
5. Precheck 只读判定，依次检查组织策略、接收方成员资格与配额、ACL 与共享条目上限，返回 allowed 与具体原因；预检不得改动资源、共享、ACL 或交换单阶段。
6. SubmitSwap 提交前在同一临界区重新执行预检；不通过时交换单转已拒绝并记录原因，资源归属、共享条目与 ACL 一律不动，预检失败零残留。
7. 提交成功一次完成三件事：资源归属与 ACL 归属改指向新所有者；原所有者条目降为协作者，权限取配置值；接收方没有条目时新增所有者条目，已有条目则提升为所有者而不重复生成。
8. 原有共享条目一条不少，其他协作者权限不变，已签发分享与待处理访问申请按资源标识继续有效，后续再次转移时上一任所有者的协作者条目同样保留；ACL 条目逐条把归属字段改写为新所有者并返回改写条数，超出配置上限时预检拒绝。
9. 重复提交同一交换单返回首次结果，不重复改写或新增条目，提交时刻不变；已提交的交换单不能取消，取消只作用于预检中的单子并记录原因，取消后资源与条目保持原样。
10. GetReceipt 返回交换单阶段、原因、保留共享清单、改写条数与提交时刻；OriginalOwnerEntries 只对已提交交换返回原所有者当前条目，未提交返回 ErrSwapNotCommitted。
11. 提交事务前重新确认成员、配额、策略与条目上限；同一交换单并发提交只能产生一次归属交换，提交与取消并发时只有一个结果，查询侧不得看到只改了一半的资源、共享与 ACL。硬性约束：资源归属、原所有者协作者条目、ACL 归属三项必须在同一提交内改写；预检与提交同一事务边界，提交时重新确认成员资格、配额与组织策略；预检失败零残留；重复提交按交换单号幂等；共享条目上限与单次 ACL 改写上限都是硬顶。

## 运行方式

```bash
go test ./...
```
