# batch54-go-app-config-01

## 题面

客服转来一张活动发券的工单：同一名用户在两个活动规则下同时命中，一个规则要给新客券，另一个规则要给回归券，发券服务按规则登记顺序选了第一条，用户只收到一张券，运营却坚持两条活动都该生效。另一头，实验组发现某条规则引用的标签在新用户身上根本没有，求值却把它当成命中，导致默认变体一直不生效。问题落在模块 `gsb/batch54-go-app-config-01` 的文件 `config_flag_match_arbiter.go`，包名 `task`，核心类型 `ConfigFlagMatchArbiter`。关键方法签名保持不变：
NewConfigFlagMatchArbiter(cfg FlagConfig) *ConfigFlagMatchArbiter
Config() FlagConfig
SubmitRules(flagKey string, rules []FlagRule) (RuleSet, error)
ReplaceRules(flagKey string, expectedVersion int, rules []FlagRule) (RuleSet, error)
Evaluate(flagKey string, subject SubjectContext) (Evaluation, error)
EvaluateBatch(flagKey string, subjects []SubjectContext) ([]Evaluation, error)
Explain(flagKey string, subject SubjectContext) (Explanation, error)
ListRules(flagKey string) ([]FlagRule, error)
DefaultVariant(flagKey string) (string, error)
RuleSetVersion(flagKey string) (int, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交规则表校验开关键、变体枚举、默认变体与规则数；变体不在枚举内返回 ErrUnknownVariant，规则超过二百五十六条返回 ErrTooManyRules，同开关键重复提交返回 ErrRuleSetExists。
2. 提交成功后规则按登记顺序编号从一开始，规则表版本为一，默认变体随表保存；规则条件为空表示无条件命中。
3. 替换规则表要求传入的表版本等于当前版本，落后返回 ErrVersionConflict；替换整体生效，版本加一，旧规则表不再被任何一次求值读取。
4. 求值先展开每条规则的全部条件，收集所有命中规则，禁止命中第一条就短路；同一变体的多条命中合并返回，匹配规则序号按升序排列。
5. 命中集只包含一个变体时返回该变体与全部命中序号；命中集包含多个变体时返回歧义错误，错误里携带全部冲突规则序号与各自变体。
6. 零命中返回声明的默认变体，标记使用了默认值，匹配规则为空；默认变体不属于变体枚举时提交规则表就拒绝。
7. 条件引用的标签在主体上下文缺失时记为未知，该规则不计入命中，也不参与歧义判断；标签存在但值不匹配同样不算命中。
8. 解释求值返回变体、命中规则清单、是否使用默认值与表版本；歧义时解释仍列出全部冲突规则，条数不得超过实际命中数。
9. 批量求值按输入主体顺序逐条返回结果，单条歧义不影响其他主体；批量结果中的表版本必须一致。
10. 条件相同的两条规则即使指向不同变体也允许登记，不在登记期拒绝，只在求值期按多命中歧义暴露。
11. 规则表替换使用写时复制，求值只读一个完整版本；并发替换与求值不得看到半张表，替换失败时旧表保持可用。
12. 快照保存各开关键、规则、默认变体与版本号，恢复后求值结果与替换前的版本一致；载荷损坏返回 ErrBadSnapshot 且现有规则表不变。硬约束：规则表替换是原子的，单次求值只读同一版本；求值必须收集全部命中并按变体归并，禁止首条短路；歧义错误必须携带全部冲突规则与各自变体；规则最多二百五十六条、变体最多十六个、解释条目数不超过命中数。解释输出要能直接贴进工单：用户命中了哪几条、每条指向哪个变体、最后为什么发这张券或为什么报歧义。只写“命中第一条”的日志，运营和客服都没法用它解释用户看到的结果。

## 运行方式

```bash
go test ./...
```

模块路径 `gsb/batch54-go-app-config-01`，包名 `task`，源码文件 `config_flag_match_arbiter.go`，测试位于 `tests/test_config_flag_match_arbiter_test.go`。只使用标准库。
