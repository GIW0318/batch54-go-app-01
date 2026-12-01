# batch54-go-app-notify-05 / notify_reply_thread

模块路径：`gsb/batch54-go-app-notify-05`
包名：`task`
实现文件：`notify_reply_thread.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-05` 导入实现）

## 题面

回信分拣台上摆着三堆邮件：正常回复、重复回复、无主回复。分拣员发现，同一封回信从邮件和网页表单各到一次，落成了两条记录；另一封回复比原通知先到，等父消息补录后，系统没有把它并回原线程，反而另起了一封；还有一批找不到父消息的回信被直接丢掉，客服再也查不到。分拣规则若只看主题，客户端改写主题后整条线索就断了。问题落在模块 gsb/batch54-go-app-notify-05 的 notify_reply_thread.go，包名 task，类型 NotifyReplyThread，负责建立消息标识索引、按直接父标识与引用链归属回复、维护待归池，并在线程关闭后保留记录。关键方法签名保持如下：

NewNotifyReplyThread(cfg ThreadConfig) *NotifyReplyThread
Config() ThreadConfig
SetNow(now time.Time)
SendNotice(noticeID, subject, messageID string) (Thread, error)
RecordReply(replyID, parentID string, references []string, subject, channel string) (Reply, error)
ResolveThread(messageID string) (int, error)
BindOrphan(replyID, noticeID string) (Reply, error)
CloseThread(noticeID string) (Thread, error)
GetThread(noticeID string) (Thread, bool)
GetReply(replyID string) (Reply, bool)
Replies(noticeID string) ([]Reply, error)
ListPending() []PendingReply
ThreadCount() int
Expire(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 发送通知校验标识与消息标识：空白返回 ErrInvalidNoticeID 或 ErrInvalidMessageID；同一通知重复发送返回 ErrNoticeExists；同一消息标识被两条通知使用返回 ErrMessageIDConflict；新线程处于等待回复，标识表只含原始标识。
2. 记录回复以回复标识去重：同一回复标识从不同渠道重复到达只保留第一条记录，返回原记录，回复计数不变。
3. 归属先看直接父标识：父标识在线程的消息标识表里，且线程未关闭、回复数与标识预算未满，就把回复归入该线程，计数加一，回复标识也进入消息标识表供后续引用。
4. 直接父标识找不到时按引用链从后向前匹配已知消息标识；命中的线程若已关闭或到达上限，回复进待归池并记下原因，不再往更早的引用回退。
5. 完全找不到父消息的回复进入待归池，不新建线程也不丢弃，原因记为无父消息；主题与发件人不参与匹配，主题相同也不能归入。
6. 父消息迟到后，用 ResolveThread 把待归回复绑回原线程，回复计数只加一次；消息标识不存在返回 ErrMessageIDNotFound，待归池不变。
7. 人工绑定 BindOrphan 只作用于待归回复，成功归入并计数；已归入或已归档返回 ErrReplyNotPending，通知不存在返回 ErrNoticeNotFound。
8. 关闭线程把状态置为已关闭并记录关闭时刻；关闭后到达的回复命中原线程时进待归池，原因记为线程已关闭，记录不消失；重复关闭返回 ErrThreadClosed。
9. 单线程回复数达到上限或回复标识预算用尽时，新回复进待归池并分别记线程已满、标识预算用尽，不挤掉已有回复。
10. 待归池按接收时刻升序返回，同一时刻按回复标识升序；线程回复按绑定时刻升序返回。
11. 快照保存线程、消息标识表、回复记录与待归池；恢复后待归回复仍可在父消息补录后绑定，关闭状态与计数保持；载荷损坏返回 ErrBadSnapshot 且不破坏现有数据。
12. 同一回复标识在两个渠道被重新编号后按新标识分别记录；父消息超过保留窗口被清理后，其待归回复不丢弃，只标记为已归档，归档以保留窗口为准。硬性约束：归属与计数在同一临界区完成，同一回复标识只归一个线程；匹配只认消息标识链，主题和发件人不作依据；单线程回复数与单通知保留标识数是硬上限；快照恢复要么全成要么全不成。交付说明里画一张标识链示意，标明待归池的三个出口：父消息迟到、线程关闭、保留窗口到期。

## 运行方式

```bash
go test ./...
```
