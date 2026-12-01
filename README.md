# batch54-go-app-event-01

## 题面

接口契约评审会上，集成团队把订阅治理的现状投在白板上：一条订阅昨天还是生效态，今天因为过滤条件改了一版就一直不投递；另一条订阅在暂停期攒下的事件，恢复后重复补了两遍；还有合作方拿着已经归档的订阅来重新验证，接口居然接受了。结论只有一句：修订、验证挑战和投递闸门必须绑在一起。问题落在模块 `gsb/batch54-go-app-event-01` 的文件 `event_subscription_verifier.go`，包名 `task`，核心类型 `EventSubscriptionVerifier`。关键方法签名保持不变：
NewEventSubscriptionVerifier(cfg SubscriptionConfig) *EventSubscriptionVerifier
Config() SubscriptionConfig
SetNow(now time.Time)
CreateSubscription(spec SubscriptionSpec) (Subscription, error)
InitiateVerification(subID string) (VerificationChallenge, error)
SubmitVerification(subID string, revision int, challengeID string, passed bool) (Subscription, error)
UpdateFilter(subID string, revision int, conditions []string) (Subscription, error)
Pause(subID string, revision int) (Subscription, error)
Resume(subID string, revision int) (ResumeResult, error)
Archive(subID string) (Subscription, error)
Deliver(subID string, event Event) (DeliveryDecision, error)
Deliverable(subID string) (DeliveryDecision, error)
StagedEvents(subID string) []Event
SkipCount(subID string) int
SubscriptionState(subID string) (Subscription, bool)
Revisions(subID string) []RevisionRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建订阅校验租户、端点与订阅标识，新订阅处于待验证、修订号一、生效水位零；同标识重复创建返回 ErrSubscriptionExists，单租户订阅数达到上限返回 ErrTenantLimit。
2. 发起验证只允许待验证或验证中的订阅，挑战绑定当前修订号并记录到期时刻；归档订阅返回 ErrArchived，其他状态返回 ErrStateConflict；挑战过期后订阅仍停在验证中，不自动生效。
3. 提交验证结果必须同时匹配挑战标识与修订号；修订号落后、挑战已用过或已过期都返回 ErrChallengeInvalid，订阅不生效。
4. 验证通过把该修订记为已验证并生效，生效水位推进到该修订，订阅进入生效；验证不通过返回 ErrVerificationFailed，订阅回到待验证且生效水位不变；同一修订并发提交只能一个成功，另一个返回 ErrChallengeInvalid。
5. 更新过滤器要求传入当前修订号，落后返回 ErrRevisionStale；更新生成新修订、作废旧挑战、订阅回到待验证，条件超上限返回 ErrTooManyConditions。
6. 暂停只作用于生效订阅，恢复只作用于暂停订阅，两者都要求当前修订号；状态不符返回 ErrStateConflict，修订号不符返回 ErrRevisionStale。
7. 暂停期到达的事件进入暂存区，按到达顺序保存且不改写事件序号；暂存区满时丢弃最旧一条并把跳过计数加一，新事件仍然入区。
8. 恢复时按暂存顺序返回补投事件并清空暂存区，订阅回到生效；补投沿用原序号，投递判定返回本次修订号。
9. 投递判定在生效态返回已投递与生效水位，在暂停态返回未投递但已暂存与生效水位，其余状态返回 ErrNotDeliverable；不得出现新旧修订半段混用。
10. 归档是终态，只保留查询；归档后发起验证、更新过滤器、暂停与恢复都返回 ErrArchived，投递返回 ErrArchived；暂停后直接归档时暂存条目清空并计入跳过。
11. 同一订阅同一时刻只保留一个未使用挑战；旧修订的验证结果不能放行新修订，提交时必须按修订号逐项核对。
12. 快照保存订阅状态、修订记录、挑战到期时刻、暂存区与跳过计数，恢复后生效水位与暂存顺序不变；载荷损坏返回 ErrBadSnapshot 且现有订阅不变。硬约束：创建、验证、更新、暂停、恢复与归档在同一临界区完成，同一修订的并发更新只能有一个成功，另一个返回 ErrRevisionStale；单订阅暂存五百条、单租户订阅两百个、挑战有效期二十四小时都是硬上限；投递判定只读一个已提交的修订水位，不得看到半段新旧混合。交付物是订阅治理实现和一份投递闸门说明：写清修订何时生效、暂停期事件去了哪里、跳过计数为什么增加。说明与实现对不上时，以投递判定返回的修订号为准。

## 运行方式

```bash
go test ./...
```

模块路径 `gsb/batch54-go-app-event-01`，包名 `task`，源码文件 `event_subscription_verifier.go`，测试位于 `tests/test_event_subscription_verifier_test.go`。只使用标准库。

投递闸门、修订生效条件、暂停期暂存与跳过计数说明见 `DELIVERY_GATE.md`。
