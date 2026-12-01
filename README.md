# batch54-go-app-share-07 / share_domain_exception

模块路径：`gsb/batch54-go-app-share-07`
包名：`task`
实现文件：`share_domain_exception.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-07` 导入实现）

## 题面

安全组接到一张工单：一家合作方的域名验证上周已经到期，他们手上的外部分享链接却仍能打开文档；另一家合作方给单个资源申请了比域名允许的最高权限还高的例外，审批居然通过了；同一个资源同一个域名前后登记了两次例外，后到的那条把先到的级别和到期时间都覆盖了。后台的域名表和例外表各自过期，访问时没人合起来看。问题落在模块 gsb/batch54-go-app-share-07 的 share_domain_exception.go，包名 task，类型 ShareDomainException，负责域名验证状态的实时读取、资源例外的登记与到期回落。关键方法签名保持如下：

NewShareDomainException(cfg ShareConfig) *ShareDomainException
Config() ShareConfig
SetNow(now time.Time)
RegisterDomain(tenantID, domain string, maxLevel, defaultLevel int) (DomainEntry, error)
SubmitVerification(tenantID, domain string) (DomainEntry, error)
ConfirmVerification(tenantID, domain string, validFor time.Duration) (DomainEntry, error)
PauseDomain(tenantID, domain string) (DomainEntry, error)
RemoveDomain(tenantID, domain string) (DomainEntry, error)
RequestException(tenantID, resource, domain string, level int, ttl time.Duration) (DomainException, error)
RevokeException(tenantID, resource, domain string) (DomainException, error)
CheckShare(tenantID, resource, domain string) (ShareAccess, error)
EffectiveLevel(tenantID, resource, domain string) (int, error)
DomainState(tenantID, domain string) (DomainEntry, bool)
Exceptions(tenantID, resource string) []DomainException
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记域名校验租户、域名与级别：最高级别一到三，默认级别不高于最高级别，非法输入返回对应错误；新域名待验证，单租户域名数超限返回 ErrDomainLimit。
2. 提交验证只接受待验证或已过期域名，重复提交返回 ErrStateConflict；确认验证必须先提交，寿命非正返回 ErrInvalidTTL，成功后记下绝对到期时刻。
3. 暂停只作用于已验证域名，暂停后访问立即拒绝；移除对任意未移除域名生效，其所有例外一律不可用，重复暂停或移除返回 ErrStateConflict。
4. 申请例外要求域名当前已验证，资源空白、级别非正或寿命非正分别返回 ErrInvalidResource、ErrInvalidLevel、ErrInvalidTTL。
5. 例外级别不得超过域名最高级别，超出返回 ErrLevelExceedsDomain 且不改动已有例外。
6. 例外唯一键是资源与域名，重复登记返回 ErrExceptionExists，后到请求不得覆盖先到的级别与到期时刻。
7. 单资源例外数超过上限返回 ErrExceptionLimit，已有例外继续有效。
8. 校验外部分享时每次现读域名当前状态：待验证、暂停、已过期或已移除都直接拒绝，不因曾经验证过而放行，也不缓存上一次结果。
9. 域名有效时优先取生效例外级别，没有生效例外用默认级别，取到的级别不得超过域名最高级别。
10. 例外到期后访问回落默认策略；域名移除后过期例外不得复活，撤销的例外也不再参与级别计算。
11. 域名重新验证通过后，原有未到期例外继续按原到期时刻生效，不需要重新登记，也不延长到期时间。
12. 同一租户重复登记同一域名时复用原条目并重新验证，不生成第二个条目；验证过期与新建分享恰好同刻时以验证状态为准，过期即拒绝。硬性约束：访问校验每次原子读取域名当前状态与生效例外，不写统一失效标记、不缓存跨请求结果，同一资源同一域名的并发登记只能保留一个例外；例外不超过域名上限，唯一键为资源与域名，重复登记拒绝而不是覆盖；到期时刻绝对，域名移除后例外全部不可用；单租户域名数与单资源例外数都是硬上限。安全组要能凭一次现读判断复现放行或拒绝的理由。

## 运行方式

```bash
go test ./...
```
