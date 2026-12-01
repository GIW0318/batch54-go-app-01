# batch54-go-app-fulfill-06 / fulfill_carrier_booking

模块路径：`gsb/batch54-go-app-fulfill-06`
包名：`task`
实现文件：`fulfill_carrier_booking.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-06` 导入实现）

## 题面

船期协调席的白板上并排写着两列号码：左边是本系统生成的订舱请求键，右边是承运商回的确认号。两边对不上就出事故：一次订舱超时，值班同学以为失败又提交一遍，承运商按两次请求接单，回来两个确认号；另一票货面单已打印，系统里却没有已确认订舱，包裹到站查不到舱位；还有客户改约，操作员只改面单线路，旧订舱没作废，舱位与新线路各说各话。订舱的难点不在选报价，而在外部系统可能比我们慢。问题落在模块 gsb/batch54-go-app-fulfill-06 的 fulfill_carrier_booking.go，包名 task，类型 FulfillCarrierBooking，负责以请求键做外部对账，并把面单签发收在已确认订舱之后。关键方法签名保持如下：

NewFulfillCarrierBooking(cfg BookingConfig) *FulfillCarrierBooking
Config() BookingConfig
SetNow(now time.Time)
CollectQuotes(unitID string, quotes []Quote) (QuoteSet, error)
SelectQuote(unitID, quoteID string) (QuoteSet, error)
SubmitBooking(unitID string, reply CarrierReply) (Booking, error)
Reconcile(unitID, requestKey string, reply CarrierReply) (Booking, error)
IssueLabel(unitID string) (Label, error)
CancelBooking(unitID, reason string) (Booking, error)
Rebook(unitID, quoteID string, reply CarrierReply) (Booking, error)
GetBooking(unitID string) (Booking, bool)
Orphans(unitID string) []OrphanConfirmation

需要修好的行为：
1. 收集报价校验单元标识、报价标识、承运商、时效、价格与失效时刻：单元空白返回 ErrInvalidUnitID，报价为空返回 ErrNoQuotes，字段非法返回 ErrInvalidQuote，报价已过期返回 ErrQuoteExpired，重复报价标识返回 ErrQuoteExists，数量超限返回 ErrQuoteLimit；报价集按报价标识升序保存。
2. 选定报价要求先有报价集，缺失返回 ErrQuoteSetMissing；报价不存在返回 ErrQuoteNotFound，已过期返回 ErrQuoteExpired；选定只记选择结果，不提交订舱。
3. 模块不做自动择优：两个承运商共用同一中转线路时，时效与价格取舍由选定动作决定，提交只按选中报价走。
4. 提交订舱要求已选定报价，否则返回 ErrQuoteNotSelected；首次提交生成唯一请求键，答复已接收且确认号非空进入已确认，明确拒绝进入已拒绝，无答复进入待对账。
5. 重复提交返回同一请求键与状态，不新增订舱、不生成第二个确认号；后续超时答复不得把已确认订舱降回待对账。
6. 待对账只由对账动作带承运商最终答复收敛：确认转已确认并写确认号，拒绝转已拒绝；本地超时不判失败。
7. 请求键与当前订舱不一致时返回 ErrStaleRequestKey，只登记一条孤证，不改变当前订舱；孤证可按单元查询。
8. 面单只对已确认订舱签发，待对账、已拒绝与已取消一律返回 ErrBookingNotConfirmed；重复签发返回同一面单。
9. 取消订舱必须带原因，空白返回 ErrInvalidReason；取消后不可回到确认，已取消订舱不得签发面单。
10. 改约先作废旧订舱再提交新请求键，新旧键必须不同；旧键之后到达的确认只记孤证，不复活旧订舱、不覆盖新订舱。
11. 待对账期间又选定另一份报价时，当前请求键与订舱记录不被改写，也不多出第二条订舱。
12. 面单签发后承运商取消订舱时，按取消处理当前订舱，重新订舱必须走新请求键，不得沿用旧键重开。硬性约束：同一单元同一时刻只有一个未作废请求键，提交、对账、出单、取消与改约同临界区原子完成，同一单元的并发操作只能有一个结果；请求键幂等，重复提交返回同一对账状态；待对账不得按本地超时判失败，已确认订舱才允许出单；改约必须先作废旧订舱，旧键迟到的确认只进孤证。

## 运行方式

```bash
go test ./...
```
