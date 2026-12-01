# batch54-go-app-tenant-06 / tenant_residency_binding

模块路径：`gsb/batch54-go-app-tenant-06`
包名：`task`
实现文件：`tenant_residency_binding.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-06` 导入实现）

## 题面

合规抽查通知单上列了一条：某租户的日志服务落在未申报区域，开通记录却显示正常。复查又发现，策略收紧后已开通服务仍在写数据；策略恢复后受限服务没有回到正常。服务区域声明、租户策略与开通绑定各走各的，通知单要求一周内给出整改口径。模块 gsb/batch54-go-app-tenant-06 的 tenant_residency_binding.go，包名 task，类型 TenantResidencyBinding。关键方法签名保持如下：

NewTenantResidencyBinding(cfg ResidencyConfig) *TenantResidencyBinding
Config() ResidencyConfig
SetNow(now time.Time)
RegisterService(spec ServiceRegion) (ServiceRegion, error)
ServiceRegions(serviceID string) (ServiceRegion, bool)
SetPolicy(policy ResidencyPolicy) (ResidencyPolicy, error)
Policy(tenantID string) (ResidencyPolicy, bool)
RequestBinding(tenantID, serviceID, dataClass string) (ServiceBinding, error)
ValidateBinding(tenantID, serviceID string) (ServiceBinding, error)
EnableBinding(tenantID, serviceID string) (ServiceBinding, error)
Revalidate(tenantID string) (RevalidationResult, error)
BindingState(tenantID, serviceID string) (ServiceBinding, bool)
Bindings(tenantID string) []ServiceBinding
MigrateData(tenantID, serviceID, targetRegion string) (ServiceBinding, error)
WriteData(tenantID, serviceID string) (ServiceBinding, error)
ReadData(tenantID, serviceID string) (bool, error)
DisableBinding(tenantID, serviceID string) (ServiceBinding, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记服务校验标识、区域与数据类：空白标识 ErrInvalidService，区域空 ErrInvalidRegion，数据类空 ErrInvalidDataClass，重复 ErrServiceExists，到顶 ErrServiceLimit；内容按副本保存。
2. 设策略校验租户与版本：空白租户 ErrInvalidTenant，版本非正 ErrInvalidPolicy，不高于当前 ErrStalePolicy；写入后立即对全租户已开通绑定做一次原子复核。
3. 申请开通要求策略与服务都在：缺策略 ErrPolicyNotFound，缺服务 ErrServiceNotFound；空白数据类 ErrInvalidDataClass，服务未声明 ErrDataClassUnsupported，策略禁止 ErrDataClassForbidden。
4. 服务可用区域与策略允许区域无交集返回 ErrRegionNotAllowed 且不留绑定；有交集时绑定到允许区域。多区域可用而只允许其一时，选哪个允许区域在申请时一次决定，之后不得改绑。
5. 每租户每服务只一个绑定，重复 ErrBindingExists；单租户到顶 ErrBindingLimit；新绑定已申请态，记录当前策略版本，无数据。
6. 校验按当前策略重核区域与数据类：不满足返回相应错误且留在已申请；满足进入已校验并把绑定策略版本推进到当前。
7. 启用只接受已校验；绑定策略版本落后返回 ErrPolicyChanged，须重新校验；启用前再核区域与数据类，成功进入启用并允许写入。策略写入与启用并发时以策略版本提交点判定，不得先启用再立即受限。
8. 策略收紧后已启用绑定不再满足区域或数据类时当场受限：保留数据、允许读、拒写并返回 ErrWritesBlocked；其他租户不受影响。
9. 策略恢复或放宽后，受限绑定重新满足时回到启用并恢复写入；从策略写入到全部复核之间不得出现部分启用、部分受限的中间态。
10. 复核重算指定租户全部绑定，返回转受限与恢复启用的服务清单、未变化数量与当前策略版本；无变化时不得改状态或版本。
11. 迁移只对启用绑定开放：目标不在服务区域 ErrInvalidRegion，策略不允许 ErrRegionNotAllowed；被拒时区域与数据不变，成功只改区域。
12. 读允许启用与受限，其余 ErrStateConflict；禁用保留数据但读写都 ErrStateConflict，且仍占唯一绑定名额；快照保存策略版本、绑定状态、受限与数据标记，损坏 ErrBadSnapshot 且内容不变。硬性约束：开通必须同时满足区域允许与数据类兼容，逐项判定、缺一拒绝；策略写入与全量复核同一临界区，查询不得看到新旧策略混用的绑定；每租户每服务一个绑定，受限只停写不删数据；开通、校验与启用三步都要重新读取当前策略版本，迁移完成后仍受同一策略约束；导出不得半复核，恢复要么全成要么全不成。最后在说明里画一条从已申请到受限再回到启用的路径，写清策略版本在哪一步被推进，并说明受限期间的读路径。

## 运行方式

```bash
go test ./...
```
