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
