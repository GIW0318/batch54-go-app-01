# batch54-go-app-cache-08 / cache_purge_manifest

模块路径：`gsb/batch54-go-app-cache-08`
包名：`task`
实现文件：`cache_purge_manifest.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-08` 导入实现）

## 题面

运维手册上写着按标签清理缓存分四步：冻结清单、打标记、分批删除、必要时中止。上周照着做了两遍，还是出了三件事：冻结之后业务又写进同名的键，被旧清单一起删了；重试第二批时删除计数翻倍，值班同学以为清理了双倍数据；已经打上标记的键，读请求仍返回旧值，用户看到的价格比页面上的还旧。问题落在模块 gsb/batch54-go-app-cache-08 的 cache_purge_manifest.go，包名 task，类型 CachePurgeManifest，负责清理清单的冻结、批次代际校验与清理中的读语义。关键方法签名保持如下：

NewCachePurgeManifest(cfg PurgeConfig) *CachePurgeManifest
Config() PurgeConfig
Write(key, value string) (int, error)
Read(key string) (ReadResult, error)
CreatePlan(spec PurgeSpec) (PurgePlan, error)
Freeze(planID string) (PurgePlan, error)
AppendKeys(planID string, keys []string) (PurgePlan, error)
Manifest(planID string) ([]string, error)
MarkBatch(planID string, batch int) (BatchOutcome, error)
DeleteBatch(planID string, batch int) (BatchOutcome, error)
Abort(planID string) (PurgePlan, error)
Resume(planID string) (PurgeProgress, error)
Progress(planID string) (PurgeProgress, error)
KeyState(key string) (KeyStatus, bool)
ReuseManifest(planID, newPlanID string) (PurgePlan, error)
ActivePlans() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 写入校验键与值，空白键返回 ErrInvalidKey，空白值返回 ErrInvalidValue；每次写入把该键版本加一并保存值。
2. 创建计划校验标识与清单：空白标识返回 ErrInvalidPlanID，清单为空返回 ErrEmptyManifest，重复标识返回 ErrPlanExists；新计划处于草稿、代际为零；清单内重复键按首次出现去重并保持顺序；去重后超过键数上限返回 ErrKeyLimit；尚未结束的草稿、已冻结与清理中计划合计到顶返回 ErrActivePlanLimit。
3. 冻结只作用于草稿计划，成功后计划代际加一并记录此刻每个清单键的版本；重复冻结返回 ErrStateConflict；冻结后追加键返回 ErrManifestFrozen。
4. 标记批次只作用于已冻结或清理中的计划，草稿返回 ErrPlanNotFrozen，已中止返回 ErrPlanAborted，已完成返回 ErrPlanCompleted，批次号超出范围返回 ErrBatchOutOfRange。
5. 标记把计划推进到清理中，并把该批次里状态为待清理、且键版本与冻结时一致的键置为已标记；版本不一致的键跳过并计入跳过数，值保持不变；已标记的键再次标记也计为跳过。
6. 读请求遇到已标记的键返回清理中且不带值；其余键按是否存在返回命中或未命中，命中结果带当前值与版本。
7. 删除批次只处理已标记且版本仍一致的键，成功删除并计入删除数；未标记、版本不一致或已删除的键跳过；同一批次重复执行计数不增加。
8. 进度总数为清单键数，标记数与删除数为累计值，批次数按批大小向上取整，下一批次取首个未完全删除的批次；全部删除后计划转入已完成。
9. 续跑把已冻结计划推进到清理中并返回进度，不重置批次指针；草稿、已中止与已完成计划分别返回 ErrPlanNotFrozen、ErrPlanAborted、ErrPlanCompleted。
10. 中止把冻结或清理中的计划转为已中止；清单保留只读，之后标记、删除、续跑都返回 ErrPlanAborted。
11. 用已完成计划创建新计划时，新计划为草稿、代际归零并复制同一份键；源计划未完成返回 ErrPlanNotCompleted，已中止返回 ErrManifestAborted，新标识已存在返回 ErrPlanExists。
12. 导出保存计划状态、代际、清单、批次进度、键标记与值版本；恢复后进度与标记保持一致，载荷损坏返回 ErrBadSnapshot 且现有计划不变。硬性约束：冻结、标记、删除、中止与续跑在同一临界区完成，同一批次并发标记只记一次；导出不得看到半批标记，恢复要么全成要么全不成；单计划键数、单批键数与活跃计划数是硬上限，超限必须拒绝而不是静默省略。

## 运行方式

```bash
go test ./...
```
