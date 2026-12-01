# batch54-go-app-search-07 / search_result_collapser

模块路径：`gsb/batch54-go-app-search-07`
包名：`task`
实现文件：`search_result_collapser.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-07` 导入实现）

## 题面

搜索结果页改版的评审会上，产品把折叠前后的两屏并排投影：左边五条同系列商品，右边只剩一条代表和一个计数角标，角标却写着折叠后的一条，运营当场指出这会让用户以为只有一件；另一组里，原来的代表被下架后整组从页面消失，计数跟着清零；还有一次，两条同分商品的代表每刷新一次就换一张脸，客服收到的截图各不相同。问题落在模块 gsb/batch54-go-app-search-07 的 search_result_collapser.go，包名 task，类型 SearchResultCollapser，负责按分组折叠结果、选出稳定代表并维护折叠前计数。关键方法签名保持如下：

NewSearchResultCollapser(cfg CollapseConfig) *SearchResultCollapser
Config() CollapseConfig
SetNow(now time.Time)
SubmitResult(doc SearchDocument) error
SetGroupKey(docKey, groupKey string) error
UpdateScore(docKey string, score float64) error
Collapse(groupKey string) (CollapsedGroup, error)
CollapseAll() ([]CollapsedGroup, error)
GroupCount(groupKey string) (int, error)
Representative(groupKey string) (SearchDocument, error)
Reselect(groupKey string) (CollapsedGroup, error)
Expand(groupKey string) ([]SearchDocument, error)
Explain(groupKey string) (CollapseExplanation, error)
DeleteResult(docKey string) error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交校验：空白键返回 ErrInvalidDocument，空白分组键返回 ErrInvalidGroupKey，分值非法返回 ErrInvalidDocument，重复键返回 ErrDuplicateResult；分组数超过上限返回 ErrGroupLimit，组内超过上限返回 ErrGroupFull，超限一律拒绝而不是悄悄丢掉后来的结果。
2. 组计数以折叠前集合为准：折叠、重选、展开都不改计数，计数只随提交、删除与改组变化。
3. 代表按组内分值降序取第一，同分按文档键字典序升序破平；同一批结果无论提交顺序如何，选出的代表必须一致。
4. 折叠只改展示：Collapse 把组置为已折叠并返回计数与代表，重复折叠幂等；CollapseAll 一次返回全部组，组之间互不影响；折叠与展开往返只改展示标记。
5. 删除结果保留组身份：计数减一；代表被删除后从剩余结果重选，组不因代表删除而消失，计数也不按折叠后条数重算。
6. 重选代表只读当前组内集合：Reselect 可重复调用，计数与组身份不变；单组重选超过上限返回 ErrReselectLimit 且代表保持不变。
7. 展开返回组内全部结果，按分值降序、同分按键升序；展开后计数不变，可以再次折叠。
8. 解释给出计数、代表、折叠状态与原因；同分破平、代表被替换和空组都要有可读原因，不能只给一个数字，解释按查询时刻生成。
9. 改组把结果迁到另一组：原组计数减一、目标组计数加一，同一结果只能属于一个组。
10. 同一结果同时匹配多个分组键时，按最先登记的分组键归属，不得在两个组里各计一次。
11. 折叠规则变更后旧代表不得沿用，下一次查询必须按新规则从当前集合重选代表。
12. 组内全部结果被删除后，组转为空组并保留在解释里，计数为零，不静默消失。硬性约束：组计数永远取折叠前集合，重选与展开不得改写；同分必须用文档键破平，结果对提交顺序不敏感；分组总数、单组结果数与单组重选次数都是硬上限，超限拒绝且不改动已有分组；折叠、删除、改组与重选在同一临界区完成，快照恢复后组身份、计数与代表保持一致，任何一层都不得出现半折叠的组。

## 运行方式

```bash
go test ./...
```
