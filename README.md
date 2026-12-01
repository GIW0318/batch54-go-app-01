# batch54-go-app-search-08 / search_relaxation_ladder

模块路径：`gsb/batch54-go-app-search-08`
包名：`task`
实现文件：`search_relaxation_ladder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-08` 导入实现）

## 题面

客服后台连着三张工单，说的是同一件事：客户把价格、品牌、尺码、库存地四项条件填全，页面只回一个零结果，没有一句解释；运营手工去掉一个条件后能搜到货，却没人记得当时去掉的是哪一项；另一位客户刷新后条数和顺序都变了，客服怀疑两次放宽用了不同的候选集。问题落在模块 gsb/batch54-go-app-search-08 的 search_relaxation_ladder.go，包名 task，类型 SearchRelaxationLadder，负责零结果查询的分级放宽、放宽顺序与解释。关键方法签名保持如下：

NewSearchRelaxationLadder(cfg LadderConfig) *SearchRelaxationLadder
Config() LadderConfig
LoadCandidates(items []Candidate) error
CandidateCount() int
SubmitQuery(q Query) (QueryState, error)
Query(queryID string) (Query, error)
IsZeroResult(queryID string) (bool, error)
Ladder(queryID string) ([]LadderStep, error)
RelaxNext(queryID string) (RelaxResult, error)
RevertLevel(queryID string) (QueryState, error)
RelaxedItems(queryID string) ([]RelaxedItem, error)
Explain(queryID string) (Explanation, error)
Count(queryID string) (int, error)
Results(queryID string) ([]Candidate, error)
ResetLadder(queryID string) (QueryState, error)

需要修好的行为：
1. 装载候选集校验标识与重复，超过上限返回 ErrCandidateLimit，重复标识返回 ErrInvalidCandidate；成功装载后整体替换旧候选集，候选上限一万。
2. 提交查询校验标识、价格区间与每类条件项数，区间下限不得高于上限且不得为负，每类最多三项，超限返回 ErrTooManyItems；同一标识同一条件重复提交返回原状态。
3. 原始条件有结果时状态为原样，记录原始结果数与当前结果数；非零结果不允许放宽，调用下一级返回 ErrNotZeroResult。
4. 原始条件零结果时状态为零，可开始放宽；阶梯固定四级，顺序为价格、品牌、尺码、库存地，一级只放宽一类条件，价格区间项写成 100-150 形式。
5. 每次只执行下一级；一级放宽后仍为零则状态保持零并记录已放宽项；连续两级必须累计前一级的放宽，不能回到原始条件重算。
6. 任一级产生结果立即停止，返回命中、级别、该类被去掉的条件项与结果数；停止后再调用下一级返回 ErrLadderStopped。
7. 四级全部放宽仍为零时返回已耗尽状态并列出全部放宽项，不把耗尽伪装成普通零结果；耗尽后再调用返回 ErrLadderExhausted。
8. 回退只撤销最近一级：该级状态记为已回退，相关放宽项移除，查询回到零；回退后再次执行下一级应重试该级而不是跳过。
9. 没有已放宽项时回退返回 ErrNothingToRevert；重置阶梯把四级都恢复为未尝试，并按原始条件重新计数。
10. 放宽与计数使用同一份候选集和同一套有效条件，不得在计数之后二次过滤；结果列表最多返回展示上限条，计数与解释报真实条数。
11. 解释返回原始结果数、最终结果数、每一级的类别、状态、结果数与当前放宽项；未执行的级别标为未尝试，回退的级别标为已回退。
12. 未知查询的查阶梯、执行、回退、解释、计数与重置都返回 ErrQueryNotFound；用户修改条件重新提交时阶梯重置，并按新条件从一级重算。硬性约束：候选集替换、查询状态推进与放宽项记录在同一把锁内完成，解释只能看到一次完整的阶梯快照；放宽和计数必须共用同一份候选集，不能一边放宽一边另算；阶梯四级、每级三项、候选一万是硬上限；耗尽与命中都是终态，不能靠继续放宽或回退绕过。用户如果在两级之间修改条件，阶梯按新条件重置，旧放宽项不得残留；放宽后结果数超过展示上限时，列表可以截断，但计数与解释不得截断。交付时请附一段从零结果到命中或耗尽的逐级记录，写明每一级用了哪些条件、得到多少条，以及页面最终展示多少条。

## 运行方式

```bash
go test ./...
```
