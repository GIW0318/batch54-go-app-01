# batch54-go-app-commerce-09 / commerce_settlement_batch

模块路径：`gsb/batch54-go-app-commerce-09`

包名：`task`

实现文件：`commerce_settlement_batch.go`

用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-09` 导入实现）

## 题面

结算日早上的卖家对账会上，财务把三张表摊开：分账条目表、结算批表和打款流水。同一商户的流水比批次多出五块，另一家的批次已经打款却又被关了一次，金额直接翻倍；还有一笔预留金没到账龄就被放进本批，卖家当天多收了钱。问题落在模块 gsb/batch54-go-app-commerce-09 的 commerce_settlement_batch.go，包名 task，类型 CommerceSettlementBatch，负责分账条目登记、账期关批、预留账龄与负向调整结转。关键方法签名保持如下：

NewCommerceSettlementBatch(cfg SettlementConfig) *CommerceSettlementBatch
Config() SettlementConfig
Advance(elapsed time.Duration) error
RegisterEntry(entry SplitEntry) (SplitEntry, error)
CaptureEntry(entryID string) (SplitEntry, error)
RegisterReserve(lot ReserveLot) (ReserveLot, error)
RegisterAdjustment(adj NegativeAdjustment) (NegativeAdjustment, error)
ClosePeriod(periodID string) error
PeriodClosed(periodID string) bool
CloseBatch(merchantID, currency string) (SettlementBatch, error)
Batch(batchID string) (SettlementBatch, bool)
BatchEntries(batchID string) []SplitEntry
Payout(batchID string) (SettlementBatch, error)
FailPayout(batchID, reason string) (SettlementBatch, error)
EntryState(entryID string) (SplitEntry, bool)
ReserveState(reserveID string) (ReserveLot, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记分账条目要求条目、商户、币种、账期标识非空白，成交金额为正，服务费与预留金非负，商户分成由成交扣除两项；标识空白返回 ErrInvalidEntry，金额非正返回 ErrInvalidAmount，分成不足返回 ErrInvalidSplit；重复条目返回 ErrEntryExists，条数超过上限返回 ErrEntryLimit，新条目处于开放态。
2. 捕获只作用于已登记且未归批的条目，成功后标记已捕获；条目不存在返回 ErrEntryNotFound，未捕获条目不参与任何结算批。
3. 登记预留金要求标识、商户、币种非空白、金额为正，空白返回 ErrInvalidReserve，金额非正返回 ErrInvalidAmount，重复返回 ErrReserveExists，新预留记为持有态；负向调整金额必须为负，非负返回 ErrInvalidAdjustment，重复返回 ErrAdjustmentExists。
4. 关闭账期按标识幂等，空白返回 ErrInvalidPeriod，重复关闭返回成功且不改变已有条目；关期只让该期条目可被归集，不直接产生批次。
5. 生成结算批只归集该商户该币种下、账期已关闭且已捕获的开放条目；没有任何可结算条目时返回 ErrNoSettleableItems，没有新的可结算条目时再次关批返回上一批；有新的可结算条目时生成新批次。
6. 批次应结由条目商户分成、到期预留金与负向调整相加，各分项保留总数，应结不得为负。
7. 预留金按登记时刻加账龄判定，未到账龄的留在持有态并留给下一批；到账龄的进入批次并记为已到期，打款成功后转为已释放。
8. 关批按商户与币种幂等，同一批次的条目、预留与调整只归集一次，重复关批返回同一批次号、同一应结金额，不得重复累加条目。
9. 打款只接受已关闭或失败的批次，成功后条目转已打款、预留转已释放、批次转已打款；重复打款返回同一批次且不再出账；批次不存在返回 ErrBatchNotFound，已打款批次改判失败返回 ErrBatchState；失败记录原因，可重试一次且只出一次账。
10. 负向调整在登记后的下一批扣减，不得丢失也不得打出负数余额；本批不足时未扣部分结转到再下一批，已扣部分标记已应用。
11. 关期后到达的迟到条目进入下一批，不回填已关闭批次；多币种分别关批打款，不能互相抵扣；预留账龄以关批快照时刻判定。
12. 快照保存条目、预留、调整与批次状态，恢复后关批与打款仍幂等，载荷损坏返回 ErrBadSnapshot 且保留现有账本；硬性约束是批次只归集已关闭账期且已捕获的条目、预留只按账龄释放、关批与打款按批次号幂等、负向调整只结转不吞掉，全部写入在同一临界区完成。

## 运行方式

```bash
go test ./...
```
