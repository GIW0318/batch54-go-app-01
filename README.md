# batch54-go-app-io-06 / io_field_merge_import

模块路径：`gsb/batch54-go-app-io-06`
包名：`task`
实现文件：`io_field_merge_import.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-06` 导入实现）

## 题面

导入回执上，运营把同一份商品表导了两次：第一次目标侧刚改过的价格被导回旧值，第二次因整行版本对不上，连本可合并的库存字段也一起被拒；还有一次导出后新增了一列，导入时整列像从未存在。合并只看整行版本，没有逐字段比较导出基线、目标当前与导入值。模块 gsb/batch54-go-app-io-06 的 io_field_merge_import.go，包名 task，类型 ImportExportFieldMerge。关键方法签名保持如下：

NewImportExportFieldMerge(cfg MergeConfig) *ImportExportFieldMerge
Config() MergeConfig
SetNow(now time.Time)
ParseRow(row FieldMergeRow) (ParsedRow, error)
Baseline(rowID string) (map[string]string, bool)
SetTargetRow(rowID string, values map[string]string) (map[string]string, error)
TargetValues(rowID string) (map[string]string, bool)
MergeRow(row FieldMergeRow) (RowMergeResult, error)
MergeBatch(rows []FieldMergeRow) (BatchMergeResult, error)
Result(rowID string) (RowMergeResult, bool)
Conflicts(rowID string) ([]FieldDecision, error)
RetryRow(rowID string, freshBaseline map[string]string) (RowMergeResult, error)
Summary() MergeSummary
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 解析行校验标识、基线与导入值：空白标识 ErrInvalidRowID，基线缺失 ErrMissingBaseline，导入值缺失 ErrMissingIncoming；基线字段超两百 ErrBaselineTooLarge，行数超十万 ErrRowLimit，重复解析 ErrRowExists。
2. 解析成功的行保留导出基线供查询，基线按字段保存并在解析结果里带上字段数；设置目标行保存目标侧当前值，空白标识与空目标集合按无效处理。
3. 合并前重新校验并读目标行：目标行在导出后被删除返回 ErrTargetRowNotFound，不按新增行写入，也不落地字段。
4. 逐字段四分支：只有导入侧变化取导入值记已导入；只有目标侧变化保留目标值记目标保留；两侧变成同一值取该值记双侧同值；两侧都变且不同才记冲突。
5. 两侧都等于基线记未变化，不写入；字段判定按字段名升序输出，每条带基线值、目标值、导入值与最终采用值。
6. 冲突字段不写入、保留目标值，非冲突字段照常写；行内既有冲突又有可写字段为部分合并，只有冲突且无可写为冲突，其余为已应用。
7. 行结果分别统计实际写入的已合并字段、冲突字段与仅目标侧保留字段；未变化不计入任何一类，结果可按行查询。
8. 基线中不存在的字段视为导出后新增列，按仅导入侧变化处理并写入，判定标记新增列；基线存在但目标侧缺失的字段仍按普通字段合并。
9. 批量逐行独立处理，单行冲突或拒绝不阻塞其他行，返回逐行结果与已应用、部分、冲突、拒绝四类计数；批次超上限 ErrBatchTooLarge 且不写入任何一行。
10. 重试冲突行时用新基线替换旧基线、沿用已保存导入值重新合并，冲突解除的字段按新判定写入；行上无冲突时重试 ErrNoConflicts。
11. 汇总累计处理行数与已合并、冲突字段数；查询不存在的行返回零值或 ErrRowNotFound，重试不存在的行同样 ErrRowNotFound。
12. 快照保存目标值、基线、逐行结果、字段判定与汇总；恢复后部分合并行仍是部分合并，冲突字段仍不写入；损坏 ErrBadSnapshot 且内容不变。硬性约束：四分支是唯一判定口径，不能按整行版本一票否决；缺基线整行拒绝，缺目标行不按新增写入；冲突字段绝不落库，先写非冲突字段也必须与行结果同时可见；单批十万行、单行基线两百字段是硬上限，超限整批拒绝；合并进度与冲突字段重启后从快照恢复，恢复要么全成要么全不成。请把“同一行一个字段冲突、另一个字段成功写入”的读法写进说明，并给出重试时新基线从哪来的一句话约定。

## 运行方式

```bash
go test ./...
```

## 合并说明

- “同一行一个字段冲突、另一个字段成功写入”按字段独立读取：冲突字段保留目标值且不落库，同一行的非冲突字段仍可成功写入；该行记为 `partial`，不是整行失败或整行回滚。
- 重试时新基线约定：必须取自冲突发现后目标系统重新导出的同一行快照，不能用本次导入表或旧导出基线代替。
