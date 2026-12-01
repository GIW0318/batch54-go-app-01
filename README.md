# batch54-go-app-fulfill-08 / fulfill_slot_booker

模块路径：`gsb/batch54-go-app-fulfill-08`
包名：`task`
实现文件：`fulfill_slot_booker.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-08` 导入实现）

## 题面

门店排班板上，周三下午的四个送达窗口只剩两个还亮着：客户在线上改约到新窗口，页面提示成功，可旧窗口的占位没有被释放，第二天站点按两份预约排了两趟车；另一个客户在截单后仍然拿到了新占位，站点当天已经排满线路；还有一次，新窗口的占位早已确认，旧占位的释放请求又被重发了一遍，客户同时占着两个时段。排班板上的占位令牌需要一套明确的规则：新占位、旧释放、确认三段，任何失败都回到原占位。问题落在模块 gsb/batch54-go-app-fulfill-08 的 fulfill_slot_booker.go，包名 task，类型 FulfillSlotBooker，负责时段容量、占位令牌、确认、改约与站点截单。关键方法签名保持如下：

NewFulfillSlotBooker(cfg BookerConfig) *FulfillSlotBooker
Config() BookerConfig
SetNow(now time.Time)
RegisterSlot(spec SlotSpec) (SlotView, error)
ListSlots(siteID string) ([]SlotView, error)
ReserveSlot(shipmentID, slotID string) (Hold, error)
Confirm(token string) (Appointment, error)
Reschedule(shipmentID, newSlotID string) (Appointment, error)
Cancel(shipmentID string) (Appointment, error)
ExpireHolds() []Hold
GetAppointment(shipmentID string) (Appointment, error)
CloseSite(siteID string) (SiteClosure, error)
SetSlotCapacity(slotID string, capacity int) (SlotView, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册时段校验标识、站点、日期、开始时间、截单时间、容量与占位上限；空白或格式非法返回 ErrInvalidSlot，重复返回 ErrSlotExists；新时段未关闭、无占位无确认。
2. ListSlots 按站点返回时段，未知站点返回 ErrSiteNotFound；视图给出容量、占位数、确认数、剩余可确认量、是否关闭与当前是否可预约。
3. 预约校验：运单标识空白返回 ErrInvalidShipmentID；时段不存在返回 ErrSlotNotFound；时段已关闭返回 ErrSlotUnavailable；站点当地日历已过截单返回 ErrCutoffPassed；同一运单已有有效预约返回 ErrAppointmentExists；时段占位数达到 MaxHolds 返回 ErrHoldLimit。
4. 截单按站点当地日历与偏移计算，不按服务器时区；跨 UTC 日期的零点截单以当地日期判定；截单后已确认预约仍可取消。
5. 占位与确认分开计数：占位不占用确认容量，单时段占位数受 MaxHolds 约束；确认把占位转为确认，确认数达到容量时返回 ErrSlotFull，原占位保持有效。
6. 占位令牌唯一，确认只接受有效令牌；未知或已消费令牌返回 ErrHoldNotFound；到达保留时刻的令牌返回 ErrHoldExpired，确认不改变时段计数。
7. ExpireHolds 释放到期的占位：令牌置为过期、时段占位数减一、对应预约转为已过期，返回清单按创建顺序。
8. 改约先为新时段取得新占位，成功后才释放旧占位并生成新令牌；新占位失败时保留原预约，新时段不残留占位；旧占位释放请求重复到达只扣减一次。
9. 同一运单同一时刻只有一个有效预约；改约次数达到 MaxReschedules 返回 ErrRescheduleLimit；取消释放占位或确认，重复取消返回 ErrAppointmentState，未知运单返回 ErrAppointmentNotFound。
10. 站点关闭把其时段置为不可用，已确认预约转为待改约但不自动取消；关闭后新预约返回 ErrSlotUnavailable，待改约预约仍可取消；容量下调不取消已确认预约，只影响后续确认。
11. 快照保存时段计数、关闭状态、占位与预约；恢复后计数、令牌与改约次数不变；载荷损坏返回 ErrBadSnapshot 且现有内容不被替换。硬性约束：同一运单同一时刻只有一个有效预约，改约的新占位与旧释放不要求同时成功，但任一失败必须回退到旧预约；占位与确认分开计数，确认只能从未过期的占位转来，容量是确认的硬上限；截单以站点当地日历为准，截单后只允许取消不允许新占位；预约、改约、取消与到期清理在同一临界区完成，快照恢复要么全成要么全不成。在排班板上把新占位、旧释放与确认走一遍，再核对截单与站点关闭两个边界。

## 运行方式

```bash
go test ./...
```
