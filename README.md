# batch54-go-app-cache-05 / cache_dependency_invalidation_graph

模块路径：`gsb/batch54-go-app-cache-05`
包名：`task`
实现文件：`cache_dependency_invalidation_graph.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-05` 导入实现）

## 题面

促销切换周的排障记录里，商品详情缓存一直比价目表慢半拍：价格键已经失效，详情条目还在返回旧价；库存键和促销键同时失效时，一部分详情先刷新、另一部分仍是旧组合，像是只做了一半；更麻烦的是两个运营配置互相引用，失效遍历绕不出去，最后只能重启节点。根因是缓存只记了条目本身，没有把条目依赖哪些源键、失效要沿哪条边传递记录下来。问题落在模块 gsb/batch54-go-app-cache-05 的 cache_dependency_invalidation_graph.go，包名 task，类型 CacheDependencyInvalidationGraph，负责维护源键到缓存条目的依赖图、按入口键级联失效、批量失效与快照恢复。关键方法签名保持如下：

NewCacheDependencyInvalidationGraph(cfg DependencyConfig) *CacheDependencyInvalidationGraph
Config() DependencyConfig
SetNow(now time.Time)
PutEntry(key, value string) (CacheEntry, error)
SetDependencies(key string, deps []string) (DependencyInfo, error)
Dependencies(key string) ([]string, error)
Dependents(key string) ([]string, error)
Depth(key string) (int, error)
Entry(key string) (CacheEntry, bool)
EntryState(key string) (CacheEntry, bool)
Entries() []CacheEntry
Invalidate(key string) (InvalidateResult, error)
InvalidateBatch(keys []string) (BatchResult, error)
InvalidationLog() []InvalidationRecord
Stats() GraphStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 写入缓存条目校验键与值：空白键返回 ErrInvalidKey，空白值返回 ErrInvalidValue；写入把条目置为有效并记录存放时刻，同键覆盖清除原有失效标记。
2. 条目数达到上限后写入新键返回 ErrEntryLimit，覆盖已有键不受条目上限影响。
3. 声明依赖校验声明键与依赖项：空白键返回 ErrInvalidKey，空白依赖返回 ErrInvalidDependency；依赖清单去重排序，单键直接依赖数超过上限返回 ErrDependencyLimitExceeded，失败时原依赖不变。
4. 依赖图允许依赖项暂时没有缓存条目，图节点与条目分开维护；声明成功后依赖、被依赖与深度都按稳定顺序可查。
5. 依赖关系成环时拒绝：自依赖与跨键环都返回 ErrDependencyCycle，新依赖不落地，既有图不变。
6. 深度按最长依赖链计数，无依赖的键深度为零；声明依赖后整张图任一节点深度超过上限返回 ErrDependencyDepthExceeded，而不只看被声明的键本身。
7. 失效从入口键出发，沿被依赖方向传递到所有直接与间接依赖条目；没有缓存条目的中间节点仍要参与遍历，最终只把有效条目转为失效，入口键为空白返回 ErrInvalidKey。
8. 失效结果按到入口键的最短距离分层、同层按键名升序给出；失效条目记录失效时刻与引起失效的入口键，查询条目值按未命中返回，查询条目状态可看到失效记录。
9. 同一入口重复失效按幂等处理：已失效条目进入已失效清单，不重复写失效记录，也不改变原失效时刻。
10. 批量失效先去重排序入口键，按多个入口的最短距离合并遍历；同一节点以相同距离被多个入口触达时，归因取键名最小的入口，只记一条失效记录。
11. 批量失效遇到未知键返回 ErrKeyNotFound，入口清单为空返回 ErrInvalidKey，整批不生效；全部入口有效时才一次性提交本次失效。
12. 失效条目被重新写入后恢复有效，未重新写入的下游条目保持失效；依赖声明的调整只改变后续失效的传播路径，不回溯改变已经失效的条目。快照保存条目、依赖边、失效记录与状态，恢复后依赖查询、失效传播与记录顺序保持一致；载荷损坏返回 ErrBadSnapshot 且现有图不变。硬性约束：依赖声明、失效遍历与恢复在同一临界区完成，并发失效同一入口只产生一组失效记录；失效记录只追加不重写，重复失效幂等；批量失效要么全生效要么全不生效，导出不得看到半失效的图，恢复要么全成要么全不成；单键依赖数、依赖深度与条目数都是硬顶。

## 运行方式

```bash
go test ./...
```
