# batch54-go-app-commerce-06 / commerce_refund_approval

模块路径：`gsb/batch54-go-app-commerce-06`
包名：`task`
实现文件：`commerce_refund_approval.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-commerce-06` 导入实现）

## 题面

客服转来的三张工单都围着同一笔支付：客户说退款审批通过后额度就不见了，另一张说渠道早就退了钱，系统里却还显示处理中；第三张更奇怪，申请被驳回后，订单后来新付的一笔钱也被算进了旧申请的额度。财务把记录叠在一起，发现退款金额始终没有只从可退余额这一本数上扣。问题落在模块 gsb/batch54-go-app-commerce-06 的 commerce_refund_approval.go，包名 task，类型 CommerceRefundApproval，负责退款申请的逐级审批、余额占用与渠道执行。关键方法签名保持如下：

NewCommerceRefundApproval(cfg RefundConfig) *CommerceRefundApproval
Config() RefundConfig
SetNow(now time.Time)
RegisterPayment(paymentID string, amount int64) (Payment, error)
SubmitRefund(spec RefundSpec) (RefundRequest, error)
Approve(requestID, approver string) (RefundRequest, error)
Reject(requestID, approver, reason string) (RefundRequest, error)
RefundableBalance(paymentID string) (int64, error)
ExecuteRefund(requestID string) (RefundRequest, error)
QueryChannel(requestID string) (ChannelResult, error)
ReportChannelResult(requestID string, succeeded bool, detail string) (RefundRequest, error)
ReleaseReservation(requestID, reason string) (RefundRequest, error)
ListHistory(paymentID string) []RefundRequest
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记支付校验标识与金额，空白返回 ErrInvalidPayment，非正或超过上限返回 ErrInvalidAmount，重复返回 ErrPaymentExists；新支付两项均为零。
2. 提交申请校验标识、支付、金额与层级，空白标识返回 ErrInvalidRequest，未知支付返回 ErrPaymentNotFound，金额非法返回 ErrInvalidAmount，原因为空返回 ErrReasonRequired，层级不在允许范围返回 ErrInvalidLevel，重复申请返回 ErrRequestExists。
3. 申请金额不得超过当前可退余额，否则返回 ErrInsufficientRefundable；可退余额等于支付减已退再减占用，不得为负。
4. 审批按层级逐级记录，审批人为空返回 ErrInvalidApprover，申请人与审批人相同返回 ErrSelfApproval，同一审批人重复审批返回 ErrDuplicateApprover；未到最后一层只记审批，不占余额。
5. 最后一层审批通过时在同一提交点占用申请金额并置为已通过，余额不足返回 ErrInsufficientRefundable 且不记该次审批；同一申请再次审批返回 ErrStateConflict。
6. 驳回只作用于未通过的申请，原因为空返回 ErrReasonRequired；驳回不占用余额，已通过或已执行申请不能驳回；被驳回申请不占额度，之后新增支付形成的余额只能被新申请使用。
7. 执行接受已通过或未达尝试上限的已失败申请，置为处理中、尝试次数加一并记录渠道单号；处理中的申请再次执行先查渠道结果，结果未到返回 ErrChannelPending，不得重复下发。
8. 渠道查询返回未开始、处理中、成功或失败；查询到成功时只记一次已退并释放占用，查询到失败时释放占用；已成功申请不再二次扣账。
9. 回调成功把占用转为已退并置为已退款，重复上报不改变金额与渠道单号；处理中收到失败则释放占用并置为失败，附失败说明。
10. 释放占用只作用于已通过申请，原因为空返回 ErrReasonRequired；释放后申请置为失败；执行成功后的申请再次执行返回 ErrAlreadyRefunded。
11. 部分退款可多次申请，累计已退加占用不得超过支付金额；历史按提交顺序返回全部申请，已驳回与已失败记录同样保留。
12. 快照保存支付已退与占用、申请状态、审批链、渠道单号、尝试次数与渠道计时；恢复后处理中申请按剩余时间续查，载荷损坏返回 ErrBadSnapshot 且不改变现有账本；审批占用与释放必须原子。硬性约束：可退余额的检查与占用在同一临界区完成，审批、执行、回调与释放不得交错；同一申请最多产生一次渠道退款，同一支付的可退余额任何时刻不能为负；导出不得看到半占用的账本，恢复要么全成要么全不成，重启后处理中申请不得被当成已退款。对账时请把三张工单对应的申请、审批链、渠道单号与可退余额逐笔列出，说明每一分钱落在已退还是占用。

## 运行方式

```bash
go test ./...
```
