# batch54-go-app-req-05

- 模块路径：`gsb/batch54-go-app-req-05`
- 包名：`task`
- 源文件：`req_keyed_lane_serializer.go`
- 核心类型：`ReqKeyedLaneSerializer`

## 题面

一张同键票据的排队顺序表被贴在值班墙上：同一笔订单的改单请求按到达顺序排列，第一张还在执行，第二张已经拿到执行权，两边的写操作交错落库；另一天队首被下游拒绝，后面的票据照常往下跑，失败原因没有传给调用方；运维把车道回收后，一张迟到的旧票据回调又把新车道标成占用。问题落在模块 gsb/batch54-go-app-req-05 的 req_keyed_lane_serializer.go，包名 task，类型 ReqKeyedLaneSerializer，负责按业务键把请求排进串行车道，维护票据、队首失败策略与车道代际。关键方法签名保持如下：

NewReqKeyedLaneSerializer(cfg LaneConfig) *ReqKeyedLaneSerializer
Config() LaneConfig
SetNow(now time.Time)
Submit(key, ticketID string) (LaneTicket, error)
Head(key string) (LaneTicket, bool)
Complete(key, ticketID string, epoch int) (LaneTicket, error)
FailHead(key, ticketID string, epoch int, reason string) (LaneAdvance, error)
SetFailurePolicy(key, policy string) error
CancelTicket(key, ticketID string, epoch int, reason string) (LaneTicket, error)
ReclaimLane(key string) (LaneEpoch, error)
LaneState(key string) (KeyLane, bool)
Tickets(key string) []LaneTicket
AuditLog() []LaneAuditEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交校验业务键与票据标识，空白返回 ErrInvalidKey 与 ErrInvalidTicketID；同键重复票据返回 ErrTicketExists；新车道代际为一，首张票据立即进入执行中，后续票据按提交顺序排队，位置从零开始。
2. 单车道票据数与车道总数都是硬上限，触顶分别返回 ErrLaneFull 与 ErrLaneLimit，已有票据的执行不受影响。
3. 完成只接受当前队首且处于执行中的票据；非队首返回 ErrNotHead，状态不符或重复完成返回 ErrTicketState，标识不存在返回 ErrTicketNotFound；完成后下一张立即接任队首执行。
4. 队首失败必须显式选择阻断或跳过。阻断策略下失败票据进入失败，后续票据保持排队并带上阻断原因，车道停止推进；跳过策略下后续票据逐张标记跳过，车道进入排空。
5. 车道阻断期间不再接受新票据，提交返回 ErrLaneBlocked；被阻断的票据逐张取消后，车道才能继续排空。
6. 取消排队票据返回被取消记录并退出活动队列，后续位置前移；取消执行中的队首同样生效，下一张立即接任执行；取消不存在的票据返回 ErrTicketNotFound。
7. 代际是回调的准入凭证：完成、队首失败与取消都必须携带提交时的代际，落后返回 ErrStaleEpoch，只在审计留下未生效记录，不得改动当前车道。
8. 车道回收要求没有排队、阻断或执行中的票据且在飞为零，否则返回 ErrLaneNotEmpty；回收成功代际加一并进入已回收，重复回收返回 ErrLaneReclaimed，之后提交的票据使用新代际。
9. 失败策略只对之后的队首失败生效，非法取值返回 ErrInvalidPolicy，车道不存在返回 ErrLaneNotFound；切换不改写已阻断或跳过的票据。
10. 失败原因为空白时返回 ErrInvalidReason，且票据、车道与审计都不变。
11. 快照保存车道、票据顺序、代际、策略与审计；恢复后执行中票据仍在执行，队首与在飞数一致，载荷损坏返回 ErrBadSnapshot 且现有内容原样保留。
12. 队首失败与第二张票据的取消同时到达时，按进入临界区的先后处理，后到者看到先到者的结果并返回 ErrTicketState，不得各自改写车道去向；被跳过的票据允许用同一标识重新提交到队尾，原跳过原因留在审计；排空期间到达的新票据进入当前代际并成为队首，回收因此推迟。硬性约束：同键同一时刻最多一个执行中票据，入队顺序即执行顺序，不允许插队；完成、失败、取消与回收在同一临界区完成，导出不得看到半更新的车道，恢复要么全成要么全不成；票据与车道数都是硬上限。

## 运行方式

在题目目录内执行：

```
go test ./... -count=1
```

Go 1.23，仅使用标准库，无外部依赖。
