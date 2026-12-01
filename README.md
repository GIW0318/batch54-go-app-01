# batch54-go-app-notify-04 / notify_receipt_reconciler

模块路径：`gsb/batch54-go-app-notify-04`
包名：`task`
实现文件：`notify_receipt_reconciler.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-04` 导入实现）

## 题面

对账台上午收到三张回执异常单：一张邮件退信、一张短信送达，同一条通知在面板上却被判成整体失败，触发了一次全渠道重投；另一张单子里，同一个渠道消息号先到退信、后到网关送达，值班同学按到达顺序把结论改成了送达；第三张是换号之后旧 token 的回执，被记到了新尝试上，新号码还没发出却已经显示已送达。问题落在模块 gsb/batch54-go-app-notify-04 的 notify_receipt_reconciler.go，包名 task，类型 NotifyReceiptReconciler，按渠道尝试和渠道消息号维护回执证据，再由证据集合重算通知级结论。关键方法签名保持如下：

NewNotifyReceiptReconciler(cfg ReconcileConfig) *NotifyReceiptReconciler
Config() ReconcileConfig
SetNow(now time.Time)
RegisterAttempt(notifyID, channel, attemptID, messageID, token string) (ChannelAttempt, error)
SubmitReceipt(receipt Receipt) (Receipt, error)
Attempts(notifyID string) ([]ChannelAttempt, error)
Receipts(notifyID string) ([]Receipt, error)
ResolveConflict(notifyID, messageID string) (Resolution, error)
RecomputeVerdict(notifyID string) (NotificationVerdict, error)
OpenQuery(notifyID, messageID, reason string) (QueryTicket, error)
Queries() []QueryTicket
Reconcile(notifyID string) (NotificationVerdict, error)
GetVerdict(notifyID string) (NotificationVerdict, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记尝试时通知、渠道、尝试与消息号任一为空白分别返回 ErrInvalidNotify、ErrInvalidChannel、ErrInvalidAttemptID 与 ErrInvalidMessageID，尝试标识重复返回 ErrAttemptExists，单渠道尝试数到顶返回 ErrAttemptLimit；登记时记录尝试时刻。
2. 同一渠道换号或换 token 时登记新尝试，旧尝试标记为已替换但仍可查询，尝试清单按渠道与尝试标识升序返回；旧消息号的回执只结到旧尝试，不写进新尝试。
3. 提交回执时来源只接受承运商、网关与客户端，状态只接受送达、退信与失败，其他值分别返回 ErrUnknownSource 与 ErrUnknownStatus；回执清单按到达顺序返回；命中尝试的回执带上尝试标识；消息号找不到对应尝试时记为待归，不猜通知也不改结论。
4. 证据以消息号加渠道事件时刻为键，同键重复提交只记一条；同一消息号不同事件时刻的回执各自留存。
5. 裁决矛盾回执按来源权威排序，承运商与网关高于客户端，与到达顺序无关；同级取渠道事件时刻更早的一条。
6. 同级且时刻相同仍给出相反状态时判为证据不足，裁决保留未决原因并生成一张查询单；同一消息号只保留一张查询单。
7. 重算时汇总全部未替换尝试：任一渠道有权威送达证据即为已送达，需重投的只有证据为失败的渠道，重投与送达渠道按字典序返回；全部尝试失败才判失败并重投全部渠道。
8. 证据不足优先于送达与失败；还没有任何证据时结论为待对账；单条回执不能直接改写结论，只能进入证据集合；结论带上证据条数。
9. 已结算通知再收到权威回执时只登记证据并开查询单，不自动重开结论。
10. 结算只接受已送达或全部失败，其余返回 ErrVerdictNotReady；重复结算返回同一结论，查询单不再增加。
11. 已替换的旧尝试与新尝试同时有送达证据时，通知级送达渠道取该渠道仍在用的尝试，旧尝试仅作历史保留。
12. 导出保存尝试、回执、证据、结论与查询单，恢复后逐项一致；载荷损坏返回 ErrBadSnapshot，内容不变。硬性约束：回执幂等以消息号加事件时刻为准，重复提交不产生第二条证据；裁决与重算互斥，结论只能由证据集合推出；导出不得看到半结算状态，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
