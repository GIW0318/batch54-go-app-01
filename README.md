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

## 逐行资格表：三层结论 × 水位版本

模块只回答“能不能取消”，不负责取消动作，也没有退款、审批或关单接口。行级结论绑定订单当前交接水位版本：同一订单同一水位只保留一个判定版本，重复评估返回原结果；水位前进后旧判定立即置为 `invalidated` 并保留供审计，显式失效置为 `expired`，失效后再次评估生成新版本。

| 行级状态 / 场景 | 判定条件 | 行结论（三层之一） | 与水位版本的对应关系 |
| --- | --- | --- | --- |
| 未交接 `not_handed` | 当前时刻 − 支付时刻 `PaidAt` ≤ `InterceptWindow`（未过窗） | 可取消 `cancellable` | 绑定订单当前水位 `Watermark`；同水位重复 `EvaluateOrder` 返回同一 `VerdictVersion` 与同一 `CreatedAt` |
| 未交接 `not_handed` | 当前时刻 − `PaidAt` > `InterceptWindow`（已过拦截窗） | 需拦截 `intercept` | 同上；水位前进时旧版本随旧判定一起失效，下次读取按新水位重算 |
| 已交接未揽收 `handed_not_picked` | 交接已发生，不再适用支付时效窗 | 需拦截 `intercept` | `OrderLine.Watermark` 记录该行最近一次交接更新时的订单水位；结论按订单水位聚合 |
| 已揽收 `picked` | 包裹已被承运商揽收 | 需退货 `return` | 同口径，不因承运商不同而改变结论 |
| 已签收 `delivered` | 包裹已签收 | 需退货 `return` | 同口径 |
| 整单 `EvaluateOrder` | 逐行计算后汇总 `Cancellable / Intercept / Return` 三类数量 | 仅当 `Cancellable == 行数`（且拦截、退货为 0）时 `WholeCancellable=true`；只有一行可取消不得推导整单可取消或关单 | 一个订单水位对应一个当前判定版本；历史按版本从旧到新保留，超过 `MaxVerdictHistory` 淘汰最旧；`invalidated`/`expired` 版本只供审计，不参与后续动作 |
| 备注①：水位边界读取 | `AdvanceWatermark` 的“水位前进 + 旧判定失效”与 `EvaluateOrder` 的“计算 + 版本落账”、`ExpireVerdict` 的失效在同一互斥临界区完成 | 判定与水位推进并发时，边界读取只能得到旧水位的完整判定或新水位的完整判定，不会读到半更新版本；返回的 `Lines` 始终是完整行集副本 | `seq` 必须严格大于当前水位，等于或小于当前值返回 `ErrWatermarkBackwards`；`GetVerdict` 返回最新一条记录（含 `invalidated`/`expired` 状态） |
| 备注②：跨承运商水位口径 | 同一订单下不同 `carrierID` 的行（如 carrier-A、carrier-B）共用订单级水位 seq | 跨承运商行一律按订单水位统一计算三层结论，不按各承运商自有水位分别判定 | 行上的 `OrderLine.Watermark` 只是该行交接反馈落账时的订单水位快照；版本绑定与整单汇总一律以订单 `Watermark` / `VerdictVersion` 为准 |

## 实现约束对照

- 所有公开方法经同一把 `sync.Mutex` 串行化；返回的结构体与 `Lines` 切片均为深拷贝，调用方修改返回值不会污染台账。
- 单行窗口锚定订单支付时刻 `PaidAt`（`RegisterOrder` 时按注入时钟 `SetNow` 记录），窗口边界按“未超过窗长即可取消”处理。
- 行数硬上限 `MaxLinesPerOrder`、判定历史硬上限 `MaxVerdictHistory` 均为配置值；超限分别返回 `ErrLineLimit` 与淘汰最旧历史。
- `Snapshot` 在锁内把订单、行状态、水位、判定历史与失效原因（`retire_reason`：`watermark_advanced` / `explicit_expire`）复制为纯 DTO 后序列化，不会看到半更新订单。
- `Restore` 先完整解析并校验载荷（魔数、版本、枚举、唯一性、计数一致性），再在锁内整体替换台账；损坏载荷返回 `ErrBadSnapshot` 且不清空现有数据，恢复要么全成要么全不成。
