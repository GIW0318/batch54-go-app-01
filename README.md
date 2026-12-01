# batch54-go-app-commerce-01 / commerce_cart_merge

模块路径：`gsb/batch54-go-app-commerce-01`
包名：`task`
实现文件：`commerce_cart_merge.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-01` 导入实现）

## 题面

登录之后购物车忽然多出三件同款：匿名车和账号车里的同一 SKU 没有并成一行，结算页按两行各算一次运费；客服让用户再登录一次，匿名车被合并第二遍，数量直接翻倍；另一些用户发现下架商品被悄悄抹掉，既不在车里也不在待处理清单，只能来投诉少东西。问题落在模块 gsb/batch54-go-app-commerce-01 的 commerce_cart_merge.go，包名 task，类型 CommerceCartMerge，负责创建购物车、维护行项快照、合并匿名车与账号车并保留待处理行。关键方法签名保持如下：

NewCommerceCartMerge(cfg CartConfig) *CommerceCartMerge
Config() CartConfig
CreateCart(cartID, owner string) (Cart, error)
PutLine(cartID, sku string, quantity int, price PriceSnapshot) (Cart, error)
MarkLineInvalid(cartID, sku, priceVersion string) (Cart, error)
RemoveLine(cartID, sku, priceVersion string) (Cart, error)
Cart(cartID string) (Cart, bool)
MergeAnonymous(anonymousCartID, accountCartID string) (MergeResult, error)
MergeResultFor(anonymousCartID, accountCartID string) (MergeResult, bool)
PendingLines(accountCartID string) ([]PendingLine, error)
ConfirmPending(accountCartID, sku, priceVersion string, quantity int) (Cart, error)
Stats(cartID string) (CartStats, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建购物车校验标识与归属，空白标识返回 ErrInvalidCartID，重复标识返回 ErrCartExists，归属只接受匿名与账号两种，其他值返回 ErrInvalidOwner。
2. 写入行项要求购物车可编辑，SKU 为空返回 ErrInvalidLine，数量不在 1 到单行上限之间返回 ErrInvalidQuantity，价格快照非法返回 ErrInvalidPrice；同一 SKU 加同一价格版本视为一行并覆盖数量，不同价格版本各自成行。
3. 每车行数达到上限时新增行返回 ErrLineCap，覆盖已有行不占新行位；下架标记与移除只作用于指定行，未知行返回 ErrLineNotFound。
4. 读取购物车与读取行项都返回快照副本，调用方改动返回值不得影响内部状态；行项按写入顺序返回，价格快照原样保留。
5. 合并以 SKU 加价格版本为归并键，同键数量相加，不同价格版本保留为两条来源行；合并后行数与总金额按结果重算。
6. 同一匿名车对同一账号的合并幂等：第二次合并不改动任何行项，返回首次结果并标记重复合并。
7. 匿名车中的失效行按原快照转入待处理清单，原因记为失效行，数量与价格不得按当前价重算；账号车原有失效行同样转入待处理。
8. 账号车行数已满时，匿名车新增 SKU 整行转入待处理并记行数上限；待处理行可在容量允许时确认进入正式行，数量不超过余量。
9. 待处理清单长度有硬顶，合并前先核算，超限返回 ErrPendingLimit 且不产生任何改动：匿名车保持原状态、账号车行项不变、不写入合并结果。
10. 匿名车与账号车数量之和超过单行上限时，正式行保留到上限，超出部分转入待处理并记数量上限，不拒绝整次合并，也不丢用户商品。
11. 合并在开始时固定两份购物车快照，合并过程中对匿名车的修改不影响本次结果，另起一轮；合并期间同一匿名车的并发合并只产生一个非重复结果。
12. 统计给出正式行数、待处理行数、总数量与总金额；导出保存购物车、待处理清单与合并结果，恢复后重复合并仍返回原结果，载荷损坏返回 ErrBadSnapshot。硬性约束：合并必须原子，读侧只能看到合并前或合并后的完整购物车；价格快照不可变，合并不得用当前价覆盖历史价；同一匿名车对同一账号的合并幂等，重复调用不得累加数量；每车行数、单行数量与待处理行数都是硬上限。交出合并前后的两份行项快照与待处理清单，结果要能按入参快照复算；重复合并与并发合并各用脚本复跑确认。

## 运行方式

```bash
cd batch54-go-app-commerce-01
go test ./...
```

只使用 Go 标准库，`go build ./...`、`go vet ./...`、`gofmt -l .` 均须干净。
