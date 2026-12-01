# batch54-go-app-commerce-04 / commerce_promotion_stack

模块路径：`gsb/batch54-go-app-commerce-04`
包名：`task`
实现文件：`commerce_promotion_stack.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-04` 导入实现）

## 题面

月度稽核在优惠核销底稿上圈出一张订单：同一笔结算里，两张属于同一互斥组的券都记了核销，优惠总额比订单金额还高；翻到下一页，一个只剩一份额度的活动被两笔相邻订单同时用掉，余额记成了负数；再往后，部分退款之后剩余两行的优惠额与订单行金额对不上，底稿合计差了七分钱。问题落在模块 gsb/batch54-go-app-commerce-04 的 commerce_promotion_stack.go，包名 task，类型 CommercePromotionStack，负责活动登记、互斥求值、组合应用、额度消耗与退款后的行级重摊。关键方法签名保持如下：

NewCommercePromotionStack(cfg PromotionConfig) *CommercePromotionStack
Config() PromotionConfig
SetNow(now time.Time)
RegisterCampaign(spec CampaignSpec) error
CampaignBalance(campaignID string) (CampaignBalance, error)
EligibleCampaigns(order Order) ([]string, error)
EvaluateOrder(order Order) (PromotionPlan, error)
ApplyPlan(orderID, planID string) (AppliedPromotion, error)
RefundOrder(orderID string, req RefundRequest) (RefundResult, error)
OrderState(orderID string) (AppliedPromotion, bool)
LineAllocations(orderID string) ([]LineAllocation, error)
ExportState() ([]byte, error)
RestoreState(data []byte) error

需要修好的行为：
1. 登记活动时标识或互斥组为空白分别返回 ErrInvalidCampaign 与 ErrInvalidGroup，优惠额或额度不为正分别返回 ErrInvalidDiscount 与 ErrInvalidQuota，同一标识重复登记返回 ErrCampaignExists。
2. 可用活动只包含满足起用金额且剩余额度为正的活动，结果按标识升序；活动余额返回已用、总额度与剩余，剩余非负；未应用订单的状态查询不存在，分摊查询返回 ErrOrderNotFound。
3. 订单标识为空白返回 ErrInvalidOrder，订单没有行返回 ErrEmptyOrder，任一行金额不为正返回 ErrInvalidLine；求值只用订单行金额，不改动任何额度。
4. 互斥组内最多选一张，取优惠额最大者；优惠额相同时取优先级更高者，仍相同时取标识更小者，选择不依赖登记顺序。
5. 叠加层数受配置上限约束，入选活动按优惠额降序、优先级降序、标识升序排列后取前若干张；优惠总额不超过订单小计。
6. 优惠按行金额比例分摊，先取整数分，余下的分按小数部分降序补，尾差相同时给标识更小的行；各行分摊之和严格等于优惠总额。
7. 应用时对入选活动的额度一次性原子消耗，任一活动额度不足返回 ErrQuotaExhausted 且一张都不扣；计划不存在或订单与计划不匹配返回 ErrPlanNotFound。
8. 同一订单号重复应用同一计划返回首次结果，不再消耗额度；换成另一份计划返回 ErrOrderApplied；并发两单争抢最后一份额度时只能有一单成功。
9. 计划在求值时确定，应用阶段只校验额度与订单状态；求值之后额度被别的订单用完，本单应用返回 ErrQuotaExhausted。
10. 退款时订单未应用返回 ErrOrderNotFound，退款清单为空返回 ErrNothingRefunded，行标识不存在返回 ErrLineNotFound，重复退款同一行返回 ErrLineAlreadyRefunded。
11. 部分退款后对剩余行重新判断活动是否仍满足起用金额并重算优惠，再按最大余数重摊，已退行不再出现在分摊里，剩余行按标识升序返回；全部退完时订单转为已冲正，优惠归零并把额度退回。
12. 导出保存活动、余额、计划与已应用订单，恢复后重复应用仍不重复扣额度；载荷损坏返回 ErrBadState，当前内容保持不变。硬性约束：应用、退款与额度消耗在同一临界区完成，同一订单号只消耗一次，额度永不为负；导出不得看到半应用订单，恢复要么全成要么全不成；叠加层数与活动额度都是硬上限。

## 运行方式

```bash
go test ./...
```
