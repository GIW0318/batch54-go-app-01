# batch54-go-app-share-06 / share_archive_suspension

模块路径：`gsb/batch54-go-app-share-06`
包名：`task`
实现文件：`share_archive_suspension.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-06` 导入实现）

## 题面

合规审计在恢复归档目录后的第二天发来问询：一份去年归档的资源，恢复后旧分享链接又能打开了，其中两条在归档期间已经被管理员撤销；审计还发现归档当天有人成功新建了分享，而删除资源后仍能点恢复。运维翻出挂起单，看到归档时刻、挂起代际和撤销标记都记了，却没人按代际筛选。问题落在模块 gsb/batch54-go-app-share-06 的 share_archive_suspension.go，包名 task，类型 ShareArchiveSuspension，负责归档挂起、恢复筛选与分享撤销。关键方法签名保持如下：

NewShareArchiveSuspension(cfg ShareConfig) *ShareArchiveSuspension
Config() ShareConfig
SetNow(now time.Time)
CreateShare(resourceID, shareID, ownerID string) (ShareRecord, error)
ArchiveResource(resourceID string) (SuspensionSet, error)
Suspension(resourceID string) (SuspensionSet, bool)
RestoreEligible(resourceID string) []ShareRecord
RestoreResource(resourceID string) (RestoreReport, error)
RevokeShare(resourceID, shareID string) (ShareRecord, error)
DeleteResource(resourceID string) (int, error)
RedeemShare(resourceID, shareID string) (ShareRecord, error)
ShareState(resourceID, shareID string) (ShareRecord, bool)
Shares(resourceID string) []ShareRecord
ResourceState(resourceID string) (Resource, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 新建分享校验资源、分享与所有者标识，空白返回 ErrInvalidShare；资源不存在时随分享创建为活跃态；重复编号返回 ErrShareExists；单资源分享数到上限返回 ErrShareLimit；新分享处于生效态并记录创建时刻。
2. 归档只作用于活跃资源，空标识返回 ErrInvalidResource，未知资源返回 ErrResourceNotFound，已归档返回 ErrStateConflict，已删除返回 ErrResourceDeleted；归档时挂起代际加一。
3. 归档与分享状态切换在同一提交点完成，所有生效分享转为已挂起并写入本次挂起代际与挂起时刻，已撤销分享保持不变；归档后兑换与访问立即返回 ErrResourceArchived。
4. 挂起查询返回资源本次归档的挂起代际、归档时刻与分享清单；资源未归档或已删除时查询不到挂起单。
5. 恢复只作用于已归档资源，未知返回 ErrResourceNotFound，未归档返回 ErrStateConflict，已删除返回 ErrResourceDeleted；归档超过配置保留时长返回 ErrArchiveExpired 且保持归档态。
6. 恢复前可查询可复活清单，只包含仍挂起、挂起代际等于当前代际且未被撤销的分享，查询本身不改变任何状态。
7. 恢复逐条比较挂起代际与撤销标记：代际一致且未撤销的转回生效、记录恢复时刻并清除挂起代际；代际不一致的跳过；已撤销的保持撤销并计入仍撤销清单。
8. 归档期间撤销只作用于挂起的分享，撤销后永久失效、记录撤销时刻并标记为归档期间撤销；恢复时不得复活，之后再次归档、恢复也不得复活。
9. 归档期间新建分享直接返回 ErrResourceArchived，不创建记录、不进入挂起集合；已删除资源上的新建、归档、撤销与恢复都返回 ErrResourceDeleted。
10. 删除资源把资源置为已删除，所有生效或挂起的分享转为已作废并返回作废条数，已撤销分享保持撤销；删除后挂起单不再可查，恢复与兑换都被拒绝。
11. 快照保存资源状态、挂起代际、归档与恢复时刻，以及每条分享的状态、挂起代际、撤销标记与恢复时刻；恢复后按原规则筛选，载荷损坏返回 ErrBadSnapshot 且不改变现有资源。硬性约束：归档与全部分享挂起必须原子，归档后不能存在仍生效的分享；恢复时撤销与复活并发以撤销胜出；挂起代际与撤销标记随快照持久化，重启后不得复活归档期间撤销的分享；单资源分享数是硬上限，归档保留时长是硬上限；导出不得看到半挂起的资源，恢复要么全成要么全不成。审计回函请按资源列出归档时刻、挂起代际、每条分享的撤销标记与恢复结果，并说明旧链接为何在恢复后仍然失效或重新生效。

## 运行方式

```bash
go test ./...
```
