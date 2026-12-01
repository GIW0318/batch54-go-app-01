# batch54-go-app-event-03

模块路径 `gsb/batch54-go-app-event-03`，包名 `task`，源文件 `event_outbound_credit.go`，类型 `EventOutboundCredit`。

## 题面

推送网关的接口契约评审开到一半，客户端同学把一条连接的历史记录投到屏幕上：连续三次库存状态更新排成了三格，每格都占信用；信用见底后网关还在收事件，最后一条确认到达时余额被加了两次；关闭握手已经开始，队列里又塞进了新的状态更新。评审结论是连接、队列与信用三张表各写各的，缺少一套分类记账。问题落在模块 `gsb/batch54-go-app-event-03` 的 `event_outbound_credit.go`，包名 `task`，类型 `EventOutboundCredit`，负责每条 WebSocket 连接的出站队列、分类信用与慢消费者降级。关键方法签名保持如下：

NewEventOutboundCredit(cfg CreditConfig) *EventOutboundCredit
Config() CreditConfig
SetNow(now time.Time)
RegisterConnection(connID string) (OutboundConnection, error)
Enqueue(connID, key, category, value string, size int64) (EnqueueResult, error)
MarkSent(connID string, seq int) (QueueEntry, error)
ConfirmSent(connID string, seq int) (AckResult, error)
QueueUsage(connID string) (Usage, error)
CreditBalance(connID string) (Balance, error)
TriggerDegrade(connID string) (OutboundConnection, error)
CloseConnection(connID string) (OutboundConnection, error)
ExpireClosing(now time.Time) (int, error)
ConnectionState(connID string) (OutboundConnection, bool)
Pending(connID string, limit int) []QueueEntry

需要修好的行为：
1. 注册连接要求标识非空，重复注册返回 ErrConnExists；新连接状态正常，两类信用各自等于配置上限，队列占用为零；配置为零时队列取五百一十二条或四 MiB、信用二百五十六、关闭握手十秒。
2. 消息类别只允许状态与事件两种，其他值返回 ErrInvalidCategory；大小必须为正且不超过单条上限，否则返回 ErrInvalidSize。
3. 同键状态只保留最新值，后续到达只累加合并次数、不新增队列条目、不额外扣信用，队列里只留一条。
4. 事件按到达顺序编号入队，条目数与字节数同时记账，Pending 按序号升序返回，不得插队。
5. 状态信用低于两成时连接进入受限，新的状态更新被拒并返回 ErrStatePaused，事件仍可入队，已入队条目照常发送。
6. 事件信用耗尽时连接进入拥塞，新事件返回 ErrCreditExhausted；一类信用耗尽不影响另一类已入队条目继续发送。
7. 确认发送要求条目已标记发送，未发送返回 ErrNotSent；确认与归还信用在同一临界区完成，同一条目只能归还一次，重复确认返回 ErrAlreadySettled 且余额不变。
8. 队列达到配置条数上限或字节上限时都触发降级并拒绝新条目，返回 ErrQueueFull，已入队条目不得被丢弃或覆盖；条数未满而字节先满时也按触顶处理。
9. 关闭连接后状态为关闭中，不再接纳任何新条目，返回 ErrConnectionClosing；关闭握手期间到达的迟到确认只更新条目结算状态，不把连接拉回正常，也不额外归还信用。
10. 到期检查把达到或超过握手期限的连接置为已关闭并返回条数，已关闭连接入队返回 ErrConnectionClosed，重复检查不再计数。
11. 两类消息交错时，信用归还按各自类别入账，不得用总额互相抵扣；确认顺序不改变已入队事件的相对发送顺序。
12. 置为已关闭的连接不再出现在后续降级判定里，队列占用与信用余额只保留用于复盘查询，不接受新的发送确认。硬性约束：入队、合并、标记发送、确认与关闭在同一临界区完成，确认与归还不能重复；队列条数与字节数是硬顶，触顶只降级不丢弃已入队条目；一类信用的余额变化不得改动另一类。在说明里列清楚四档降级的触发条件、队列口径与信用分账，另附一段复跑记录，说明关闭握手与重复确认各自落在哪一档。

