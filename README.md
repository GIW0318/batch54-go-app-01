# batch54-go-app-event-09 / event_aggregate_migration

模块路径：`gsb/batch54-go-app-event-09`
包名：`task`
实现文件：`event_aggregate_migration.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-09` 导入实现）

## 题面

发布评审会上，一张聚合迁移交接单被逐栏核对：聚合键、旧车道、在途票号、新车道四栏里，票号一栏空着，而当晚就有一批事件要跨车道送达；上一轮预演里，旧车道在新车道接管后仍发了一次号，下游看到两个一模一样的序号；另一次回滚之后，新车道残留了一串没有归还的票，重放时同一事件被投递两遍。评审结论是发号权交接规则必须先写死。问题落在模块 gsb/batch54-go-app-event-09 的 event_aggregate_migration.go，包名 task，类型 EventAggregateMigration，负责把单个聚合从共享车道迁到目标车道，并守住序号、票据与归属。关键方法签名保持如下：

NewEventAggregateMigration(cfg MigrationConfig) *EventAggregateMigration
Config() MigrationConfig
SetNow(now time.Time)
AppendEvent(aggregateID string) (AppendResult, error)
StartMigration(aggregateID, targetLane string) (MigrationSession, error)
RegisterTicket(aggregateID string) (HandoffTicket, error)
DeliverTicket(aggregateID string, seq int64) (HandoffTicket, error)
ConfirmTicket(aggregateID string, seq int64) (HandoffTicket, error)
Tickets(aggregateID string) []HandoffTicket
Drain(aggregateID string) (MigrationSession, error)
TakeOver(aggregateID string) (AggregateRecord, error)
Rollback(aggregateID string) (AggregateRecord, error)
Owner(aggregateID string) (string, error)
LaneState(aggregateID string) (string, error)
ArchiveAggregate(aggregateID string) (AggregateRecord, error)
AggregateState(aggregateID string) (AggregateRecord, bool)
Session(aggregateID string) (MigrationSession, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 追加事件按聚合维护序号：新聚合落在共享车道，序号从 1 起；不同聚合的序号互不影响；聚合标识空白返回 ErrInvalidAggregate；对不存在的聚合查询归属返回 ErrAggregateNotFound。
2. 开始迁移要求聚合已存在且处于共享状态，目标车道非空且不同于当前归属车道；重复开始返回 ErrStateConflict；并发迁移数与车道总数超过配置上限分别返回 ErrMigrationLimit 与 ErrLaneLimit。
3. 迁移开始即停正常发号：旧车道不再为该聚合分配正常事件号，期间追加事件返回 ErrMigrationInProgress；归属读请求在接管前仍解析到旧车道。
4. 票号来源固定为旧车道的保留票号段：迁移会话在同一单调序列上继续发号，登记一张交接票就占用下一个号，票号不复用、不回填，也不因确认乱序而改变；单聚合在途票达到配置上限返回 ErrTicketLimit。
5. 交接票只能登记在迁移在途的聚合上，其他状态返回 ErrNoMigration；票的流转为已登记到已投递再到已确认，跳步或重复推进返回 ErrTicketState，未登记的票号返回 ErrTicketNotFound。
6. 排空要求所有已登记票都已确认，仍有未确认票返回 ErrTicketsPending 且阶段保持迁移准备；排空成功进入排空中；重复排空返回 ErrStateConflict。
7. 接管只允许在排空中执行，成功后聚合归属切到新车道，正常事件号从最大票号之后继续，已确认票不重发，票号段作废但号码不复用。
8. 回滚把在途聚合退回共享车道，未确认票按票号升序归还，已确认票保持确认且不重发；恢复分配后的正常事件号从最大票号之后继续；接管完成后再回滚返回 ErrStateConflict，没有迁移会话时返回 ErrNoMigration。
9. 归档只允许在迁移不在途时执行，迁移准备或排空中归档返回 ErrMigrationInProgress；归档后的聚合不再追加事件，重复归档返回 ErrAggregateArchived。
10. Tickets 按票号升序返回，Session 给出会话阶段与两侧车道；快照保存聚合归属、停号位置、会话与全部票据，恢复后阶段、票号与归属一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有记录。硬性约束：迁移中一个聚合的序号分配方唯一，切换与票集合同批写入；新车道接管前不对外暴露；单聚合在途票、车道总数与并发迁移都是硬上限；快照恢复要么全成要么全不成，重启后停号位置不得回退，票号不得重发。

## 运行方式

```bash
go test ./...
```
