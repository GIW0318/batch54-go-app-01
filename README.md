# batch54-go-app-tenant-09 / tenant_sandbox_clone

模块路径：`gsb/batch54-go-app-tenant-09`
包名：`task`
实现文件：`tenant_sandbox_clone.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-09` 导入实现）

## 题面

值班群里转来一张截图：某位开发为复现线上问题，把生产库连接串贴进了本地环境，两天后沙箱里出现一整批未脱敏的手机号；同一周，另一个沙箱仍在调用生产计费接口，一次回收脚本还把源租户的附件表清掉了。事故通报要求把生产租户到隔离沙箱的克隆收进一条流水线，任何一步超出边界都算事故。问题落在模块 gsb/batch54-go-app-tenant-09 的 tenant_sandbox_clone.go，包名 task，类型 TenantSandboxClone。关键方法签名保持如下：

NewTenantSandboxClone(cfg SandboxConfig) *TenantSandboxClone
Config() SandboxConfig
SetNow(now time.Time)
RegisterMaskRule(domain, field string, sensitive bool) error
LoadSourceDomain(tenantID, domain string, records []SourceRecord) error
RequestClone(cloneID, sourceTenantID string, domains []string, ttl time.Duration) (CloneJob, error)
AdvanceSnapshot(cloneID string) (CloneJob, error)
MaskDomain(cloneID, domain string) (DomainStatus, error)
VerifyMasking(cloneID, domain string) (DomainStatus, error)
ProvisionSandbox(cloneID, sandboxTenantID string) (SandboxTenant, error)
MarkReady(cloneID string) (SandboxTenant, error)
ReadSandboxField(cloneID, domain, recordID, field string) (string, bool)
RegisterMember(cloneID, email string) (SandboxMember, error)
RegisterIntegration(cloneID, name, targetURL string) (IntegrationBinding, error)
ResolveIntegration(cloneID, name string) (string, error)
RenewSandbox(cloneID string, ttl time.Duration) (SandboxTenant, error)
ReclaimSandbox(cloneID, reason string) (SandboxTenant, error)
ExpireSandboxes(now time.Time) int
CloneState(cloneID string) (CloneJob, bool)
SandboxState(cloneID string) (SandboxTenant, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记规则与源数据：域或字段空白返回 ErrInvalidDomain 或 ErrInvalidField；记录标识为空或重复返回 ErrInvalidRecord；同租户同域再次装载整体替换。
2. 申请克隆校验标识、源租户与域：空白返回 ErrInvalidCloneID 或 ErrInvalidTenantID，未选域返回 ErrInvalidDomain，源租户未装载该域返回 ErrDomainNotFound；寿命非正或超上限返回 ErrInvalidTTL；克隆重复返回 ErrCloneExists；活跃沙箱数到顶返回 ErrSandboxQuota。新克隆为已申请状态。
3. 推进快照分两步：第一次进入快照中并记录快照时刻，同时抓取源租户当刻只读副本；第二次进入脱敏；其他状态返回 ErrStateConflict，克隆不存在返回 ErrCloneNotFound。
4. 脱敏只作用于脱敏阶段，域名必须在本次克隆的选择里，否则返回 ErrStateConflict 或 ErrDomainNotFound。
5. 脱敏逐域按规则进行：敏感字段改写为 ***，非敏感字段原样保留，脱敏字段数按该域敏感字段个数计；成功后进入已脱敏。
6. 域内出现没有规则的字段时整次脱敏停在该域：返回 ErrUnregisteredField，域置为已阻断并列出未登记字段，克隆停在脱敏阶段；补登记规则后可重新脱敏。
7. 覆盖校验只作用于已脱敏域，否则或重复返回 ErrStateConflict，已阻断域返回 ErrDomainBlocked；通过后该域进入已校验。
8. 创建沙箱要求所有域已校验，否则返回 ErrDomainsPending；成功后克隆进入配置中并记录沙箱标识。
9. 就绪检查在配置中执行并重新校验全部域的脱敏覆盖：源租户在克隆期间新增的敏感字段若没有规则，本次就绪必须阻断，不能沿用旧规则；通过后沙箱与克隆同进就绪，到期时刻为当前时刻加寿命。
10. 读取沙箱字段只对已脱敏或已校验域开放，返回脱敏值；敏感字段永远读不到原值，记录或字段不存在返回 false。
11. 沙箱成员只在配置中或就绪的沙箱上登记，空邮箱或缺 @ 的邮箱返回 ErrInvalidEmail，同一沙箱内重复邮箱返回 ErrMemberExists，成员邮箱统一改写为沙箱域内地址。
12. 续期只作用于就绪沙箱并重算到期时刻，超上限返回 ErrInvalidTTL；到期清理把沙箱与克隆同置过期并返回条数；回收只释放沙箱记录与成员，源租户记录条数不变，重复回收返回 ErrStateConflict；源租户下线不影响已有沙箱的保留期。硬性约束：克隆只读源租户在快照时刻的副本，任何阶段都不得回写源租户；申请、推进、脱敏、校验、创建与就绪在同一临界区完成，同一沙箱的并发就绪只能成功一次；导出不得看到半脱敏的域，恢复要么全成要么全不成；每源租户活跃沙箱数与沙箱寿命都是硬顶。

## 运行方式

```bash
go test ./...
```
