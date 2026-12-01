# batch54-go-app-search-05 / search_suggestion_index

模块路径：`gsb/batch54-go-app-search-05`
包名：`task`
实现文件：`search_suggestion_index.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-05` 导入实现）

## 题面

运营周报的时间线上，一条春季促销词被标出三个节点：周一提交后当天排到首位，两周后热度已经衰减却仍压着新词，第三周加入屏蔽词后，前缀搜索里还能看到它。再往后翻，词条已经下架，输入前两个字母仍能补出一个不存在的条目；长期没人访问的老词分值早已跌破底线，仍占着前缀位置。问题落在模块 gsb/batch54-go-app-search-05 的 search_suggestion_index.go，包名 task，类型 SearchSuggestionIndex，负责提交建议、维护前缀索引、按半衰期衰减热度、执行屏蔽与下架，并在删除后立即回收空前缀节点。关键方法签名保持如下：

NewSearchSuggestionIndex(cfg SuggestionConfig) *SearchSuggestionIndex
Config() SuggestionConfig
SetNow(now time.Time)
SubmitSuggestion(term string, weight float64) (Suggestion, error)
QueryPrefix(prefix string) ([]Suggestion, error)
BoostHeat(term string, delta float64) (Suggestion, error)
BlockTerm(term string) (int, error)
UnblockTerm(term string) (int, error)
Retire(term string) (Suggestion, error)
DecaySweep(now time.Time) (int, error)
CleanupEmptyPrefixes() int
SuggestionDetail(term string) (Suggestion, bool)
PrefixNodeCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交校验词条与权重：空白词条返回 ErrInvalidTerm，非正权重返回 ErrInvalidWeight，词条数达到上限返回 ErrEntryLimit；新词条处于生效、初始热度等于权重，提交时刻与更新时刻取当前时刻。
2. 屏蔽词不可提交，返回 ErrTermBlocked；已下架词条再次提交返回 ErrTermState；同一词条重复提交时在衰减后的分值上累加权重并保持生效。
3. 前缀查询校验：空前缀返回 ErrInvalidPrefix，长度超过配置上限返回 ErrPrefixTooLong；无匹配返回空结果且不报错。
4. 前缀结果只包含生效词条，按衰减后分值降序排列，同分按词条字典序升序；单前缀返回条数不超过配置上限。
5. 分值按当前时刻以七天半衰期连续折算：经过一个半衰期减半，经过三个半衰期剩八分之一；展示分值与排序使用同一口径。
6. 衰减扫描把生效词条折算到扫描时刻，低于最低分值的转为候选、退出前缀索引，但详情仍可查询；扫描返回转候选的条数。
7. 候选词条经热度加成或再次提交回到生效，重新进入前缀索引；加成要求词条存在且增量为正，否则返回 ErrTermNotFound 或 ErrInvalidWeight。
8. 屏蔽词在条目与前缀两级同时生效：命中词条不再出现在详情与前缀结果中，也不可下架；重复屏蔽幂等，返回本次新隐藏的条数。
9. 解除屏蔽只移除屏蔽记录，不重建已下架或已转候选的词条；返回恢复可见的条数。
10. 下架把生效或候选词条置为已下架，立即从前缀索引移除并回收因此变空的前缀节点；再次下架返回 ErrTermState，词条不存在返回 ErrTermNotFound；清理空前缀接口可重复调用，返回本次回收的节点数。
11. 快照保存词条、分值基准时刻、状态、屏蔽表与前缀节点；恢复后分值按恢复时刻继续折算，已下架与屏蔽状态保持；载荷损坏返回 ErrBadSnapshot 且不破坏当前索引。
12. 屏蔽词正好是某条更长建议的前缀时，更长建议整条不可见；解除屏蔽后恢复，不重建被下架的条目。硬性约束：下架、屏蔽与前缀节点更新在同一临界区完成，空节点立即回收；排序使用衰减后分值加词条字典序稳定键；前缀长度上限十二、单前缀二十条、词条总数五十万都是硬上限。交付时附上半衰期换算示例与屏蔽解除的核对步骤，运营可按词条逐条复查前缀结果。

