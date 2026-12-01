# batch54-go-app-io-04 / io_import_inverse_log

模块路径：`gsb/batch54-go-app-io-04`
包名：`task`
实现文件：`io_import_inverse_log.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-04` 导入实现）

## 题面

把错误导入的处置过程按时间线摆开：十四点零五分批次落地一万二千行，十五点运营发现供应商编码写错；回滚脚本重新扫描订单表，把供应商后来改过的两百行一起删了；十六点重跑回滚，同一批反向操作又执行一遍；十七点预检时还没有下游引用，执行时新出库单已经挂在那批行上。问题落在模块 gsb/batch54-go-app-io-04 的 io_import_inverse_log.go，包名 task，类型 ImportExportInverseLog。关键方法签名保持如下：

NewImportExportInverseLog(cfg ImportConfig) *ImportExportInverseLog
Config() ImportConfig
SetNow(now time.Time)
LoadRow(rowKey, value string) error
RecordImport(batchID string, rows []ImportedRow) (ImportBatch, error)
RollbackPrecheck(batchID string) (RollbackPlan, error)
ExecuteRollback(batchID string) (RollbackResult, error)
RetryRollback(batchID string) (RollbackResult, error)
Conflicts(batchID string) []InverseOp
Ops(batchID string) []InverseOp
BatchState(batchID string) (ImportBatch, bool)
CurrentRow(rowKey string) (BusinessRow, bool)
UpdateRow(rowKey, value string) (BusinessRow, error)
AddReference(rowKey, referenceID string) error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 导入批次校验批次号、行集与类型：空批次 ErrInvalidBatchID、空行集 ErrEmptyBatch、空行标识 ErrInvalidRowKey、类型非新建或更新 ErrInvalidOpKind；重复批次 ErrBatchExists，超过单批行数上限 ErrBatchTooLarge；批次不存在时预检、执行与重试返回 ErrBatchNotFound。
2. 行标识在批次内唯一，重复 ErrRowExists；新建行遇到已有业务行 ErrRowExists，更新行找不到业务行 ErrRowNotFound；登记整批落地或整批不落地。
3. 新建行写入业务表版本一，并登记撤销新建的反向操作；更新行把值写成导入值、版本加一，并登记恢复旧值的反向操作，旧值与导入写入版本一并记录；业务行后续更新同样推进版本，找不到行返回 ErrRowNotFound。
4. 反向操作条目含批次号、行标识、操作类型、旧值、导入写入版本与状态；条目按登记顺序返回，日志只追加，导入事实不因回滚改写。
5. 预检只读：逐条比对当前行版本与导入写入版本、行是否存在、是否已有下游引用，给出可执行与冲突计数，不改条目与批次状态；重复登记同一引用返回 ErrReferenceExists，空白引用返回 ErrInvalidReferenceID，行不存在返回 ErrRowNotFound。
6. 回滚只按日志顺序处理待执行条目，不扫描业务表；撤销新建删除业务行，恢复旧值写回旧值；成功条目标记已执行。
7. 执行时逐条二次校验：当前行版本与导入写入版本不等、行不存在或已有下游引用，条目转冲突并保留当前值。
8. 遇到第一条冲突即停止，其余条目保持待执行，批次转部分回滚；返回执行数、冲突总数与跳过数。
9. 重试只处理仍待执行的条目：已执行跳过、已冲突不再执行，遇到冲突仍停止；待执行处理完且无冲突时批次转已回滚。
10. 同一批次重复回滚不重复执行：已执行条目跳过，返回执行零条；冲突条目保留待人工处理并可单独查询。
11. 快照保存业务行、反向操作、批次与冲突；恢复后未执行仍可重试、已执行不再执行、冲突仍保留；载荷损坏返回 ErrBadSnapshot 且现有内容不变。
12. 回滚后同一业务键被新批次重新导入时，旧批次的反向操作不得作用于新行；更新行的反向操作是恢复旧值，不是删除该行。硬性约束：导入登记、回滚与执行标记原子完成，同一条目只执行一次；日志只追加，导入旧值与写入版本在回滚后保持原样；引用检查必须在执行阶段做，预检之后新建的引用同样能拦住；单批次行数与反向操作保留期是硬上限；快照恢复要么全成要么全不成，重启后执行标记从持久恢复。

## 运行方式

```bash
go test ./...
```
