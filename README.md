# batch54-go-app-search-10

模块路径：gsb/batch54-go-app-search-10
包名：task
源文件：search_ranking_statistics.go
测试文件：tests/test_search_ranking_statistics_test.go
核心类型：SearchRankingStatistics

## 题面

周一上午的搜索质量复核会上，运营把同一组关键词在十分钟内查了三次：第一次按销量排出的前五名，十分钟后变成了另一批商品；第二次查询时统计已经过了有效期，结果仍沿用旧权重；第三次切到兜底顺序，同一关键词两次查询的前十名顺序又对不上。复核会最后归到一处：查询开始时没有固定统计快照与排序来源。问题落在模块 gsb/batch54-go-app-search-10 的 search_ranking_statistics.go，包名 task，类型 SearchRankingStatistics。关键方法签名保持如下：

NewSearchRankingStatistics(cfg SearchConfig) *SearchRankingStatistics
Config() SearchConfig
SetNow(now time.Time)
RegisterStatistic(item StatisticItem) (StatisticItem, error)
RefreshStatistics(items []StatisticItem) (int, error)
BuildSnapshot() (RankingSnapshot, error)
SnapshotInfo(snapshotID string) (RankingSnapshot, bool)
CurrentSnapshot() (RankingSnapshot, bool)
ExecuteQuery(query RankingQuery) (QueryResult, error)
QuerySource(queryID string) (string, bool)
MarkFallback(snapshotID, reason string) (RankingSnapshot, error)
EvictSnapshots() (int, error)
StatisticCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记统计校验文档标识，空白返回 ErrInvalidDocumentID；同一文档重复登记按更新处理，统计项数到顶返回 ErrStatisticLimit；登记不改变已有快照。
2. 刷新统计先校验整批条目，空白标识返回 ErrInvalidDocumentID，批内重复返回 ErrDuplicateDocument，合并后超过上限返回 ErrStatisticLimit；成功刷新使采集代际加一并返回写入条数，旧快照内容不变。
3. 构建快照要求至少一条统计，否则返回 ErrNoStatistics；快照标识按构建顺序编号 snap-1、snap-2，采集代际初始为一，记录生效时刻、条目数，到期时刻为构建时刻加配置有效期，初始为生效。
4. 保留份数到顶时淘汰最早一份，已记录结果不变；当前快照为最近构建的一份；被淘汰快照查询返回 ErrSnapshotNotFound。
5. 执行查询校验标识与条数：空白或重复标识返回 ErrInvalidQuery 或 ErrQueryExists，排序字段只允许销量、库存、评分、上新，其他返回 ErrInvalidSortField，条数非正返回 ErrInvalidLimit；无快照返回 ErrNoSnapshot。
6. 统计来源的排序按所选字段降序，同值按文档标识升序，名次从一开始连续编号；结果同时记录固定下来的快照标识与排序来源。
7. 查询开始时快照已过有效期或已被标记过期，先把快照状态置为过期，整条查询切到兜底顺序，排序来源记为兜底，结果标记为非最优；不得新旧权重混排。
8. 兜底顺序按固定兜底字段升序、同字段按文档标识升序，同一快照上的两次兜底查询必须给出完全相同的顺序；兜底字段为空的条目按文档标识参与兜底，不得丢弃。
9. 查询开始后固定快照与来源；期间刷新统计或构建新快照，只影响之后的查询，已返回结果与已记录来源保持不变。
10. 标记兜底只作用于生效快照，记录原因并把状态改为过期，之后再来的查询走兜底；对已过期快照重复标记返回 ErrSnapshotState。
11. 淘汰快照清掉已过期或已兜底的快照并返回条数，仍在生效的当前快照不在此列。
12. 快照保存统计项、采集代际、快照表与已执行查询；恢复后来源与顺序一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。同一快照多路并发读取时，各路顺序、来源与非最优标记完全一致。硬性约束：登记、刷新、构建、淘汰与标记在同一临界区完成，查询开始一次性取出快照与来源；统计项上限两千、排序字段四类、保留快照三份，超限必须拒绝或淘汰；导出不得看到半更新的统计表，恢复要么全成要么全不成。交付时把同一查询刷新前后的两份结果并排贴出：前一份停在旧快照与旧顺序，后一份才看到新统计；另附兜底顺序表，说明过期后为何不再参考权重。

## 运行方式

在本题目录下执行：

```bash
cd /mnt/d/CC-领域专项/工作区/batch54-go-app/batch54-go-app-search-10
go test ./... -count=1
```

go build ./... 与 go vet ./... 可用于检查编译与静态问题。
