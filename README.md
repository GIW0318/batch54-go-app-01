# batch54-go-app-search-06 / search_reindex_divergence

模块路径：`gsb/batch54-go-app-search-06`
包名：`task`
实现文件：`search_reindex_divergence.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-06` 导入实现）

## 题面

搜索质量周报上，重建任务连续三天标着差集已清空，可抽查仍能搜到版本落后的商品，删除的商品也还挂在结果里；发布当天又有文档版本冲突被当成一致，运维翻遍报表只看到总条数为零。评审会上大家承认，重建的完成条件一直写成了条数，而不是逐个商品文档比较出来的差集。问题落在模块 gsb/batch54-go-app-search-06 的 search_reindex_divergence.go，包名 task，类型 SearchReindexDivergence，负责按文档键维护追平差集并判定可发布。关键方法签名保持如下：

NewSearchReindexDivergence(cfg ReindexConfig) *SearchReindexDivergence
Config() ReindexConfig
SetNow(now time.Time)
StartTask(taskID string) (ReindexTask, error)
CaptureChange(taskID string, change DocChange) (int, error)
ReportIndexed(taskID string, docID string, version int, deleted bool) error
ComputeDivergence(taskID string) (DivergenceReport, error)
ListDivergences(taskID string) []Divergence
RewriteDocument(taskID, docID string) (Divergence, error)
MarkConflict(taskID, docID, reason string) (Divergence, error)
SampleStability(taskID string) (StabilityResult, error)
TaskState(taskID string) (ReindexTask, bool)
PendingChanges(taskID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开始重建校验任务标识，空白返回 ErrInvalidTask，重复返回 ErrTaskExists；活动重建数到配置上限返回 ErrConcurrencyLimit；新任务处于构建态，计数全部为零。
2. 捕获变更校验文档键与版本，空白或非正版本返回 ErrInvalidChange；已可发布任务返回 ErrTaskPublished；捕获队列达到上限返回 ErrCaptureBacklog 并标记任务降级；捕获成功累加计数。
3. 上报索引版本写入重建侧文档视图，供后续比较使用；已可发布任务拒绝上报；上报本身不算源变更，不重置采样计数。
4. 计算差集逐个商品文档比较：源有索引无记缺失，索引版本落后记版本落后，索引版本超前或删除标记相反记冲突；源已删除而索引未删除必须记为缺失差项。
5. 差集按三类分别计数并给出总数与是否为空；总数超过配置上限返回 ErrDivergenceLimit，原差集与状态不变。
6. 差项按文档键升序返回副本；比较成功后任务进入收敛态，差集条数写入任务，待比较队列清零。
7. 补写只能作用于差集中存在的文档；源版本在计算后变化返回 ErrSourceMoved 且索引不变；补写成功按源版本写入并包含删除标记，返回记录标为已补写并带写入版本，随后把该差项移出差集，补写计数累加。
8. 标记冲突要求文档在源侧存在，重复标记返回 ErrConflictExists；冲突即使两侧版本相等也留在差集里，直到补写完成才移除。
9. 采样只允许收敛态任务，未计算过返回 ErrTaskState；每次采样重新比较，差集为空才把空采样计数加一，达到配置次数后任务标记可发布。
10. 差集非空时采样把空采样计数清零；采样期间捕获到新变更也立即清零，同一文档反复变更时从最后一次变更重新累计。
11. 已可发布任务拒绝捕获、上报、计算、补写与采样；发布后并发名额释放，新任务可以开始。
12. 快照保存任务状态、源与索引两侧文档视图、差集、冲突理由与空采样计数；恢复后按原差集继续，载荷损坏返回 ErrBadSnapshot；冲突文档的源版本回滚时按回滚后的版本重新比较。硬性约束：捕获、上报、比较、补写与采样在同一临界区完成，同一文档不能在差集里重复出现；发布判定必须同时满足差集为空与连续三次空采样；差集上限、捕获队列长度与重建并发都是硬上限，超限不得静默丢弃；导出不得看到半更新的文档视图，恢复要么全成要么全不成，重启后采样计数与已发布状态不得回退。报表复核时请把缺失、落后、冲突三栏与商品文档键逐条对齐，并写明哪一次采样让任务从收敛转为可发布。

## 运行方式

```bash
go test ./...
```
