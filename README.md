# batch54-go-app-coord-06 / coord_ticket_fair_dispatcher

模块路径：`gsb/batch54-go-app-coord-06`
包名：`task`
实现文件：`coord_ticket_fair_dispatcher.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-06` 导入实现）

## 题面

周一的派单看板上，两张团队值班表并排贴着：左边只压一单，右边已积七单，新工单却还是落到右边；同一张工单被点了两次派发，团队在办数记成两单；另一张转给满载团队后，当天被原样退回。待认领工单没有按技能与在办量分配，满载团队也没被挡在门外。问题落在模块 gsb/batch54-go-app-coord-06 的 coord_ticket_fair_dispatcher.go，包名 task，类型 CoordTicketFairDispatcher。关键方法签名保持如下：

NewCoordTicketFairDispatcher(cfg DispatchConfig) *CoordTicketFairDispatcher
Config() DispatchConfig
SetNow(now time.Time)
RegisterTeam(spec TeamSpec) (Team, error)
SubmitTicket(ticketID, skill string, priority int) (Ticket, error)
DispatchNext() (Assignment, error)
DispatchTicket(ticketID string) (Assignment, error)
StartWork(ticketID string) (Ticket, error)
ResolveTicket(ticketID, conclusion string) (Ticket, error)
TransferTicket(ticketID, targetTeam string) (Assignment, error)
ReturnTicket(ticketID, reason string) (Ticket, error)
TeamState(teamID string) (Team, bool)
TicketState(ticketID string) (Ticket, bool)
PendingTickets() []Ticket
Teams() []Team
Assignments(teamID string) []Assignment
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记团队校验标识、技能与容量：空白标识 ErrInvalidTeamID，无技能 ErrInvalidSkill，容量非正 ErrInvalidCapacity，重复 ErrTeamExists，到顶 ErrTeamLimit；新团队正常态、在办为零。
2. 提交工单校验标识、技能与优先级：空白标识 ErrInvalidTicketID，空白技能 ErrInvalidSkill，优先级限一到三（ErrInvalidPriority），重复 ErrTicketExists，到顶 ErrTicketLimit；新工单入池且无团队、无分配序号。
3. 派发下一单先取优先级最高者，同优先级按提交先后；同一时刻提交的同优先级工单次序只要求稳定，具体规则由实现约定；池空 ErrNoPendingTickets。
4. 可接团队须正常态、覆盖技能、在办小于容量；其中选在办最少者，相同按标识升序；无可接 ErrNoEligibleTeam 且工单留池。
5. 派发同时置工单已分配、在办加一、生成序号一的分配；在办达到容量即隔离。
6. 对已分配或处理中的工单重复 DispatchTicket 幂等：返回当前分配，不加在办、不推进序号、不新增记录；池中工单则执行一次派发。
7. 开始处理只接受已分配；待认领 ErrTicketState，已解决 ErrTicketResolved，重复开始 ErrTicketState 且不改在办。
8. 解决接受已分配或处理中，空白结论 ErrInvalidConclusion；成功后已解决、在办减一、分配已解决；重复解决 ErrTicketResolved。
9. 转派接受已分配或处理中：目标不存在 ErrTeamNotFound，同队 ErrSameTeam，技能不覆盖 ErrTeamSkillMismatch，满载 ErrTeamAtCapacity；成功生成序号加一的分配，原分配已转派，两边在办一减一加，工单回已分配；失败不改原分配与在办。
10. 退回把已分配或处理中放回池中，清团队、生成已退回分配、在办减一；对池中退回 ErrTicketState；对不存在工单操作 ErrTicketNotFound；退回工单保留原优先级，再次派发产生序号加一的新分配。
11. 隔离只看在办：达到容量即隔离，降到容量以下恢复；隔离团队不参与派发与转派；刚恢复是否本轮立即接单由实现按快照决定。
12. 快照保存团队技能、容量、在办、隔离态，工单状态与分配序号，以及池顺序；恢复后池仍按优先级与提交先后，满载仍隔离；损坏 ErrBadSnapshot 且内容不变。硬性约束：派发、开始处理、解决、转派、退回同一临界区，工单状态、团队在办与分配记录一起提交，查询不得看到加了一半的负载；重复派发按工单标识幂等，不能靠调用方去重；团队容量与团队、工单总量是硬上限，隔离团队绝不接新单；派发顺序、团队选择与隔离判定都只能读取同一份提交后的状态；快照不得半更新，恢复要么全成要么全不成。交付时先写清优先级、在办与隔离的判定顺序，再用一次满载转派失败说明原团队在办不被扣减，并列出隔离团队的两种恢复路径。

## 运行方式

```bash
go test ./...
```
