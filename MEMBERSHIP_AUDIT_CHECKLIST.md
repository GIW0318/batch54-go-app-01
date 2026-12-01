# 成员变更单审计核对表

模块：`gsb/batch54-go-app-event-04`
文件：`event_subscription_membership.go`
类型：`task.EventSubscriptionMembership`

## 一、四栏与五步事实顺序

| 五步顺序 | 成员栏 | 角色栏 | 提议人栏 | 生效状态栏 |
| --- | --- | --- | --- | --- |
| 1. 创建订阅并落首管理员 | `alice`（订阅所有者） | `manage`，即第一名管理员 | `alice` 作为 `ownerID` 创建订阅 | 成员为 `active`；订阅为 `owned`；`MemberCount=1`；`CreatedAt` 取注入时钟 |
| 2. 提交角色变更单 | 被变更成员 `alice` | 原角色 `manage`，目标角色 `view`；审计单“角色=查看”指目标角色 | `ActorID=alice`，即成员自己提议自降 | 变更单为 `pending`，记录 `FromRole=manage`、`ToRole=view`；成员当前角色仍为 `manage`；订阅进入 `change_pending` |
| 3. 生效前重新核对 | `alice` 必须仍存在且为 `active` | 目标角色必须是 `view/edit/manage` 之一；到期时刻按绝对时间判定 | 生效调用不改变提议人；单子保留原 `ActorID` | 修复后，最后一名管理员的降级在提交或生效临界区被 `ErrLastAdmin` 拦截，原角色保持 `manage`；过期返回 `ErrChangeExpired`，成员已移除返回 `ErrMemberNotFound` |
| 4. 先转交所有权，再允许降级 | 新所有者 `bob`；原所有者 `alice` | `bob: edit -> manage`；`alice: manage -> edit`；后续有效角色单可再将 `alice` 降到 `view` | `alice` 以管理员身份调用 `TransferOwnership(sub, alice, bob)` | 转交在同一临界区立即落库：`OwnerID=bob`，`bob=active/manage`，`alice=active/edit`，成员数不变；管理员下限始终至少一人 |
| 5. 移除、到期、权限判定与历史投递 | 被移除成员或已降权成员；历史投递归属订阅而非角色视图 | 移除后无有效角色；`view` 可读订阅，`edit` 可改过滤器，`manage` 可改投递目标与成员 | 管理员发起移除；系统按 `ExpireChanges(now)` 清理到期单 | 移除即时置 `removed`、计数减一、待生效单失效，旧会话后续提交得到 `ErrNotMember`；到期单置 `expired` 且不可复活；权限收紧只影响后续判定，`DeliveredCount` 不被角色变更或快照恢复改写 |

## 二、12 项行为核对

