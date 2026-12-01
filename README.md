# batch54-go-app-cache-04 / cache_warmup_progress

模块路径：`gsb/batch54-go-app-cache-04`
包名：`task`
实现文件：`cache_warmup_progress.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-04` 导入实现）

## 题面

凌晨三点，缓存预热计划在源站限流后被值班同学手动中止，交接记录写着可续跑。续跑却把已提交的两千多条重取一遍，源站配额中午见底；反压期间低优先队列仍在抢额度，已领取条目因计划中止被丢弃，执行者手里的令牌再也结算不了。问题落在模块 gsb/batch54-go-app-cache-04 的 cache_warmup_progress.go，包名 task，类型 CacheWarmupProgress。关键方法签名保持如下：

NewCacheWarmupProgress(cfg WarmupConfig) *CacheWarmupProgress
Config() WarmupConfig
SetNow(now time.Time)
CreatePlan(planID string, entries []WarmupEntry) (WarmupPlan, error)
ClaimBatch(planID, workerID string, max int) ([]WarmupClaim, error)
CommitEntry(planID, tokenID string) (WarmupItemState, error)
ReportBackpressure(planID string, active bool) (WarmupPlan, error)
Bitmap(planID string) (WarmupBitmap, error)
AbortPlan(planID, reason string) (WarmupPlan, error)
ResumePlan(planID string) (WarmupPlan, error)
PlanState(planID string) (WarmupPlan, bool)
ExpireTokens(planID string, limit int) (int, error)
TokenState(tokenID string) (WarmupToken, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建计划校验标识、条目与优先级：空标识 ErrInvalidPlanID、无条目 ErrEmptyPlan、重复键 ErrDuplicateKey、优先级非高或低 ErrInvalidPriority；超条目上限 ErrEntryLimit、重复计划 ErrPlanExists；新计划运行中、代际一，条目全部待取。
2. 领取按优先级从高到低、同级按登记顺序发放；每次领取带计划代际并生成唯一令牌，到期为当前时刻加有效期；同一条目同一时刻只有一张有效令牌，已领取条目不会被再次领到。
3. 领取受两级硬顶：已领取未提交数不得超暂存上限，超出 ErrStagedLimit；未结算令牌数不得超并发上限，超出 ErrConcurrencyLimit；批大小非正 ErrInvalidClaimSize，执行者为空 ErrInvalidWorkerID；超过剩余额度时按剩余额度发放。
4. 提交把条目从已取推进到已提交并同时结算令牌，位图已取减一、已提交加一；提交已结算令牌返回 ErrTokenSettled 且位图不变；未知令牌 ErrTokenNotFound，未知计划 ErrPlanNotFound。
5. 位图按优先级分片给出待取、已取、已提交计数，计划视图给出总数、已领取与已提交；已提交条目永久跳过。
6. 报告反压把计划切到受限，领取只发放高优先条目且未结算令牌上限降为二；解除反压回到运行并恢复低优先领取；受限期间已领取条目仍可提交结算，不因反压被丢弃。
7. 令牌过期扫描只处理未结算令牌：条目仍为已取时退回待取、已取减一并把令牌标记过期，提交返回 ErrTokenExpired；已提交条目不受过期影响，其令牌提交时已结算，扫描既不计过期数也不回退位图。
8. 中止计划把运行中或受限计划转为已中止并保留位图，之后领取返回 ErrPlanAborted；对已中止计划再次中止返回 ErrPlanAborted，对已完成计划中止返回 ErrPlanNotRunning。
9. 续跑只接受已中止计划：代际加一、计划回到运行，已提交条目保持提交，已取未提交条目退回待取等待重新领取；对运行中或已完成计划续跑返回 ErrPlanNotAborted。
10. 全部条目提交后计划转已完成，此后领取与反压报告返回 ErrPlanNotRunning。
11. 快照保存计划、位图、代际与令牌；恢复后已提交条目仍跳过、未结算令牌仍可结算、计数与代际不变；载荷损坏返回 ErrBadSnapshot 且当前内容不变。
12. 单计划条目五万、并发十六、暂存两千、令牌有效期为硬配置；反压下的并发二不得被单次领取突破。硬性约束：领取、提交、中止与续跑在同一临界区完成，同一条目只有一张有效令牌；位图与令牌结算原子推进，提交成功后过期扫描不得回退条目；快照恢复要么全成要么全不成，重启后已提交条目不得重取；条目数、并发数、暂存数与令牌有效期都是硬上限。

## 运行方式

```bash
go test ./...
```
