# batch54-go-app-fulfill-07 / fulfill_promise_ledger

模块路径：`gsb/batch54-go-app-fulfill-07`
包名：`task`
实现文件：`fulfill_promise_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-07` 导入实现）

## 题面

运营周会上，履约组把承诺批次与交接水位的交叉表投上大屏：一行明明已经交接，重算后承诺日期又挪了两天，客户手里出现两个日期；同一自然日两个批次同时对同一行生效，日期互相覆盖；还有一行已履约，风险标记一到就被改成了违约。问题落在模块 gsb/batch54-go-app-fulfill-07 的 fulfill_promise_ledger.go，包名 task，类型 FulfillPromiseLedger，负责支付后按订单行生成承诺、按日批次推进并在交接后冻结。关键方法签名保持如下：

NewFulfillPromiseLedger(cfg PromiseConfig) *FulfillPromiseLedger
Config() PromiseConfig
SetNow(now time.Time)
CreatePromise(spec PromiseSpec) (Promise, error)
ActivateBatch(batchID string) (Batch, error)
RecordHandover(orderID, lineID string, at time.Time) (Handover, error)
Recalculate(batchID string) (Recalculation, error)
MarkAtRisk(promiseID, note string) (Promise, error)
MarkFulfilled(promiseID string) (Promise, error)
MarkBreached(promiseID, reason string) (Promise, error)
SupersedeBatch(batchID string) (int, error)
GetHistory(orderID, lineID string) []Promise
PromiseState(promiseID string) (Promise, bool)
BatchState(batchID string) (Batch, bool)
HandoverAt(orderID, lineID string) (time.Time, bool)
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建承诺校验承诺标识、订单、行、批次与仓库，任一空白返回 ErrInvalidPromise；承诺日期为零返回 ErrInvalidPromiseDate；同一订单行只能有一条初始承诺，承诺标识或订单行重复都返回 ErrPromiseExists。
2. 首次使用批次标识时创建草稿批次；已有批次仓库不一致返回 ErrWarehouseMismatch；承诺全局数到顶返回 ErrPromiseLimit；新承诺版本为一、状态草稿。
3. 激活批次只接受草稿批次：未知批次返回 ErrBatchNotFound，已激活返回 ErrBatchActive；批内行数超过单批上限返回 ErrBatchLimit，整批保持草稿。
4. 激活时若批内任一行已有生效承诺，整批返回 ErrBatchConflict，所有承诺保持草稿；成功时批次与全部承诺同时转为生效。
5. 交接水位按订单行记录，未知行返回 ErrLineNotFound；水位只向前推进，同一时刻重复登记返回原水位；水位写入后该行承诺冻结，承诺日期、版本与批次不再被重算改写。
6. 重算只从生效或已被取代的批次发起，草稿批次返回 ErrStateConflict；对每个未交接行生成版本加一的新承诺并放入新草稿批次，新承诺日期按当前时刻加配置的承诺时长生成，对已交接行跳过并计入跳过数，旧承诺原样保留。
7. 重算按仓网分组，组内行数超过单批上限时拆成多个新批次，拆批不丢行；返回新批次标识、生成数与跳过数。
8. 新批次要生效必须先把旧批次置为被取代：把生效批次置为被取代并返回条数；草稿批次不可取代，重复取代返回零。
9. 风险标记只作为注释追加：草稿承诺返回 ErrPromiseNotActive；生效与风险中的承诺转为风险中并追加注释；已履约与已违约的承诺只追加注释，状态不变。
10. 履约把生效或风险中的承诺置为已履约，重复履约返回原状态；草稿返回 ErrPromiseNotActive，已违约返回 ErrStateConflict。
11. 违约把生效或风险中的承诺置为已违约；已履约承诺不得改为违约，返回 ErrStateConflict；历史按版本升序保留每个版本的状态、承诺日期与注释。
12. 同一行交接水位晚于承诺生效时刻的补录按水位记录处理但不重算旧承诺；重算扫描批次时另一行完成交接，按先取得锁的一方分流；跨时区截单归属以登记时记录的自然日为准。硬性约束：同一行同时只有一个生效批次，批次生效与交接水位写入原子；交接后该行承诺冻结，重算只生成新批次并跳过已交接行；单批次行数、全局承诺数是硬顶；导出保存批次、承诺版本与交接水位，恢复要么全成要么全不成，历史版本不得被覆盖。

## 运行方式

在模块目录执行：

```bash
go test ./...
```
