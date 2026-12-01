# batch54-go-app-tenant-02 / tenant_suspension_holds

模块路径：`gsb/batch54-go-app-tenant-02`
包名：`task`
实现文件：`tenant_suspension_holds.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-02` 导入实现）

## 题面

周一上午客服接到同一位客户的三通电话：九点整还能改配置，九点零五改不动了，九点十分又突然可以，十点再试第三次被拒。值班查后台，计费侧的欠费持有在九点零二被清掉，法务侧的案件持有九点零八才补上，中途还有一次后台任务把积压的写放了出来。客户只看到时写时停，运维看到的是两条来源各管各的。问题落在模块 gsb/batch54-go-app-tenant-02 的 tenant_suspension_holds.go，包名 task，类型 TenantSuspensionHolds，负责租户暂停持有集合与写准入。关键方法签名保持如下：

NewTenantSuspensionHolds(cfg HoldConfig) *TenantSuspensionHolds
Config() HoldConfig
SetNow(now time.Time)
CreateTenant(tenantID string) (TenantSuspension, error)
AddHold(tenantID, source, holdID, reason string) (HoldRecord, error)
ClearHold(tenantID, source, holdID string) (TenantSuspension, error)
Holds(tenantID string) []HoldRecord
RequestRecovery(tenantID string) (RecoveryTicket, error)
ConfirmRecovery(tenantID string, version int) (TenantSuspension, error)
AdmitWrite(tenantID, actor string) (Admission, error)
AdmitRead(tenantID string) (Admission, error)
QueueBackgroundWrite(tenantID, writeID string) (int, error)
ListBlockedWrites(tenantID string) []string
ReleasePendingWrites(tenantID string) ([]string, error)
SuspensionDuration(tenantID string) (time.Duration, error)
TenantState(tenantID string) (TenantSuspension, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开通租户要求标识非空：空白返回 ErrInvalidTenant，重复返回 ErrTenantExists；新租户为 active、版本为零、没有持有，开通时刻记为激活时刻。
2. 持有按来源加持有编号唯一：同一组合重复添加只保留首份，添加时刻与版本都不变；同一来源可以并行挂多个不同编号的持有，清除必须逐个点名，不能按来源一次清空。
3. 任一持有存在时租户为 suspended 并记录首次暂停时刻；暂停期间再加持有不改变暂停时刻，只增加持有与版本；再次暂停以新持有加入时刻重新起算；持有不会随时间自动消失。
4. 写准入逐个持有判定：暂停时返回未放行并列出全部阻塞持有，按来源与编号排序；活跃时放行且阻塞列表为空。
5. 清除持有必须给出存在的来源与编号：不存在返回 ErrHoldNotFound 且版本不变；清掉最后一个持有后租户仍是 suspended，直到恢复确认。
6. 请求恢复要求持有集合为空：仍有持有返回 ErrHoldsRemain 并把剩余持有带回；已是活跃返回 ErrTenantActive；成功返回当前版本与请求时刻。
7. 确认恢复必须携带请求时的版本且持有集合为空：版本落后返回 ErrRecoveryStale，没有请求就确认返回 ErrRecoveryNotRequested；确认与新增持有同时发生时以后到的版本为准，恢复失败并重新列出持有。
8. 暂停时长按首次暂停到确认恢复计算，活跃租户返回上一段时长；从未暂停返回零；暂停期间查询随时钟推进增长，确认后冻结为最终值。
9. 读准入按配置放行或拒绝；拒绝时同样列出全部阻塞持有，允许时只给结论，两种情况都不改变持有集合与版本。
10. 暂停期间后台写进入待处理队列并返回位次，重复编号返回 ErrWriteExists；活跃时排队返回 ErrTenantNotSuspended。
11. 恢复前释放待处理写返回 ErrTenantSuspended；确认恢复后按入队顺序一次性放行并清空队列；重复释放返回空列表，不重复放行。
12. 快照保存租户、持有、版本与待处理写；恢复后暂停状态与队列一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有租户。硬性约束：持有增删、状态切换与写准入读取同一份持有集合，并在同一临界区完成；导出不得看到半个持有集合，恢复要么全成要么全不成，版本不得回退；每租户持有数与来源种类都是硬顶。交付时写清持有集合、版本与写准入的判定顺序，附一段客户三通电话各自被哪条持有拦下的对照；包内用例逐条跑通。

## 运行

在包目录执行：

```bash
go test ./...
```

`go test ./...` 会编译实现与 tests 下的用例，用例文件保持原样。
