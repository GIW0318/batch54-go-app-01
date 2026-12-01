# batch54-go-app-collab-05 / collab_publish_schedule

模块路径：`gsb/batch54-go-app-collab-05`
包名：`task`
实现文件：`collab_publish_schedule.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-05` 导入实现）

## 题面

内容日历改版后，运营一周里按错三次按钮：已排期稿件点撤稿，整篇被删，第二天计划也没了；已上线稿件想撤，撤完线上仍在；跨时区改期按北京时间填九点，纽约读者提前一天看到。复盘结论是把撤稿与归档拆成两个动作，发布只认锁定版本。问题落在模块 gsb/batch54-go-app-collab-05 的 collab_publish_schedule.go，包名 task，类型 CollabPublishSchedule。关键方法签名保持如下：

NewCollabPublishSchedule(cfg ScheduleConfig) *CollabPublishSchedule
Config() ScheduleConfig
SetNow(now time.Time)
SaveContent(contentID string, revision int, body string) (ContentRevision, error)
ContentRevisionAt(contentID string, revision int) (ContentRevision, bool)
CreatePlan(planID, contentID, zone, scheduledLocal string) (PublishPlan, error)
Reschedule(planID, scheduledLocal string) (PublishPlan, error)
LockVersion(planID string, revision int) (PublishPlan, error)
PublishDue(now time.Time) ([]PublishResult, error)
Withdraw(planID, reason string) (PublishPlan, error)
Archive(planID string) (PublishPlan, error)
GetPlan(planID string) (PublishPlan, bool)
PlanSnapshot(planID string) (PublishSnapshot, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 保存内容修订校验标识与修订号：空白标识、非正修订号、重复修订号分别返回 ErrInvalidContentID、ErrInvalidRevision、ErrRevisionExists；保存记录正文与保存时刻。
2. 建计划校验标识、内容、时区与计划时间：空白计划、内容无修订、时区不可解析、时间格式错误、重复计划分别返回 ErrInvalidPlanID、ErrContentNotFound、ErrInvalidZone、ErrInvalidScheduleTime、ErrPlanExists。
3. 生效时区支持 IANA 名称与正负小时偏移，计划时间按该时区解析成绝对时刻；同一段本地时间在不同时区对应不同时刻；新计划处于草稿且无版本锁；夏令时不存在的小时按该时区规则归一。
4. 锁定版本只接受已保存的修订：修订不存在、修订号非正、重复锁定分别返回 ErrRevisionNotFound、ErrInvalidRevision、ErrVersionLocked；成功后计划进入已排期并记录锁定时刻。
5. 同一内容同一时刻只能有一个待发布计划：第二个计划锁定同一时刻返回 ErrContentConflict；改期后可以锁定。
6. 计划时刻落在配置的提前量窗口内时推进到待发布但不生成发布快照；窗口之外保持已排期。
7. 到点发布只使用锁定版本，发布与版本锁同一提交点完成，发布瞬间的新编辑只进入下一次计划；结果给出内容、版本与快照标识，计划进入已发布；没有版本锁的草稿到点不发布也不报错。
8. 重复到点触发只发布一次：已发布计划再次落入触发窗口不生成第二个快照，发布时刻与快照标识保持不变。
9. 撤稿只接受已排期与待发布计划，进入已撤稿并记录原因；重复撤稿返回 ErrStateConflict；已发布计划撤稿返回 ErrAlreadyPublished，状态与快照都不变。
10. 归档只接受已发布计划，进入已归档并记录时刻，发布快照原样保留；对未发布计划归档、重复归档、对已归档计划撤稿都返回 ErrStateConflict；归档后重新排期要新建计划并重新锁定版本。
11. 改期只接受草稿、已排期与待发布计划，保留原版本锁与生效时区，改到与其他计划同一时刻返回 ErrContentConflict；已发布或已归档计划改期返回 ErrStateConflict。
12. 快照保存内容修订、计划、版本锁与发布快照，恢复后已发布与已归档状态不变，重复触发仍不生成第二个快照；载荷损坏返回 ErrBadSnapshot，现有内容不受影响。硬性约束：同一内容同一时刻只有一个待发布计划，锁定、发布与归档在同一临界区完成；发布快照一经生成不得修改，发布必须与该计划的版本锁一起提交；改期不更换版本锁，到点判定只用计划声明的生效时区；导出不得看到半改写的计划，恢复要么全成要么全不成；单内容修订数与计划数都是硬顶。交付前把撤稿与归档的边界写成一张状态表：哪些状态可撤、哪些只能归档、归档后快照从哪个字段取。

## 运行方式

```bash
go test ./...
```

## 撤稿与归档状态表

| 当前状态 | 撤稿 `Withdraw` | 归档 `Archive` | 可改期 `Reschedule` | 快照读取 |
| --- | --- | --- | --- | --- |
| `draft` | 拒绝：`ErrStateConflict` | 拒绝：`ErrStateConflict` | 允许 | 无快照 |
| `scheduled` | 允许，进入 `withdrawn` | 拒绝：`ErrStateConflict` | 允许 | 无快照 |
| `pending` | 允许，进入 `withdrawn` | 拒绝：`ErrStateConflict` | 允许 | 无快照 |
| `published` | 拒绝：`ErrAlreadyPublished` | 允许，进入 `archived` | 拒绝：`ErrStateConflict` | `PlanSnapshot(planID)` |
| `withdrawn` | 拒绝：`ErrStateConflict` | 拒绝：`ErrStateConflict` | 拒绝：`ErrStateConflict` | 无快照 |
| `archived` | 拒绝：`ErrStateConflict` | 拒绝：`ErrStateConflict` | 拒绝：`ErrStateConflict` | `PlanSnapshot(planID)` |

归档只改变计划状态并记录 `ArchivedAt`，不会删除或改写发布快照。`PublishPlan.SnapshotID` 只是快照标识；归档后正文和锁定版本始终从 `PlanSnapshot(planID)` 返回的不可变 `PublishSnapshot` 读取。
