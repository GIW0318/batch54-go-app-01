# batch54-go-app-search-09 / search_index_router

模块路径：`gsb/batch54-go-app-search-09`

包名：`task`

实现文件：`search_index_router.go`

用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-09` 导入实现）

## 题面

周三下午的查询接口评审会上，前端把两张表并排投在屏幕上：左边是计划选中的三个索引，右边是实际回包的索引结果。一个慢索引超时后，页面既显示部分结果又把缺口当成空结果；另一条查询里三个索引全部失败，接口仍回成功和空列表。问题落在模块 gsb/batch54-go-app-search-09 的 search_index_router.go，包名 task，类型 SearchIndexRouter，负责索引登记、路由计划固定、单索引结果收集与整体汇总。关键方法签名保持如下：

NewSearchIndexRouter(cfg RouterConfig) *SearchIndexRouter
Config() RouterConfig
RegisterIndex(spec IndexSpec) error
Indexes() []IndexSpec
Coverage(fields []string) []string
PlanRoute(queryID string, fields []string) (RoutePlan, error)
FreezePlan(queryID string) (RoutePlan, error)
Plan(queryID string) (RoutePlan, bool)
ReportIndex(queryID, indexName string, outcome IndexOutcome) (IndexResult, error)
MarkTimeout(queryID, indexName string) (IndexResult, error)
Summarize(queryID string) (QueryResult, error)
Result(queryID string) (QueryResult, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记索引要求名称非空白、字段集非空、代价非负，名称空白返回 ErrInvalidIndex，字段为空返回 ErrInvalidFields，代价为负返回 ErrInvalidCost；重复名称返回 ErrIndexExists，超过索引登记上限返回 ErrIndexLimit；索引列表按名称排序返回副本。
2. 覆盖查询返回所有能覆盖任一请求字段的索引名，按名称排序；没有任何索引覆盖的字段不进入覆盖结果。
3. 生成路由计划要求查询标识非空白、字段集非空，同一标识重复建计划返回 ErrQueryExists；计划初始为待选，选出索引后进入待固定。
4. 选索引按代价从低到高，只选能为尚未覆盖字段增加覆盖的索引，同价按名称排序；目标索引数超过配置上限返回 ErrIndexLimit；仍有字段无人覆盖返回 ErrUncoveredField。
5. 固定计划只对待选计划生效，成功后计划为已固定并记录固定时刻；固定后再登记更便宜的索引不得改变旧计划的索引集合，再次生成计划返回已固定计划。
6. 上报单索引结果只接受已固定计划中的索引，计划未固定返回 ErrPlanNotFrozen，索引不在计划内返回 ErrIndexNotPlanned，同一索引重复上报返回 ErrIndexAlreadyReported，查询不存在返回 ErrPlanNotFound，已成功索引不得重查。
7. 单索引耗时超过配置超时即记为超时，超时索引携带的文档整份丢弃并计入缺口；结果带错误信息记为失败；只有未超时且无错误的结果记为成功。
8. 汇总要求计划内每个索引都已上报，仍有等待中的索引返回 ErrQueryIncomplete；汇总不清空已记录结果，也不重新执行任何索引。
9. 成功结果按文档键去重，同一键保留排序分更高的一条；合并后按排序分从高到低、同分按键升序排列，总数超过上限时按该顺序保留前若干条。
10. 全部索引成功时整体为完成且无缺口；部分成功、部分超时或失败时整体为部分完成，缺口按索引名列出；全部索引超时或失败时整体为失败并附各索引错误，不得降级成部分完成或空结果。
11. 计划、索引结果、固定时刻与已汇总结果都要能导出；恢复后已固定计划不得重新选索引，已成功索引不得重查，载荷损坏返回 ErrBadSnapshot 且保留现有内容。
12. 硬性约束：计划一旦固定，索引集合与查询字段不得因单索引状态变化而重选；超时与失败只标缺口，不影响其他成功索引；目标索引数、单索引超时与部分结果条数都是硬上限；并发上报与汇总只能看到完整结果，导出不得出现半更新计划。

## 运行方式

```bash
go test ./...
```
