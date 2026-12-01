# batch54-go-app-tenant-01 / tenant_closure_erasure

模块路径：`gsb/batch54-go-app-tenant-01`
包名：`task`
实现文件：`tenant_closure_erasure.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-01` 导入实现）

## 题面

注销工单在保留期最后一天被要求撤回：客户上午提工单说误操作，客服下午才发现内容域已经擦除，计费域还停在保留期；同一天另一个租户的法律保留通知只针对计费域，工单系统却把整个租户的擦除一起停住；还有一份注销单在擦除开始前撤回，数据恢复了，可重新注销时保留期却从旧日期起算。四张单子把冻结、域保留期、擦除顺序与部分撤回摊开。问题落在模块 gsb/batch54-go-app-tenant-01 的 tenant_closure_erasure.go，包名 task，类型 TenantClosureErasure。关键方法签名保持如下：

NewTenantClosureErasure(cfg ClosureConfig) *TenantClosureErasure
Config() ClosureConfig
SetNow(now time.Time)
RegisterTenant(tenantID string) (TenantRecord, error)
RegisterDomain(tenantID string, spec DomainSpec) (DomainState, error)
SubmitClosure(tenantID string) (TenantRecord, error)
WithdrawClosure(tenantID string) (WithdrawResult, error)
AddLegalHold(tenantID, domain, reason string) (DomainState, error)
ReleaseLegalHold(tenantID, domain string) (DomainState, error)
TenantWritable(tenantID string) (bool, error)
AdvanceErasure(tenantID string) (EraseProgress, error)
ClosureState(tenantID string) (TenantRecord, bool)
DomainStates(tenantID string) ([]DomainState, error)
ErasedDomains(tenantID string) ([]string, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记租户校验标识，空白返回 ErrInvalidTenant，重复返回 ErrTenantExists，租户数到顶返回 ErrTenantLimit；新租户为活跃、未冻结且可写。
2. 登记数据域要求租户存在且未提交注销，否则返回 ErrTenantNotFound 或 ErrStateConflict；空白域名返回 ErrInvalidDomain，保留期非正返回 ErrInvalidRetention，重复返回 ErrDomainExists，依赖未知返回 ErrUnknownDependency，自依赖返回 ErrDependencyCycle，域数到顶返回 ErrDomainLimit。
3. 提交注销把活跃租户推进到关闭中并置冻结，写入判定立即为否；重复提交返回 ErrStateConflict；提交后不得再登记数据域。
4. 提交时按每个域自己的保留期算出可擦除时刻，内容域与计费域可相差很多天，不能用租户级期限代替；保留期未到不擦除。
5. 擦除按依赖顺序推进，先擦除被依赖的派生与索引域，再擦除主数据；同一批推进里，依赖已擦除的域继续，依赖未擦除的域进入跳过；已擦除域按名称升序可查。
6. 法律保留只作用于所属域，该域进入保留态并记录原因，其他域照常擦除；已擦除域不得加法律保留，返回 ErrDomainErased；重复加保留或对非保留域解除返回 ErrStateConflict。
7. 解除法律保留把域退回保留态，保留期已过的下次推进即可擦除；推进幂等，已擦除的域不重复计数，擦除时刻不变。
8. 全部域擦除后租户为已关闭；仍有域被保留或保留期未到时，租户停在关闭中或擦除中，不得提前关闭。
9. 撤销在首个域擦除前可完整恢复：租户回活跃、解冻、各域回保留态且可擦除时刻清零；此时再推进返回 ErrStateConflict。
10. 已有域被擦除后撤销只能恢复未擦除域，租户记为部分保留，已擦除域保持已擦除且不可复活；全部域都已擦除时撤销返回 ErrClosureComplete。
11. 撤销后重新提交注销，保留期从新的提交时刻重算；撤销与擦除同时到达以擦除提交点为准，已提交的擦除不得回退成完整恢复；租户标识在全部域擦除完成前不得被新租户复用。
12. 快照保存租户状态、冻结、各域保留期、可擦除与擦除时刻、法律保留；恢复后继续推进按剩余保留期判定，损坏载荷返回 ErrBadSnapshot 且不破坏现有租户。硬性约束：提交注销与冻结在同一提交点完成，写入判定与状态切换不得分两步；擦除按依赖顺序执行且每个域幂等；撤销只在首个域擦除前完整恢复，之后只恢复未擦除域；租户数、域数与保留期都是硬边界，超限不得登记。

## 运行方式

```bash
go test ./...
```
