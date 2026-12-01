# batch54-go-app-commerce-03 / commerce_stock_reservation

模块路径：`gsb/batch54-go-app-commerce-03`
包名：`task`
实现文件：`commerce_stock_reservation.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-03` 导入实现）

## 题面

运营复盘会上，两拨投诉被摆到同一张桌子上：一边是客户已经付款却收到缺货通知，另一边是活动库存从下午起一直显示售罄，后台却挂着几十笔未付款订单。财务把账补上后更乱：同一笔预留被释放两次，可售量凭空多出三件；一笔已经确认的订单又被清理任务当成过期预留回收。问题落在模块 gsb/batch54-go-app-commerce-03 的 commerce_stock_reservation.go，包名 task，类型 CommerceStockReservation。关键方法签名保持如下：

NewCommerceStockReservation(cfg ReservationConfig) *CommerceStockReservation
Config() ReservationConfig
SetNow(now time.Time)
SetStock(sku string, onHand int) (StockLevel, error)
StockOf(sku string) (StockLevel, error)
Available(sku string) (int, error)
Reserve(req ReserveRequest) (Reservation, error)
Confirm(reservationID string, quantity int) (Reservation, error)
ConfirmAll(reservationID string) (Reservation, error)
Release(reservationID string) (Reservation, error)
ReservationByID(reservationID string) (Reservation, bool)
ReservationsByOrder(orderID string) []Reservation
ExpireDue(now time.Time) (int, error)
OccupancyOf(sku string) (Occupancy, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. SetStock 校验 SKU 与非负在库量，非法返回 ErrInvalidStock；首次设置建立台账，重复设置替换在库量；缩减到低于有效预留加已售时返回 ErrStockBelowCommitted，原在库量保持不变。
2. Reserve 校验预留号、SKU、订单号与数量：空白返回 ErrInvalidReservation，非正数量返回 ErrInvalidQuantity，超过单笔上限返回 ErrQuantityLimit，寿命超上限返回 ErrInvalidTTL，重复预留号返回 ErrReservationExists。
3. 可售量始终等于在库减有效预留再减已售；预留前重新计算，数量超过可售返回 ErrInsufficientStock 且不留下任何预留；任何操作都不得让可售量变成负数。
4. 单 SKU 未完成预留数到顶返回 ErrReservationLimit，过期或已释放的预留不计入未完成数；到期时刻为创建时刻加寿命，寿命为零时取配置默认值。
5. Confirm 只作用于有效预留：数量非正返回 ErrInvalidQuantity，超过剩余预留返回 ErrOverConfirm；成功时剩余预留减少、已售增加、可售量不变；剩余为零转已确认。
6. 部分确认拆分预留：剩余数量继续按原到期时刻有效，已确认数量单独计入已售；ConfirmAll 把全部剩余一次确认，剩余为零后状态为已确认。
7. Release 只作用于有效预留，把剩余数量还给可售并转已释放；重复释放或对已确认预留释放返回 ErrReservationState，可售只增加一次。
8. 到期预留不能确认也不能释放：操作返回 ErrReservationExpired，剩余数量回到可售、已售不变、状态转已过期；到期判定以当前时钟为准。
9. Available 与 StockOf 读取时按当前时钟回收已到期预留，不必等待清理任务；ExpireDue 按传入时刻批量回收并返回条数；回收只影响剩余预留，已确认数量不受影响。
10. ReservationByID 返回单笔预留，ReservationsByOrder 按预留号升序返回该订单全部预留并保留终态；OccupancyOf 返回未完成笔数、剩余预留量、已售量与可售量。
11. 设置在库、创建预留、确认、释放、到期回收与调整数量在同一临界区完成；同一 SKU 的并发预留只能有一个成功；快照损坏返回 ErrBadSnapshot，恢复后库存、预留与已售一致。硬性约束：在库、有效预留与已售三数必须守恒，可售量任何时刻不得为负；确认与释放必须在同一临界区判定，同一预留并发确认与释放只能有一个结果；单 SKU 未完成预留数、单笔预留数量与到期时长都是硬顶，超限一律拒绝。

## 运行方式

```bash
go test ./...
```
