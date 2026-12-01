# batch54-go-app-config-05

- 模块路径：`gsb/batch54-go-app-config-05`
- 包名：`task`
- 源文件：`config_breaking_impact_ledger.go`
- 核心类型：`ConfigBreakingImpactLedger`

## 题面

契约评审上并排贴两张表：左边是候选版本删掉和收窄的键，右边是声明过这些键的消费方。两张表并非一一对应，一次删除往往牵出多个消费方；上一轮有人按整次变更申请一张豁免，只放过了其中一条影响，同一变更换个消费方又卡住。更糟的是豁免到期后发布门仍放行，因为裁决复用了上次结果。问题落在模块 gsb/batch54-go-app-config-05 的 config_breaking_impact_ledger.go，包名 task，类型 ConfigBreakingImpactLedger，负责把破坏性差异展开成影响条目、按条目发豁免，并在每次发布时重裁决。关键方法签名保持如下：

NewConfigBreakingImpactLedger(cfg LedgerConfig) *ConfigBreakingImpactLedger
Config() LedgerConfig
SetNow(now time.Time)
RegisterDeclaration(spec ConsumerDeclaration) (ConsumerDeclaration, error)
RevokeDeclaration(consumerID string) (ConsumerDeclaration, error)
ComputeImpacts(candidate CandidateSchema) ([]ImpactItem, error)
GrantExemption(impactID, operator string, ttl time.Duration) (Exemption, error)
RevokeExemption(exemptionID string) (Exemption, error)
ReleaseDecision(candidate CandidateSchema) (ReleaseDecision, error)
Impacts() []ImpactItem
Exemption(exemptionID string) (Exemption, bool)
Exemptions() []Exemption
ConsumerState(consumerID string) (ConsumerDeclaration, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记声明校验消费方、键名、类型与枚举，空白消费方或空键集返回 ErrInvalidConsumer，声明内重复键返回 ErrDuplicateKey，类型空白返回 ErrInvalidType，枚举含空值或重复值返回 ErrInvalidEnum，重复登记返回 ErrDeclarationExists，总数到顶返回 ErrDeclarationLimit。
2. 撤销声明必须显式发起，撤销后该消费方不再进入影响面；重复撤销返回 ErrAlreadyRevoked，未知消费方返回 ErrDeclarationNotFound。
3. 计算影响面逐键比较：候选缺少该键记为删除；候选类型更窄或不可兼容记为类型收窄；声明可选而候选必填记为必填收紧；声明枚举未被候选全部覆盖记为枚举缩小。
4. 删除、类型收窄、必填收紧与枚举缩小各自独立成条，条目由键、变更类型、消费方唯一确定；条目先为待裁决，绑定生效豁免后转已豁免，裁决时未豁免的转阻断；同一键同一消费方的不同变更类型不得合并。
5. 单键条目超上限返回 ErrImpactLimit 且不替换上次结果；条目按键、变更类型、消费方排序，同一份声明两次计算顺序必须相同。
6. 豁免只能绑定一条影响条目，条目不存在返回 ErrInvalidImpact；操作人空返回 ErrInvalidOperator，时长非正或超限返回 ErrInvalidTTL，同一条目已有生效豁免返回 ErrExemptionExists。
7. 豁免到期为绝对时间，由授予时刻加时长得出；到期按裁决时当前时刻判定，不随时钟回拨延长，也不自动续期；续期必须重新申请并保留旧豁免记录，不能原地改到期时刻。
8. 裁决每次按当前声明与时刻重算，不复用上次条目或裁决；只要存在未被生效豁免覆盖的阻断条目就判定阻断。
9. 部分豁免只放行被覆盖条目，其余继续阻断；全部条目被覆盖或影响面为空时才放行。
10. 撤销豁免把对应条目恢复为阻断；已撤销不得再次撤销，未知豁免返回 ErrExemptionNotFound，条目已不存在时撤销仍要成功并留审计。
11. 已下线但未撤销声明的消费方仍计入影响面，只有显式撤销才消失；同一消费方同一键同时出现必填收紧与枚举缩小时，两条条目分别计算，不得合并。
12. 快照保存声明、条目、豁免与到期；恢复后豁免仍按原绝对时刻判定，载荷损坏返回 ErrBadSnapshot 且内容不变。硬性约束：登记、撤销、计算、豁免与裁决在同一临界区完成，同一影响条目同一时刻只有一条生效豁免；导出不得看到半更新的豁免表，恢复要么全成要么全不成，重启后到期判定不得回退；单键条目数与豁免时长都是硬上限。

## 运行方式

在题目目录内执行：

```
go test ./... -count=1
```

Go 1.23，仅使用标准库，无外部依赖。
