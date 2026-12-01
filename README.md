# batch54-go-app-tenant-08 / tenant_plan_resize

模块路径：`gsb/batch54-go-app-tenant-08`
包名：`task`
实现文件：`tenant_plan_resize.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-08` 导入实现）

## 题面

续约会上销售答应客户随时可以降到小套餐，客户第二天就提交了降档，隔天投诉两件事：半年积累的分析数据少了三分之二，页面只剩最近一个月的量；账单上又出现一笔说不清的扣款，财务查了半天只看到套餐已经换成小的，差额却没有入账。同一张变更单客户连点了两次提交，第二次又走了一遍完整流程。问题落在模块 gsb/batch54-go-app-tenant-08 的 tenant_plan_resize.go，包名 task，类型 TenantPlanResize，负责套餐即时变更、剩余账期差额结算与降档超额处置。关键方法签名保持如下：

NewTenantPlanResize(cfg ResizeConfig) *TenantPlanResize
Config() ResizeConfig
RegisterPlan(plan Plan) error
OpenAccount(tenantID, planCode string, cycleStart, cycleEnd int64) (Account, error)
SelectOveragePolicy(tenantID string, policy OveragePolicy) error
Policy(tenantID string) (OveragePolicy, bool)
CurrentPlan(tenantID string) (Plan, bool)
Usage(tenantID string) (UsageSnapshot, bool)
RecordUsage(tenantID string, units int) (UsageSnapshot, error)
SubmitChange(req ChangeRequest) (ChangeReceipt, error)
ConfirmChange(changeID string) (ChangeReceipt, error)
PreviewDelta(tenantID, targetPlan string, at int64) (ChangeReceipt, error)
OverageRecords(tenantID string) []OverageRecord
SettleCycle(tenantID string, at int64) (Settlement, error)
ChangeState(changeID string) (ChangeReceipt, bool)
Ledger(tenantID string) []LedgerEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册套餐校验代码、包含用量与价格：空白代码、非正用量或负价格返回 ErrInvalidPlan；重复代码返回 ErrPlanExists；套餐数到顶返回 ErrPlanLimit。
2. 开户校验租户、套餐与账期：空白租户返回 ErrInvalidTenant，未知套餐返回 ErrPlanNotFound，账期终点不晚于起点返回 ErrInvalidCycle；重复开户返回 ErrAccountExists，新账户用量为零。
3. 选择超额策略只接受 block 与 bill，其他值返回 ErrInvalidPolicy；降档产生超额而尚未选择策略时提交返回 ErrPolicyRequired。
4. 记录用量只接受正整数，零或负数返回 ErrInvalidUnits；策略为 block 且累计将超过当前上限时返回 ErrUsageBlocked，原有用量保持不变。
5. 试算差额不改变任何状态：返回起止套餐、按剩余账期比例算出的差额与切换会产生的超额单位；未知套餐返回 ErrPlanNotFound。
6. 提交变更在同一个提交点切换配额并让变更单生效，不设未来生效时刻：升降档都按剩余账期占整期比例计算，已有用量保留不删除。
7. 差额符号固定按方向：升档为正表示补收，降档为负表示抵扣或退还；差额绝对值按比例向下取整到分，舍入尾差固定归服务提供方，不向租户收取。
8. 降档时已有用量超出新上限的部分生成一条超额记录：策略 bill 记为按量计费，金额按超出的单位数乘套餐按量单价计算；策略 block 记为阻止新用量并把账户置为阻止态；两种策略都不改动已有用量与已有数据。
9. 同一变更编号重复提交返回同一回执，不重复切换、不重复计费；同一编号携带不同租户或不同目标套餐返回 ErrChangeConflict，且不产生任何写入。
10. 确认生效返回已存回执，未知编号返回 ErrChangeNotFound；账期结算把本次变更差额与未结算超额一起落账并返回结算金额，超额记录转为已结算，重复结算返回 ErrCycleSettled。
11. 导出保存套餐、账户、策略、回执、超额记录与账目；恢复后当前套餐、用量、策略与回执一致，载荷损坏返回 ErrBadSnapshot 且现有账户不变。
12. 提交时刻必须落在当前账期内，早于起点或已到终点返回 ErrCycleClosed；并发重复提交同一变更只能生效一次，配额切换与差额记录同进同退。硬性约束：配额切换、变更单生效与超额记录在同一临界区完成，不能出现配额已换而回执缺失；差额按剩余账期比例计算，升档补收、降档抵扣的方向固定，尾差归服务提供方；降档超额必须有显式策略，已有数据与已有用量一律不得删除。

## 运行方式

```bash
go test ./...
```
