# batch54-go-app-commerce-05 / commerce_subscription_dunning

模块路径：`gsb/batch54-go-app-commerce-05`
包名：`task`
实现文件：`commerce_subscription_dunning.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-05` 导入实现）

## 题面

每月一日零点二十分，续费批处理的失败名单会准时出现在运营群里。名单本身不稀奇，稀奇的是同一批账期里既有客户在宽限期内正常使用，又有人被同一账期扣了两次；宽限结束的客户权益没有降级，而暂停后的成功回款被当成了自动恢复。问题落在模块 gsb/batch54-go-app-commerce-05 的 commerce_subscription_dunning.go，包名 task，类型 CommerceSubscriptionDunning，负责按账期维护催收阶梯、安排并接收重试、执行宽限与降级、处理暂停恢复和扣款冲正。关键方法签名保持如下：

NewCommerceSubscriptionDunning(cfg DunningConfig) *CommerceSubscriptionDunning
Config() DunningConfig
SetNow(now time.Time)
RegisterChargeResult(subID, period string, result ChargeResult) (PeriodState, error)
SubscriptionState(subID string) (Subscription, bool)
PeriodStateFor(subID, period string) (PeriodState, bool)
ScheduleRetry(subID, period string) (RetryPlan, error)
RetryPlanFor(subID, period string) (RetryPlan, bool)
ReportRetryResult(subID, period string, attempt int, result ChargeResult) (PeriodState, error)
Payments(subID string) []Payment
EnterGrace(subID, period string) (PeriodState, error)
DowngradeEntitlements(subID, period string) (PeriodState, error)
Suspend(subID, reason string) (Subscription, error)
Resume(subID string) (Subscription, error)
ReversePayment(subID, paymentID string) (Payment, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记扣款校验订阅标识、账期与金额：空白标识或账期返回 ErrInvalidSubscriptionID 或 ErrInvalidPeriod，非正金额返回 ErrInvalidAmount；同一账期已有未冲正扣款返回 ErrPeriodPaid，已有登记但未成功返回 ErrChargeStarted。
2. 首次失败按该账期进入逾期：记录原因、重试次数归零、下次重试取当前时刻加阶梯第一档；首次成功登记唯一扣款，账期与订阅回到正常。
3. 安排重试只对逾期或宽限账期生效，按已用次数返回下一档；次数到硬顶或阶梯用尽返回 ErrNoRetryScheduled，暂停返回 ErrSuspended，账期不存在返回 ErrPeriodNotFound。
4. 上报重试按次数顺序，次数不等于已用次数加一返回 ErrRetryMismatch；失败只累加次数并安排下一档，不改变成功状态。
5. 任一阶段重试成功一次即停止后续重试：登记唯一扣款，账期与订阅回到正常，清空宽限与下次重试，此后不再产生计划。
6. 进入宽限只对逾期账期生效，宽限截止取当前时刻加配置宽限期；正常、暂停或已降级账期返回 ErrStateConflict 或 ErrSuspended，截止时刻不改变。
7. 宽限结束前降级返回 ErrGraceNotEnded 且权益不变；到达或超过截止后降级把账期与订阅置为暂停、权益降为基本、清空重试计划。
8. 暂停后不再主动扣款，安排重试返回 ErrSuspended；迟到渠道的成功结果仍要记账，只新增唯一扣款并保持暂停，权益不恢复。
9. 恢复只能显式调用且只对暂停订阅生效，恢复后订阅正常、权益完整；恢复不补发暂停期间的账期权益，也不新增历史扣款，重复恢复返回 ErrStateConflict。
10. 冲正只作用于未冲正扣款，标记后账期回到逾期并按当前重试次数安排下一次重试；重复冲正返回 ErrPaymentReversed，未知扣款返回 ErrPaymentNotFound。
11. 快照保存订阅状态、账期状态、重试次数、下次重试时刻、扣款流水与冲正标记；恢复后次数不重置、绝对时刻不漂移；载荷损坏返回 ErrBadSnapshot 且不破坏当前数据。
12. 同一账期两个重试通道同时成功只记一笔扣款并回到正常；宽限最后一刻重试成功与降级同时发生，成功优先且权益不降级。硬性约束：登记、重试、宽限、降级、暂停、恢复与冲正在同一临界区完成，账期状态单调；每账期重试次数硬顶，成功即停；暂停后不再主动扣款；快照恢复要么全成要么全不成，重试计数不重置。交付时附一份按账期展开的阶梯对照，把重试次数与暂停后的记账分开列清，月底对账可按账期逐条核对。

## 运行方式

```bash
go test ./...
```
