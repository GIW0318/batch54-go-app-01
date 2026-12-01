# batch54-go-app-notify-07 / notify_frequency_fallback

模块路径：`gsb/batch54-go-app-notify-07`
包名：`task`
实现文件：`notify_frequency_fallback.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-07` 导入实现）

## 题面

会员日第二天的客服复盘会上，同一个接收人连收五条营销短信，另一批用户却一条都没收到；运营翻出频次配置说额度只有两条，第三条以后系统显示发送成功，实际哪里也没到；还有一次，高优先级的安全提醒把普通通道的额度全占了，普通通知排到窗口结束也没人处理；更糟的是有个通知降级到邮件后又补发了一遍短信，用户被触达两次。问题落在模块 gsb/batch54-go-app-notify-07 的 notify_frequency_fallback.go，包名 task，类型 NotifyFrequencyFallback，负责把超出频次上限的通知分流到降级渠道、摘要或延后队列，不允许静默丢弃。关键方法签名保持如下：

NewNotifyFrequencyFallback(cfg NotifyConfig) *NotifyFrequencyFallback
Config() NotifyConfig
SetNow(now time.Time)
Evaluate(req NotifyRequest) (FallbackDecision, error)
ChooseFallback(req NotifyRequest) (FallbackDecision, error)
MergeIntoDigest(notifyID string) (DigestEntry, error)
Defer(notifyID string) (DeferEntry, error)
Preempt(notifyID string) ([]DeferEntry, error)
ReevaluateDeferred(window int) ([]FallbackDecision, error)
GetDecision(notifyID string) (FallbackDecision, bool)
Usage(recipientID, category string, window int) int
Digest(recipientID string, window int) DigestEntry
Deferred(window int) []DeferEntry
Deliver(notifyID string) (FallbackDecision, error)
ReportDelivery(notifyID, reason string) (FallbackDecision, error)
Abandon(notifyID, reason string) (FallbackDecision, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 评估入口校验通知、接收人、类别与渠道，任一空白返回 ErrInvalidRequest，类别未配置返回 ErrUnknownCategory；同一通知在同一窗口重复评估返回已记录的决定，不产生第二次触达。
2. 类别额度未满时按原渠道直发，决定动作为直发且计入该接收人该类别该窗口的用量；额度判定只看直发，降级不占类别额度。
3. 额度已满时按类别降级链选择低成本渠道，必须跳过原渠道；找不到可用渠道时不返回直发成功，而是转摘要或延后。
4. 摘要开关关闭或摘要容量已满时进入延后队列并保留原因；延后项跨窗口保留，不得静默丢弃。
5. 同一通知同一接收人同一窗口只允许一个降级决定：ChooseFallback 返回已记录的决定，不得改回原渠道，也不得再发第二次。
6. MergeIntoDigest 只接受摘要决定，按到达顺序并入接收人摘要；摘要满后新的同渠道通知转延后，不得覆盖已有摘要项。
7. Defer 只接受延后决定，记录通知、类别、原因与窗口；重复延后或对直发决定延后返回 ErrStateConflict。
8. Preempt 让高优先级通知占用普通通道预算，抢占数不超过通道预算乘比例上限；被抢占的普通通知转为延后并保留原因，超过比例返回 ErrPreemptLimit。
9. ReevaluateDeferred 在下一窗口重新评估延后项：额度可用则直发，仍不可用则按降级链再分流；超过最大延后窗口数时转摘要或明确放弃。
10. Deliver 只接受直发或降级决定并置为已投递，重复投递返回 ErrStateConflict；降级渠道投递失败时不再降一级，只能转摘要或延后。
11. 跨类别共用同一通道时，被高优先级抢占的普通通知按进入窗口的先后进入延后队列，后到的通知不得插到先到之前。
12. 快照保存决定、用量、摘要与延后队列；恢复后同一窗口的决定与用量不得回退，载荷损坏返回 ErrBadSnapshot。硬性约束：同一通知同一接收人同一窗口只产生一个决定，决定后不回退原渠道；高优先级抢占比例有硬上限，被抢占通知必须保留在延后队列；延后队列跨窗口保留并有最大延后窗口数，过期项转摘要或明确放弃；决定写入、抢占与重评估在同一临界区完成。客服要能凭一条通知追到它最终去了哪个渠道、为什么。

## 运行方式

```bash
go test ./...
```
