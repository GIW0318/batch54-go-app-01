# batch54-go-app-coord-02 / coord_order_custody_transfer

模块路径：`gsb/batch54-go-app-coord-02`
包名：`task`
实现文件：`coord_order_custody_transfer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-02` 导入实现）

## 题面

客服转来一张订单操作时间线：上午十点零七分，原属主刚把改价提交下去；十点零八分，交接单挂出；十点十分，接手方点下接受；十点十二分，改价回执才回来。复盘会上四个人对着打印出来的时间轴各说各话，有人说价是旧属主改的，有人说单一交接就该新属主认，还有人说这张单从头到尾没有冻结过。交接单、订单归属、在途操作三本账各记各的，是这次复盘的根因。问题落在模块 gsb/batch54-go-app-coord-02 的 coord_order_custody_transfer.go，包名 task，类型 CoordOrderCustodyTransfer，负责订单处理归属的交接单、订单归属与在途操作。关键方法签名保持如下：

NewCoordOrderCustodyTransfer(cfg CustodyConfig) *CoordOrderCustodyTransfer
Config() CustodyConfig
SetNow(now time.Time)
CreateOrder(orderID, ownerID string) (OrderCustody, error)
ProposeTransfer(spec TransferSpec) (CustodyTransfer, error)
SubmitTransfer(transferID string) (CustodyTransfer, error)
BeginAcceptance(transferID, actor string) (CustodyTransfer, error)
AcceptTransfer(transferID, actor string) (CustodyTransfer, error)
RejectTransfer(transferID, actor, reason string) (CustodyTransfer, error)
WithdrawTransfer(transferID, actor string) (CustodyTransfer, error)
IssueOperation(orderID, operationID string) (InflightOperation, error)
RecordReceipt(orderID, operationID string, succeeded bool) (InflightOperation, error)
WriteOrder(orderID, actor, payload string) (OrderCustody, error)
TransferState(transferID string) (CustodyTransfer, bool)
OrderState(orderID string) (OrderCustody, bool)
ListInflight(orderID string) []InflightOperation
ListTransfers(orderID string) []CustodyTransfer
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建单要求订单号与属主非空：空白返回 ErrInvalidOrder，重复订单返回 ErrOrderExists；新单归属该属主、状态为 owned、交接次数为零。
2. 提议交接校验单号、订单与双方属主：空白或双方相同返回 ErrInvalidTransfer，单号重复返回 ErrTransferExists，订单不存在返回 ErrOrderNotFound；提议后交接单为 draft 并记录创建时刻，订单不冻结、归属不变。
3. 提交把 draft 推到 pending，同时冻结订单并记录交接单号与提交时刻；冻结后任何新写与在途操作都返回 ErrOrderFrozen 且错误带回交接单号，接手方另起操作也一样被拒。
4. 提交前属主可以正常发在途操作与写订单；在途操作记录发出时刻与发出属主，写成功记录写入人。
5. 交接中只有接手方可以开始接受与接受：其他属主调用返回 ErrNotAcceptor；接受必须从 in_progress 发起，跳过开始接受返回 ErrTransferState。
6. 接受时归属原子切到接手方、订单解冻、交接次数加一，交接单记为 effective 并记录决定时刻；旧属主此后写入返回 ErrNotOwner。
7. 驳回把 pending 或 in_progress 的交接单记为 rejected，订单回到原属主并解冻，驳回原因保留；接手方在驳回后写入仍被拒。
8. 撤回由原属主发起，把 draft、pending 或 in_progress 的交接单记为 withdrawn，订单回到原属主并解冻；已撤回的单不能再开始接受或接受，已发出的在途操作继续按原属主结算。
9. 交接单提交后，冻结前已发出的在途操作仍挂在原属主名下，接受与驳回都不改这条归属；回执始终按发出时的属主记账，交接生效也不改判。
10. 回执对同一在途操作只能登记一次：首次置为 settled 并记录结果与时刻，重复登记返回 ErrOperationState，不覆盖首次结果。
11. 每订单在途操作数与已提议交接数都有硬顶，超限返回 ErrInflightLimit 或 ErrTransferLimit；陌生人写订单返回 ErrNotOwner 且不留下写入人。
12. 快照保存订单、交接单与在途操作；恢复后归属、交接次数与终态一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有记录。硬性约束：提交、接受、驳回、撤回与回执登记在同一临界区完成，接受与归属切换不能分两步被读到；导出不得看到半更新的订单，恢复要么全成要么全不成，重启后在途归属与交接单终态不得漂移；每订单在途数与交接数都是硬上限。

## 运行

在包目录执行：

```bash
go test ./...
```

`go test ./...` 会编译实现与 tests 下的用例，用例文件保持原样。
