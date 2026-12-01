# batch54-go-app-event-08 / event_backfill_quota

模块路径：`gsb/batch54-go-app-event-08`
包名：`task`
实现文件：`event_backfill_quota.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-08` 导入实现）

## 题面

评审会上摊开一张出站配额分配表：总配额一千，实时保留三成，回填可借七成，已借未还单独一栏。上周的故障落在这三栏之间：回填批次把七成全领走，实时事件只能在门外干等；另一个会话暂停后没人跟进，十二小时还挂在表上；新会话申请按已用配额判断，没有预算也照样进队列。问题落在模块 gsb/batch54-go-app-event-08 的 event_backfill_quota.go，包名 task，类型 EventBackfillQuota，负责回填与实时共享出站配额时的准入、领取、发送、确认、暂停、回收与进度查询。关键方法签名保持如下：

NewEventBackfillQuota(cfg QuotaConfig) *EventBackfillQuota
Config() QuotaConfig
SetNow(now time.Time)
Quota() QuotaView
Admit(sessionID string, requested int) (AdmissionResult, error)
ClaimBatch(sessionID string, seq int64, count int) (BackfillBatch, error)
SendBatch(sessionID string, seq int64) (BackfillBatch, error)
ConfirmBatch(sessionID string, seq int64) (BackfillBatch, error)
PauseSession(sessionID string) (BackfillSession, error)
ResumeSession(sessionID string) (BackfillSession, error)
ReclaimPaused() []BackfillSession
Progress(sessionID string) (BackfillProgress, error)
RealtimeEmit(units int) (QuotaView, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 申请回填：标识空白返回 ErrInvalidSessionID，活跃会话重复申请返回 ErrSessionExists，会话数达到 MaxSessions 返回 ErrSessionLimit，剩余预算不足返回 ErrAdmissionDenied 并给出可用额度与原因，不排队。
2. 实时保留额度不低于总配额三成，配置更低时按三成向上取整；回填上限为总配额减保留额度，可用额度为上限减已借未还，再受实时用量挤压，最低为零。
3. 领取要求会话处于回填中：序号为正且同会话未用过，重复返回 ErrBatchExists；单批一到 MaxBatchSize，否则 ErrBatchTooLarge；未确认批次达到 MaxInFlightBatches 返回 ErrInFlightLimit。
4. 领取超过可用额度返回 ErrQuotaExhausted 且不生成批次；领取成功批次进入已领取并记录时刻，已借未还按批大小增加，待发批次不占额度。
5. 发送只作用于已领取批次，成功后进入已发送并记录时刻；已发送或已确认再发送返回 ErrBatchState，未知序号返回 ErrBatchNotFound。
6. 确认只作用于已发送批次，成功后进入已确认、记录时刻并归还额度；对已领取未发送的批次直接确认返回 ErrBatchState，不得提前归还额度。
7. 确认推进已确认序号与批次数，乱序确认只推进连续序号且进度不回退；进度返回会话状态、已确认序号、批次数、在途与待发批次数，已回收会话也可查。
8. 暂停把会话置为暂停并记录时刻，未确认批次回到待发、归还额度、序号保持；暂停期间领取返回 ErrSessionState。
9. 恢复只作用于暂停会话；未超过 PauseTTL 回到回填中并清空暂停时刻，超过按回收处理并返回 ErrSessionExpired。
10. 暂停超限的会话被回收，释放未确认额度并保留已确认进度；回收后拒绝恢复，但可按同一标识重新申请，续用已确认序号；回收与再次申请同时到达时同一标识只保留一个活跃会话。
11. 实时优先占用额度：未超过保留额度时已领取批次保持已领取、暂不发送；超过保留额度时按批次由新到旧把已领取与已发送未确认批次标记为被实时抢占并退回待发、归还额度；实时累计超过总配额上限返回 ErrQuotaExhausted。
12. 快照保存会话、批次、已借未还与实时用量；恢复后进度与批次可继续；载荷损坏返回 ErrBadSnapshot 且不替换现有内容。硬性约束：准入、领取、发送、确认、暂停与回收在同一临界区完成，同一批次只能确认一次；保留额度不低于三成、暂停上限十分钟、并发会话二十、单会话在途六十四、单批两百条都是硬上限；恢复要么全成要么全不成，已确认进度不得回退。先核对分配表上的保留额度和可用额度，再走一遍领取、发送与确认，最后看暂停超期后的再次申请。

## 运行方式

```bash
go test ./...
```
