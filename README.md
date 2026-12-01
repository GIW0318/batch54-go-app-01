# batch54-go-app-tenant-05 / tenant_domain_rollback

模块路径：`gsb/batch54-go-app-tenant-05`
包名：`task`
实现文件：`tenant_domain_rollback.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-05` 导入实现）

## 题面

一次误删配置的复盘会上，运维提出只把配置域回滚到前一天凌晨：订单域引用了这批配置对象，回滚后引用全部悬空；另一组同学坚持把整个租户切到旧快照，结果与配置无关的审计域也被带回旧值。评审结论是按数据域部分回卷：选域补齐依赖闭包，各域按自己的目标时刻恢复，跨域引用核对不通过就整单撤回。问题落在模块 gsb/batch54-go-app-tenant-05 的 tenant_domain_rollback.go，包名 task，类型 TenantDomainRollback。关键方法签名保持如下：

NewTenantDomainRollback(cfg RollbackConfig) *TenantDomainRollback
Config() RollbackConfig
SetNow(now time.Time)
RegisterDomain(spec DomainSpec) (DataDomain, error)
AddDependency(domainID, dependsOn string) error
DependencyClosure(planID string) ([]string, error)
CreatePlan(planID, tenantID string) (RollbackPlan, error)
SelectDomain(planID, domainID string, target time.Time) (PlanDomain, error)
ValidatePlan(planID string) (PlanValidation, error)
PlanState(planID string) (RollbackPlan, bool)
PutObject(tenantID, domainID, objectID string) (DomainObject, error)
RecordWrite(tenantID, domainID string) (DataDomain, error)
RecordReference(tenantID, fromDomain, fromObjectID, toDomain, toObjectID string) error
Objects(tenantID, domainID string) []DomainObject
References(tenantID string) []Reference
Execute(planID string) (RollbackPlan, error)
AbortPlan(planID, reason string) (RollbackPlan, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册数据域校验标识与保留期：空白标识返回 ErrInvalidDomainID，非正保留期返回 ErrInvalidRetention，重复注册返回 ErrDomainExists；新域状态为当前，对象数为零。
2. 声明依赖要求两个域都已注册：未知域返回 ErrDomainNotFound，自依赖或形成环返回 ErrDependencyCycle，重复声明返回 ErrDependencyExists；失败不得留下新边。
3. 建计划校验标识与租户：空白分别返回 ErrInvalidPlanID 与 ErrInvalidTenantID，重复计划返回 ErrPlanExists；新计划处于草稿，不含任何域。
4. 选域校验计划状态与目标时刻：只有草稿可继续选域，重复选域返回 ErrDuplicateSelection，未知域返回 ErrDomainNotFound，目标时刻为零或晚于当前时刻返回 ErrInvalidTargetTime。
5. 依赖闭包按依赖图双向补齐：既补齐选中域依赖的上游域，也把依赖选中域的下游域一并列出，去重后返回；闭包查询不改变计划内容。
6. 规划校验先核对闭包完整性：缺域时返回 ErrClosureIncomplete，在结果与计划里列出缺失域清单，计划停留在草稿，任何域都不得进入恢复。
7. 规划校验再核对保留期：任一域的目标时刻早于该域可恢复的最早时刻，整个计划拒绝并返回 ErrOutsideRetention，列出超出保留期的域，已合法的域也不执行；目标时刻恰好等于最早可恢复时刻时按可恢复处理。
8. 校验通过把计划推进到规划完成；此后不再接受选域，重复校验返回 ErrPlanState。
9. 执行按依赖在上、引用方在下的顺序逐域恢复到各自目标时刻：目标时刻之后创建的对象在该域消失，之前创建的对象保留；未选中的域保持当前对象不变。
10. 执行完成后做跨域引用核对：恢复域内仍存在的对象指向的目标对象若已被回卷，整个计划中止，原因写明不一致的域与对象，已恢复域按撤销点回到执行前状态。
11. 中止只作用于未完成的计划，记录原因并进入已中止；已应用或已中止的计划再次中止返回 ErrPlanState，中止后执行同样返回 ErrPlanState。
12. 快照保存域依赖、计划、目标时刻与对象清单，恢复后已应用与已中止状态保持不变，对象可见性一致；载荷损坏返回 ErrBadSnapshot，现有内容不受影响。硬性约束：选域、闭包校验、执行与中止在同一临界区完成，同一计划同一时刻只有一个执行者；某域在执行期间被写入时，该域按冲突失败并触发整单撤销；导出不得看到半改写的域对象，恢复要么全成要么全不成，重启后已中止计划不得被重新执行；域数、计划域数与单域对象数是硬顶。交付前写清撤销点的记录口径：每个域在执行前记下对象清单与写入计数，撤销按这份记录回放，不依赖整租户别名切换。

## 运行方式

```bash
go test ./...
```

## 撤销点记录口径

执行前按 `tenant/domain` 为每个计划域保存完整对象记录（含 `Live` 状态）、写入计数和最后写入时间，并保存租户引用集；冲突或引用核对失败时，按这份执行前检查点逐域回放，删除执行窗口内新增的对象/引用记录，不通过整租户别名切换实现回滚。
