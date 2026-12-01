# batch54-go-app-notify-06 / notify_digest_cycle

模块路径：`gsb/batch54-go-app-notify-06`
包名：`task`
实现文件：`notify_digest_cycle.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-06` 导入实现）

## 题面

推送运营的班次交接本上连着记了三条：晚间摘要在封口后仍被塞进新条目，客服拿到的内容和用户收到的不一致；发送失败重试时，下一窗口的条目混进了上一份摘要；还有用户反馈九点后的通知整批消失，翻记录只剩一个数字。交接班的人说，封口时没有留下只读清单，迟到条目也没有明确的下一站。问题落在模块 gsb/batch54-go-app-notify-06 的 notify_digest_cycle.go，包名 task，类型 NotifyDigestCycle，负责按接收人维护摘要窗口、封口快照与发送回执。关键方法签名保持如下：

NewNotifyDigestCycle(cfg DigestConfig) *NotifyDigestCycle
Config() DigestConfig
SetNow(now time.Time)
OpenWindow(recipient string) (DigestWindow, error)
AddItem(recipient, itemID, title, body string) (DigestItem, error)
Seal(recipient, windowID string) (DigestWindow, error)
Render(recipient, windowID string) (DigestRender, error)
Send(recipient, windowID string, delivered bool) (SendReceipt, error)
Withdraw(recipient, windowID string) (DigestWindow, error)
ListItems(recipient, windowID string) ([]DigestItem, error)
Windows(recipient string) []DigestWindow
CurrentWindow(recipient string) (DigestWindow, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开窗口校验接收人，空白返回 ErrInvalidRecipient；已有收集中的窗口返回 ErrWindowOpen；新窗口处于收集态并记录开启时刻。
2. 加条目校验条目标识与标题，空白返回 ErrInvalidItem；同一接收人下条目编号重复返回 ErrItemExists；条目只落当前收集窗口，没有则自动开一个。
3. 条目数触顶或正文将超长时，先封口当前窗口，再开新窗口接收；单条标题本身超长返回 ErrItemTooLong 且不改变窗口。
4. 封口只作用于收集中的窗口，空窗口返回 ErrEmptyWindow；生成只读清单快照并记录封口时刻与快照编号，封口后条目不增不减，重复封口返回 ErrStateConflict。
5. 渲染只作用于已封口窗口，按同一快照编号生成摘要正文、标题与条目编号清单，置为已渲染并记录渲染时刻；渲染只读该快照，重复渲染返回 ErrStateConflict。
6. 发送只作用于已渲染窗口，成功时写入已发送回执、快照编号、尝试次数与渠道单号，记录发送时刻、置为已发送；已发送窗口再次发送返回 ErrAlreadySent，未渲染窗口发送返回 ErrStateConflict。
7. 发送失败返回 ErrDeliveryFailed、回执记为失败并保留已渲染状态，尝试次数加一；重试沿用同一封口快照，不能把封口后新到的条目塞进上一份摘要。
8. 封口后的迟到条目进入下一收集窗口，原摘要清单不变，下一窗口可独立封口与发送。
9. 撤回只作用于已封口或已渲染且未发送的摘要；渲染完成、发送前撤回时，回执记为已撤回且不产生发送记录；已发送摘要撤回返回 ErrAlreadySent，重复撤回返回 ErrStateConflict。
10. 已发送摘要保留回执与全部条目明细；查询条目按窗口返回副本，未知窗口返回 ErrWindowNotFound；当前窗口返回最新窗口。
11. 快照保存各接收人的窗口顺序、窗口状态、条目清单、快照编号、渲染结果与发送回执；恢复后已发送与已渲染状态不变，载荷损坏返回 ErrBadSnapshot 且不改变现有窗口；同一接收人同一时刻只有一个收集窗口。硬性约束：封口与条目清单快照生成在同一临界区完成，封口后的条目只读；渲染与发送只使用封口快照，发送失败重试不得换快照；条目数与单条正文长度都是硬上限，超限拆下一条摘要且明细全部保留；窗口跨接收人时区重置时按接收人本地日期归属，跨日条目进入新窗口；导出不得看到半封口窗口，恢复要么全成要么全不成，重启后已发送摘要不得重新发送。交接班时请把每个接收人的窗口顺序、封口编号、发送回执与迟到条目去向排成一张表，说明哪条通知落在哪一窗口。

## 运行方式

```bash
go test ./...
```
