# batch54-go-app-share-05 / share_access_request

模块路径：`gsb/batch54-go-app-share-05`
包名：`task`
实现文件：`share_access_request.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-05` 导入实现）

## 题面

季度权限评审会上，四张工单被并到同一页：同一份报表被同一个人连续申请三次，待办里出现三张单；一张授权过期一周，访问检查仍然放行；申请被拒第二天又提交，冷却像不存在；还有人本来就有编辑权限，批准后又多出一张授权。问题落在模块 gsb/batch54-go-app-share-05 的 share_access_request.go，包名 task，类型 ShareAccessRequest，负责把访问申请单与限时授权分开管理、复用待处理申请、按绝对到期时刻收回授权并维护拒绝冷却。关键方法签名保持如下：

NewShareAccessRequest(cfg ShareConfig) *ShareAccessRequest
Config() ShareConfig
SetNow(now time.Time)
SubmitRequest(userID, resourceID, reason string) (AccessRequest, error)
PendingRequests(userID string) []AccessRequest
Approve(requestID, level string, ttl time.Duration) (Grant, error)
Deny(requestID, reason string) (AccessRequest, error)
RevokeGrant(grantID, reason string) (Grant, error)
AccessCheck(userID, resourceID, level string) (AccessDecision, error)
GrantState(grantID string) (Grant, bool)
RequestState(requestID string) (AccessRequest, bool)
ExpireGrants(now time.Time) (int, error)
CooldownUntil(userID, resourceID string) (time.Time, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交申请校验用户、资源与理由：空白用户或资源返回 ErrInvalidUserID 或 ErrInvalidResourceID；同一用户同一资源已有待处理申请时直接返回该申请，不新建；新申请处于待处理并记录创建时刻。
2. 待处理上限：单用户达到配置上限返回 ErrUserPendingLimit，单资源达到配置上限返回 ErrResourcePendingLimit，已存在的待处理申请不受影响。
3. 拒绝冷却：拒绝把待处理申请置为已拒绝并记录冷却截止为拒绝时刻加配置时长；冷却内再次提交返回 ErrCooldown，冷却结束后允许新建。
4. 批准校验级别与时长：未知级别返回 ErrInvalidLevel，时长非正或超过配置上限返回 ErrInvalidTTL；申请不存在返回 ErrRequestNotFound，非待处理返回 ErrRequestState。
5. 批准生成授权时，到期时刻为批准时刻加请求时长，绝对时刻不随查询漂移；申请置为已批准并记录来源授权。
6. 访问检查按读、评论、写、管理四个级别从低到高判定，只有有效授权级别不低于请求级别才放行；无授权或级别不足返回不允许并给出原因。
7. 访问检查先按当前时刻收回已到期授权：到期时刻小于等于当前时刻的授权置为已到期，同刻检查以授权状态为准，不能先放行再收回。
8. 到期收回接口扫描全部生效授权，把已到期置为已到期并返回条数；重复扫描返回零，不重复写终态。
9. 撤销只作用于生效授权，撤销后立即访问拒绝；已到期或已撤销返回 ErrGrantState，未知授权返回 ErrGrantNotFound。
10. 快照保存申请、授权、冷却与绝对到期时刻；恢复后按当前时刻重新判定到期与冷却，待处理申请唯一性与授权状态不变；载荷损坏返回 ErrBadSnapshot 且不破坏现有数据。
11. 申请人在待处理期间已通过其他途径获得同等或更高权限时，批准不再生成新授权，直接把申请置为已批准并返回已有授权。
12. 授权被撤销与其到期同刻发生时只记一次终态，不重复写审计；待处理申请在批准前已有权限的，也按已有授权处理。硬性约束：提交、批准、拒绝、撤销、到期收回与访问检查在同一临界区完成，授权到期与访问判定同源；同一用户同一资源的待处理申请唯一；拒绝冷却期内不建新单；授权最长七天且到期时刻绝对；单用户二十条、单资源一百条待处理上限；快照恢复要么全成要么全不成。交付时附申请单与授权的两条状态线，以及到期时刻与访问检查同源的一处判定说明。

## 运行方式

```bash
go test ./...
```
