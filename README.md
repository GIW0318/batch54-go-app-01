# batch54-go-app-commerce-02

模块路径 `gsb/batch54-go-app-commerce-02`，包名 `task`，核心文件 `commerce_chargeback_evidence.go`，类型 `CommerceChargebackEvidence`。

## 题面

<!-- prompt:start -->
周一上午，支付运营把七笔拒付通知导进对账表，当天就对不上：其中一笔按通知编号已经立过案，系统又建了第二宗；另一笔在举证截止后补了一份物流签收，案件被改判胜诉；还有一宗的两份证据写着同一摘要，点开却发现来源被换过，审计无法复现当时的材料。财务当天只能把这七笔全部挂起，等举证材料重新整理。问题落在模块 gsb/batch54-go-app-commerce-02 的 commerce_chargeback_evidence.go，包名 task，类型 CommerceChargebackEvidence，负责拒付案件的立案、证据条目、封存与裁决。关键方法签名如下：

NewCommerceChargebackEvidence(cfg ChargebackConfig) *CommerceChargebackEvidence
Config() ChargebackConfig
RegisterTransaction(txnID string, amountCents int64) error
OpenCase(noticeID, txnID string, amountCents int64, deadline time.Time) (ChargebackCase, error)
Case(noticeID string) (ChargebackCase, bool)
SubmitEvidence(noticeID, entryID, source, digest string, at time.Time) (EvidenceEntry, error)
Evidence(noticeID string) ([]EvidenceEntry, error)
Seal(noticeID string, at time.Time) (EvidenceBundle, error)
Decide(noticeID, verdict string, at time.Time) (ChargebackCase, error)
DeadlineStatus(noticeID string, now time.Time) (string, error)
SettleOverdue(now time.Time) ([]ChargebackCase, error)
PendingCases(now time.Time) []ChargebackCase
DeclaredAmount(txnID string) int64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记交易校验标识与金额：空标识返回 ErrInvalidTxn，金额非正返回 ErrInvalidAmount，重复登记返回 ErrTxnExists；登记后申报总额为零。
2. 立案校验通知编号、交易是否存在、申报金额、截止时刻与案件上限：空编号、未知交易、非正金额、截止不晚于立案时刻、单案金额超过交易额分别返回 ErrInvalidNotice、ErrTxnNotFound、ErrInvalidAmount、ErrInvalidDeadline、ErrAmountExceeded，超上限返回 ErrCaseLimit；申报金额以分为单位，同一交易可以有多宗不同通知的拒付。
3. 同一通知编号只立案一次，重复返回 ErrCaseExists；新案状态为 opened，证据数为零，立案时刻取服务端时钟。
4. 提交证据要求案件处于 opened 或 collecting，条目带来源、摘要与接收时刻；空条目、空来源、空摘要返回 ErrInvalidEvidence，条目重复返回 ErrEvidenceExists，条数超上限返回 ErrEvidenceLimit；首次提交把案件推进到 collecting；接收时刻用于封存时排序，晚到的条目不会插到前面。
5. 证据列表按接收顺序返回，调用方改动返回的切片不得影响已冻结的条目。
6. 封存要求至少一条证据，否则返回 ErrNoEvidence；封存成功给出证据包摘要与封存时刻，案件进入 sealed；重复封存返回 ErrCaseSealed；封存会冻结当前全部条目，之后新增的条目不属于本证据包。
7. 截止之后提交证据或封存一律返回 ErrDeadlinePassed，案件状态保持不变；封存成功同样受截止约束，先到者生效；封存后的任何提交返回 ErrCaseSealed。
8. 裁决只接受 won 与 lost，其余返回 ErrInvalidVerdict；未封存就裁决返回 ErrNotSealed；终态案件再次裁决返回 ErrCaseDecided，状态不得回退；裁决结果要落到案件上，供对账与审计按通知编号回查。
9. 逾期结算把截止已过且未封存的案件自动判负为 auto_lost，返回按通知编号排序的列表；已判负案件不能再封存或裁决，也不再等待人工裁决或补交材料；截止状态区分 collecting、expired、sealed、decided 与 auto_lost。
10. 待举证列表只含 opened 与 collecting，按截止时刻升序；申报总额按交易汇总所有案件金额。
11. 导出与恢复保留交易、案件、证据与摘要，损坏数据返回 ErrBadSnapshot 且不破坏现有案件；恢复后未封存案件仍可继续举证，已封存的保持冻结。硬约束：同一通知编号只立案一次；证据条目一经封存不可增删改；截止判定按服务端时钟，封存与逾期结算原子择一，不会既封存又判负；案件数、证据条数都是硬上限。
<!-- prompt:end -->

## 运行方式

在包目录执行：

```
go test ./...
```

模块声明见 `go.mod`，测试位于 `tests/test_commerce_chargeback_evidence_test.go`。
