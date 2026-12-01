# batch54-go-app-commerce-08 / commerce_giftcard_transfer

模块路径：`gsb/batch54-go-app-commerce-08`
包名：`task`
实现文件：`commerce_giftcard_transfer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-08` 导入实现）

## 题面

门店收银台前，顾客把一叠礼品卡摊开要求并成一张：两张旧卡余额加进去后，卡面总额对了，第二天两张旧卡还能继续花；另一位顾客拿转让凭据来兑换，凭据被第二个手机号又兑了一次；还有一张一百元卡拆出三十元子卡后，母子合计成了一百三十元。问题落在模块 gsb/batch54-go-app-commerce-08 的 commerce_giftcard_transfer.go，包名 task，类型 CommerceGiftcardTransfer，负责多卡合并、拆分与转让凭据。关键方法签名保持如下：

NewCommerceGiftcardTransfer(cfg GiftcardConfig) *CommerceGiftcardTransfer
Config() GiftcardConfig
SetNow(now time.Time)
IssueCard(issue CardIssue) (GiftCard, error)
ActivateCard(cardID string) (GiftCard, error)
Balance(cardID string) (int64, error)
ConsumeCard(cardID, holder string, amount int64) (GiftCard, error)
MergeCards(mergeID, targetID string, sourceIDs []string) (MergeResult, error)
SplitCard(cardID, childID string, amount int64) (SplitResult, error)
CreateTransfer(cardID, toHolder string, expiresAt time.Time) (TransferCredential, error)
RedeemTransfer(credentialID string) (TransferResult, error)
CancelTransfer(credentialID string) (TransferCredential, error)
Ledger(cardID string) []LedgerEntry
ExportState() ([]byte, error)
RestoreState(data []byte) error

需要修好的行为：
1. 发卡校验卡号、持有人与金额，金额为负或超过单卡余额上限返回 ErrInvalidAmount，重复卡号 ErrCardExists，卡数到顶 ErrCardLimit；新卡为已发行。
2. 激活只作用于已发行卡，重复激活 ErrStateConflict；余额查询返回当前余额，已合并或已转让的卡余额为零且不可消费。
3. 消费要求持卡人一致、卡已激活、未锁定、余额足够；持卡人不符 ErrHolderMismatch，余额不足 ErrInsufficientBalance，非激活 ErrCardNotActive，锁定 ErrCardLocked。
4. 合并按合并编号幂等：同一编号、目标与来源集合重复提交只回原回执，不再入账；同一编号换了目标或来源集合返回 ErrMergeConflict。
5. 合并先校验目标与全部来源：目标在用未锁定，来源互不相同、全部在用未过期；任一来源无效整次合并失败，返回 ErrInvalidSource，来源与目标余额都不变。
6. 标记来源、来源清零、目标入账、写回执在同一事务：先标记来源再入账；入账失败如目标余额上限不足，恢复全部来源状态余额，目标不变，回执记失败与原因，返回 ErrMergeFailed。
7. 入账成功后来源卡为已合并、余额为零且不可再消费，回执为已应用并记总额；重复同一编号不产生第二条回执，也不二次扣减来源。
8. 拆分只作用于在用未锁定的卡，金额须大于零且小于原余额；生成子卡并扣减母卡，母子余额之和等于原余额，子卡消费不影响母卡。
9. 子卡标识不能已存在，未知母卡返回 ErrCardNotFound，金额非法返回 ErrInvalidAmount，子卡标识重复返回 ErrCardExists，失败时母卡余额不变。
10. 创建转让凭据要求卡在用未锁定，签发后原卡锁定不可消费；同一卡已有开放凭据返回 ErrTransferExists；凭据记录原持有人、目标持有人与到期。
11. 凭据只能兑换一次：余额转到新持有人名下的新卡，原卡转已转让且余额为零，凭据转已兑换；再次兑换返回 ErrTransferClosed；取消后原卡解锁可消费；到期兑换返回 ErrTransferExpired，原卡解锁但凭据不能再兑换。
12. 导出恢复包含卡、凭据、回执与流水；恢复后余额、状态与回执一致；载荷损坏返回 ErrBadStatePayload 且不破坏现有卡与余额。硬性约束：合并的来源标记、目标入账与回执写入必须原子，任何一步失败都把全部来源恢复原状，不能留下源卡已合并而余额没到账的半成品；同一合并编号只有一条回执，成功与失败都带状态和原因；转让凭据签发后原卡锁定到兑换、取消或到期，凭据本身只能成功兑换一次；合并、拆分与转让总额严格守恒；卡、凭据、回执与流水重启后不得回退，恢复失败不破坏现有余额。交付时请附一张总额核对表：发卡、合并、拆分、转让、消费五个动作前后，每张卡与凭据的余额都要对上，失败回执也要给出当时余额。

## 运行方式

```bash
go test ./...
```
