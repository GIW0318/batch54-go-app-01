# batch54-go-app-coord-07 / coord_asset_reference_reclaimer

模块路径：`gsb/batch54-go-app-coord-07`
包名：`task`
实现文件：`coord_asset_reference_reclaimer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-07` 导入实现）

## 题面

内容页删除后，图床里同一张图仍占着空间；运维把图清掉，隔天恢复旧稿却整页破图。两个方向相反的工单指向同一件事：资源存活没有按引用集判断，回收与恢复各走各的。问题落在模块 gsb/batch54-go-app-coord-07 的 coord_asset_reference_reclaimer.go，包名 task，类型 CoordAssetReferenceReclaimer，负责维护资源、引用集、回收宽限与墓碑。关键方法签名保持如下：

NewCoordAssetReferenceReclaimer(cfg ReclaimConfig) *CoordAssetReferenceReclaimer
Config() ReclaimConfig
SetNow(now time.Time)
RegisterAsset(assetID string) (AssetRecord, error)
AddReference(assetID, contentID string) (AssetRecord, error)
ReleaseReference(assetID, contentID string) (AssetRecord, error)
ReferenceSet(assetID string) ([]string, error)
ScheduleReclaim(assetID string) (AssetRecord, error)
Revive(assetID string) (AssetRecord, error)
ReclaimDue(now time.Time) (int, error)
RestoreContent(contentID string, assetIDs []string) (RestoreReport, error)
Tombstone(assetID string) (ReclaimTombstone, bool)
SweepTombstones(now time.Time) (int, error)
AssetState(assetID string) (AssetRecord, bool)
ExportLedger() ([]byte, error)
RestoreLedger(data []byte) error

需要修好的行为：
1. 注册资源校验标识与总数上限，空白返 ErrInvalidAssetID，重复返 ErrAssetExists，到顶返 ErrAssetLimit；新资源处于活跃、引用集为空。
2. 加引用校验资源与内容标识，未知资源返 ErrAssetNotFound，空白内容返 ErrInvalidContentID，单资源引用数到顶返 ErrReferenceLimit；引用集按内容去重并按标识排序返回。
3. 解引用只移除一条引用，引用不存在返 ErrReferenceNotFound；只要引用集非空资源保持活跃，不得因为解除了一条引用就安排回收。
4. 回收安排只允许引用集为空，仍有引用返 ErrAssetReferenced，重复安排返 ErrStateConflict；进入待回收时给出截止时刻，为安排时刻加固定宽限。
5. 宽限内新增引用立即把资源拉回活跃并清除回收截止时刻；宽限内手动复活同样回到活跃；已过截止时刻的复活返 ErrGraceExpired。
6. 到期回收处理所有到期的待回收资源并返回回收条数；资源转已回收，同时立墓碑，墓碑到期时刻为回收时刻加固定留存。
7. 已回收且墓碑仍有效的资源拒绝新增引用，返 ErrAssetTombstoned；墓碑到期后由清理移除并返回条数，过期墓碑不再返回。
8. 恢复旧内容按资产列表逐个判定：活跃或待回收资源接受并登记引用，待回收资源同时复活；命中有效墓碑的资源拒绝并给出原因；未知资源同样拒绝。
9. 恢复报告给出接受、拒绝两个列表和每个拒绝原因，接受列表排序；恢复不得因为部分拒绝而丢弃已接受的引用。
10. 导出账本包含资源状态、引用集、回收截止与墓碑；恢复后状态、引用与墓碑一致；载荷损坏返 ErrBadSnapshot 且不破坏当前账本。
11. 资源活跃以当前生效引用集为空为唯一条件；引用解除与回收判定在同一临界区完成，导出不得看到只解除了一半的引用集。
12. 宽限从引用集最后一次变为空的时刻起算；宽限内重新引用后再解除，宽限重新起算。回收后恢复旧内容必须命中墓碑，不能用旧引用把资源复活成空壳。硬性约束：引用解除与回收安排必须原子，宽限内新增引用与到期回收并发时只能有一个结果；宽限与墓碑留存都是固定时长，资源总数与单资源引用数是硬上限；导出不得看到半更新的账本，恢复要么全成要么全不成，重启后待回收截止与墓碑不得回落到初始状态。tests 目录保持原样。

## 运行方式

```bash
go test ./...
```
