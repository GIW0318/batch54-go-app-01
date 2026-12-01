# batch54-go-app-event-10 / event_archive_replay

模块路径：`gsb/batch54-go-app-event-10`
包名：`task`
实现文件：`event_archive_replay.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-10` 导入实现）

## 题面

合规审计翻出两年前的归档台账：封存时登记的区间摘要与台账上的条数对不上，回放却照样返回了部分事件；另一份保留期已过的包，在还有回放句柄占用时被后台任务销毁，审计员手里的结果断在半截；同时段还有两个包把同一段事件号重复收录，报表多算了一轮。审计组要求把封存、校验、回放与销毁串成证明链。问题落在模块 gsb/batch54-go-app-event-10 的 event_archive_replay.go，包名 task，类型 EventArchiveReplay，负责事件归档包的区间收录、摘要封存、回放申请与保留期销毁。关键方法签名保持如下：

NewEventArchiveReplay(cfg ArchiveConfig) *EventArchiveReplay
Config() ArchiveConfig
SetNow(now time.Time)
CreateArchive(packageID, category string) (ArchivePackage, error)
AppendEvent(packageID string, eventID, size int64) (ArchivePackage, error)
SealArchive(packageID string) (ArchivePackage, error)
VerifyDigest(packageID string) (DigestReport, error)
RequestReplay(packageID, handleID string) (ReplayHandle, error)
ReplayState(handleID string) (ReplayHandle, bool)
ReleaseReplay(handleID string) (ReplayHandle, error)
AbortReplay(handleID, reason string) (ReplayHandle, error)
DestroyArchive(packageID string) (DestroyResult, error)
Retention(packageID string) (RetentionInfo, error)
ArchiveState(packageID string) (ArchivePackage, bool)
ListArchives(category string) []ArchivePackage
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建包校验标识与类别，标识为空返回 ErrInvalidPackageID、类别不在保留表返回 ErrInvalidCategory；同一标识重复建包返回 ErrPackageExists；新包处于构建中，区间为空、条数与字节为零。
2. 追加只接受构建中的包，事件号严格递增，非正、乱序或重复返回 ErrEventOutOfOrder；首条事件定区间起点，末条定终点。
3. 总字节超过上限时返回 ErrPackageSizeLimit，已收录区间、条数与字节不变；每次追加同时维护区间与条数。
4. 封存要求至少一条事件，没有事件返回 ErrPackageEmpty；封存时计算摘要、写入条数、按类别定保留天数与到期时刻；封存后不可变，再追加返回 ErrPackageSealed。
5. 封存时与已封存包的区间相交则返回 ErrArchiveOverlap；部分重叠与完全包含是否同罪，按封存时快照解释并在说明里写清，构建中的包可以暂时并存。
6. 摘要覆盖事件号区间与条数，校验返回是否有效、区间、条数与摘要值；摘要不符返回 ErrDigestMismatch，且不得返回部分事件或建立句柄。
7. 申请回放只接受已封存、摘要有效且未过保留期的包；摘要不符返回 ErrDigestMismatch，保留到期返回 ErrRetentionExpired，两种情况都不改变包状态。
8. 回放句柄按申请、执行、完成或中止推进；并发回放数达到上限时返回 ErrReplayLimit，释放或中止后名额归还；同一句柄标识重复返回 ErrReplayExists，句柄必须指向存在的包；重复释放或对已中止句柄操作返回 ErrReplayState，句柄不存在返回 ErrReplayNotFound。
9. 销毁检查与回放申请并发时，谁先取得提交点谁生效；检查之后才开始的回放不得落在已销毁包上，这条交错口径要在说明里给出。
10. 销毁只接受已过保留期的包，未到期返回 ErrRetentionActive；存在活跃回放句柄时不得强断，返回 ErrReplayActive、占用原因与活跃数，包保持已封存并记延后。
11. 保留期调整只对新封存包生效，已封存包沿用封存当天的天数；按类别取三十、九十、三百六十五天，单包字节与并发回放数都是硬顶。
12. 快照保存包区间、摘要、保留信息、回放句柄与销毁台账；恢复后已封存包仍不可变、活跃回放计数不变；载荷损坏返回 ErrBadSnapshot 且当前内容不变。硬性约束：封存、校验、回放与销毁在同一临界区完成，摘要与区间、条数一次写入；销毁前的活跃句柄检查与句柄建立不得交错；导出不得看到半封存包，恢复要么全成要么全不成；单包字节、并发回放数与保留天数都是硬上限。材料交三样：封存台账、回放句柄清单、销毁延后记录；摘要在封存后不可变、销毁前必查活跃句柄，这两条要能各自定位到实现与运行记录。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