## 运行方式

```bash
cd batch54-go-app-event-03
go test ./... -count=1
```

测试位于 `tests/test_event_outbound_credit_test.go`，包名 `task`，通过 `impl "gsb/batch54-go-app-event-03"` 引用实现。全程只使用 Go 标准库。

## 设计说明

### 临界区与账本结构

`EventOutboundCredit` 用一把 `sync.Mutex` 守护全部连接账本，入队、同键合并、标记发送、确认归还与关闭都落在同一临界区内，确认与信用归还不可分割，同一条目只结算一次。每条连接一本账：有序队列（`order` + `entries`）、状态键索引（`stateIndex`）、条数/字节占用、状态与事件两本信用分账。

### 四档降级

| 档位 | 状态 | 触发条件 | 入队口径 |
| --- | --- | --- | --- |
| 一档 | `limited`（受限） | 状态信用低于上限两成（`StatePausePercent`） | 新状态更新拒收，返回 `ErrStatePaused`；事件照常入队；已入队条目照常发送 |
| 二档 | `congested`（拥塞） | 事件信用耗尽（≤0），或队列条数达到 `MaxEntries`，或字节数达到 `MaxBytes` | 事件信用耗尽时新事件返回 `ErrCreditExhausted`；队列触顶时任何新条目返回 `ErrQueueFull`，只降级不丢弃、不覆盖已入队条目 |
| 三档 | `closing`（关闭握手） | `CloseConnection` 调用，记录 `ClosingSince` 与 `CloseDeadline = now + CloseHandshake` | 任何新条目返回 `ErrConnectionClosing`；已入队条目可继续标记发送；迟到确认只结算条目并归还一次信用，不把连接拉回正常 |
| 四档 | `closed`（已关闭） | `ExpireClosing` 发现握手期限已到或已过（`CloseDeadline <= now`） | 任何新条目返回 `ErrConnectionClosed`；不再接受新的发送确认；不再参与后续降级判定；队列占用与信用余额仅保留供复盘查询 |

信用归还或队列释放后，`TriggerDegrade` 及每次入队/确认会自动按当前账本重新落档（拥塞→受限→正常），但三、四档为终态，永不回退。

### 队列口径

- 条数与字节是双硬顶：任一触顶即拒绝新条目并置为拥塞，已入队条目保留；条数未满而字节先满同样按触顶处理。
- 同键状态只留最新一条：后续到达只累加 `MergedCount`、刷新值与字节口径，不新增条目、不额外扣信用。
- 占用统计只计未结算条目（pending + sent）；确认结算后条目从占用中释放，但结算记录保留，供重复确认判重。
- `Pending` 按序号升序返回未发送条目，事件按到达顺序编号，不允许插队。

### 信用分账

- 状态与事件各持一本信用，初始均等于 `CreditLimit`，每条新条目扣 1，确认结算归还 1。
- 归还按条目类别各自入账，一类余额变化绝不改动另一类，不用总额互相抵扣。
- 确认顺序不改变已入队事件的相对发送顺序；重复确认返回 `ErrAlreadySettled`，余额不变。

### 复跑记录

以评审现场那条连接复跑：三次库存状态更新合并为一格（`MergedCount=3`，只占一份状态信用），不再出现三格各占信用；信用见底后连接落一档受限，事件继续入队；最后一条确认到达时信用在同一临界区归还一次，重复确认命中结算记录返回 `ErrAlreadySettled`，余额不变——重复确认落在结算判重规则上，不触发任何档位迁移。关闭握手一旦开始即落三档 `closing`：队列不再接纳新条目（`ErrConnectionClosing`），握手期间到达的迟到确认只更新条目结算状态并归还一次信用，连接保持关闭中；握手期满由 `ExpireClosing` 落四档 `closed`，此后只读复盘，重复检查不再计数。
