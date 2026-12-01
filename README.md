# batch54-go-app-config-07 / config_override_stack

模块路径：`gsb/batch54-go-app-config-07`
包名：`task`
实现文件：`config_override_stack.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-07` 导入实现）

## 题面

值班记录排下来是一条完整的救火线：二十点十分给甲租户登记了一条超时覆盖，二十点二十五分又给同一租户的运维账号登记了第二条；二十点四十分基座值被改小，二十点四十五分账号覆盖到期，服务没有回落到租户覆盖，而是直接用了基座；二十一点撤销中间那层，最上面一层也跟着消失。问题落在模块 gsb/batch54-go-app-config-07 的 config_override_stack.go，包名 task，类型 ConfigOverrideStack，负责基座值的独立更新、临时覆盖的分层入栈，以及任意层退出后的回落。关键方法签名保持如下：

NewConfigOverrideStack(cfg OverrideConfig) *ConfigOverrideStack
Config() OverrideConfig
SetNow(now time.Time)
SetBase(key, value string) (BaseValue, error)
BaseValue(key string) (BaseValue, bool)
RegisterOverride(spec OverrideSpec) (Override, error)
RevokeOverride(overrideID string) (Override, error)
OverrideState(overrideID string) (Override, bool)
StackFor(key string) []Override
Effective(key string, subject Subject) (EffectiveValue, error)
ExplainSource(key string, subject Subject) (SourceExplanation, error)
AdvanceDue(now time.Time) (int, error)
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 基座按键独立维护当前值与修订号，首次写入修订号为一，之后每次加一；空键返回 ErrInvalidOverride。
2. 登记覆盖校验标识、键、范围与范围标识，空白或未知范围返回 ErrInvalidOverride；同一标识重复登记返回 ErrOverrideExists。
3. 覆盖寿命必须为正且不超过二十四小时，否则返回 ErrInvalidTTL；起始时刻为空取当前时刻，起始时刻在未来时处于待生效。
4. 同一键的非终态覆盖层数到八返回 ErrStackLimit；登记序号按同键递增，撤销与到期不回收序号。
5. 同范围覆盖按登记序构成栈，后登记为栈顶；读取先找与主体匹配的最窄范围，取该范围栈顶，找不到再退到更宽范围，全部没有才读基座当前值。
6. 读取结果给出值、来源、范围、覆盖标识与基座修订号；来源为覆盖时使用栈顶值，来源为基座时使用当前基座值；解释结果按由窄到宽列出参与匹配的层与最终取值；键既无覆盖也无基座返回 ErrKeyNotFound。
7. 撤销覆盖把该层置为已撤销并立即摘除；撤销栈顶后当前值回落到同范围下一层；撤销中间层不改变上层位置，栈保持连续；重复撤销返回原状态。
8. 到期推进把到达到期时刻的生效层置为已到期并返回摘除条数，把到达到始时刻的待生效层转为生效；重复推进返回零；到期层只摘自己，不影响其他范围。
9. 最窄范围栈清空后回落到仍生效的较宽范围，而不是直接回基座；较宽范围也为空才读基座。
10. 覆盖退出时读基座当前值，不读登记时的快照；覆盖期间基座连续更新多次，全部覆盖退出后读最后一次写入的值。
11. 导出保存基座修订号、层范围与到期时刻；恢复后栈顺序、生效状态与到期时刻一致，载荷无法解析返回 ErrBadSnapshot 且不破坏当前内容。
12. 栈顶到期与人工撤销同刻发生时只摘除一次且最终值一致；同范围覆盖全部退出后基座被回滚到更早内容时仍读当前基座值，不以修订号变旧为由拒绝。硬性约束：登记、撤销、到期推进与基座写入在同一临界区完成，读取只能看到完整栈；摘除任意层后栈保持连续，上层位置不变；覆盖与基座各自独立更新，互不覆盖；每键八层、单次二十四小时是硬顶；导出与恢复要么全成要么全不成，绝对到期时刻重启后不得失真。

## 运行方式

在模块目录执行：

```bash
go test ./...
```
