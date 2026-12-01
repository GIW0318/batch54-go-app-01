# batch54-go-app-event-06 / event_consumer_migration

模块路径：`gsb/batch54-go-app-event-06`
包名：`task`
实现文件：`event_consumer_migration.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-06` 导入实现）

## 题面

契约升级的协调单摊在会议桌上，上半页只有版本与双投窗口，下半页是一张消费者采用名单。协调人按名单逐个打电话，问题却出在名单：有的消费者只处理了一个版本，名单上却已记成已切换；名单里还挂着一条阻塞记录，版本却被批准退役，旧结构下线后链路直接断掉；窗口过了两周还在双投，投递量翻倍才发现没人收口。版本推进与消费者采用原本写在两张纸上，现在必须收进同一处判定。问题落在模块 gsb/batch54-go-app-event-06 的 event_consumer_migration.go，包名 task，类型 EventConsumerMigration，负责按采用名单裁决契约升级的推进与退役。关键方法签名保持如下：

NewEventConsumerMigration(cfg MigrationConfig) *EventConsumerMigration
Config() MigrationConfig
SetNow(now time.Time)
RegisterVersion(version string) (ContractVersion, error)
OpenDualWindow(version string, window time.Duration) (ContractVersion, error)
VersionState(version string) (ContractVersion, bool)
RegisterConsumer(consumerID, version string) (ConsumerAdoption, error)
RemoveConsumer(consumerID string) error
MarkBlocked(consumerID, version, reasonCode string) (ConsumerAdoption, error)
SwitchConsumer(consumerID, version string) (ConsumerAdoption, error)
AdoptionList(version string) []ConsumerAdoption
DeliveryVersions(consumerID string) ([]string, error)
RetireVersion(version string) (RetireResult, error)
WindowRemaining(version string) (time.Duration, error)
ExpireDue(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记版本校验标识非空，重复登记（含退役）返回 ErrVersionExists，版本数到二十返回 ErrVersionLimit；新版本处于候选态、采用数为零、不设窗口截止。
2. 打开双投窗口只接受候选版本，窗口大于零且不超过十四天，超出返回 ErrInvalidWindow；同一时刻只允许一个迁移处于双投或单投新态，否则返回 ErrMigrationActive；截止为当前时刻加窗口。
3. 登记消费者只在双投窗口内进行，消费者标识空白返回 ErrInvalidConsumerID，单版本登记数到五百返回 ErrConsumerLimit；同一消费者重复登记返回既有采用记录，不新增第二条；采用名单按消费者标识升序返回。
4. 投递版本按采用状态给出：名单外消费者只收基础版本；双投接收收基础版本与新版本；已切换只收新版本；阻塞与待迁移只收基础版本。
5. 标记阻塞必须带非空原因码，原因码空白返回 ErrInvalidReasonCode；只有双投接收中的消费者可以标记，标记后不再接收新版本并阻止退役。
6. 切换消费者只在双投窗口内允许，阻塞消费者返回 ErrConsumerBlocked；切换后只收新版本；全部消费者切换完成时版本进入单投新态。
7. 退役只接受双投中或单投新版本：存在阻塞或待迁移消费者时返回 ErrRetireBlocked，并给出原因码清单与涉及消费者；无阻碍时进入已退役，已退役版本不可再切换或登记。
8. 窗口到期由到期处理把未切换消费者降为待迁移并停止双投，返回条数，不强制切换；剩余时间读取在到期后为零，没有窗口返回 ErrNoWindow。
9. 双投期间把消费者移出名单只影响其后的投递，已切换记录与新版本计数不回滚。
10. 快照保存版本状态、采用名单、窗口截止时刻与原因码；恢复后状态一致，剩余窗口按恢复时钟计算。
11. 快照损坏返回 ErrBadSnapshot，版本与采用名单保持原样。
12. 版本数、单版本消费者数与双投窗口长度都是硬顶，超限一律拒绝。硬性约束：采用名单与版本状态同批写入，切换、阻塞、退役与到期降级同临界区完成；双投只投给名单内已登记消费者，名单外始终收基础版本；退役前必须确认名单内没有阻塞与待迁移；重启后采用名单与窗口截止时刻不得失真。

## 运行方式

```bash
go test ./...
```
