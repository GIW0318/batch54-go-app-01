# batch54-go-app-share-01 / share_link_grant

模块路径：`gsb/batch54-go-app-share-01`
包名：`task`
实现文件：`share_link_grant.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-01` 导入实现）

## 题面

撤销分享链接的第二天，外部合作方仍能通过旧链接打开合同附件，安全审计记成高危；同一批链接里，最后一个兑换名额被两个请求同时抢到，剩余数变成负数；运营把过期链接重新启用后，旧链接和旧凭据一起复活，撤销记录形同虚设。问题落在模块 gsb/batch54-go-app-share-01 的 share_link_grant.go，包名 task，类型 ShareLinkGrant，负责创建分享链接、原子兑换并签发凭据、撤销与代际校验、过期清理和同资源重建。关键方法签名保持如下：

NewShareLinkGrant(cfg ShareConfig) *ShareLinkGrant
Config() ShareConfig
SetNow(now time.Time)
Now() time.Time
CreateLink(spec LinkSpec) (ShareLink, error)
Redeem(linkID, subject string) (RedeemResult, error)
Remaining(linkID string) (int, error)
Revoke(linkID, reason string) (ShareLink, error)
Validate(credentialID, subject string) (AccessDecision, error)
PurgeExpired() (int, error)
Rebuild(oldLinkID string, spec LinkSpec) (ShareLink, error)
Link(linkID string) (ShareLink, bool)
Credential(credentialID string) (ShareCredential, bool)
Credentials(linkID string) []ShareCredential
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建链接校验标识、资源、所有者、权限、上限与到期：空白标识返回 ErrInvalidLinkID，重复标识返回 ErrLinkExists，资源为空返回 ErrInvalidResource，所有者为空返回 ErrInvalidOwnerID，权限非法返回 ErrInvalidPermission，权限高于所有者返回 ErrPermissionTooHigh，上限超出允许范围返回 ErrInvalidLimit，未知链接返回 ErrLinkNotFound。
2. 到期时刻必须晚于当前时刻且不超过最长有效期，否则返回 ErrInvalidExpiry 或 ErrLifetimeExceeded；新链接处于生效中、代际为 1、剩余兑换数等于上限。
3. 兑换要求链接生效、未到期且剩余大于零并在同一临界区完成扣减与凭据签发；扣到零立即转为已用尽，剩余数不得为负。
4. 凭据记录链接号、代际、主体、权限、资源标识与到期，到期取链接到期；同一链接的凭据按签发顺序可查。
5. 撤销只作用于生效中的链接，成功后退还剩余名额并把链接代际加一；已用尽、已过期、已撤销都是终态，再次撤销返回 ErrLinkTerminal，不可复活。
6. 校验凭据先查是否存在，再比对链接状态与代际：链接已撤销返回拒绝并记已撤销，即使凭据未到期；代际不一致也拒绝，不得只看凭据。
7. 凭据到期后校验返回拒绝并记已过期；链接到期后兑换返回 ErrLinkExpired，清理任务把到期生效链接批量转为已过期并返回条数。
8. 重建只允许针对已用尽、已过期或已撤销的旧链接，且资源标识必须一致；旧链接仍为生效中时返回 ErrLinkActive，资源不一致返回 ErrResourceMismatch。
9. 重建产生新链接号与自己的代际，旧链接与旧凭据永久拒绝；新链接的上限、权限与到期按新参数校验，不沿用旧链接的名额。
10. 同一链接最后一个名额被两个请求同时兑换时只能有一个成功，另一个返回已用尽，剩余数为零，凭据只签发一张。
11. 资源被移到其他目录后，已签发凭据仍按创建时的资源标识访问，不跟随路径；重建同资源链接也以资源标识为准，不做路径推断。
12. 代际与剩余数随导出保存，恢复后按绝对到期时刻判断状态；载荷损坏返回 ErrBadSnapshot 且不破坏现有链接与凭据。硬性约束：兑换扣减与凭据签发原子，剩余数不为负；撤销递增链接代际，凭据校验必须同时匹配链接号与代际；已用尽、已过期、已撤销都是终态，重新创建只能产生新链接；单链接最多 1000 次兑换、最长 30 天、权限级别不超过资源所有者；代际与剩余数重启后从导出内容恢复。最后交付链接与凭据的代际对照、撤销前后校验记录、恢复后的剩余数一致性证明；过期清理与重建再用脚本复跑确认。

## 运行方式

```bash
cd batch54-go-app-share-01
go test ./...
```

只使用 Go 标准库，`go build ./...`、`go vet ./...`、`gofmt -l .` 均须干净。
