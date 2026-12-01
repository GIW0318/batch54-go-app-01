# batch54-go-app-search-02

模块路径 `gsb/batch54-go-app-search-02`，包名 `task`，核心文件 `search_saved_query_budget.go`，类型 `SearchSavedQueryBudget`。

## 题面

<!-- prompt:start -->
周一上午的运营周报会上，同一张保存搜索给出了三种数字：上周还带分面计数的报表这周全空；另一张报表的排序忽然只剩一个字段；还有一张说结果比上季度少了一截，却没人说得清少在哪里。运营只能把三张报表都标成待核对，周会推迟。追下去发现求值没有预算概念，扫描量、排序字段和分面数被一次性放开，超额时各段各自降级，又都写成了完整结果。问题落在模块 gsb/batch54-go-app-search-02 的 search_saved_query_budget.go，包名 task，类型 SearchSavedQueryBudget，负责保存搜索的求值预算、分级降级、结果结算与跨级比较。关键方法签名如下：

NewSearchSavedQueryBudget(cfg BudgetConfig) *SearchSavedQueryBudget
Config() BudgetConfig
RegisterQuery(queryID string, scanRows int64, sortFields, facetCount int) (SavedQuery, error)
BeginEvaluation(queryID string) (Evaluation, error)
AllocateBudget(evalID string) (EvalBudget, error)
ExecuteQuery(evalID string, rows []SearchRow) (Execution, error)
RecordDegradation(evalID string, level int) (Evaluation, error)
Settle(evalID string, timedOut bool) (Evaluation, error)
Compare(leftEvalID, rightEvalID string) (Comparison, error)
Level(evalID string) (int, bool)
BudgetRemain(evalID string) (int64, error)
Results(evalID string) ([]SearchRow, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册保存搜索校验标识、扫描量、排序字段与分面数：空标识返回 ErrInvalidQuery，重复返回 ErrQueryExists，扫描量非正或字段数为负返回 ErrInvalidNeed；排序字段与分面数为零表示不需要该能力。
2. 保存搜索数量受配置上限约束，超限返回 ErrQueryLimit 且不落库。
3. 触发求值前要确认搜索存在，未知返回 ErrQueryNotFound；同一搜索同时只允许一个进行中的求值，第二次返回 ErrEvalInFlight，求值标识由服务分配，新求值状态为 queued。
4. 分配预算按档位从小到大挑第一个能覆盖扫描量的档：严格小于档上限才算覆盖，刚好等于上限要落到下一档；三档都覆盖不了返回 ErrBudgetInsufficient；重复分配返回 ErrBudgetAllocated；配置里的三档扫描上限逐档放大。
5. 执行前必须已分配预算，否则返回 ErrEvalState；送进来的行数超过本档扫描上限返回 ErrScanOverBudget 且状态不变。
6. 执行按固定顺序降级：分面数超出预算先去掉分面记为 L1；排序字段仍超出预算再去掉多字段排序记为 L2；不允许先砍排序再砍分面；每一级只去掉它对应的那一段能力，其他部分保持可用。
7. L1 结果不带分面计数，多字段排序照常；L2 结果只保留单字段排序，分面一并去掉；排序默认按得分降序、新鲜度降序、标识升序，L2 只保留得分与标识。
8. 降级等级与结果同批持久化；RecordDegradation 只能逐级下移，跳级返回 ErrLevelSkip，同级重复返回 ErrLevelConflict，回退返回 ErrLevelRegression；等级只增不减，结算之后不再接受新的降级请求。
9. 结算分已结算与失败两种：超时一律记为 failed，不记为降级成功；未执行就结算返回 ErrEvalNotExecuted，重复结算返回 ErrEvalSettled。
10. 失败或未结算的求值不许查结果、不参与比较，失败求值返回 ErrEvalFailed；跨等级比较返回不可比较并给出原因；同等级比较返回差异条数，差异以两侧行标识集合的对称差计。
11. 预算余量返回本档扫描上限减去声明扫描量；导出与恢复保留档位、等级与结果，恢复后等级与结果可继续查询，损坏数据返回 ErrBadSnapshot。硬约束：预算档固定三档，结果上限一万条，等级只升不降；求值、降级与结算在同一临界区完成，导出不得看到半份结果；同一搜索的求值串行推进，并发触发只能有一个成功。
<!-- prompt:end -->

## 运行方式

在包目录执行：

```
go test ./...
```

模块声明见 `go.mod`，测试位于 `tests/test_search_saved_query_budget_test.go`。
