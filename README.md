# batch54-go-app-io-10 / io_period_supersession

模块路径：`gsb/batch54-go-app-io-10`
包名：`task`
实现文件：`io_period_supersession.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-10` 导入实现）

## 题面

月初对账时，财务发现补录上月流水把本月已确认数据冲掉一截：补录只覆盖上月，系统却把整表整体替换；另一天两个修正版本部分重叠，同一天出现了两笔金额；还有一次区间外的数据被顺手删掉。对账线索落在模块 gsb/batch54-go-app-io-10 的 io_period_supersession.go，包名 task，类型 ImportExportPeriodSupersession，负责按日期段接收版本、切段替换并解析生效段。关键方法签名保持如下：

NewImportExportPeriodSupersession(cfg SupersessionConfig) *ImportExportPeriodSupersession
Config() SupersessionConfig
SetNow(now time.Time)
SubmitVersion(spec VersionSpec) (PeriodVersion, error)
SliceSegments(versionID string) ([]PeriodSegment, error)
CoverageCalendar() []PeriodSegment
SegmentAt(date time.Time) (SegmentResolution, error)
Version(versionID string) (PeriodVersion, bool)
ArchiveVersion(versionID string) (PeriodVersion, error)
SegmentsForVersion(versionID string) []PeriodSegment
Segments() []PeriodSegment
VersionCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. SubmitVersion 校验标识、起止日期与行集合，空白标识返回 ErrInvalidVersion，起止倒置或行落在区间外返回 ErrInvalidRange，行数超限返回 ErrRowLimit，重复版本返回 ErrVersionExists，版本总数超限返回 ErrVersionLimit；接收后的版本不改变生效段。
2. 迟到判定按版本结束日期与当前生效段比较：结束日期早于当前生效段最晚起点的版本返回 ErrLateVersion；带补录标记的版本跳过迟到判定，但仍按段替换而不是追加。
3. SliceSegments 只接受已接收版本，按新区间切开现有生效段：重叠部分被替代，未重叠部分保留原版本与日期；切分结果保证同一日期只有一个生效段，段之间不重叠。
4. 切段把受影响的旧段标记为被替代并保留原区间供审计，未受影响的段不动；新版本区间整体成为一条生效段，行数按区间内的行统计；版本推进到已切段。
5. 切段受段数上限约束：预计段数超过上限返回 ErrSegmentLimit，版本、段表与计数都不变；整个切分与替换在同一临界区原子完成。
6. SegmentAt 按日期返回唯一生效段、所属版本与查询日期；日期不在任何生效段内返回 ErrNoSegment；查询只看生效段，不看版本状态。
7. CoverageCalendar 按起始日期升序返回全部生效段，相邻段允许留空，但绝不重叠；Segments 返回全部段，包括已替代段，按起始日期升序。
8. SegmentsForVersion 返回某版本产生过的全部段，含仍生效的裁剪段与已替代的原段；Version 返回版本记录，不存在的版本返回 false。
9. ArchiveVersion 只接受已切段版本，归档后版本记录仍可按标识查询用于审计，重复归档或未切段归档返回 ErrStateConflict。
10. 先导入整月版本，再导入其中一段的修正版，修正区间读修正版，修正区间外日期仍读原版；原版本不因部分替代整体失效。
11. 再次导入与多个现有段重叠的区间，逐段替换被覆盖部分，任一日期都只命中一个段；新版本未覆盖的旧段保持原样。
12. Snapshot 保存版本、段、段状态与段号计数；Restore 后生效段与被替代段保持一致，继续导入仍能正确切段；载荷损坏返回 ErrBadSnapshot 且不破坏现有段表。硬性约束：同一日期同一时刻只有一个生效段，切分时保证段不重叠；替换逐段原子，旧版本非重叠段保持生效；区间外数据不动，替换不触发范围外删除；迟到判定按版本结束日期与当前生效段比较，补录标记只放宽判定；段表与版本归档状态持久化，导出不得看到切了一半的段表，恢复要么全成要么全不成；版本数与段数都是硬上限。

## 运行方式

```bash
go test ./...
```
