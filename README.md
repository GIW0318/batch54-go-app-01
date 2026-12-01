# batch54-go-app-fulfill-02 / fulfill_wave_assigner

模块路径：`gsb/batch54-go-app-fulfill-02`
包名：`task`
实现文件：`fulfill_wave_assigner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-02` 导入实现）

## 题面

拣货区白板上还留着上周三两个班次的工位记录：第一班在封存后又收了两张急单，成员清单和拣货位预算同时被改；第二班遇到单品缺货，只把缺的那一行删掉，订单剩下的行留在波次里，复核时打出一个半包；交接前又发现同一张订单同时挂进了两个波次，两个工位各拣了一遍。问题落在模块 gsb/batch54-go-app-fulfill-02 的 fulfill_wave_assigner.go，包名 task，类型 FulfillWaveAssigner，负责按截单时刻与库区把订单编入波次，并管住封存、拣货、整单退出与交接。关键方法签名保持如下：

NewFulfillWaveAssigner(cfg WaveConfig) *FulfillWaveAssigner
Config() WaveConfig
SetNow(now time.Time)
OpenWave(waveID, zoneID string, cutoff time.Time) (Wave, error)
JoinOrder(waveID string, order OrderRef) (WaveAssignment, error)
SealWave(waveID string) (Wave, error)
RecordPick(waveID, orderID string, lines int) (Wave, error)
LeaveOrder(waveID, orderID, reason string) (Wave, error)
ReopenWave(waveID string) (Wave, error)
CloseWave(waveID string) (Wave, error)
WaveState(waveID string) (Wave, bool)
WaveMembers(waveID string) []string
SlotBudget(waveID string) (SlotBudget, error)
OrderAssignment(orderID string) (WaveAssignment, bool)
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开波校验波次标识、库区与截单时刻：空白标识或库区返回 ErrInvalidWave，重复波次返回 ErrWaveExists，波次总数触顶返回 ErrWaveLimit；新波次处于开放、成员为空。
2. 加单只对开放波次生效：截单时刻已到返回 ErrCutoffPassed，库区不符返回 ErrZoneMismatch，订单行数或拣货位非正返回 ErrInvalidOrder，波次订单数或拣货位预算不足分别返回 ErrWaveFull、ErrSlotBudget。
3. 同一订单同一时刻只能属于一个未完结波次；重复加入同一波次或另一波次都返回 ErrOrderAssigned，并带回已有归属，后到的请求不新建成员。
4. 封存只对开放波次生效，且成员数达到最小起拣量，否则返回 ErrBelowMinPick 且状态不变；封存时把成员清单与已分配拣货位一起定格，并记录封存时刻。
5. 封存后拒绝新订单，成员清单与拣货位预算均不变；已有成员仍可拣货，首次拣货把波次推进到拣货中。
6. 拣货回执只接受波次成员，数量必须为正，同一订单累计不得超过其行数，超出返回 ErrPickOverflow；全部成员拣完后波次进入复核。
7. 缺货上报只允许整单退出：成员整单移除，拣货位回补库区，已拣行作为历史只增不减，当前应拣行数相应减少；成员数低于起拣量也不自动解散波次。
8. 整单退出后订单归属释放，可以加入另一个开放波次；退出只对封存或拣货中的波次生效，其他状态返回 ErrWaveState，非成员返回 ErrOrderNotMember。
9. 复核态可由重开退回拣货中，成员与拣货位不变，仍不接受新订单；重开不改变已拣行，超出订单行数的补录被拒绝。
10. 复核态交接后波次终结，之后任何加单、拣货、退出与重开都返回 ErrWaveState，已拣行与成员清单只读保留。
11. 导出保存波次状态、封存快照、成员、拣货位预算、已拣行与订单归属；恢复后波次可继续拣货、退单与交接，截单与最小起拣量口径不变；载荷损坏返回 ErrBadSnapshot 且现有波次不变。
12. 加入、封存与整单退出在同一临界区完成；同一订单并发加入两个波次时只有一个成功，另一个返回已有归属。硬性约束：同一订单同一时刻只有一个未完结归属；封存快照的成员清单与拣货位预算不可被后续加单改写；整单退出必须回补拣货位且已拣行只增不减；波次订单数、库区拣货位与最小起拣量都是硬上限；导出不得出现半个波次，恢复要么全成要么全不成。交付波次生命周期与拣货位回补的对照说明，并在班次记录里标出封存快照的取值时点。

## 运行方式

```bash
go test ./...
```
