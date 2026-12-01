# batch54-go-app-config-09 / config_compat_window

模块路径：`gsb/batch54-go-app-config-09`
包名：`task`
实现文件：`config_compat_window.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-09` 导入实现）

## 题面

升级窗口开到一半，值班群里连着三条消息：一台还没升级的旧实例读不到刚上线的新键，直接进了降级模式；运维把旧键删掉之后，冷却期内又有一台旧实例被拉起，读配置失败；更麻烦的是，回滚脚本把旧版本拉回来时，窗口已经关闭，注册请求被静默丢弃。事后复盘按时间线摆开，缺的不是发布步骤，而是版本存活、可读键集、冷却与关闭之间的先后约束。问题落在模块 gsb/batch54-go-app-config-09 的 config_compat_window.go，包名 task，类型 ConfigCompatWindow，用一个兼容窗口记录配置变更号、参与版本、每版本可读键集、实例存活计数与冷却起点。关键方法签名保持如下：

NewConfigCompatWindow(cfg CompatConfig) *ConfigCompatWindow
Config() CompatConfig
SetNow(now time.Time)
OpenWindow(changeID string) (CompatWindow, error)
RegisterVersion(version string, readableKeys []string, legacy bool) (VersionRecord, error)
ReportInstances(version string, count int) (VersionRecord, error)
CanTighten() (bool, error)
ApplyTighten() (TightenResult, error)
CloseWindow() (CompatWindow, error)
Status() (CompatWindow, error)
Keys() ([]string, error)
CheckRead(version, key string) (bool, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 未开启窗口时查询状态、可收紧性与键集都返回 ErrNoWindow；变更号空白返回 ErrInvalidChange；窗口已开启或已关闭时再次开启分别返回 ErrWindowState 与 ErrWindowClosed。
2. 开启后登记版本：版本名空白返回 ErrInvalidVersion，重复返回 ErrVersionExists，活跃版本数超过配置上限返回 ErrVersionLimit；每版本可读键集去重后按字典序保存，空白键返回 ErrInvalidKeys。
3. 实例存活按版本绝对计数上报，负数返回 ErrInvalidCount，未知版本返回 ErrVersionNotFound；旧版本存活总数汇总到窗口，新版本不参与收紧判定。
4. 旧版本存活不为零时不可收紧：CanTighten 返回 false，ApplyTighten 返回 ErrLegacyInstances。
5. 旧版本存活清零时冷却开始计时；冷却未满时 CanTighten 为 false，ApplyTighten 返回 ErrCooldownActive；冷却期满且存在至少一个新版本才可收紧，没有新版本返回 ErrNoNewVersion。
6. 收紧的可删键集是旧版本可读键的并集减去所有新版本可读键的交集；任一新版本读不到的键不得删除；保留键集为交集，两者都按字典序给出。
7. 收紧成功后窗口进入可收紧阶段，此时旧版本实例重新上报存活或重新登记旧版本都会把阶段退回开启中，冷却重新计时。
8. 关闭只允许在可收紧阶段执行，成功后进入已关闭终态并记录关闭时刻；已关闭窗口再次关闭返回 ErrWindowClosed。
9. 关闭后旧版本注册返回 ErrWindowClosed，旧版本读取旧键也返回 ErrWindowClosed；新版本注册同样拒绝，窗口不可重开。
10. Keys 返回所有新版本可读键的交集；CheckRead 按版本判断某个键是否可读，未知版本返回 ErrVersionNotFound；Status 给出变更号、阶段、版本列表、旧版本存活数、冷却起点、可删与保留键集。
11. 快照保存窗口阶段、版本与可读键集、实例计数、冷却起点与关闭时刻；恢复后阶段与键集一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有窗口。硬性约束：版本存活集合变更与收紧判定在同一临界区完成，关闭后不接受旧版本重新加入；收紧要求旧版本实例为零且冷却期满，冷却期内出现旧版本即重新计时；多个新版本的兼容键集取交集，任一版本读不到就不允许删该键；最多 4 个活跃版本、窗口最长 48 小时；窗口状态、存活集合与冷却起点重启后从持久化恢复。

## 运行方式

```bash
go test ./...
```
