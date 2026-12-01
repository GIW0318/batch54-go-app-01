# batch54-go-app-coord-08 / coord_command_parking_lot

模块路径：`gsb/batch54-go-app-coord-08`
包名：`task`
实现文件：`coord_command_parking_lot.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-08` 导入实现）

## 题面

订单迁移窗口刚开始，客服在详情页连点三次改地址，每次都转圈失败；值班同学改成先记下命令、等迁移结束再执行，结果三条命令按结束时刻倒序落库，最后一条旧地址盖住前两条。另一张工单里，客户在锁定期间先后提交两次改地址，分别基于版本五与版本六，恢复后系统只确认实体存在就把两条都跑了，版本六的修改被版本五的旧内容覆盖。问题落在模块 gsb/batch54-go-app-coord-08 的 coord_command_parking_lot.go，包名 task，类型 CoordCommandParkingLot，负责实体被锁定或迁移期间的命令暂存、版本校验与有序放行。关键方法签名保持如下：

NewCoordCommandParkingLot(cfg ParkingConfig) *CoordCommandParkingLot
Config() ParkingConfig
LockEntity(entityID, reason string, version int) (EntityVersion, error)
RestoreEntity(entityID, reason string) (EntityVersion, error)
Submit(entityID, commandID, kind, payload string, expectedVersion int) (ParkedCommand, error)
ReleaseNext(entityID string) (ParkedCommand, error)
Cancel(entityID, commandID string) (ParkedCommand, error)
CommandState(entityID, commandID string) (ParkedCommand, bool)
Pending(entityID string) []ParkedCommand
EntityState(entityID string) (EntityVersion, bool)
ParkingState() ParkingStatus
CloseParking() error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 锁定实体校验标识、原因与版本：空白标识返回 ErrInvalidEntityID，原因只接受 lock 与 migrate，其他值返回 ErrInvalidHold，版本小于一返回 ErrInvalidVersion；首次锁定按传入版本建立实体，同一实体同一原因重复锁定返回 ErrEntityHeld。
2. 提交命令要求实体已存在，未知实体返回 ErrEntityNotFound；空白命令标识返回 ErrInvalidCommandID，空白类型返回 ErrInvalidKind，期望版本小于一返回 ErrInvalidVersion；重复命令标识返回 ErrCommandExists。
3. 实体处于锁定或迁移时命令进入暂存，状态为 parked；实体可写时提交直接进入 ready；单实体未完成命令数或整体未完成命令数到顶返回 ErrParkingLimit。
4. 恢复实体按原因解除持有，原因不在持有集内返回 ErrEntityNotHeld 且持有集不变；全部解除后实体回到可写，版本不变。
5. 放行只在实体可写时进行，仍被持有时返回 ErrEntityHeld 且暂存内容不变；每次只处理该实体接收顺序最前的一条未取消命令。
6. 期望版本等于实体当前版本时命令进入已执行，实体版本加一并返回执行后的命令；版本不等时进入冲突并记录原因，返回 ErrVersionConflict。
7. 冲突命令让整组停在冲突点：后续命令保持原状态，重复放行返回 ErrGroupBlocked，不得越过冲突先执行后面的命令。
8. 取消只对尚未执行的暂存或可执行命令生效，成功进入已取消；对冲突、已执行或已取消命令返回 ErrNotCancellable。
9. 已取消命令保留在查询与导出里，但不参与放行也不阻塞后续；取消之后按剩余命令的接收顺序继续。
10. 实体可写且没有未完成命令时放行返回 ErrNoPending；关闭暂存区后提交返回 ErrParkingClosed，已暂存命令仍可按序放行。
11. 导出保存实体版本、持有原因、命令内容、状态与接收序号；恢复后序号与状态保持一致，已执行与冲突命令不得回到暂存，载荷损坏返回 ErrBadSnapshot 且现有暂存区不变。
12. 提交、放行、取消、锁定与恢复在同一临界区完成，同一命令并发取消与放行只有一个结果；导出与恢复要么全成要么全不成，恢复后版本不得回退。硬性约束：同一实体的放行严格按接收序号推进，冲突点之前未处理完不得触碰后面的命令；实体版本只增不减，任何路径都不得把已执行命令退回暂存；单实体未完成命令数与整体未完成命令数是硬上限，接收序号只增不减。

## 运行方式

```bash
go test ./...
```
