# batch54-go-app-search-03 / search_spell_governor

模块路径：`gsb/batch54-go-app-search-03`
包名：`task`
实现文件：`search_spell_governor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-search-03` 导入实现）

## 题面

品牌 Xenova 的搜索词纠正工单本周第三次回到客服主管手里：用户输入完整品牌名，结果页却提示您是不是要找 Xenovia；另一边，型号 XQ-700 被纠正成 XQ-70，运营只能逐条回滚。复盘会同时摆出候选分级表与保护词表，大家发现保护词判定排在候选生成之后，低置信候选也被直接替换，用户的拒绝只影响当次查询。问题落在模块 gsb/batch54-go-app-search-03 的 search_spell_governor.go，包名 task，类型 SearchSpellGovernor。关键方法签名保持如下：

NewSearchSpellGovernor(cfg SpellConfig) *SearchSpellGovernor
Config() SpellConfig
SetNow(now time.Time)
AddDictionaryWord(term string, frequency int) error
DictionarySize() int
RegisterProtected(word string) error
RemoveProtected(word string) error
ProtectedWords() []string
IsProtected(word string) bool
SubmitQuery(term string) (QueryResult, error)
Candidates(term string) ([]Candidate, error)
ChooseCorrection(term, candidate string) (QueryResult, error)
KeepOriginal(term string) (QueryResult, error)
RecordFeedback(term, candidate string, adopted bool) (FeedbackSummary, error)
FeedbackStats(term string) (FeedbackSummary, bool)
QueryState(term string) (QueryResult, bool)

需要修好的行为：
1. AddDictionaryWord 校验词与词频，空白或非正词频分别返回 ErrInvalidTerm 与 ErrInvalidFrequency；同词重复写入按更新处理；字典按词频降序、同频按词面升序排名，排名用于候选分级。
2. RegisterProtected 校验空白、重复与上限，分别返回 ErrInvalidTerm、ErrProtectedExists、ErrProtectedLimit；ProtectedWords 按词面升序返回；RemoveProtected 对不存在的词返回 ErrProtectedNotFound。
3. 保护词判定先于候选生成：SubmitQuery 命中保护词时返回 protected 状态、空候选、无纠正，即使字典里存在高置信近词也不得生成。
4. 候选从编辑距离 1 或 2 的字典词生成并排除原词；距离 1 且词频排名进入高频位次为高置信，距离 2 为中置信，距离 1 但排名不在高频位次为低置信；距离超过 2 不进入候选。
5. 候选先按置信档排序，再按编辑距离升序、词频降序、词面升序；Rank 从一并连续编号；单次候选数受配置上限硬顶，超出的直接丢弃。
6. 只有排名第一且高置信的候选可以自动替换：SubmitQuery 返回 corrected 状态与 Corrected 词；中置信与低置信只返回 suggested 状态且 Corrected 为空；AutoReplaced 必须与是否真正发生替换一致。
7. ChooseCorrection 只接受当前候选表中的词，否则返回 ErrCandidateNotFound；成功后状态为 corrected 并记录一次采纳反馈；KeepOriginal 拒绝排名第一的候选、状态为 kept，并记录一次拒绝。
8. 反馈按词与候选分别累计：同一候选在窗口内累计拒绝达到阈值后排序下降一档，每满一轮再降一档，最低降到末档；置信等级字段不因排序变化而改写。
9. 反馈窗口按当前时钟回溯，窗口外的事件不计入拒绝次数与统计；FeedbackStats 返回窗口内的采纳数、拒绝数与最近反馈时刻；没有反馈的词返回不存在。
10. 对未提交查询、无候选或保护词状态调用选择纠正、保留原词或写入反馈，分别返回 ErrNoCandidates 或 ErrCandidateNotFound；空白查询返回 ErrInvalidTerm。
11. 写入字典、保护词、查询结果与反馈在同一临界区完成；同一候选的并发拒绝只能各计一次并按累计值统一重排，查询侧看到的候选表必须是完整的一版。硬性约束：保护词表上限、单次候选上限、反馈窗口与拒绝阈值都是硬顶；保护词判定与候选生成不可分割，候选排序与反馈累计不可交错；统计不得把窗口外事件算进来，前一百之外的词频也不得被当成高置信。

## 运行方式

```bash
go test ./...
```
