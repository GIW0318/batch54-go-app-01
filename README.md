# batch54-go-app-fulfill-01

## 题面

仓网大促复盘从一张时间线开始：早上九点计划冻结，十点旧世代的分配回执陆续到达，把已经确认的单元改到了另一个仓；十一点一个单元执行失败后触发重拆，已经出库的单元在新世代里又被算了一遍；下午父单取消，子单元的回执仍在流转，仓库照常出库。问题落在模块 `gsb/batch54-go-app-fulfill-01` 的文件 `fulfill_split_planner.go`，包名 `task`，核心类型 `FulfillSplitPlanner`。关键方法签名保持不变：
NewFulfillSplitPlanner(cfg FulfillConfig) *FulfillSplitPlanner
Config() FulfillConfig
SetNow(now time.Time)
CreatePlan(orderID string) (SplitPlan, error)
AddUnit(orderID, sku string, qty int, warehouse string) (FulfillUnit, error)
Freeze(orderID string) (SplitPlan, error)
ApplyReceipt(orderID string, generation, seq int, receipt Receipt) (ReceiptResult, error)
CancelUnit(orderID string, seq int, reason string) (FulfillUnit, error)
CancelPlan(orderID, reason string) (SplitPlan, error)
Rebuild(orderID string) (SplitPlan, error)
Reconcile(orderID string) (ReconcileReport, error)
PlanState(orderID string) (SplitPlan, bool)
Units(orderID string) []FulfillUnit
UnitsByGeneration(orderID string, generation int) []FulfillUnit
WaitingUnits(orderID string) []FulfillUnit
CompletePlan(orderID string) (SplitPlan, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建拆单计划要求订单标识非空，新计划处于草稿、世代一、父单单元数为零；同订单重复创建返回 ErrPlanExists。
2. 添加履约单元按加入顺序分配单元序号并记录仓库、数量与所在世代；单订单超过三十二个单元返回 ErrUnitLimit，非覆盖仓返回 ErrWarehouseUnknown。
3. 单仓当日承接量达到上限时，新单元进入等待队列，状态为等待，仓库仍保留请求仓，不换仓也不丢弃。
4. 冻结把草稿计划锁定为只读分配，添加单元返回 ErrPlanFrozen；冻结后原世代只读，首笔回执落位时进入执行，同订单同时只有一个执行中世代。
5. 回执必须携带计划世代与单元序号；世代号落后于当前执行世代返回 ErrStaleGeneration，单元归属与阶段保持不变；同一承运商单号被两个父单引用时，单元归属按父单与世代确定。
6. 回执确认把单元从已分配推进到已确认并记录承运商与单号；重复确认返回 ErrUnitState，等待中的单元不能直接确认。
7. 重拆从当前执行世代派生新世代，旧世代只读；已确认单元在新世代只读继承且只计一次，未确认单元回到可分配状态；原仓拒收已确认单元时走改仓审批，不在子世代原地改仓。
8. 同一订单并发重拆只能派生一个子世代，另一个调用返回已经生成的子世代，不得出现两个并行的执行中世代。
9. 取消单元只作用于未确认单元，已确认单元返回 ErrUnitConfirmed；取消父单把计划置为已中止，并向所有未确认单元传播取消。
10. 父单取消后到达的子单元回执进入取消待确认，不产生出库记录，也不得把计划改回执行中。
11. 对账报告列出父单单元数、各世代单元数、有效单元数与已中止单元数；父单单元数必须等于当前子世代有效单元数加已中止单元数，等式不成立时标记不平；冻结后仓网新增仓库，等待队列单元留到下一世代再分配。
12. 快照保存计划状态、世代指针、各世代单元与仓承接计数，恢复后旧世代仍只读、已确认单元不重复计数；载荷损坏返回 ErrBadSnapshot 且现有计划不变。硬约束：冻结、重拆与回执落位在同一临界区完成，世代指针是唯一事实来源，旧世代回执按世代号拒收；已确认单元进入子世代后只读，未确认单元才允许重分配；单订单三十二个单元与单仓日承接量都是硬上限，超出进入等待队列而不是换仓。复盘报告最后要能回答三件事：旧世代回执为什么没落地、重拆后每个单元落在哪一代、父单取消后哪些回执停在取消待确认。三件事答不上来，拆单计划就还没有真正冻结。

## 运行方式

```bash
go test ./...
```

模块路径 `gsb/batch54-go-app-fulfill-01`，包名 `task`，源码文件 `fulfill_split_planner.go`，测试位于 `tests/test_fulfill_split_planner_test.go`。只使用标准库。
