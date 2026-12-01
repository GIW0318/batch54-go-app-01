# batch54-go-app-fulfill-05

- 模块路径：`gsb/batch54-go-app-fulfill-05`
- 包名：`task`
- 源文件：`fulfill_return_intake.go`
- 核心类型：`FulfillReturnIntake`

## 题面

退货交接班记录上，同一 RMA 的授权、收货、质检、处置四个数量连续三班对不上：上一班把同一包裹扫了两遍，返架多出一倍；下一班收到混装包裹，另一张 RMA 的两行被当成可返架；第三班还有两行没质检就关案，剩余数量从账上消失。问题落在模块 gsb/batch54-go-app-fulfill-05 的 fulfill_return_intake.go，包名 task，类型 FulfillReturnIntake，负责按 RMA 授权行核销收货、隔离超收与未授权数量，并推进质检与处置。关键方法签名保持如下：

NewFulfillReturnIntake(cfg IntakeConfig) *FulfillReturnIntake
Config() IntakeConfig
SetNow(now time.Time)
AuthorizeReturn(spec ReturnAuthorization) (ReturnCase, error)
StartTransit(caseID string) (ReturnCase, error)
ReceiveParcel(parcelID string, lines []ParcelLine) (ParcelReceipt, error)
SplitMixedParcel(parcelID string, lines []ParcelLine) ([]ParcelGroup, error)
InspectLine(caseID, lineID, result string) (AuthorizedLine, error)
DisposeLine(caseID, lineID, disposition string) (AuthorizedLine, error)
AdjustAuthorization(caseID, lineID string, authorizedQty int) (AuthorizedLine, error)
CloseCase(caseID string) (ReturnCase, error)
GetBalance() Balance
CaseState(caseID string) (ReturnCase, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 授权退货校验案件、订单与授权行，空白返回 ErrInvalidCase 或 ErrInvalidLine，重复案件返回 ErrCaseExists，同案重复行返回 ErrDuplicateLine，非正授权数返回 ErrInvalidQuantity；新案件为已授权，行收货为零。
2. 运输推进只接受已授权案件，重复推进或未运输先收货都返回 ErrStateConflict。
3. 收货按行匹配 RMA 授权行，累计收货不得超过授权数；授权内数量进入可用库存并计入核销，超出部分进入隔离区单独计数，不得回补。
4. 包裹号与行号构成幂等键：同一包裹以相同行与数量重复收货返回首次结果并标记重复，库存与余额不再变化；不同行或数量返回 ErrParcelConflict。
5. 未授权案件或未授权行整行进入隔离区并计入未授权计数，不进入可用库存；混装包裹先由拆分入口按案件分组，组内保持首次出现顺序，含未知案件或行的组标记为未授权；同包裹内同案不同批次的两行按行号升序核销，批次只记录。
6. 质检只接受已收货行，未收货返回 ErrNotReceived，重复质检返回 ErrAlreadyInspected，结论非法返回 ErrInvalidInspection；首次质检推进到质检中。
7. 质检不通过的行，授权内已回补数量从可用库存转入隔离区并保留结论；通过不改变库存。
8. 处置只接受已质检未处置行，未质检返回 ErrNotInspected，重复处置返回 ErrAlreadyDisposed，处置值非法返回 ErrInvalidDisposition；返架只允许质检通过行，否则返回 ErrNotRestockable；申诉改判须重交质检结论，已报废的行不得返架。
9. 隔离把该行数量转入隔离区，报废从当前余额扣减并计入报废；返架保持可用库存不变，三种处置都写回行记录。
10. 全部已收货行处置完成后案件转已处置；关闭要求全部已收货行都有处置结论，否则返回 ErrOpenLines 并保持质检中；未收货行记为未到货；关闭后收货、质检、处置与调减一律返回 ErrCaseClosed。
11. 授权数调减只重算未收上限：已收超出新授权数的差额从可用库存转入隔离区并计入超收，未收上限按新授权数计算，已完成质检结论不变；已进质检未处置的行保持质检中，处置时按调减后余额结算。
12. 快照保存案件、授权行、包裹结果与余额；恢复后重复包裹仍按幂等返回，案件状态与余额一致；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：收货、质检、处置、调减与关闭在同一临界区完成，同一包裹同一行只允许一次有效核销；导出不得看到半更新的余额，恢复要么全成要么全不成，重启后重复收货不得二次回补库存；单案行数、单行授权数与案件总数都是硬上限。

## 运行方式

在题目目录内执行：

```
go test ./... -count=1
```

Go 1.23，仅使用标准库，无外部依赖。
