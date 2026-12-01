# batch54-go-app-tenant-04 / tenant_billing_profile

模块路径：`gsb/batch54-go-app-tenant-04`
包名：`task`
实现文件：`tenant_billing_profile.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-04` 导入实现）

## 题面

税务审计抽取的三十张发票里，同一税号同时出现在 A、B 两家租户的抬头下；A 上月把开票资料换成新版本，旧版本的税号却继续被 B 用来提交验证；还有一张三个月前开出的发票，抬头被新版本资料追溯改成了新法人名称，和客户手里的发票对不上。问题落在模块 gsb/batch54-go-app-tenant-04 的 tenant_billing_profile.go，包名 task，类型 TenantBillingProfile。关键方法签名保持如下：

NewTenantBillingProfile(cfg BillingConfig) *TenantBillingProfile
Config() BillingConfig
SetNow(now time.Time)
CreateDraft(tenantID, versionID string, data BillingData) (BillingProfile, error)
SubmitForVerification(tenantID, versionID string) (BillingProfile, error)
RecordVerification(tenantID, versionID string, approved bool, reason string) (BillingProfile, error)
Activate(tenantID, versionID string) (BillingProfile, error)
CurrentProfile(tenantID string) (BillingProfile, bool)
ProfileAt(tenantID string, at time.Time) (BillingProfile, bool)
RetireProfile(tenantID string) (BillingProfile, error)
CloseTenant(tenantID string) (TenantClosure, error)
TaxIDHolder(taxID string) (TaxIDHold, bool)
ProfileHistory(tenantID string) []BillingProfile
IssueInvoice(tenantID, invoiceID string) (InvoiceRecord, error)
Invoice(tenantID, invoiceID string) (InvoiceRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建草稿校验租户、版本与税号：空租户 ErrInvalidTenantID、空版本 ErrInvalidVersionID、空税号 ErrInvalidTaxID，重复版本 ErrVersionExists；新版本草稿态，版本号按租户内已有版本递增。
2. 草稿提交验证即占位税号：状态转已提交并生成持有占位；占位属于同一租户时放行，属于其他租户且仍持有、已确认或保留期时返回 ErrTaxIDTaken，版本留在草稿且不占位；重复提交或状态不符 ErrVersionState，未知版本 ErrVersionNotFound。
3. 只有已提交版本可以记录验证：通过转已验证、把占位置为已确认并记录验证说明；失败转回草稿、释放占位并保留原因；其他状态返回 ErrVersionState。
4. 激活必须显式调用且只接受已验证版本，未验证 ErrNotVerified；激活后该版本为当前版本，上一版本转历史并记录替代时刻。
5. 同一租户同一时刻只有一个当前版本；激活新版本时，旧税号与新税号不同则释放旧占位，相同则占位转挂到新版本。
6. 历史版本只读：列表按创建顺序返回，当前版本保留激活时刻，被替代版本保留替代时刻；按时刻查询返回该时刻生效的版本，激活前查不到。
7. 停用把当前版本转历史并释放税号，租户随后可提交新版本；无当前版本时停用返回 ErrNoActiveProfile。
8. 关闭租户记录关闭时刻与保留截止时刻；关闭后创建草稿、提交验证、激活、停用都返回 ErrTenantClosed，重复关闭同样返回 ErrTenantClosed。
9. 占位按全局唯一键查询，返回持有租户、版本、状态与释放时刻；验证失败、停用、换税号激活都要把旧占位置为已释放，保留期结束的占位由按时刻清理置为已过期。
10. 开票时把当前版本资料整体快照写入发票记录，此后激活新版本不改变已开发票的抬头、税号与地址；同一发票号重复开具返回 ErrInvoiceExists。
11. 快照保存版本、占位、发票与租户关闭记录；恢复后当前版本、占位归属与历史查询结果一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。
12. 同一税号两租户同时提交只能一方成功；租户关闭后税号在保留期内不可被新租户提交，结束后才释放，期间历史发票仍可查。硬性约束：提交占位、验证、激活与停用原子完成，同一税号同一时刻只能被一个租户持有；同一租户同一时刻只有一个当前版本，激活是唯一替换入口；已开发票引用开票时快照，不被新版本追溯改写；版本、占位与发票的快照恢复要么全成要么全不成；租户关闭后的保留期是硬窗口，期内占位不得被其他租户提交。

## 运行方式

```bash
go test ./...
```
