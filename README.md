# batch54-go-app-event-05

- 模块路径：`gsb/batch54-go-app-event-05`
- 包名：`task`
- 源文件：`event_failure_classifier.go`
- 核心类型：`EventFailureClassifier`

## 题面

周二下午的分类评审会上，运维把四列对照表投在屏幕上：规则号、匹配字段、类别、依据。第一条暂时性规则把支付超时送进重试，第二条数据性规则却把同一失败判进丢弃；规则升级后，昨天判过的失败又被新版本改写，重试消息的退避在每次重投后回到一秒。另一个队列里，三条待审毒消息把正常消息堵在出队口。问题落在模块 gsb/batch54-go-app-event-05 的 event_failure_classifier.go，包名 task，类型 EventFailureClassifier，负责按带版本的规则给失败定性，决定重试、待审或丢弃，并维护退避与毒消息顺序。关键方法签名保持如下：

NewEventFailureClassifier(cfg ClassifierConfig) *EventFailureClassifier
Config() ClassifierConfig
SetNow(now time.Time)
RegisterRule(rule FailureRule) (FailureRule, error)
UpgradeRules(rules []FailureRule) (int, error)
SubmitFailure(msgID, queue string, signal FailureSignal) (Classification, error)
Classify(msgID string) (Classification, bool)
Confirm(msgID, operator, reason string) (Classification, error)
Override(msgID, category, operator, reason string) (Classification, error)
Reclassify(msgID string, signal FailureSignal) (Classification, error)
RouteResult(msgID string) (RouteResult, bool)
NextVisibleAt(msgID string) (time.Time, error)
PendingPoison(queue string) []Classification
NextRetry(queue string) (Classification, bool)
Finalize(msgID string) (Classification, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记规则校验规则号、匹配字段、类别与依据，空白或类别非法返回 ErrInvalidRule，重复规则号返回 ErrRuleExists，总数到顶返回 ErrRuleLimit；登记顺序决定优先级，同一失败命中多条时以先登记的为准。
2. 规则升级整体替换规则集，版本加一，只影响升级之后提交的失败；升级前的分类保留原规则号、版本与路由，不得追溯改写。
3. 提交失败按当前版本首条命中规则定性：暂时性重试，数据性待审，策略性丢弃；无规则命中返回 ErrNoRuleMatch 且不产生记录；消息或队列空白返回 ErrInvalidMsgID 或 ErrInvalidQueue。
4. 暂时性失败按一秒、五秒、三十秒、五分钟封顶的阶梯算下次可见时刻，阶梯只与累计失败次数有关；同一消息重投只增加失败次数，不新增记录，也不清零。
5. 暂时性消息再次提交失败时按下一档重算可见时刻；待审与丢弃的消息再次提交返回 ErrAlreadyRouted，已终结返回 ErrFinalized。
6. 单条消息分类记录最多三条，覆盖或重新裁定都追加记录，超出返回 ErrRecordLimit；记录保留类别、规则号、版本、匹配字段、操作人与依据。
7. 覆盖只作用于未终结记录，类别只能是数据性或策略性，其他返回 ErrInvalidCategory，已终结记录返回 ErrFinalized；成功后原自动路由立即撤销，下次可见时刻清零，消息退出重试候选。
8. 重新裁定按当前规则版本重算类别与路由，撤销未执行的原路由并追加记录；无命中返回 ErrNoRuleMatch 且保留原分类。
9. 待审毒消息按首次失败时刻升序、同刻按标识升序排列，独立于主队列；主队列取下一张重试消息时跳过待审与丢弃，毒消息不得占住出队位置。
10. 确认只作用于未终结记录，只记录操作人与依据，不改变路由；终结清除下次可见时刻并退出重试候选，重复终结返回 ErrFinalized。
11. 队列暂停不改变已算出的下次可见时刻，恢复后按原时刻判定；暂停期间取重试候选返回空。
12. 快照保存规则集、版本、记录、计数、路由与可见时刻；恢复后再次失败接着原计数走下一档退避，载荷损坏返回 ErrBadSnapshot 且现有分类不变。硬性约束：登记、升级、覆盖、重新裁定与终结在同一临界区完成，同一消息只保留一条当前分类；导出不得看到半更新的规则集，恢复要么全成要么全不成，重启后退避计数不得归零；规则数、单消息记录数与退避档位都是硬上限。

## 运行方式

在题目目录内执行：

```
go test ./... -count=1
```

Go 1.23，仅使用标准库，无外部依赖。
