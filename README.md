# batch54-go-app-io-01 / io_import_plan_preview

模块路径：`gsb/batch54-go-app-io-01`
包名：`task`
实现文件：`io_import_plan_preview.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-01` 导入实现）

## 题面

正式提交前，运营把预检报表和提交结果并排放：预检说会新增一百二十行，提交后目标表只多了一百一十八行，差的两行是预检里被拒绝的行，台账里查不到；另一批导入在预检后换了同名文件，提交照着新文件跑完，没人发现计划已经过期；同一个人连点两次提交，同一份数据落了两遍。问题落在模块 gsb/batch54-go-app-io-01 的 io_import_plan_preview.go，包名 task，类型 ImportExportPlanPreview。关键方法签名保持如下：

NewImportExportPlanPreview(cfg ImportConfig) *ImportExportPlanPreview
Config() ImportConfig
SetNow(now time.Time)
UploadSource(name string, content []byte) (SourceRef, error)
ReplaceSource(sourceID string, content []byte) (SourceRef, error)
RegisterMapping(version int, fields []string) (MappingSpec, error)
CurrentMapping() (MappingSpec, bool)
Preview(sourceID string, mappingVersion int) (ImportPlan, error)
GetPlan(planID string) (ImportPlan, bool)
CommitPlan(planID string) (CommitResult, error)
CancelPlan(planID string) (ImportPlan, error)
RebuildPlan(planID string) (ImportPlan, error)
RejectedRows(planID string) ([]RejectedRow, error)
TargetRows() []TargetRow
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 上传登记校验文件名与内容，空白文件名返回 ErrInvalidSource，空内容返回 ErrEmptySource；每个来源记录内容的 sha256 小写十六进制指纹、字节数与从一递增的修订号。
2. 替换来源内容会推进修订号并重算指纹与字节数，来源未知返回 ErrSourceNotFound，空内容返回 ErrEmptySource。
3. 登记映射校验版本与字段，版本非正或字段少于三个返回 ErrInvalidMapping，重复版本返回 ErrMappingExists；当前映射取已登记的最高版本。
4. 每个非空行按标识、名称、金额三列解析：列数不为三记为 field_count，标识为空记为 empty_id，金额非整数或为负记为 bad_amount，同文件内标识重复记为 duplicate_id；上述四类行进入拒绝，其余按目标表是否已有该标识记为新增或更新。
5. 预检把逐行结论、目标行标识、计划号、源内容指纹、映射版本、创建与到期时刻冻结成计划，状态为就绪；非空行数超过上限返回 ErrTooManyRows，来源或映射未知返回对应错误。
6. 提交前重新计算源内容指纹并比对当前映射版本，任一不一致返回 ErrPlanInvalidated，整单不写目标表；指纹以内容为准，与文件名、字节数或修改时间无关。
7. 提交只执行计划内的行，新增写入目标表，更新覆盖同名行，拒绝行逐条写入台账并保留原行号与原因；台账在计划提交后仍按原行号可查，即使该行在源文件里已被替换或删除。
8. 同一计划重复提交返回首次结果，不重复写入；计划已提交后的任何并发提交看到同一结果。
9. 计划超过有效期返回 ErrPlanExpired 并置为已过期，提交不写目标表；取消就绪计划置为已取消，取消后提交返回 ErrStateConflict。
10. 已作废或已过期的计划可用 RebuildPlan 按当前来源与当前映射重建，新计划使用新计划号与新的到期时刻，旧计划保持原状态。
11. 提交、取消与重建都要校验计划状态，未知计划返回 ErrPlanNotFound；单文件行数、计划有效期与同时就绪计划数都是硬边界。
12. 快照保存来源内容与指纹、映射版本、计划逐行结论、拒绝台账、目标表与剩余有效期；恢复后按剩余有效期判定，损坏载荷返回 ErrBadSnapshot 且不破坏现有计划与目标表。硬性约束：预检、提交、取消与重建必须原子，提交要么按计划全量生效要么一行不写；计划绑定源指纹与映射版本，任一变化整单作废；拒绝行台账不可丢，重复提交不得产生第二份数据。

## 运行方式

```bash
go test ./...
```
