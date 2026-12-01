# batch54-go-app-config-06 / config_publish_ack_barrier

模块路径：`gsb/batch54-go-app-config-06`
包名：`task`
实现文件：`config_publish_ack_barrier.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-06` 导入实现）

## 题面

发布控制台进度条已到百分之百，配置版本也显示成功；三个消费方里却有一个仍在读旧结构，日志里两种字段名交替出现。运维回看发布记录，订阅方清单是发布过程中现算的，确认数只统计当时在线的一方；另一版本确认没收齐就自动提交，事后补的确认谁也说不清算不算数；还有一次中止后，迟到确认把发布状态拉回等待，回滚按钮点不下去。问题落在模块 gsb/batch54-go-app-config-06 的 config_publish_ack_barrier.go，包名 task，类型 ConfigPublishAckBarrier，负责在发布开始时冻结订阅方清单与确认位图，并按确认情况提交或转挂起。关键方法签名保持如下：

NewConfigPublishAckBarrier(cfg BarrierConfig) *ConfigPublishAckBarrier
Config() BarrierConfig
SetNow(now time.Time)
RegisterPublish(publishID, version string, subscribers []string) (Gate, error)
JoinSubscriber(publishID, subscriberID string) (Gate, error)
LeaveSubscriber(publishID, subscriberID string) error
Freeze(publishID string) (Gate, error)
Distribute(publishID string) (Gate, error)
Ack(publishID, subscriberID string) (Gate, error)
ExpireDue(now time.Time) (int, error)
ManualCommit(publishID string, missing []string) (Gate, error)
Abort(publishID string) (Gate, error)
GateState(publishID string) (Gate, bool)
Audit(publishID string) []AuditEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记发布校验发布号、版本与订阅方：发布号空白返回 ErrInvalidPublishID，版本空白返回 ErrInvalidVersion，订阅方为空返回 ErrNoSubscribers，重复去重，超过两百返回 ErrTooManySubscribers；新发布处于已准备。
2. 冻结把订阅方清单与确认位图一次固定、订阅方按标识升序保存并进入分发中，重复冻结返回 ErrStateConflict；冻结后新增订阅方不参与本次，不需确认也不计入缺失。
3. 分发只接受已冻结发布，未冻结返回 ErrStateConflict；进入等待确认并记录截止为当前时刻加十分钟。
4. 确认只接受冻结清单内订阅方，名单外返回 ErrNotSubscriber；重复确认幂等，不改变计数也不新增审计；全部确认时自动提交并记录时刻。
5. 在已准备或分发中阶段确认返回 ErrStateConflict；确认、提交、挂起、中止互斥，导出不得看到半更新的位图。
6. 到期处理把确认期已过且仍缺确认的发布转挂起并返回条数，配置不提交；未到期或已齐全的发布不转挂起。
7. 挂起、已提交或已中止之后的确认只写审计，不改变状态与位图；挂起后补确认不能自动提交。
8. 人工提交只接受挂起状态，缺失清单为空返回 ErrMissingListRequired，含清单外订阅方返回 ErrInvalidMissingList，与当前未确认集合不一致返回 ErrMissingListMismatch；提交后缺失清单写入审计。
9. 人工提交写下的缺失清单成为下一版必含名单，下一版登记缺少这些订阅方一律拒绝；确认期内先确认后被移出订阅集合的订阅方，本次仍按冻结清单计数。
10. 中止把未到终态的发布置为已中止并写审计，已提交或已中止的发布不可再中止；终态不可逆。
11. 快照保存发布状态、冻结清单、确认位图、截止、缺失清单与审计；恢复后未提交发布继续等待，已提交与已中止保持终态。
12. 快照损坏返回 ErrBadSnapshot，发布、位图与审计保持原样。硬性约束：确认集合与位图在冻结时一次固定，中途加入不参与本次；确认、自动提交、挂起、人工提交与中止同临界区完成，终态不可逆；人工提交必须附缺失清单并进入审计；单次发布订阅方两百、确认期十分钟都是硬顶；重启后位图、截止与终态从快照恢复，不重新确认。

## 运行方式

```bash
go test ./...
```
