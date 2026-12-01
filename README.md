# batch54-go-app-commerce-10

模块路径：gsb/batch54-go-app-commerce-10
包名：task
源文件：commerce_preorder_deposit.go
测试文件：tests/test_commerce_preorder_deposit_test.go
核心类型：CommercePreorderDeposit

## 题面

预售尾款日客服队列从早九点排到中午：一位客户说尾款窗口刚过一分钟，定金就被记成没收，银行回单却显示扣款成功；另一位客户取消预售三天后，定金既没退也没没收，订单页停在待付；还有一位客户付完尾款，页面显示已支付，正式订单却没生成。三张工单落在同一账：定金、尾款、取消与逾期没有在同一提交点结算。问题落在模块 gsb/batch54-go-app-commerce-10 的 commerce_preorder_deposit.go，包名 task，类型 CommercePreorderDeposit。关键方法签名保持如下：

NewCommercePreorderDeposit(cfg PreorderConfig) *CommercePreorderDeposit
Config() PreorderConfig
SetNow(now time.Time)
CreatePreorder(spec PreorderSpec) (Preorder, error)
PayDeposit(preorderID string, amount int64) (Preorder, error)
BalanceDue(preorderID string) (int64, error)
PayBalance(preorderID string, amount int64) (BalanceSettlement, error)
CancelPreorder(preorderID, reason string) (Preorder, error)
SettleOverdue(preorderID string) (Preorder, error)
DepositDisposition(preorderID string) (string, error)
ForfeitDeposit(preorderID string) (Preorder, error)
RefundDeposit(preorderID string) (Preorder, error)
ConvertToOrder(preorderID string) (FormalOrder, error)
PreorderState(preorderID string) (Preorder, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建预售单校验标识、用户与金额，空白或金额非正返回 ErrInvalidPreorder，重复标识返回 ErrPreorderExists；新单待付定金，处置为空；每用户单数到顶返回 ErrUserPreorderLimit。预售单不存在一律返回 ErrPreorderNotFound。
2. 支付定金只作用于待付，金额须等于应收，否则返回 ErrAmountMismatch 且状态不变；成功进入尾款待付，记录支付时刻，截止为支付时刻加固定窗口。
3. 查询应付尾款只在尾款待付时返回金额，其他状态返回 ErrBalanceNotDue；尾款与定金互相独立，不得抵扣。
4. 支付尾款要求待付、当前早于截止且金额等于应收；窗口已过返回 ErrWindowClosed，状态与订单不变。
5. 金额不符计入重试次数，未到硬顶返回 ErrAmountMismatch，到顶返回 ErrBalanceRetryLimit；到顶后即使金额正确也不再受理，预售单记下重试次数并保持尾款待付直到逾期结算。
6. 尾款与建单在同一提交点完成：预售单进入已支付，支付时刻、定金处置记为已抵扣且金额为定金金额、订单标识同时写入；订单金额取尾款金额；重复支付返回 ErrStateConflict，不生成第二张订单。
7. 取消只作用于尾款待付且窗口未结束的单，成功进入已取消并记录时刻；窗口后取消返回 ErrWindowClosed，必须走逾期结算。
8. 退还只作用于已取消未处置的单，成功记为已退还并记录金额与时刻；重复退还或其他状态返回 ErrDispositionDone 或错误状态，已支付单不进入退还。已退还后的迟到尾款必须拒绝，不得再次扣款或改回已支付。
9. 逾期结算只作用于待付且已到截止，成功置为已没收、处置记为已没收；未到截止返回 ErrWindowOpen，已结算或取消返回 ErrStateConflict。尾款提交早于结算判定的按已支付处理，结算不得再没收。
10. 没收可由待付或已取消未处置单发起，只写一次处置；已支付单不能没收并返回 ErrStateConflict，已处置单再次没收返回 ErrDispositionDone。
11. 转正式订单只在已支付时返回现有订单，重复调用返回同一张；尾款未付返回 ErrOrderNotReady，已取消或已没收返回 ErrStateConflict。
12. 快照保存预售单、订单与处置；恢复后状态、金额、时刻与订单标识一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。同一预售单两路并发支付尾款只能一路成功，另一路不得扣款也不得建单。硬性约束：定金、尾款、取消、逾期结算与处置同在一临界区完成，尾款成功与建单不可分开提交；导出不得看到已扣款未建单状态，恢复要么全成要么全不成；每用户单数、重试次数与尾款窗口都是硬上限，超限必须拒绝。交付按日切前后对账样例复核：尾款成功必须出现订单，逾期没收只能有一条处置记录；把取消与退还顺序写成说明。

## 运行方式

在本题目录下执行：

```bash
cd /mnt/d/CC-领域专项/工作区/batch54-go-app/batch54-go-app-commerce-10
go test ./... -count=1
```

go build ./... 与 go vet ./... 可用于检查编译与静态问题。
