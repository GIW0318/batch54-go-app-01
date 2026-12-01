# batch54-go-app-file-06 / file_rights_window

模块路径：`gsb/batch54-go-app-file-06`
包名：`task`
实现文件：`file_rights_window.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-06` 导入实现）

## 题面

版权方的两封临时通知和运营的排期表被并排贴在白板上：左边通知要求某部片子立刻停止分发，右边排期表写着这部片子的授权窗口到月底；另一部片子的窗口上周已经到期，下载链接却还能打开；还有一批海报和切片派生自同一素材，源素材下架后仍各自提供访问。三张纸指向同一缺口：授权窗口与下架标记分开维护，派生文件又各记一套状态。问题落在模块 gsb/batch54-go-app-file-06 的 file_rights_window.go，包名 task，类型 FileRightsWindow，负责按窗口与下架标记回答某一时刻能否分发，并让派生继承源素材结论。关键方法签名保持如下：

NewFileRightsWindow(cfg RightsConfig) *FileRightsWindow
Config() RightsConfig
SetNow(now time.Time)
CreateWindow(assetID string, start, end time.Time) (RightsWindow, error)
ExtendWindow(assetID string, newEnd time.Time) (RightsWindow, error)
Takedown(assetID, reason string) (Asset, error)
BatchTakedown(assetIDs []string, reason string) (BatchTakedownResult, error)
Distributable(assetID string, at time.Time) (Distribution, error)
RegisterDerived(derivedID, sourceAssetID string) (DerivedFile, error)
DerivedDistributable(derivedID string, at time.Time) (Distribution, error)
Versions(assetID string) []RightsWindow
History(assetID string) []RightsEvent
AssetState(assetID string) (Asset, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记窗口校验素材标识、起止与跨度：结束不晚于开始返回 ErrInvalidWindow，跨度超过配置上限返回 ErrWindowTooLong，素材已下架返回 ErrAssetTakenDown；首个窗口版本为一。
2. 同一素材的窗口不得重叠，重叠返回 ErrWindowOverlap 且原窗口与版本不变；单素材窗口数到配置上限返回 ErrWindowLimit。
3. 可分发只由查询时刻是否落在有效窗口与素材是否已下架共同决定：早于窗口为 scheduled，落在窗口内为 live，晚于窗口为 expired，已下架一律 taken_down，结果带上命中的窗口版本。
4. 续期只改未下架素材的最后一个窗口，新结束必须晚于当前结束且不超过自开始起的跨度上限，提交后版本加一并追加到版本列表；已过期素材续期后按新窗口恢复 scheduled 或 live。
5. 下架必须带原因，空白原因返回 ErrInvalidTakedownReason，超过长度上限返回 ErrReasonTooLong；下架不可逆，已下架素材不得再登记或续期窗口，重复下架返回 ErrAlreadyTakenDown。
6. 批量下架逐个素材提交，每个素材的提交各自生效，结果列出已下架与失败的标识并给出成功条数；中途某个素材失败时，前面已提交的保持下架，后面的不再按本次请求标记。
7. 派生登记在源素材名下，重复标识返回 ErrDerivedExists，单素材派生数到上限返回 ErrDerivedLimit；派生不复制窗口，读取时向源素材取当时的窗口与下架状态。
8. 派生文件的可分发结论与源素材在同一查询时刻一致，返回结果带上源素材标识与命中的窗口版本；派生标识未知返回 ErrDerivedNotFound。
9. 窗口结束与下架发生在同一时刻时，查询必须返回不可分发且原因取下架，不能因为窗口边界先算而放过一条。
10. 版本与历史只追加：Versions 按提交顺序返回窗口版本，History 记录登记、续期与下架，重复查询不改变顺序。
11. 快照保存素材状态、窗口版本、派生关系与历史；恢复后已下架素材仍不可分发，已过期窗口仍按时刻判定。
12. 快照损坏返回 ErrBadSnapshot，素材、窗口与派生关系不变。硬性约束：下架优先于任何时间窗口且不可逆，单个素材的下架提交原子生效；窗口变更按版本提交，派生访问读取时继承源素材；可分发判定不跨临界区读状态；单素材窗口数、单窗口跨度、下架原因长度与单素材派生数都是硬顶。

## 运行方式

```bash
go test ./...
```
