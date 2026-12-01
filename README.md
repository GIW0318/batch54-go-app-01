# batch54-go-app-io-07 / io_pending_reference_queue

模块路径：`gsb/batch54-go-app-io-07`
包名：`task`
实现文件：`io_pending_reference_queue.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-07` 导入实现）

## 题面

周六凌晨的批量导入中，人员文件比组织架构文件早到四十分钟，目标表在等待期间本应为空，实际却已经写进了人员行：父部门还没有对象，导入程序没有等待，留下几百条悬挂引用；等组织架构文件到达，程序只补了直接下属，孙部门仍卡在待定区；另一批行的父对象被撤销后，已提交的子行悄悄留在表里。问题落在模块 gsb/batch54-go-app-io-07 的 io_pending_reference_queue.go，包名 task，类型 ImportExportPendingReference，负责待定引用行、父对象唤醒、级联提交与补偿。关键方法签名保持如下：

NewImportExportPendingReference(cfg QueueConfig) *ImportExportPendingReference
Config() QueueConfig
SetNow(now time.Time)
SubmitRow(row Row) (RowResult, error)
SubmitBatch(rows []Row) (BatchResult, error)
PendingFor(referenceKey string) ([]PendingReference, error)
NotifyParentArrived(parentKey string) (WakeReport, error)
WakePending(referenceKey string) (WakeReport, error)
CleanupExpired(now time.Time) (int, error)
RevokeParent(parentKey string) (CompensationReport, error)
CompensationList() ([]CompensatedRow, error)
RowState(rowID string) (RowRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交行校验行标识与对象键，空白返 ErrInvalidRowID 或 ErrInvalidObjectKey；引用键非空时不得为空白，返 ErrInvalidReference；重复行标识返 ErrRowExists；每行只提交一次。
2. 行不引用父对象或父对象已到达时立即提交，登记自己的对象键可用，并触发等待该键的待定行。
3. 父对象未到达时行进入待定，按引用键建索引并记录入队序号与入队时刻；待定期间目标表不得出现该行；待定行同时占用其对象键，父对象到达前该键不可用。
4. 待定查询按引用键返回入队序号升序的待定行，包含行标识、序号与入队时刻；没有待定行返回空列表而不是错误。
5. 父对象到达通知把对象键登记为可用，按入队序号唤醒待定行并级联处理它们的子行；一次唤醒返回已提交行与剩余待定数。
6. 显式唤醒只对已到达的父对象生效，父对象未到达返 ErrParentNotArrived；重复唤醒不得重复提交同一行。
7. 同一引用键的待定行按入队序号唤醒，不按行内容或行标识排序。
8. 单引用键待定行数到顶后新行返 ErrPendingLimit；单批行数超过上限时整批拒绝并返 ErrBatchLimit，不写入任何行。
9. 待定超过固定时限后由清理任务拒绝并记录超时原因，返回拒绝条数；被拒绝行从待定索引移除。
10. 已拒绝行不因父对象迟到而复活，迟到通知与显式唤醒都不得把它改成已提交。
11. 撤销父对象使引用它的已提交子行进入补偿清单，并级联处理这些子行的子行；补偿清单按行标识排序，重复撤销不重复记账。
12. 导出包含行状态、待定队列、已到达对象与补偿清单；恢复后待定序号、队列顺序与补偿一致，损坏载荷返 ErrBadSnapshot。硬性约束：唤醒与提交原子，父对象到达时同一行只提交一次；父对象撤销与级联补偿原子，已提交子行不得静默保留；待定超时按固定时限拒绝且拒绝后不复活；单批行数、单引用键待定行数与补偿清单长度都是硬上限；导出不得看到半更新的待定队列，恢复后待定顺序与补偿状态不得回落到空。把两批行的到达顺序写清楚：人员行先待定，组织架构到达后按入队序号唤醒并级联。

## 运行方式

```bash
go test ./...
```
