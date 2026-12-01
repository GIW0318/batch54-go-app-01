# batch54-go-app-fulfill-04

- 模块路径：`gsb/batch54-go-app-fulfill-04`
- 源文件：`fulfill_cancel_eligibility.go`
- 包名：`task`
- 类型：`FulfillCancelEligibility`

## 题面

运营把它叫逐行资格表：表头一行写着订单号与交接水位版本，下面三行分别列未交接、已交接未揽收、已签收，右边对应可取消、需拦截、需退货三种结论。这张表在上周的大促后被反复质疑：已经交给承运商的一行仍被判成可取消，客服直接点了退款；三行里只有一行可取消，整单却被当成可取消关闭；同一个订单两次取消请求落在不同水位版本上，生成两份互相矛盾的资格结果。问题落在模块 gsb/batch54-go-app-fulfill-04 的 fulfill_cancel_eligibility.go，包名 task，类型 FulfillCancelEligibility。这个模块只回答能不能取消，不负责怎么取消，也没有退款、审批或关单接口。关键方法签名保持如下：

NewFulfillCancelEligibility(cfg EligibilityConfig) *FulfillCancelEligibility
Config() EligibilityConfig
SetNow(now time.Time)
RegisterOrder(orderID string) (OrderRecord, error)
GetOrder(orderID string) (OrderRecord, bool)
RegisterLine(orderID, lineID, carrierID string) (OrderLine, error)
UpdateHandover(orderID, lineID, status string, at time.Time) (OrderLine, error)
AdvanceWatermark(orderID string, seq int) (Watermark, error)
EvaluateLine(orderID, lineID string) (LineVerdict, error)
EvaluateOrder(orderID string) (OrderVerdict, error)
GetVerdict(orderID string) (OrderVerdict, bool)
ExpireVerdict(orderID string) (OrderVerdict, error)
ListLines(orderID string) []OrderLine
VerdictHistory(orderID string) []OrderVerdict
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记订单校验标识，空白返回 ErrInvalidOrderID，重复返回 ErrOrderExists；新订单水位为零、无行、无判定，并记录支付时刻。
2. 登记订单行校验行标识与承运商，空白行返回 ErrInvalidLineID，空白承运商返回 ErrInvalidCarrierID，重复行返回 ErrLineExists；行默认未交接，水位取订单当前水位，订单行数随之增加。
3. 交接状态只接受未交接、已交接未揽收、已揽收、已签收四种，其他值返回 ErrInvalidHandoverStatus；更新记录交接时刻与当前水位，未知订单或行分别返回 ErrOrderNotFound 与 ErrLineNotFound；跨承运商行按订单水位统一计算。
4. 单行判定读交接水位与拦截时效窗：未交接且未过窗为可取消；未交接但已过窗、已交接未揽收为需拦截；已揽收与已签收为需退货。
5. 整单判定逐行计算，分别汇总可取消、需拦截、需退货三类数量，只有全部行可取消时整单才可取消；部分行可取消不得推导整单关闭。
6. 判定结果绑定当前水位版本，同一订单同一水位只保留一个判定，重复评估返回原结果，不生成第二个版本；水位边界并发读取只返回一个完整版本。
7. 水位只能前进，传入值不大于当前值返回 ErrWatermarkBackwards；前进时旧判定立即失效并保留供审计，下一次读取必须按新水位重算。
8. 失效判定不可用于后续动作，查询返回失效状态；显式失效没有当前判定时返回 ErrNoVerdict，失效后再次评估生成新版本。
9. 判定不写退款、不关单、不改行状态与订单水位；评估前后必须一致。
10. 判定历史按版本从旧到新保留，超出上限淘汰最旧；已失效与已过期版本只供审计，不参与后续动作。
11. 订单行数超过配置上限返回 ErrLineLimit，未知订单返回 ErrOrderNotFound，空订单评估返回 ErrNoLines。
12. 导出保存订单、行状态、水位、判定历史与失效原因；恢复后当前水位、行状态与判定版本保持一致，载荷损坏返回 ErrBadSnapshot 且不清空数据。硬性约束：水位前进、判定生成与失效在同一临界区完成，判定与水位推进并发时只能得到旧水位完整判定或新水位完整判定；导出不得看到半更新的订单，恢复要么全成要么全不成；单订单行数与判定历史条数都是硬上限。最后把三层结论与水位版本的对应关系画成一张行级表附在说明里。水位边界读取与跨承运商水位口径，用同一张表补两行备注。

## 运行方式

在本目录执行：

```bash
go test ./...
```
