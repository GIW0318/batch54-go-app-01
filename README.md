# batch54-go-app-config-08 / config_release_rationale_gate

模块路径：`gsb/batch54-go-app-config-08`
包名：`task`
实现文件：`config_release_rationale_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-08` 导入实现）

## 题面

一次常规发布评审被按下暂停：说明材料里写了三项，评审工具却算出了五个差异键；其中一项写的是本次根本不会改的键，另一项把前后值写反，还有一项只写了总体影响，说“风险可控”，没有逐键条目。更麻烦的是，同一份说明里同一个键写了两遍，第一遍的值对、第二遍的值错，评审人按后一条放行，发布后才发现真实变化和说明不是一回事。问题落在模块 gsb/batch54-go-app-config-08 的 config_release_rationale_gate.go，包名 task，类型 ConfigReleaseRationaleGate，负责准备候选配置、实时求差异、登记发布说明并逐键裁决。关键方法签名保持如下：

NewConfigReleaseRationaleGate(cfg GateConfig) *ConfigReleaseRationaleGate
Config() GateConfig
SetNow(now time.Time)
SetConfig(key, value string) error
DeleteConfig(key string) error
CurrentConfig() map[string]string
PrepareRelease(releaseID string, candidate map[string]string) (Release, error)
ListDiffKeys(releaseID string) ([]ConfigDiff, error)
RebuildDiff(releaseID string) (DiffReport, error)
RegisterRationale(releaseID string, entries []RationaleEntry) (Rationale, error)
Judge(releaseID string) (GateVerdict, error)
RetryVerdict(releaseID string) (GateVerdict, error)
Verdict(releaseID string) (GateVerdict, bool)
WithdrawRationale(releaseID string) (Rationale, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 运行配置按写入与删除维护，键空白返回 ErrInvalidConfigKey，删除不存在的键返回 ErrConfigKeyNotFound，CurrentConfig 返回副本。
2. 准备发布校验发布标识与候选：标识空白返回 ErrInvalidRelease，候选为空返回 ErrEmptyCandidate，重复准备返回 ErrReleaseExists；候选在准备时复制保存。
3. 差异在每次查询或裁决时按候选与当前运行配置重新计算，不冻结样本：只有当前有而候选没有为 removed，只有候选有为 added，两边都有但值不同为 changed，值逐字比较。
4. ListDiffKeys 按键升序返回逐键差异，RebuildDiff 返回键清单、数量、是否为空与计算时刻；差异键超过 MaxDiffKeys 返回 ErrDiffLimit。
5. 登记发布说明要求发布存在；条目键空白、变更类型不是 added/removed/changed 或影响说明空白返回 ErrInvalidEntry；条目数超过 MaxEntries 返回 ErrEntryLimit。
6. 登记成功后说明进入已提交并记录提交时刻；已提交可以重新登记并替换条目；已裁决再登记返回 ErrRationaleJudged。
7. 裁决要求说明处于已提交，草稿、已撤回或未登记返回 ErrRationaleNotSubmitted；裁决每次都按实时差异重算。
8. 说明与差异必须逐键一一对应：键集合相等且数量相等才可能通过，变化类型、变化前值、变化后值都应与实时差异一致；条目排列顺序不构成差异，比对按键集合而不是行序。
9. 差异有而说明没有按漏项阻断，裁决代码 missing_keys，并列出未覆盖键；说明数量不足同样按漏项处理。
10. 说明有而差异没有按多余项阻断，代码 extra_keys，并列出多余键；差异为零而说明非空时，全部条目按多余项阻断。
11. 键对上但类型或前后值不一致按值不符阻断，代码 value_mismatch，并列出该键；同一键出现两次按 duplicate_entry 阻断并列出重复键，不取最后一条。
12. 裁决结果可按发布查询；撤回说明回到草稿、清空条目与裁决；已裁决的发布可用 RetryVerdict 按当前差异重新裁决；快照保存运行配置、候选、说明与裁决，载荷损坏返回 ErrBadSnapshot 且现有内容不被替换。硬性约束：说明条目与差异键必须一一对应，数量与键集合都相等，单次说明最多 200 条、差异键最多 200 个；差异按键粒度实时计算，不冻结样本或配置摘要；裁决不缓存，每次裁决与重裁都按当时运行配置重算；登记、裁决、撤回与恢复在同一临界区完成，快照要么全成要么全不成。用两张键清单对照一次即可，说明是差异的映射，不是一段摘要。

## 运行方式

```bash
go test ./...
```
