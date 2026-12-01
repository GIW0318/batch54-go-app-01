# batch54-go-app-event-07 / event_expiry_arbiter

模块路径：`gsb/batch54-go-app-event-07`
包名：`task`
实现文件：`event_expiry_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-07` 导入实现）

## 题面

月末结算对账时，财务把两张表并排放着：同一笔延迟计划在一张表里是已取消，在另一张表里却是已释放；同一把键的释放记录里，后登记的计划因为到期更早先出了库，先登记的还压在队列里；对账系统重启后，已裁决但尚未释放的计划又被重新裁决了一次，两次结果还不一样。问题落在模块 gsb/batch54-go-app-event-07 的 event_expiry_arbiter.go，包名 task，类型 EventExpiryArbiter，负责延迟计划的登记、取消与到期的唯一裁决，以及按同键登记序号推进的释放批次。关键方法签名保持如下：

NewEventExpiryArbiter(cfg ExpiryConfig) *EventExpiryArbiter
Config() ExpiryConfig
SetNow(now time.Time)
RegisterPlan(spec PlanSpec) (DelayPlan, error)
CancelPlan(planID string, seenVersion int, reason string) (Arbitration, error)
TriggerExpiry(planID string, seenVersion int) (Arbitration, error)
PlanVerdict(planID string) (Arbitration, bool)
ClaimReleases(key string, max int) ([]ReleaseItem, error)
ConfirmRelease(planID string) (DelayPlan, error)
PendingClosure() []DelayPlan
RecoverPending() (int, error)
SameKeyOrder(key string) []string
PlanState(planID string) (DelayPlan, bool)
ReleaseCount() int
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记校验计划标识与键，任一空白返回 ErrInvalidPlan，重复标识返回 ErrPlanExists；延迟非正返回 ErrInvalidDelay，超过最长延迟返回 ErrDelayTooLong。
2. 每键在途计划到一百、全局计划到十万时登记分别返回 ErrKeyLimit 与 ErrGlobalLimit；被拒绝的登记不得占用同键序号。
3. 新计划版本为一，同键登记序号递增且不回收，到期时刻为登记时刻加延迟，状态为待裁决。
4. 取消与到期都携带所见计划版本；计划待裁决且版本一致时，先到者写入唯一终态：取消胜把计划置为已取消，到期胜把计划置为已到期待释放，并留下裁决结果。
5. 后到的一方返回 ErrAlreadyArbitrated 并带回已有结果，不得覆盖终态；已裁决计划再次提交取消或到期，结果不变。
6. 已取消计划不进入释放队列；已到期待释放计划才可被领取，领取按同键登记序号取连续前缀，一批不超过请求条数；未知键的领取返回空批且不报错。
7. 后登记但到期更早的计划不能插队，前一条未领取时后一条不得先出；一次批次只取同键连续前缀。
8. 领取把计划置为已领取并记录领取时刻；确认释放把已领取计划置为已释放并记录释放时刻，释放计数加一。
9. 确认释放幂等：已释放计划再次确认返回已释放且计数不变；未领取计划确认返回不可释放，计划留在待释放。
10. 待收口清单列出所有已裁决但未释放的计划，按同键序号排序；导出保存计划版本、裁决结果、同键序号与释放计数；恢复后这些内容一致，计划进入待收口，恢复不重新裁决。
11. 恢复待收口把已领取未确认的计划退回可领取状态并返回处理条数，释放仍只允许确认一次；已释放计划不再进入待收口。
12. 取消携带的版本早于登记版本时按过期版本拒绝，不产生裁决；同键前一条被取消时，后一条的释放位置仍按登记序号决定；到期触发与批次领取同时到达时，先取得锁的一方决定该批内容。硬性约束：裁决、领取、确认与恢复必须原子；同一计划的终态只写一次；同键释放顺序跨批次保持；每键在途一百、全局十万、最长延迟三十天是硬上限，超限登记直接拒绝；导出不得看到半裁决状态，恢复要么全成要么全不成。

## 运行方式

在模块目录执行：

```bash
go test ./...
```
