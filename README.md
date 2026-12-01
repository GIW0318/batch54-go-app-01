# batch54-go-app-req-07 / req_cooldown_ticket_ledger

模块路径：`gsb/batch54-go-app-req-07`
包名：`task`
实现文件：`req_cooldown_ticket_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-07` 导入实现）

## 题面

客服工单里有一组反复出现的记录：调用方被限流拒绝后拿到一张冷却票据，明明还差几秒冷却才结束，重试却被放行，下游又挨了一轮突刺；同一张票据在网关的两个实例上同时提交核销，两边都回了成功，账上出现两条核销记录；另一张票从甲租户的票据池流出，却被乙租户在别的路由上核销成功。问题落在模块 gsb/batch54-go-app-req-07 的 req_cooldown_ticket_ledger.go，包名 task，类型 ReqCooldownTicketLedger，负责拒绝后签发冷却票据、按租户与路由约束核验、按代际吊销并保留核销审计记录。关键方法签名保持如下：

NewReqCooldownTicketLedger(cfg TicketConfig) *ReqCooldownTicketLedger
Config() TicketConfig
SetNow(now time.Time)
Generation() int
IssueTicket(spec TicketSpec) (CooldownTicket, error)
InspectTicket(ticketID string) (CooldownTicket, error)
Redeem(ticketID string, attempt RedemptionAttempt) (RedemptionRecord, error)
RevokeGeneration(generation int) (int, error)
ExpireDue(now time.Time) (int, error)
TicketState(ticketID string) (CooldownTicket, bool)
Redemptions(ticketID string) []RedemptionRecord
Count() int
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 签发校验票据标识、租户、路由与原因，任一空白都要拒绝：票据标识空白返回 ErrInvalidTicketID，其余空白返回 ErrInvalidTicketScope；配置的冷却时长非正或超过冷却上限时签发返回 ErrInvalidCooldown；重复标识返回 ErrTicketExists。
2. 新票处于冷却中，记录签发时刻、冷却结束时刻与票据到期时刻；代际取当前代际，初始代际为一；在途票据数到顶返回 ErrTicketLimit，不得为接纳新票挤掉已有票据。
3. 查验返回票据副本：冷却未结束报冷却中，冷却已结束且未核销报可核销，已过票据到期时刻报已过期；未知标识返回 ErrTicketNotFound；查验不消耗票据，也不改变冷却起点。
4. 核销先看票据终态：已核销、已吊销、已过期分别返回 ErrTicketRedeemed、ErrTicketRevoked、ErrTicketExpired；冷却未结束返回 ErrCoolingDown，票据不变。
5. 范围包含租户、路由与原因三项，任一不匹配返回 ErrScopeMismatch，回执用 MismatchField 指明 tenant、route 或 reason，票据不被消耗。
6. 冷却结束且范围一致时核销成功：票据进入已核销并记录核销时刻，回执状态为成功；同一张票第二次核销返回 ErrTicketRedeemed，票据仍为已核销，成功回执只保留一条。
7. 核销在票据、回执与在途计数上同一临界区完成；两路并发核销同一张票只有一个成功，另一路拿到 ErrTicketRedeemed，不得出现两条成功回执。
8. 吊销按代际生效：吊销当前代际把所有未核销票据置为已吊销并返回条数，当前代际加一；已核销票据保留原状态与回执；吊销未来代际返回 ErrUnknownGeneration，重复吊销旧代际返回零条。
9. 到期清理把超过票据到期时刻且未核销的票据置为已过期并返回条数，重复清理返回零；已核销票据与回执不受到期清理影响。
10. 导出保存票据状态、代际、关键时刻以及全部核销回执；恢复后这些内容一致，载荷无法解析返回 ErrBadSnapshot，且不得破坏当前账本。
11. 冷却结束时刻与核销请求同时到达时，以服务端处理请求的当前时刻判定；同一张票在冷却结束前被同一调用方多次查验，不改变冷却起点，也不占用核销次数。硬性约束：签发、核销、吊销与到期清理在同一临界区完成，票据状态与回执同时落账；导出不得看到半更新的票据账，恢复要么全成要么全不成，重启后已吊销票据不得重新放行；在途票据数、冷却上限与票据寿命都是硬上限。

## 运行方式

在模块目录执行：

```bash
go test ./...
```