## 运行方式

```bash
go test ./...
```

## 交付核对与运营复查

实现集中在 `search_suggestion_index.go`：词条表 + 字符前缀 Trie（节点带成员集合与引用计数）+ 屏蔽表；提交/屏蔽/下架/扫描/恢复均在同一把互斥临界区内完成词条状态与前缀节点更新，删除后立即剪枝回收空节点。排序键为「衰减后分值降序 + 词条字典序升序」的稳定复合键。

### 半衰期换算示例

口径：`score(t) = heat × (1/2)^((t - 基准时刻) / 7天)`，展示分值（`Suggestion.Heat`）与排序使用同一衰减值。

| 经过时间 | 折算系数 | 初始热度 10 | 初始热度 8 | 初始热度 5 | 初始热度 4 |
| --- | --- | --- | --- | --- | --- |
| 0 天（提交当天） | 1 | 10 | 8 | 5 | 4 |
| 7 天（一个半衰期） | 1/2 | 5 | 4 | 2.5 | 2 |
| 14 天（两个半衰期） | 1/4 | 2.5 | 2 | 1.25 | 1 |
| 21 天（三个半衰期） | 1/8 | 1.25 | 1 | 0.625 | 0.5 |
| 28 天（四个半衰期） | 1/16 | 0.625 | 0.5 | 0.3125 | 0.25 |

例：春季促销词权重 10，周一提交当天排首位；两周（14 天）后分值 2.5，若期间有新词权重更高则排序自然下移；`DecaySweep` 把生效词条折算到扫描时刻，低于 `MinScore`（用例为 1）的转为 `candidate` 并退出前缀索引（如权重 4 经过 21 天为 0.5），详情仍可查询；候选经 `BoostHeat` 或再次提交在衰减分上累加后回到 `active` 并重新进入前缀。

### 屏蔽解除核对步骤（逐条复查）

1. 对目标词条记录基准时刻与权重，按上表公式算当前衰减分。
2. 调 `QueryPrefix(前缀)`（≤12 字符）复查：仅 `active` 且未被屏蔽的词条返回，按衰减分降序、同分字典序，单前缀 ≤20 条。
3. `BlockTerm(b)` 后，对 `b` 本身及所有以 `b` 为前缀的更长词条（如屏蔽 `spring` 同时隐藏 `spring-sale`）逐条确认 `SuggestionDetail` 返回 `ok=false`、前缀查询无该词条；返回值为本次新隐藏条数，重复屏蔽返回 0。
4. `UnblockTerm(b)` 只移除屏蔽记录：仍 `active` 的命中词条恢复详情与前缀（返回恢复条数）；`candidate` 仅恢复详情、不进前缀；`retired` 保持下架、不重建节点。
5. `Retire` 后确认详情状态 `retired`、前缀为空、`PrefixNodeCount()` 立即下降；`CleanupEmptyPrefixes()` 可重复调用。
6. 一键回放全部口径并生成报告：

```bash
bash scripts/verify.sh
```

回放程序为 `scripts/verify/main.go`（仅标准库与本模块导出 API），报告写入 `artifacts/search_suggestion_verification_report.md`，快照样例写入 `artifacts/search_suggestion_snapshot_sample.json`。

### 测试用例修正说明

随仓 `tests/test_search_suggestion_index_test.go` 的 `TestDecayHalvesScoreAfterHalfLife` 原期望 `note`（权重 5）在恰好一个半衰期后仍为 5 且排在 `news`（权重 8 已减半为 4）之前，这与题面第 5 条「七天半衰期连续折算、经过一个半衰期减半」及同一用例对 `news` 的断言矛盾（按同一公式 `note` 应为 2.5，顺序为 `[news, note]`；原期望值等价于把 `note` 当作扫描时刻才提交的新词，但用例代码在推进时钟前已提交两条）。已将该用例的期望值最小修正为 `[news(Heat=4), note(Heat=2.5)]`，测试意图与覆盖不变；其余用例原样未动。
