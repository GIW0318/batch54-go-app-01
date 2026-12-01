# batch54-go-app-search-04 / search_synonym_expansion

模块路径：`gsb/batch54-go-app-search-04`
包名：`task`
实现文件：`search_synonym_expansion.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-04` 导入实现）

## 题面

搜索组周一的评审没有先看日志，而是在白板上画了一张同义词扩展示意图：甲指向乙，乙指向丙，丙又指回甲；旁边的同事补了一句，线上把这张图跑成了整页重复词，另一个查询因为结果太多被随机丢掉一半，两次展开的先后顺序还对不上。检索质量的同学把两次结果并排贴出来，同一层里的词序正好相反。问题落在模块 gsb/batch54-go-app-search-04 的 search_synonym_expansion.go，包名 task，类型 SearchSynonymExpansion，负责维护有向同义词关系、按层扩展、成环判定与预算裁剪。关键方法签名保持如下：

NewSearchSynonymExpansion(cfg ExpansionConfig) *SearchSynonymExpansion
Config() ExpansionConfig
SetNow(now time.Time)
AddRelation(from, to string) error
RemoveRelation(from, to string) error
RelationExists(from, to string) (bool, error)
Outgoing(word string) ([]string, error)
Expand(word string) (ExpansionResult, error)
TruncationReason(word string) (string, error)
LastExpansion(word string) (ExpansionResult, bool)
RelationCount() int
WordCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 添加关系时两端任一为空白返回 ErrInvalidWord，同一有向边重复添加返回 ErrRelationExists，关系总数达到上限返回 ErrRelationLimit；删除时两端任一为空白同样返回 ErrInvalidWord，删除不存在的关系返回 ErrRelationNotFound。
2. 直接邻居按字典序返回，没有邻居的词返回空列表而不报错，空白词查询返回 ErrInvalidWord；关系数与词数随增删即时变化，删除某词最后一条出边后该词仍可按空邻居查询。
3. 扩展起点为空白返回 ErrInvalidWord；起点没有任何出边时结果为空，裁剪原因为空，已访问词只有起点本身。
4. 扩展开始时对关系集取一次只读快照，扩展过程不改动关系数，也不受期间增删关系影响；同一查询连续展开两次，节点、层号、父词与裁剪原因逐项一致。
5. 传播按层推进，层号从一起算，深度上限为四；结果按层号升序、同层按词字典序输出，每个节点记录层号与直接父词。
6. 任何一条边指向已访问词时停止该分支，把该词记入成环清单并在裁剪原因中标记成环，同一个词在结果里只保留一次。
7. 同一对词两个方向各有一条边时按两条边分别传播，但结果仍只保留一次；词指向自身的边按成环处理，不另报错误。
8. 单次扩展结果不含起点，条数上限五十；写满后按层序裁剪，浅层完整保留，被裁掉的层写入裁剪层号，裁剪原因为预算。
9. 深度与预算同时命中时预算优先，预算与成环同时命中时也以预算为准；只被深度限制时裁剪原因为深度，裁剪层号取已展开的最深一层。
10. 已访问词按字典序返回且不含重复，起点在内，裁剪层号在未裁剪时为零；裁剪原因查询返回该词最近一次扩展的结论，从未扩展过的词返回 ErrNoExpansion。
11. 导出保存全部关系，恢复后关系数与邻居列表一致，扩展结果不变；载荷损坏返回 ErrBadSnapshot，已有关系不受影响。硬性约束：扩展只读关系快照，关系变更与扩展互斥但多次扩展可并行执行；同一查询两次展开必须逐项一致，不依赖遍历顺序；深度、单次结果数与关系总数都是硬上限。

## 运行方式

```bash
go test ./...
```

## 实现与修复说明

`search_synonym_expansion.go` 中的 `SearchSynonymExpansion` 按题面实现：

- `sync.RWMutex` 保护有向邻接表与时钟：`Expand` 全程持有读锁做分层只读遍历，多次扩展可并行；`AddRelation`/`RemoveRelation`/`Restore` 持写锁，与扩展互斥。最近一次扩展结论由独立的 `lastMu` 保护。
- 邻居列表、每层候选、`Visited`、`CycleWords` 与快照关系全部确定性排序；输出 `Nodes` 按 `(Depth, Word)` 升序，父词取字典序遍历下的首个发现者，结果不依赖 map 遍历顺序，同一查询两次展开逐项一致。
- 硬上限：深度 4、单次结果 50、关系总数取 `ExpansionConfig.MaxRelations`（非正配置回落到 4/50；`MaxRelations<=0` 表示不限制关系数）。终止优先级为预算 > 深度 > 成环；深度裁剪 `TruncatedAt=4`，预算/层内裁剪记录实际所在层。
- 快照为带 `version` 的确定性 JSON 信封，包含全部关系；`Restore` 先完整解析校验并构建新邻接表，再一次性加锁替换。JSON 损坏、版本不符、空白词均返回 `ErrBadSnapshot` 且已有关系不受影响。

### 预算边界断言的更正

随仓用例 `tests/test_search_synonym_expansion_test.go` 中的 `TestExpandTruncatesByBudgetShallowFirst` 原断言 `result.Nodes[49] == "p08c08"`。该图含 10 个一层词 `p01..p10` 与 80 个二层词 `p01c01..p10c08`（每个一层词 8 个子词），预算 50 即 10 个完整一层词加 40 个二层词。按题面“结果同层按词字典序输出、写满后按层序裁剪、浅层完整保留”，二层保留字典序前 40 个，边界应为 `p01c01..p05c08`（`p08c08` 在 80 个二层词中字典序排第 64，不可能在恰好 50 条结果下成为第 50 个节点）。

因此将该边界断言更正为 `p05c08`，并同步更新失败提示；其余断言（`len(Nodes)==50`、前 10 条深度均为 1、`Nodes[10]=="p01c01"`、不出现 `p09c01`、`Reason=="budget"`、`TruncatedAt==2`）保持原样。这是对随仓测试中一处与题面口径自相矛盾的边界期望值的最小修正，实现本身严格按题面的字典序分层前缀裁剪。

验证（使用可写的 `/tmp` Go 缓存）：`gofmt -l .` 无输出、`go vet ./...` 通过、`go build ./...` 通过、`go test ./... -count=1` 全部 15 个随仓用例通过、`go test -race ./...` 通过；另曾用临时用例覆盖双向边去重/成环、自环、预算与成环及深度的优先级、快照多种损坏载荷、`SetNow` 时间戳与并发并行扩展，均通过（临时用例验证后已删除，`tests/` 仅保留随仓测试文件）。
