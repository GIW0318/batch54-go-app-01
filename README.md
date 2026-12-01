# batch54-go-app-event-04

- 模块路径：`gsb/batch54-go-app-event-04`
- 源文件：`event_subscription_membership.go`
- 包名：`task`
- 类型：`EventSubscriptionMembership`

## 题面

审计把一张成员变更单摊在桌上：四栏分别是成员、角色、提议人、生效状态，其中角色一栏写着查看，提议人一栏却是这位成员自己，生效状态还标着已生效。顺着这张单子往下查，三件事都能复现：最后一名管理员把自己降成查看之后，订阅再也没有人能改投递目标；被移除的成员用旧会话仍能提交过滤器修改；还有一次权限收紧之后，历史投递记录被一并藏了起来。问题落在模块 gsb/batch54-go-app-event-04 的 event_subscription_membership.go，包名 task，类型 EventSubscriptionMembership，负责订阅成员的邀请、接受、角色变更、移除、所有权转交与权限判定。关键方法签名保持如下：

NewEventSubscriptionMembership(cfg MembershipConfig) *EventSubscriptionMembership
Config() MembershipConfig
SetNow(now time.Time)
CreateSubscription(subID, tenantID, ownerID string) (Subscription, error)
SubscriptionState(subID string) (Subscription, bool)
InviteMember(subID, actorID, inviteeID, role string) (ChangeTicket, error)
AcceptInvite(subID, changeID string) (Member, error)
SubmitChange(subID, actorID, memberID, role string) (ChangeTicket, error)
ApplyChange(subID, changeID string) (ChangeTicket, error)
WithdrawChange(subID, changeID string) (ChangeTicket, error)
TicketState(subID, changeID string) (ChangeTicket, bool)
RemoveMember(subID, actorID, memberID string) (Member, error)
TransferOwnership(subID, actorID, newOwnerID string) (Member, error)
CanPerform(subID, memberID, action string) (bool, error)
MemberRole(subID, memberID string) (Member, bool)
Members(subID string) []Member
ExpireChanges(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建订阅校验订阅、租户与所有者，空白返回 ErrInvalidSubscription，重复标识返回 ErrSubscriptionExists；所有者成为第一名管理员，订阅处于有主状态，成员数为一。
2. 角色只有查看、编辑、管理三级，其他值返回 ErrInvalidRole；邀请要求操作者是管理员，否则返回 ErrPermissionDenied；邀请单七天后到期，订阅进入变更待生效；同一成员重复邀请返回 ErrMemberExists，不生成第二张邀请单。
3. 接受邀请只认待生效的邀请单，重复接受返回 ErrChangeNotPending，过期接受返回 ErrChangeExpired；接受后成员进入已加入，成员数加一，订阅回到有主状态。
4. 变更单由管理员提交，记录原角色与目标角色，提交时角色不变；提交后订阅进入变更待生效，待生效单清零后回到有主；同一成员只能有一张待生效的角色变更单，重复提交返回 ErrStateConflict。
5. 生效时重新核对成员仍在、单未过期、角色合法；过期返回 ErrChangeExpired 并保持原角色，成员已移除返回 ErrMemberNotFound。
6. 撤销最后一名管理员返回 ErrLastAdmin，必须先转交所有权；转交后新所有者升管理员，原所有者降编辑，成员数不变；转交与撤销并发时以先落库者为准，另一方返回 ErrStateConflict。
7. 移除成员要求操作者是管理员，移除最后一名管理员返回 ErrLastAdmin；移除立即生效，待生效变更单一并失效，其后续提交返回 ErrNotMember。
8. 权限判定按角色分级：查看可读订阅，编辑可改过滤器，管理可改投递目标与成员；角色不足返回 false 与 ErrPermissionDenied，已移除成员返回 ErrNotMember。
9. 权限收紧只影响之后的配置修改与投递目标变更，不回溯已投递事件；已投递数量不减。
10. 成员上限一百名，达到上限后邀请返回 ErrMemberLimit，已邀请未接受也占名额。
11. 变更单七天未生效由到期清理撤回，返回撤回条数，角色保持不变；撤回与过期不可复活。
12. 导出保存订阅、成员、角色与全部变更单；恢复后待生效单仍可继续生效，已移除成员不得复活，载荷损坏返回 ErrBadSnapshot 且不清空成员。硬性约束：邀请、接受、提交、生效、移除与转交在同一临界区完成，管理员下限在并发降级下仍成立，只有一方成功；导出不得看到半更新的成员表，恢复要么全成要么全不成；成员上限、角色级数与变更单有效期都是硬上限。交付时把成员、角色、提议人、生效状态四栏与五步事实顺序写成核对表。重复邀请与转交撤销并发这两处，用一段文字各给一句结论。

## 运行方式

在本目录执行：

```bash
go test ./...
```
