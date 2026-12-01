# batch54-go-app-fulfill-10 / fulfill_attempt_ledger

模块路径：`gsb/batch54-go-app-fulfill-10`
包名：`task`
实现文件：`fulfill_attempt_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-10` 导入实现）

## 题面

早班交接时，站长老周翻了一页尝试账本就发现不对：同一张运单第三次派送已经失败，系统却又排了第四次；派送员离线补传的第二次结果被当成新尝试，账上多一行；客户在第二次出发后改的地址，被回填到已签收的第一次记录里。三行记录指向同一件事：尝试序号、结果与地址版本没有绑在一起。问题落在模块 gsb/batch54-go-app-fulfill-10 的 fulfill_attempt_ledger.go，包名 task，类型 FulfillAttemptLedger，负责按尝试序号记账、锁定地址版本与再派退回。关键方法签名保持如下：

NewFulfillAttemptLedger(cfg DeliveryConfig) *FulfillAttemptLedger
Config() DeliveryConfig
SetNow(now time.Time)
ScheduleAttempt(waybillID, addressID string) (DeliveryAttempt, error)
Depart(waybillID string) (DeliveryAttempt, error)
RecordOutcome(waybillID string, seq int, result, reason string) (RecordResult, error)
Reschedule(waybillID string) (DeliveryAttempt, error)
CorrectAddress(waybillID, addressID string) (AddressVersion, error)
ReturnToSender(waybillID, reason string) (Waybill, error)
GetAttempts(waybillID string) ([]DeliveryAttempt, error)
WaybillState(waybillID string) (Waybill, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 排期创建运单与第一次尝试，重复运单返回 ErrWaybillExists，空白运单标识返回 ErrInvalidWaybillID，空白地址返回 ErrInvalidAddress；新运单处于已排期、次数为一、地址版本为一，尝试序号从一递增。
2. 出发只接受最新一次已排期尝试，锁定当前地址版本与出发时刻；重复出发或没有已排期尝试返回 ErrAttemptState，运单不存在返回 ErrWaybillNotFound，已终止返回 ErrWaybillClosed。
3. 结果上报按尝试序号幂等：同一序号同一结果重复上报返回首次结果，次数不变；同一序号出现不同结果返回 ErrOutcomeConflict，进入异常并保留首次结果，不增加次数。
4. 上报只接受已出发尝试，未出发返回 ErrAttemptState，序号不存在返回 ErrAttemptNotFound；结果只接受成功或失败，其他值返回 ErrInvalidOutcome；成功使运单签收并终止，失败记录原因。
5. 再排期只在最新尝试失败且未达最大次数时创建下一序号；未失败返回 ErrAttemptState，已达上限返回 ErrAttemptLimitReached，已终止返回 ErrWaybillClosed；再排期后运单回到已排期。
6. 地址更正生成新版本，只影响之后出发的尝试；已出发尝试继续使用出发时锁定的版本，签收记录不因改址改写。
7. 未达最大次数退回返回 ErrReturnNotAllowed；达到上限后只允许退回，退回为终态，运单、尝试与次数保留，之后改约或再排期返回 ErrWaybillClosed。
8. 退回后客户改约只能新建运单，原运单不可复活，原地址版本不迁移到新运单。
9. 尝试按序号升序返回，每个序号只出现一次；运单查询给出阶段、次数、当前地址版本与终止原因。
10. 快照保存运单、尝试、地址版本与终态；恢复后已签收与已退回仍为终态；载荷损坏返回 ErrBadSnapshot 且当前内容不变。
11. 同一序号并发上报只能落库一次，序号唯一与地址版本锁定在同一临界区完成，任何时刻尝试次数不得超过单运单上限。三条边界要写进说明：派送员离线补传时尝试序号已被后续排期复用该如何归属；同一运单跨站点改派时旧站点的尝试计数是否继承；退回途中客户要求改地址时新地址版本归属哪张运单。硬性约束：同一运单同一尝试序号唯一，结果上报幂等，冲突只认首次落库；地址版本只对未出发尝试生效，已出发尝试锁定出发时版本；最大尝试次数是硬顶，达到后只允许退回，退回后改约只能新建运单；上报与再排期在同一临界区完成，导出不得看到半更新尝试账，恢复要么全成要么全不成。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
