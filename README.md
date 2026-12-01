# batch54-go-app-cache-07 / cache_hot_set_sizer

模块路径：`gsb/batch54-go-app-cache-07`
包名：`task`
实现文件：`cache_hot_set_sizer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-07` 导入实现）

## 题面

复盘会上，两条访问曲线被并排投在屏幕上：一条只在单个窗口冲到两成命中，随后立刻回落；另一条连续三个窗口都稳定在两成以上。值班同学照着第一条扩了副本，命中被摊薄后每个副本都不热；第二条反而因为队列里排着别的键没扩上去。问题落在模块 gsb/batch54-go-app-cache-07 的 cache_hot_set_sizer.go，包名 task，类型 CacheHotSetSizer，负责按窗口占比判定热点、维护副本集合与总预算。关键方法签名保持如下：

NewCacheHotSetSizer(cfg SizerConfig) *CacheHotSetSizer
Config() SizerConfig
SetNow(now time.Time)
RegisterAccess(key, replicaID string, hit bool) error
WindowStats(key string) ([]WindowStat, error)
SettleWindow(now time.Time) (int, error)
Promote(key string) (KeyHotness, error)
ExpandOne(key string) (ReplicaSet, error)
ShrinkOne(key string) (ReplicaSet, error)
ReplicaSet(key string) (ReplicaSet, error)
BudgetRemaining() BudgetStatus
WaitingForBudget() []string
SweepCool(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记访问校验键，空白返 ErrInvalidKey；新键自动进入观察并只带主副本；副本标识只接受已存在的 r1、r2 等，未知返 ErrReplicaNotFound；跟踪键数到顶返 ErrKeyLimit。
2. 窗口按固定 60 秒切分，登记访问计入当前窗口；窗口统计按时间升序返回历史，未知键返 ErrKeyNotFound。
3. 结算窗口只结算已经结束的窗口；任一键连续三个已结算窗口的命中占比都超过两成才从观察升为候选，单窗口尖峰不得成为候选。
4. 提升只作用于候选，非候选返 ErrNotCandidate；热点键数到顶返 ErrHotKeyLimit；提升后集合只保留主副本。
5. 扩容每次只加一个副本，副本标识依次为 r1、r2；键必须处于热点且最近三个窗口的占比确认，未确认返 ErrNotConfirmed，单键副本到顶返 ErrReplicaLimit。
6. 扩容消耗总副本预算，预算不足返 ErrBudgetExhausted 并把键放进等待队列，等待队列按命中占比从高到低排序，不得直接拒绝所有键。
7. 缩容每次撤一个副本，只撤集合内命中占比最低的副本，占比相同按标识升序；只剩主副本返 ErrMinimumReplicas。
8. 主副本恒在集合中，扩缩都不得移除主副本；副本只承接读，集合查询返回副本标识与各自占比；副本内容与主副本同版本，不写回主副本。
9. 键的命中占比连续两个结算窗口低于回落阈值时降回观察，集合收回到主副本；单个冷窗口不触发降级。
10. 预算余量报告总量、已用、剩余与等待键；导出后恢复必须保持窗口历史、状态、副本集合与预算占用。
11. 预算不足时多个键排队，预算释放后按占比优先而不是按登记先后；排队键仍按窗口继续统计，不因等待而冻结。
12. 清理非热点只移除最近三个窗口都没有访问且没有附加副本的观察键，返回移除条数；候选与热点不得被清理。硬性约束：窗口结算与访问登记同一临界区完成，结算时只能看到完整窗口；扩缩每次只动一个副本且需连续三个窗口确认；单键副本数、热点键数与总副本预算同时受限，预算不足按占比排队；导出不得看到半更新的副本集合，恢复后预算占用与等待队列不得回落到空。提交前请给出两条曲线的窗口占比表：单窗口尖峰的键停在候选，连续三个窗口超阈值的键才出现 r1 副本。

## 运行方式

```bash
go test ./...
```
