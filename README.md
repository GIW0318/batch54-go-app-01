# batch54-go-app-cache-02 / cache_fill_ticket

模块路径：`gsb/batch54-go-app-cache-02`
包名：`task`
实现文件：`cache_fill_ticket.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-02` 导入实现）

## 题面

值班日志里同一个商品键在十点零分零秒一零零到十点零分零秒一四零之间到了五个回填请求：第一个取到票据去源站，后面四个排进队列；源站卡住，第四个请求先超时离开；票主拖到三秒多才回来提交，缓存已经被另一路撤销清空。当天客服看到的页面一会儿旧价、一会儿空白，谁也说不出这五个请求各自该拿到什么结果。问题落在模块 gsb/batch54-go-app-cache-02 的 cache_fill_ticket.go，包名 task，类型 CacheFillTicket，负责单键回填票据、等待队列与撤销。关键方法签名保持如下：

NewCacheFillTicket(cfg TicketConfig) *CacheFillTicket
Config() TicketConfig
SetNow(now time.Time)
RequestTicket(key, holder string) (TicketGrant, error)
CheckWaiter(waiterID string) (WaitStatus, error)
SubmitFill(ticketID, value string) (FillTicket, error)
RevokeTicket(ticketID, reason string) (FillTicket, error)
DeleteKey(key string) (int, error)
PurgeExpired() (int, error)
TicketState(ticketID string) (FillTicket, bool)
KeyState(key string) (string, bool)
CachedValue(key string) (string, bool)
Waiters(key string) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 申请票据校验键与申请人：空白返回 ErrInvalidKey 或 ErrInvalidHolder；键已经有值返回 ErrKeyFilled，不再签发新票。
2. 同键同一时刻只签发一张票据：首个请求拿到 granted 票据，记录键、持有人、签发时刻与到期时刻，到期时刻为签发时刻加票据有效期。
3. 后续请求一律进入等待队列，返回排队位次与等待截止时刻，截止时刻为入队时刻加等待超时；队列按到达顺序排列，可用 Waiters 查回。
4. 单键等待者有硬顶，超限返回 ErrWaiterLimit；键状态在未命中、回填中、有值之间切换，删除后不再有状态；票据与键状态查询都返回副本，不因外部持有而改变内部记录。
5. 提交回填值要求票据存在且处于已签发：不存在返回 ErrTicketNotFound，空值返回 ErrInvalidValue，已提交或已撤销返回 ErrTicketState。
6. 提交时票据已经过期返回 ErrTicketExpired，键保持未命中；成功提交把票据记为已提交，写入值与版本，键转为有值。
7. 提交成功后队列中所有等待者直接得到已填结果，队列清空，不再为它们重新签票。
8. 撤销只作用于已签发票据，把票据记为已撤销；提交与撤销同时到达时只有一方成功，另一方按票据终态拒绝；若有等待者，队首立即获得一张新票据与新的到期时刻，其余等待者位次前移；没有等待者时键回到未命中；等待者被唤醒后原票主再提交，按已撤销拒绝，不能顶掉新票据。
9. 清理过期票据返回处理条数：过期票据记为已过期并把键交给队首重新取票；没有等待者时键回到未命中；清理可以重复执行，已终结的票据不再计数。
10. 删除键要作废该键所有未完成票据，让所有等待者收到已作废结果，返回被作废的票据数；删除后旧票据提交返回 ErrTicketRevoked，键保持不存在。
11. 等待超过截止时刻后查询该等待者得到超时状态并移出队列，超时者不能再用队列位次提交；未知等待者返回 ErrWaiterNotFound。
12. 快照保存票据、键值与等待队列；恢复后票据终态、键状态与队列顺序一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有内容。硬性约束：同一键的取票、提交、撤销、删除与过期清理共用键级临界区，提交与撤销对同一票据只能有一个成功；导出与恢复不允许出现半张票据或半个队列；票据有效期、等待超时与单键等待者数都是硬上限。

## 运行

在包目录执行：

```bash
go test ./...
```

`go test ./...` 会编译实现与 tests 下的用例，用例文件保持原样。
