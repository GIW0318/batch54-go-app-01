# batch54-go-app-config-10 / config_value_quarantine

模块路径：`gsb/batch54-go-app-config-10`
包名：`task`
实现文件：`config_value_quarantine.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-10` 导入实现）

## 题面

发布事故的追责记录里写着：一次手误把超时从 5.0 改成 500，配置服务照单全收，十分钟后支付链路集体超时；复盘时又发现，同键的正常微调因为样本只有三个被反复隔离，而有绝对上限的键在界内波动也被相对规则拦下。追责会开到最后，大家承认问题不在手误，而在隔离判定没有分路径。问题落在模块 gsb/batch54-go-app-config-10 的 config_value_quarantine.go，包名 task，类型 ConfigValueQuarantine，负责按键维护发布基线、绝对边界与离群隔离单。关键方法签名保持如下：

NewConfigValueQuarantine(cfg QuarantineConfig) *ConfigValueQuarantine
Config() QuarantineConfig
SetNow(now time.Time)
RegisterKey(key string) (KeyState, error)
DeclareBounds(key string, bounds ValueBounds) (KeyState, error)
SubmitCandidate(key string, value float64, digest string) (CandidateResult, error)
Baseline(key string) (Baseline, error)
KeyState(key string) (KeyState, bool)
ListQuarantines(key string) []ValueQuarantine
ReleaseQuarantine(quarantineID string, publishSucceeded bool) (ValueQuarantine, error)
RejectQuarantine(quarantineID, reason string) (ValueQuarantine, error)
ExpireQuarantines(now time.Time) (int, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册键校验标识，空白返回 ErrInvalidKey、重复返回 ErrKeyExists；新键没有当前值、基线为空、未声明任何边界。
2. 声明绝对边界时下界大于上界返回 ErrInvalidBounds，未注册键返回 ErrKeyNotFound；边界按闭区间解释，撤销边界后该键回到无边界路径。
3. 提交候选校验键存在、摘要非空、值为有限数；非数值与无穷值返回 ErrInvalidValue，摘要为空返回 ErrInvalidDigest，且不改动任何账。
4. 声明了边界就只按闭区间判定：界内放行，超出边界即隔离；即使离散度很大也不叠加相对判定。
5. 未声明边界且基线少于五个样本时直接放行并建立基线，不生成隔离单。
6. 未声明边界且样本足够时，用最近二十个发布值的中位数与中位数绝对偏差判定，阈值取三倍缩放偏差；超出隔离，未超出放行。
7. 放行候选把当前值替换成候选值并将值追加进基线窗口，窗口只保留最近二十个；隔离候选不改当前值与基线。
8. 同一键同一值摘要在待审期间复用同一张隔离单；已拒绝或已超时的不复用，必须重新判定并生成新单。
9. 放行只在发布成功后更新基线与当前值；发布失败保持已批准未发布，基线与当前值不变；拒绝与超时只改隔离单状态，对已拒绝或已超时单放行返回 ErrQuarantineState。
10. 隔离单二十四小时到期，单键最多二十张待审单，触顶后新的离群候选返回 ErrQuarantineLimit 且不生成单据。
11. 快照保存键、边界、基线窗口、当前值与隔离单；恢复后判定路径、到期时刻与待审计数不变；载荷损坏返回 ErrBadSnapshot 且当前内容不变。
12. 同一键的提交、放行、拒绝与超时清理串行提交，基线原子替换，读取方不得看到半更新窗口。三条边界要写进说明：同一离群值第一次被拒绝后再次提交必须重新判定，不能复用已拒绝的隔离单；键的绝对边界撤销后，旧隔离单仍按撤销前的边界解释；放行到发布之间值再次被修改时，发布按放行时的值，不重新隔离。硬性约束：边界路径与离散度路径互斥，有边界时不得叠加相对判定；基线更新只发生在放行且发布成功之后，原子替换；基线窗口、最少样本数、待审单数与隔离时长都是硬上限；导出不得看到半更新基线，恢复要么全成要么全不成。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
