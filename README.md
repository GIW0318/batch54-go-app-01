# batch54-go-app-coord-01 / coord_tenant_lease_registry

模块路径：`gsb/batch54-go-app-coord-01`
包名：`task`
实现文件：`coord_tenant_lease_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-01` 导入实现）

## 题面

季度对账那天，资源方台账和租户台账第一次对不上：一块加速卡在资源方显示空闲三天，租户侧却还挂着一张在用的租约；另一块卡上，前后两个租户的占用时段重叠了六个小时；还有一批租约到期后一直停在待回收，既没有再出租，也没人把它关掉。三本记录指向同一处：授予、续租、回执和回收各自推进，没有一张以租约号为锚的状态机。问题落在模块 gsb/batch54-go-app-coord-01 的 coord_tenant_lease_registry.go，包名 task，类型 CoordTenantLeaseRegistry。关键方法签名保持如下：

NewCoordTenantLeaseRegistry(cfg LeaseConfig) *CoordTenantLeaseRegistry
Config() LeaseConfig
SetNow(now time.Time)
RegisterResource(spec ResourceSpec) (Resource, error)
RequestLease(resourceID, tenantID string) (TenantLease, error)
GrantLease(resourceID, leaseID string) (TenantLease, error)
RenewLease(leaseID, tenantID string) (TenantLease, error)
AcknowledgeReclaim(leaseID, tenantID string) (TenantLease, error)
AckOf(leaseID string) (ReclaimAck, bool)
ReleaseLease(leaseID, tenantID string) (TenantLease, error)
SweepExpired() (SweepResult, error)
ResourceState(resourceID string) (Resource, bool)
LeaseState(leaseID string) (TenantLease, bool)
Leases() []TenantLease
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记资源校验标识，空白返回 ErrInvalidResource，重复返回 ErrResourceExists，资源数到顶返回 ErrResourceLimit；新资源为空闲、无租约。
2. 申请租约校验租户标识，空白返回 ErrInvalidTenant，资源未知返回 ErrResourceNotFound；申请处于申请中并记录申请时刻，尚未授予时到期为空。
3. 资源已有申请中、已授予或待回收的租约时，新申请返回 ErrResourceBusy 并带回当前租约；活跃租约数到顶返回 ErrLeaseLimit。
4. 授予把申请中租约推进到已授予，同一提交点把资源置为已租出并写入租约号与租户；到期为授予时刻加租期；重复授予返回 ErrStateConflict，租约未知返回 ErrLeaseNotFound。
5. 续租只接受已授予或续租中的租约，租户不符返回 ErrTenantMismatch；是否到期以资源方收到请求的时刻判定，发出早于到期但收到时已到期仍返回 ErrLeaseExpired。
6. 到期前续租把到期推进为当前时刻加租期，续租次数加一，状态记为续租中；续租不改写资源的租出状态。
7. 到期扫描把已到期租约移入待回收，资源同步置为待回收并记录回收截止时刻，截止为扫描时刻加宽限期；扫描返回本次到期数与本次回收数。
8. 待回收租约收到租户回执后标记已回收，资源回到空闲并清空租约号；重复回执返回 ErrStateConflict；宽限期内补发回执只视为归还，租户想继续使用必须重新申请，原租约不复活。
9. 宽限期结束仍无回执的，由下一次扫描标记已回收并释放资源；已回收或已释放的租约号不得再续租，返回 ErrLeaseExpired，同一资源的新租约必须使用新租约号。
10. 主动释放只接受活动租约，成功后标记已释放并立即把资源置为空闲；已回收、已释放或申请中的租约再次释放返回 ErrStateConflict。
11. 查询按租约号升序返回全部租约，资源与租约查询对未知标识返回不存在；申请中的租约不改变资源状态，资源仍为空闲。
12. 快照保存资源、租约状态、到期与回收截止时刻；恢复后待回收截止不变，已授予租约按原到期判定，损坏载荷返回 ErrBadSnapshot 且不破坏现有账目。硬性约束：授予与资源状态切换、回执与资源释放、扫描与状态推进都必须原子完成，同一资源同一时刻只有一个有效租约；续租、回执与扫描并发时只有一个转移生效，其余返回明确错误；资源数、活跃租约数、租期与宽限期都是硬边界，超限不得写入。

## 运行方式

```bash
go test ./...
```
