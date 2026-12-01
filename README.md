# batch54-go-app-cache-10 / cache_admission_policy

模块路径：`gsb/batch54-go-app-cache-10`
包名：`task`
实现文件：`cache_admission_policy.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-10` 导入实现）

## 题面

值班手册第十六页写着缓存准入的四段流程，可上周的复盘记录全是反例：一次冷启动的新键在十分钟内占满正式段，稳定键被挤去冷却；容量探针刚把水位调到紧张，准入却按上一分钟的读数继续放行；一个刚冷却的键又被当成新键重新观察，计数从零开始。问题落在模块 gsb/batch54-go-app-cache-10 的 cache_admission_policy.go，包名 task，类型 CacheAdmissionPolicy，负责按段位与水位决定新键能否进入缓存。关键方法签名保持如下：

NewCacheAdmissionPolicy(cfg AdmissionConfig) *CacheAdmissionPolicy
Config() AdmissionConfig
SetNow(now time.Time)
SetWatermark(used, capacity int) error
Watermark() WatermarkState
Admit(key string) (Admission, error)
RecordAccess(key string) (KeyEntry, error)
PromoteProbation(key string) (KeyEntry, error)
PromoteOfficial(key string) (KeyEntry, error)
Demote(key, reason string) (KeyEntry, error)
Evict(key string) error
RejectionReason(key string) (Rejection, bool)
PurgeCooling(now time.Time) (int, error)
Segment(key string) (KeyEntry, bool)
Entries() []KeyEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. SetWatermark 校验已用与总量，负数、总量非正或已用大于总量返回 ErrInvalidWatermark；水位按同一份读数分成宽松、紧张、拒绝三档，Watermark 返回最近一次读数与档位。
2. Admit 校验键非空，空白返回 ErrInvalidKey；未知键在宽松水位下进入观察段并返回允许，在紧张或拒绝水位下被拒并返回对应原因与当时水位，不落任何条目。
3. 已知观察或试用键在水位紧张时返回不允许但保留原段位与计数；已知正式键不受水位压力影响，始终允许；冷却键再次到达按冷却处理，段位保持冷却、计数不重置。
4. 条目总数达到配置容量后，新键返回不允许并给出容量已满原因，已有条目不被驱逐；正式段条目不会因为新键到来而让位。
5. RecordAccess 给观察段累计访问、给试用与正式段累计命中；不存在的键返回 ErrEntryNotFound；冷却键的访问不改变计数。
6. PromoteProbation 只接受访问次数达到观察阈值的观察键，成功后进入试用并清零命中；次数不足或段位不符返回 ErrNotPromotable；试用区占比达到上限时拒绝并返回 ErrProbationShare。
7. PromoteOfficial 只接受命中达到试用阈值的试用键，成功后进入正式；命中不足或段位不符返回 ErrNotPromotable；试用区占比达到上限时拒绝。
8. Demote 把正式或试用键降为冷却并记录原因与冷却截止时刻；已冷却返回 ErrStateConflict，观察键不可降级；冷却期内的访问不延长也不缩短冷却。
9. PurgeCooling 只把冷却截止时刻已到的键放回观察段，计数清零并清空冷却时刻，返回放回条数；未到期的键保持冷却。
10. RejectionReason 返回该键最近一次拒绝的原因与水位；Evict 移除任意段位的键，重复移除返回 ErrEntryNotFound。
11. Snapshot 保存条目段位、计数、冷却时刻与最近水位；Restore 后段位与水位保持，冷却清理仍按原截止时刻生效，载荷损坏返回 ErrBadSnapshot 且不破坏现有条目。
12. 准入、晋升、降级与冷却清理在同一临界区完成，晋升与拒绝互斥；段位转换与水位判定使用同一份水位读数；并发请求同一新键只生成一个观察条目。硬性约束：正式段不因新键被驱逐，压力只作用于观察与试用；候选段位的转换与水位判定必须共用同一快照，同一键同一时刻只能处在一个段位；观察两次访问、试用五次命中、试用区占比两成、冷却十分钟都是硬边界；导出不得看到半更新的段位表，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