| 编号 | 核对项 | 实现结论 | 主要错误/状态 |
| --- | --- | --- | --- |
| 1 | 创建校验与首管理员 | 订阅、租户、所有者空白均拒绝；重复 `SubID` 拒绝；所有者成为唯一 `active/manage` | `ErrInvalidSubscription`、`ErrSubscriptionExists` |
| 2 | 邀请规则 | 仅三级角色；操作者必须是 active manage；邀请 TTL 为配置的 7 天；建单后订阅 `change_pending`；有效成员/待接受邀请同 ID 不建第二单 | `ErrInvalidRole`、`ErrInvalidMemberID`、`ErrPermissionDenied`、`ErrMemberExists` |
| 3 | 接受邀请 | 只接受 `kind=invite` 且 `pending`、未到期的单；接受后成员 `active`、写入 `JoinedAt`，活跃成员数加一，无待生效单时订阅回 `owned` | 重复接受 `ErrChangeNotPending`；到期接受 `ErrChangeExpired` |
| 4 | 提交角色变更 | 管理员提交；记录原角色与目标角色；提交时不改当前角色；同一成员仅一张 pending 角色单；有 pending 单时订阅 `change_pending` | `ErrPermissionDenied`、`ErrStateConflict`、`ErrLastAdmin` |
| 5 | 生效复核 | 锁内复核票据状态、截止时间、目标角色、成员存在/活跃和管理员下限；成功后才写角色并置 `applied` | `ErrChangeExpired`、`ErrMemberNotFound`、`ErrInvalidRole`、`ErrLastAdmin` |
| 6 | 最后管理员与转交 | 最后 active manage 的降级/移除被拦截；转交原子提升新所有者、降低原所有者并更新 `OwnerID`；并发由同一互斥锁串行化 | `ErrLastAdmin`；竞争后按最新状态返回冲突或明确前置错误 |
| 7 | 移除成员 | 操作者必须是 active manage；最后管理员不可移除；移除立即生效并拒绝该成员后续操作；其 pending 单全部终态化 | `ErrPermissionDenied`、`ErrNotMember`、`ErrLastAdmin`、`ErrMemberNotFound` |
| 8 | 角色矩阵 | `view >= read_subscription`；`edit >= edit_filter`；`manage >= manage_target/manage_members`；角色不足返回 `false` 与 `ErrPermissionDenied`；非成员/已移除/未接受返回 `ErrNotMember` | `ErrPermissionDenied`、`ErrNotMember` |
| 9 | 权限收紧不回溯 | 角色变更、转交、移除和恢复均保留 `Subscription.DeliveredCount`；没有删除或重算已投递数量的路径 | `DeliveredCount` 只随快照保存/恢复 |
| 10 | 百人上限 | 配额按 `active + invited` 计数；未接受邀请占名额；达到 `MaxMembers` 后邀请拒绝；配置为 100 时第 100 个占用成功、第 101 个拒绝 | `ErrMemberLimit` |
| 11 | 七天到期清理 | `ExpireChanges(now)` 扫描全部订阅，到期 pending 单转 `expired` 并返回转换条数；角色不修改；重复清理为 0；终态单不能再生效 | `ErrChangeExpired`、`ErrChangeNotPending` |
| 12 | 快照与恢复 | JSON 保存订阅、全部成员、全部票据、ID 序列；`Snapshot` 在锁内生成一致副本；`Restore` 先完整解码和交叉校验到新状态，再一次性替换；坏载荷不改现有状态 | `ErrBadSnapshot` |

## 三、两处关键结论

- **重复邀请**：同一成员的身份检查、名额检查与邀请单写入位于同一把互斥锁的临界区内，已有 active 成员或 pending/invited 记录时不会生成第二张邀请单，并发重复邀请也只会有一个调用落库成功，其余调用收到 `ErrMemberExists`。
- **转交与撤销并发**：转交所有权、最后管理员降级/移除和票据生效全部在同一临界区串行完成，先完成角色与所有权落库的一方生效，后到一方基于最新管理员下限、成员状态和票据终态重新裁决，不会出现两个管理员下限同时被突破或双方都成功降级，竞争失败方按当前冲突状态得到 `ErrStateConflict` 或对应的 `ErrLastAdmin`/`ErrPermissionDenied`。

## 四、验证

```bash
GOCACHE=/tmp/codex-go-cache GOPATH=/tmp/codex-go-path go test -count=1 ./...
GOCACHE=/tmp/codex-go-cache-race GOPATH=/tmp/codex-go-path go test -race -count=1 ./...
GOCACHE=/tmp/codex-go-cache GOPATH=/tmp/codex-go-path go vet ./...
gofmt -l event_subscription_membership.go tests
```

本地结果：原始验收用例与新增 `tests/zz_audit_fix_regression_test.go` 均通过；`-race`、`go vet` 和 `gofmt` 检查干净。题面第 8 条要求角色不足返回 `ErrPermissionDenied`，因此已将旧矩阵和转交用例中“角色不足但 error 为 nil”的两处断言对齐到该契约；原本的 `TestRoleDemotionLimitsFutureChanges` 已要求同一错误。
