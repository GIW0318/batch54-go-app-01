# batch54-go-app-search-01 / search_facet_planner

模块路径：`gsb/batch54-go-app-search-01`
包名：`task`
实现文件：`search_facet_planner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-01` 导入实现）

## 题面

运营在筛选面板上勾选品牌甲之后，页面反而少了一批商品：品牌面里甲的计数从 320 掉到 210，乙的计数也跟着掉；同一面里再勾上乙，结果直接归零；另一个页面刚算完计数就有人改了选择，结果集和计数拼在一起时差了一个版本，明细与数字对不上。问题落在模块 gsb/batch54-go-app-search-01 的 search_facet_planner.go，包名 task，类型 SearchFacetPlanner，负责登记分面、维护选择、按口径计算计数并返回同一版本的结果集。关键方法签名保持如下：

NewSearchFacetPlanner(cfg FacetConfig) *SearchFacetPlanner
Config() FacetConfig
RegisterFacet(spec FacetSpec) (FacetInfo, error)
RetireFacet(name string) error
Facets() []FacetInfo
Select(facet string, values []string) (SelectionState, error)
ClearFacet(facet string) error
ClearAll() error
SelectionVersion() int
Selections() []SelectionState
ComputeCounts() (FacetCounts, error)
Query() (SearchResult, error)
QueryWithCounts() (SearchView, error)
Join(result SearchResult, counts FacetCounts) (SearchView, error)
ExplainCounts(facet string) (FacetExplanation, error)
CountVersions() []int
CountsAt(version int) (FacetCounts, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记分面校验名称、取值与数量：空白名称返回 ErrInvalidFacet，重复名称返回 ErrFacetExists，超过分面上限返回 ErrFacetLimit；取值重名返回 ErrDuplicateValue，单面取值超过上限返回 ErrValueLimit。
2. 下线分面只允许对已登记分面调用，未知名称返回 ErrFacetNotFound；下线后该分面退出结果与计数，若它正被选中则一并清除选择并递增过滤版本。
3. 提交选择要求分面已登记且未下线，取值属于该分面，未知取值返回 ErrUnknownValue；同一选择重复提交不递增版本，选择变化才递增。
4. 同一分面多选取并集，跨分面取交集；结果集按商品标识升序，总数与去重后的标识数一致，没有选择时返回全部出现过的商品。
5. 每个分面的计数排除自身选择、保留其他分面的选择；计数覆盖该分面的全部取值，取值为零的项也要保留并给出零。
6. 计数按分面登记顺序、面内取值顺序输出；结果集与全部分面计数处于同一过滤版本，查询时不得混用两个版本。
7. 计算计数按当前版本生效并留存快照，同一版本重复计算返回同一份结果；超过保留版本数时先丢弃最旧的版本。
8. 结果与计数拼合先比对版本，任一方版本与当前过滤版本不一致或两者不同版本时返回 ErrVersionConflict，不返回拼合结果。
9. 清空单个分面在没有选择时不递增版本，有选择时移除选择并递增一次；清空全部分面只递增一次版本，与逐个清空不同。
10. 同一分面选择全部取值时，结果集等于只受其他分面约束的集合，该面计数按各取值自身规模给出，不因全选而放大或归零。
11. 某分面取值为空仍参与跨面交集，与之相交的结果为零，其他分面计数也按交集口径归零，不得把它当作没有选择处理。
12. 选择引用已下线分面时返回 ErrFacetRetired 并保持原选择与版本不变；计数解释给出被排除的分面、保留的分面与当前版本；导出保存分面、选择、版本与保留计数，恢复要么全成要么全不成，载荷损坏返回 ErrBadSnapshot。硬性约束：选择变更、版本递增与计数口径替换必须原子，读侧只能看到完整旧口径或完整新口径；结果集与全部分面计数共用同一过滤版本，跨版本拼合一律拒绝；分面上限 32、每面取值上限 500、保留版本 5；已下线分面不参与任何计数与结果。把选中品牌前后品牌面的计数对照、结果版本与计数版本冲突的拒绝记录、同面全选与空分面参与交集的口径说明一并交出；版本递增与快照恢复用脚本再走一遍。

## 运行方式

```bash
cd batch54-go-app-search-01
go test ./...
```

只使用 Go 标准库，`go build ./...`、`go vet ./...`、`gofmt -l .` 均须干净。

## 口径复核脚本

```bash
bash scripts/verify.sh
```

脚本先运行 `scripts/verify`（`package main`，仅使用 Go 标准库与本模块导出 API），以断言方式重放全部关键口径，再执行 `go test ./... -count=1`。回放覆盖：

- 选中品牌前后品牌面计数对照（320/260/120/0 规模场景，本面排除自身选择）；
- `Join` 结果版本与计数版本不一致、两者不同版本时的 `ErrVersionConflict` 拒绝记录；
- 同一分面全选等价于只受其他分面约束、计数不放大不归零；
- 零成员取值参与跨面交集导致结果与其他分面计数归零；
- 版本递增/重复提交/单清/全清/下线的版本语义，以及 `ErrFacetRetired`、`ErrUnknownValue`、`ErrFacetNotFound` 拒绝；
- 快照导出分面、选择、版本与保留计数，恢复全成或全不成、损坏载荷返回 `ErrBadSnapshot`；
- 保留版本上限 5 时最旧版本先淘汰、同版本重复计算返回同一份快照。

生成的对照与口径说明写入 `artifacts/facet_verification_report.md`，快照样例写入 `artifacts/facet_snapshot_sample.json`。

说明：随仓 `tests/test_search_facet_planner_test.go` 的 `TestSelectVersionSemantics` 原把已登记的 `brand/丙` 当作“未知取值”提交，与同一文件 `catalogPlanner` 登记 `丙` 以及 `TestQueryWithCountsSameVersion` 的顺序断言矛盾；已将该负向用例的取值改为目录中不存在的 `丁`（一行改动），测试意图与覆盖不变，其余用例原样未动。
