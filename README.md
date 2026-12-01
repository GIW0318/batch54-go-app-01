# batch54-go-app-req-01

## 题面

支付对账组转来一张双写投诉：同一笔退款在凌晨被下游记了两遍，一次来自主调用，一次来自两秒后补发的对冲调用。日志显示主调用在触发窗口内就成功了，调度器却只盯着在飞时长，照样送出第二次请求。问题落在模块 `gsb/batch54-go-app-req-01` 的文件 `req_hedge_group_scheduler.go`，包名 `task`，核心类型 `ReqHedgeGroupScheduler`。它管理逻辑请求的对冲组，每个尝试有阶段账，取消有时延，越过不可撤销写的尝试不能再用“已取消”抹掉。关键方法签名：
NewReqHedgeGroupScheduler(cfg HedgeConfig) *ReqHedgeGroupScheduler
Config() HedgeConfig
SetNow(now time.Time)
OpenGroup(reqID string) (HedgeGroup, error)
DispatchPrimary(reqID, attemptID string) (HedgeAttempt, error)
EvaluateHedge(reqID string) (HedgeDecision, error)
DispatchHedge(reqID, attemptID string) (HedgeAttempt, error)
MarkIrreversible(reqID, attemptID string) (HedgeAttempt, error)
RequestCancel(reqID, attemptID string) (CancelTicket, error)
ConfirmCancel(reqID, attemptID string) (CancelTicket, error)
ExpireCancels(now time.Time) (int, error)
RecordResult(reqID, attemptID string, result AttemptResult) (HedgeAttempt, error)
SettleGroup(reqID, reason string) (GroupSettlement, error)
GroupState(reqID string) (HedgeGroup, bool)
Attempts(reqID string) []HedgeAttempt
CancelTickets(reqID string) []CancelTicket
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建组要求请求标识非空，新组处于待启动、零尝试；重复建组返回 ErrGroupExists，未收束组数达到上限返回 ErrGroupLimit。
2. 派发主尝试只允许待启动组，成功后组进入主尝试在飞、尝试阶段为已派发并记录派发时刻；重复派发返回 ErrAttemptState，组不存在返回 ErrGroupNotFound；尝试标识重复返回 ErrAttemptExists。
3. 触发窗口从主尝试派发时刻按单调时钟计算；窗口未到、已派发对冲、组已收束都返回不增发，原因分别为窗口未到、对冲已派发、组已收束；窗口到期与主尝试成功返回同时发生时，先按已登记的尝试结果判定，不得因评估先跑而增发。
4. 派发对冲前必须重新校验窗口与组状态：窗口未到返回 ErrHedgeNotDue，已有对冲返回 ErrHedgeLimit，未派发主尝试返回 ErrAttemptState；全程最多一个对冲。
5. 尝试进入不可撤销写用 MarkIrreversible 登记，成功后阶段变为不可撤销且记录时刻；已完成或已取消的尝试返回 ErrAttemptState，阶段不得回退。
6. 请求取消生成取消票据，状态为已发出并记录截止时刻；对已越过不可撤销写的尝试返回 ErrIrreversibleStage，对已完成尝试返回 ErrAttemptState。
7. 取消确认只在票据已发出时有效：确认后尝试阶段与结果都变为已取消；确认前已过截止时刻返回 ErrCancelTimeout 并把票据记为取消未确认。
8. 到期清理把超时未确认的票据记为取消未确认并返回条数；尝试按实际阶段保留，不得因超时宣称尚未写出的尝试已取消。
9. 登记尝试结果要求尝试仍在进行，成功或失败写入阶段与完成时刻；已收束组返回 ErrGroupSettled，且不改动既有阶段与副作用归属。
10. 收束组逐尝试列出阶段、结果、取消状态，并单列越过不可撤销写的副作用归属；取消确认仍在途而另一边已写出时，两笔写分别归属；收束不强行裁定唯一胜者。
11. 重复收束返回 ErrGroupSettled；未派发主尝试的组可按放弃收束，原因保留在收束账上。
12. 快照保存组状态、尝试阶段、取消票据与时钟，恢复后已收束组不得重新派发，未确认取消仍为未确认；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬约束：窗口判定、增发、取消登记、阶段推进与收束在同一临界区完成，并发增发只能一个成功；触发窗口用单调时钟，回拨外部时钟不得让窗口提前到期；单组最多两个尝试，取消时延与组数上限都是硬上限；快照恢复要么全成要么全不成。交付前请把收束后的逐尝试台账打印出来核对：每个尝试停在哪个阶段、哪笔写归到哪个尝试、取消卡在确认还是超时。台账对不上就说明收束逻辑还在按唯一赢家记账。

## 运行方式

```bash
go test ./...
```

模块路径 `gsb/batch54-go-app-req-01`，包名 `task`，源码文件 `req_hedge_group_scheduler.go`，测试位于 `tests/test_req_hedge_group_scheduler_test.go`。只使用标准库。
