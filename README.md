# batch54-go-app-file-09 / file_version_takedown_guard

模块路径：`gsb/batch54-go-app-file-09`
包名：`task`
实现文件：`file_version_takedown_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-09` 导入实现）

## 题面

季度合规审计翻到一份对外文档的版本清单：最新一版的摘要与登记值对不上，三个月前的侵权投诉还挂在待办，两版都仍可下载；整改后的派生版本没等复核就挂上了下载页，投诉人也没收到通知。问题落在模块 gsb/batch54-go-app-file-09 的 file_version_takedown_guard.go，包名 task，类型 FileVersionTakedownGuard，负责在抽检或投诉后隔离版本、阻断下载、派生修正版本，并在通知与复核通过后才恢复可见。关键方法签名保持如下：

NewFileVersionTakedownGuard(cfg TakedownConfig) *FileVersionTakedownGuard
Config() TakedownConfig
SetNow(now time.Time)
RegisterVersion(fileID, versionID, digest string) (FileVersion, error)
InspectVersion(fileID, versionID, observedDigest string) (InspectionResult, error)
FileComplaint(fileID, versionID, complaintID, reason string) (FileVersion, error)
CreateDerivedVersion(fileID, sourceVersion, derivedVersion, transform, digest string) (FileVersion, error)
StartReview(fileID, versionID, reviewer string) (FileVersion, error)
ApproveReview(fileID, versionID string) (FileVersion, error)
RejectReview(fileID, versionID, reason string) (FileVersion, error)
TakeDownVersion(fileID, versionID, reason string) (FileVersion, error)
NotifyStakeholder(fileID, versionID, channel string) (Notice, error)
Downloadable(fileID, versionID string) (bool, error)
CurrentVersion(fileID string) (string, error)
VersionState(fileID, versionID string) (FileVersion, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记版本校验文件、版本与摘要非空，返回可见状态与登记顺序；重复版本返回 ErrVersionExists，单文件版本数超过配置上限返回 ErrVersionLimit；CurrentVersion 取最近登记的可见版本，文件不存在返回 ErrFileNotFound。
2. 抽检只作用于可见版本：摘要一致返回匹配且状态不变；不符则返回不匹配并转入隔离，记录来源为抽检；对非可见版本再抽检返回 ErrVersionState。
3. 投诉要求投诉编号与原因非空，空白返回 ErrInvalidComplaint；同一投诉编号只能立案一次，重复提交返回 ErrComplaintExists 且不覆盖首次原因；只有可见版本能被投诉，其他状态返回 ErrVersionState。
4. 隔离即阻断下载：Downloadable 只对可见版本返回真；文件只剩隔离版本时 CurrentVersion 返回 ErrNoVisibleVersion。
5. 派生版本只能来自已隔离版本，否则返回 ErrDerivedSource；版本号不得与来源相同或已存在，处置说明与摘要必须非空；同一来源同时只允许一个待复核派生，重复创建返回 ErrDerivedExists。
6. 派生版本在复核通过前不可见：它处于派生待审，Downloadable 为假，也不能被抽检；直接通过返回 ErrVersionState。
7. 开始复核要求派生版本处于派生待审、复核人非空，且来源版本已有通知记录；没有记录返回 ErrNoticeRequired，复核人空白返回 ErrInvalidReviewer，状态不符返回 ErrVersionState。
8. 复核通过只作用于复核中的派生版本，成功后转为可见并成为当前版本；被隔离的来源保持隔离，不随派生版本通过而复活。
9. 复核驳回要求原因非空，成功后派生版本进入已下架；已下架是终态，再次驳回、通过或下架都返回 ErrVersionState。
10. 通知按版本与渠道去重，同渠道重复发送返回 ErrNoticeExists 且计数不变；只有隔离、派生待审与复核中的版本可以通知，其他状态返回 ErrVersionState；通知计数随成功发送递增。
11. 主动下架允许运营把可见或隔离版本置为已下架，重复下架返回 ErrVersionState；其他版本的可见性不变。
12. 复核并发达到配置上限后，新的开始复核返回 ErrReviewLimit；快照保存版本状态、隔离原因、派生来源、通知渠道与登记顺序，恢复后状态一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有记录。硬性约束：隔离先于派生，派生先于复核，复核通过才恢复可见；同一版本的同一投诉编号、同一通知渠道都只生效一次；版本状态转移在同一临界区完成，快照恢复要么全成要么全不成，重启后已隔离版本不得重新可见；单文件版本数与并发复核数都是硬上限。

## 运行方式

```bash
go test ./...
```
