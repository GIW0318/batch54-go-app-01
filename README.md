# batch54-go-app-io-09 / io_shard_schema_watermark

模块路径：`gsb/batch54-go-app-io-09`
包名：`task`
实现文件：`io_shard_schema_watermark.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-09` 导入实现）

## 题面

导出服务的分片清单长这样：片号、开始水位、封存水位、状态。运维盯着这张表说，只看清单上的水位会漏掉中途发生的变化——第 3 片扫描到一半时上游加了一列，封存后仍标着可发布；第 7 片重导以后，旧水位的那一片又被装进了同一个制品；有同学把列改回原样，以为水位会退回去。问题落在模块 gsb/batch54-go-app-io-09 的 io_shard_schema_watermark.go，包名 task，类型 ImportExportShardWatermark。关键方法签名保持如下：

NewImportExportShardWatermark(cfg ShardConfig) *ImportExportShardWatermark
Config() ShardConfig
SetNow(now time.Time)
RegisterSchemaVersion(columns []string) (SchemaVersion, error)
SchemaWatermark() int
SchemaVersions() []SchemaVersion
StartExport(exportID string, shardCount int) (ExportRun, error)
RecordShardStart(exportID string, shard int) (ShardRecord, error)
SealShard(exportID string, shard int, columns []string) (ShardRecord, error)
VoidShard(exportID string, shard int, reason string) (ShardRecord, error)
ReexportShard(exportID string, shard int) (ShardRecord, error)
AssembleArtifact(exportID string, shards []int) (Artifact, error)
PublishArtifact(exportID string) (Artifact, error)
ShardState(exportID string, shard int) (ShardRecord, bool)
ExportState(exportID string) (ExportRun, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记结构版本：空白列名或空列集返回 ErrInvalidColumns；列集合按去重排序后的名字比较，集合变化时水位加一，集合不变时水位不动；返回记录带上水位、列集合、是否变化与登记时刻。
2. 结构水位单调递增、只增不回；只保留最近的结构版本，超出上限淘汰最旧的，SchemaWatermark 始终返回当前值。
3. 开始导出校验标识与片数：空白标识返回 ErrInvalidExportID，片数小于一或超过单片上限返回 ErrInvalidShardCount，标识重复返回 ErrExportExists；清单水位取当前结构水位，未登记结构版本时返回 ErrSchemaRequired。
4. 记录分片开始只作用于未发布导出的待扫描分片：片号超出范围返回 ErrShardOutOfRange，导出不存在返回 ErrExportNotFound，分片状态不符返回 ErrShardState；开始后记下当前水位、尝试次数加一。
5. 封存分片只作用于扫描中的分片：封存时再取一次当前水位，与开始水位不一致则整片作废并返回 ErrWatermarkDrift，一致则进入已封存。
6. 作废分片只作用于扫描中或已封存的分片并记录原因，对未开始的分片作废返回 ErrShardState；作废分片不可再封存。
7. 重导单片作用于作废或已封存的分片，把它退回待扫描并清空两次水位，其他分片不受影响；重导后再次开始会得到新的尝试次数。
8. 装配制品只接受已封存且封存水位等于清单水位的分片，未封存返回 ErrShardNotSealed，水位不符返回 ErrWatermarkMismatch；装配记录的片号按升序排列。
9. 发布前逐片重新校验封存水位与清单水位，任一不符或分片已被重导返回 ErrWatermarkMismatch；发布成功后导出与制品同时进入已发布。
10. 未装配就发布返回 ErrArtifactNotAssembled，重复发布返回 ErrArtifactPublished；发布后该导出不再接受分片开始。
11. 列集合加列后再删除该列回到原集合时水位已经递增过，旧分片仍然作废；只有注释或默认值变化、列集合不变时水位不动，已封存分片不作废；同一片号重导两次以最后一次封存记录为准，旧记录不参与装配。
12. 快照保存水位、保留版本、导出清单、分片记录与制品；恢复后已封存分片仍可装配、已发布制品不可再次发布；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：登记、开始、封存、作废、重导、装配与发布同一临界区完成，同一分片的并发封存只能落下一次结果；结构水位只在列集合变化时推进，回退不降水位；导出不得看到半封存的分片，恢复要么全成要么全不成；单次导出片数与保留结构版本数都是硬顶。

## 运行方式

```bash
go test ./...
```
