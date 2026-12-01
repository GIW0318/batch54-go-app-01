# batch54-go-app-io-03 / io_key_version_feed

模块路径：`gsb/batch54-go-app-io-03`
包名：`task`
实现文件：`io_key_version_feed.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-03` 导入实现）

## 题面

季度迁移演练进行到第二小时，消费者侧的对账视图和全量导出第一次出现差异：一个已经删除的主键在消费者视图里又活了，另一个键的最新改名被一段迟到的旧段覆盖；演练脚本把三段导出按相反顺序投给消费者，结果每次合并出来的视图都不一样。指挥席要求先把键版本、删除墓碑与段不可变的规则钉死。问题落在模块 gsb/batch54-go-app-io-03 的 io_key_version_feed.go，包名 task，类型 ImportExportKeyVersionFeed。关键方法签名保持如下：

NewImportExportKeyVersionFeed(cfg FeedConfig) *ImportExportKeyVersionFeed
Config() FeedConfig
SetNow(now time.Time)
RegisterChange(key string, version uint64, value []byte, deleted bool) (KeyEntry, error)
CurrentEntry(key string) (KeyEntry, bool)
SealSegment() (ExportSegment, error)
ReadSegment(segmentID string) (ExportSegment, error)
MergeSegments(consumerID string, segmentIDs []string) (ConsumerView, error)
ConsumerState(consumerID string) (ConsumerView, bool)
FullView() map[string]KeyEntry
CompactTombstones(now time.Time) (int, error)
CheckIncremental(key string) error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记变更校验主键、版本与取值：空白主键返回 ErrInvalidKey，版本为零返回 ErrInvalidVersion，删除墓碑携带非空值返回 ErrInvalidEntry。
2. 每键版本单调递增：新版本必须大于该键已登记的最大版本，否则返回 ErrStaleVersion 且不改变当前条目；版本水位在删除后继续保留。
3. 更新与删除墓碑都按主键保存当前条目；墓碑带版本与变更时刻，查询当前条目时明确标记为已删除，值必须为空。
4. 封存段把自上次封存以来的变更按主键折叠，同一键多次变更只保留最高版本；段头记录起止变更序号与去重后的条目数。
5. 单段去重后的键数达到上限时，新键登记返回 ErrSegmentLimit，已有键的新版本仍可写入；封存后可继续接纳新键。
6. 段一经封存内容不可变：重复读取同一段返回字节一致的内容，之后新建段不影响旧段，同段重发也不改变内容。
7. 合并按主键版本取最大，跨键与跨段顺序不影响结果；同一段内同键已在封存时折叠，不依赖行序；同一批段无论合并几次，结果都保持一致。
8. 消费者可分批接收段，已收到段涉及的主键按版本合并；段头序号覆盖出现缺口时，视图标记需要全量基线，不能把缺失段当成未删除或未出现。
9. 删除墓碑版本高于旧更新时删除胜出；先收到墓碑再收到旧段，合并结果仍是删除；消费者视图只保留每键最高版本，重复合并同一段不改变视图。
10. 合并请求中任一段标识不存在时整次合并失败返回 ErrSegmentNotFound，消费者视图保持合并前的状态，不落部分结果。
11. 墓碑保留七天，过期清理后该键的增量请求返回 ErrFullBaselineRequired，调用方必须走全量导出；快照保存条目、段、消费者视图与版本水位，恢复后重复读取字节一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有内容。硬性约束：单段最多 5000 个键，墓碑保留七天，二者都是硬上限；封存、合并与清理在同一临界区完成，段封存后不得再改写；导出段字节必须可重发且一致，恢复要么全成要么全不成，版本水位不得回退。

## 运行方式

```bash
go test ./...
```
