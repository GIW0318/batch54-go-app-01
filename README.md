# batch54-go-app-commerce-07 / commerce_invoice_credit

模块路径：`gsb/batch54-go-app-commerce-07`
包名：`task`
实现文件：`commerce_invoice_credit.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-07` 导入实现）

## 题面

月结最后一天，财务把对账底稿摊在桌上：一张结算单下挂着两个蓝票号，金额却只收到一笔款；另一张发票的金额被月中的补丁悄悄改过，纸质票面与系统数字对不上；还有一张红字票冲的金额比原票剩余额还多，账上出现负数应收。复核同事把重开、作废、红冲三条路径混着用，越理越乱。问题落在模块 gsb/batch54-go-app-commerce-07 的 commerce_invoice_credit.go，包名 task，类型 CommerceInvoiceCredit，负责结算单的蓝票开具、红字冲减与不可变单据链维护。关键方法签名保持如下：

NewCommerceInvoiceCredit(cfg InvoiceConfig) *CommerceInvoiceCredit
Config() InvoiceConfig
SetNow(now time.Time)
CreateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error)
UpdateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error)
ValidateDraft(settlementID string) (InvoiceDraft, error)
IssueInvoice(settlementID string) (Invoice, error)
AmendInvoice(number, title string, amountCents int64) (Invoice, error)
InvoiceByNumber(number string) (Invoice, bool)
InvoiceBySettlement(settlementID string) (Invoice, bool)
VoidDraft(settlementID string) (InvoiceDraft, error)
CreateCredit(invoiceNumber string, amountCents int64) (CreditNote, error)
ValidateCredit(creditNumber string) (CreditNote, error)
IssueCredit(creditNumber string) (CreditNote, error)
CreditChain(invoiceNumber string) (CreditChain, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 草稿校验：空白结算单返回 ErrInvalidSettlement，空白抬头返回 ErrInvalidTitle，金额非正返回 ErrInvalidAmount；同一结算单已有未作废草稿时再建返回 ErrDraftExists。
2. 草稿只在开具前可改：UpdateDraft 只接受草稿态，进入已校验后改动返回 ErrDraftState；ValidateDraft 只接受草稿态，重复校验返回 ErrDraftState。
3. 开具只接受已校验草稿，未校验返回 ErrDraftState；开具时一次性分配前缀加四位序号，编号单调唯一且不得复用，格式由配置前缀决定，缺省时使用默认前缀。
4. 已开票不可原地修改：抬头与金额在开具时冻结，AmendInvoice 返回 ErrInvoiceImmutable 且原票不变；按编号和按结算单查询必须返回同一张票。
5. 同一结算单只允许一张有效蓝票；蓝票开具成功后再次提交草稿必须拒绝，不能开出第二张。
6. 红字必须引用已开蓝票：未知编号返回 ErrInvoiceNotFound，金额非正返回 ErrInvalidAmount，超过剩余可冲额返回 ErrCreditExceedsRemaining。
7. 红字校验按当时剩余额复核：草稿建立后剩余额被其他红字占用时，校验或开具返回 ErrCreditExceedsRemaining，不得超冲。
8. 红字开具后累计冲减重算：未冲完的原票转为部分冲减，冲减到零转为全额冲减；全额冲减后再申请红字返回 ErrInvoiceFullyCredited。
9. 作废只限未开具草稿：已校验草稿可作废并允许重新建草稿；已开票结算单调用作废返回 ErrAlreadyIssued，已开票只能红冲。
10. 编号水位只增不减：开具失败、草稿作废都不得回退已分配编号；编号分配成功但票据写入失败时，该编号作废留痕而不是静默重用。
11. 冲减链返回原票、已开红字与剩余可冲额，红字按编号升序排列，每条红字保留引用关系与开具时刻；快照保存草稿、蓝票、红字与编号水位，恢复后链与水位一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有账本。硬性约束：开具与编号分配必须原子完成，编号单调唯一且不因失败回退；红字累计冲减不得超过原票金额，同一结算单只允许一张有效蓝票；开具、冲减、作废与快照写入在同一临界区完成，导出不得看到只写了一半的红字链；单结算单金额、红字金额与编号水位都是硬边界，超出必须拒绝。月结同事要能凭一条冲减链复算任一张票的余额。

## 运行方式

```bash
go test ./...
```
