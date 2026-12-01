# batch54-go-app-notify-02

模块路径 `gsb/batch54-go-app-notify-02`，包名 `task`，核心文件 `notify_quiet_window.go`，类型 `NotifyQuietWindow`。

## 题面

<!-- prompt:start -->
凌晨三点的客服录音里，住在纽约的用户抱怨促销短信总是在半夜进来，而他明明设了晚十点到早八点的静默；同一天客服又收到反向投诉，说静默期结束后的第一条提醒晚了一个小时，正好撞上夏令时切换；还有一条紧急取件通知，客户要求立即送达，结果同一接收人的另外两条普通提醒也跟着提前发了。值班同学把三起投诉并在一起看，才发现都出在同一套静默判定上。问题落在模块 gsb/batch54-go-app-notify-02 的 notify_quiet_window.go，包名 task，类型 NotifyQuietWindow，负责接收人本地静默窗口的判定、暂存、改期与释放。关键方法签名如下：

NewNotifyQuietWindow(cfg NotifyConfig) *NotifyQuietWindow
Config() NotifyConfig
SetRecipient(recipientID, timeZone string, startMinute, endMinute int) (Recipient, error)
Schedule(noticeID, recipientID string, at time.Time, urgency string) (NoticeState, error)
EvaluateWindow(recipientID string, at time.Time) (WindowVerdict, error)
Hold(noticeID string) (NoticeState, error)
RescheduleHeld(noticeID, timeZone string, startMinute, endMinute int) (NoticeState, error)
Release(noticeID string, at time.Time) (NoticeState, error)
Cancel(noticeID string) (NoticeState, error)
SetUrgency(noticeID, urgency string) (NoticeState, error)
ListHeld(recipientID string) []NoticeState
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记接收人要校验时区名与窗口分钟数：未知时区返回 ErrInvalidTimeZone，分钟小于零、超过一天或起止相同返回 ErrInvalidWindow。
2. 排期校验通知标识、接收人、紧急级别与通知上限：空标识、未知接收人、非法级别、重复标识分别返回 ErrInvalidNotice、ErrRecipientNotFound、ErrInvalidUrgency、ErrNoticeExists。
3. 静默判定先把时刻换到接收人时区，再按当地分钟数判断是否落在窗口内，跨午夜的窗口按起点到午夜、午夜到终点两段判断；判定结果给出是否在窗口内、当地时刻、窗口起止与释放时刻；窗口起止以当地分钟表示，不能把两段简单相加。
4. 落在窗口内的普通通知排期即转入 held，释放时刻取当前窗口结束的当地时刻，投递次数保持零；窗口外的通知保持 scheduled，释放时刻就是到达时刻；释放时刻落在窗口结束的那一分钟，不早也不晚。
5. 紧急通知不受暂存约束，到达即释放并记一次投递；同一通知不会重复投递。
6. 手动 Hold 只对 scheduled 通知有效，已暂存返回 ErrNoticeHeld，已释放返回 ErrAlreadyReleased；手动暂存后仍按原窗口释放，暂存不等于取消。
7. 暂存改期用新的时区与窗口重算释放时刻，旧释放时刻作废；改期只作用于本条通知。
8. 释放幂等：重复释放返回同一状态且投递次数不再增加；取消只对未释放的通知有效，已释放返回 ErrAlreadyReleased，已取消再释放返回 ErrAlreadyCancelled；释放后的通知不能再改期，也不能回到暂存。
9. 升为紧急只释放本条一次，同一接收人的其他暂存通知保持原状，不得被连带提前释放。
10. 同一接收人的普通暂存通知数受 MaxHeldPerRecipient 硬顶约束；超限通知并入该接收人的汇总暂存记录，汇总记录不计入该硬顶；暂存列表按释放时刻升序，同一时刻按通知标识升序；汇总记录标识以 SummaryNoticePrefix 开头，并列出被并入的通知；释放汇总等于释放被并入的通知。
11. 导出与恢复保留接收人、通知状态、释放时刻与投递次数，损坏数据返回 ErrBadSnapshot；导出不改变通知状态，恢复后继续按原释放时刻推进。硬约束：同一通知同一时刻只有一个暂存记录；释放与取消原子，释放后不得重新暂存；窗口按接收人当地日历与夏令时规则计算，不用固定偏移；紧急穿透只作用于本条一次。
<!-- prompt:end -->

## 运行方式

在包目录执行：

```
go test ./...
```

模块声明见 `go.mod`，测试位于 `tests/test_notify_quiet_window_test.go`。
