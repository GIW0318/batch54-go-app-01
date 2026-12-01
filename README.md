# batch54-go-app-config-03

模块路径 `gsb/batch54-go-app-config-03`，包名 `task`，源文件 `config_blue_green_cutover.go`，类型 `ConfigBlueGreenCutover`。

## 题面

实际执行时第三行还空着，切上去的却是三小时前的候选；回切时又发现稳定版本栈里只剩当前一代，上一代早被挤掉。核对人把单子退回来，要求门闩、观察期与版本栈三者对得上，任何一环没闭合都不许切。问题落在模块 `gsb/batch54-go-app-config-03` 的 `config_blue_green_cutover.go`，包名 `task`，类型 `ConfigBlueGreenCutover`，负责切换单、预热门闩、单指针切流、观察期与稳定版本栈。关键方法签名保持如下：

NewConfigBlueGreenCutover(cfg CutoverConfig) *ConfigBlueGreenCutover
Config() CutoverConfig
SetNow(now time.Time)
CreateCase(caseID, resourceID, baseVersion string) (CutoverCase, error)
BindCandidate(caseID, version, digest string) (CutoverCase, error)
ReportCheck(caseID, name string, required, passed bool, digest string) (CheckResult, error)
AdvanceCheckVersion(caseID string) (CutoverCase, error)
Gate(caseID string) (GateReport, error)
SubmitCutover(caseID, digest string) (CutoverResult, error)
Observation(caseID string) (Observation, error)
ReportObservation(caseID string, healthy bool) (CutoverCase, error)
ConfirmStable(caseID string) (CutoverResult, error)
Rollback(resourceID string) (CutoverResult, error)
Route(resourceID string) (string, error)
Stack(resourceID string) ([]string, error)
CaseState(caseID string) (CutoverCase, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建切换单要求参数非空、标识唯一，新单处于空闲，路由指向基线版本，栈只含基线一代。
2. 绑定候选要求切换单尚未提交，记录版本与摘要并进入预热中；候选摘要变化后，之前针对旧摘要的检查结果一律作废。
3. 上报检查要求名称非空并携带候选摘要；检查分必检与可选，摘要与当前候选不一致的结果只记作过期，不参与门闩判定。
4. 门闩只认全部分项达标：任一必检项未通过、缺项、或没有任何必检项时都判为未就绪，路由指针保持不变；检查版本推进后旧结果全部作废，必须重新上报。
5. 提交切流只允许在已就绪且摘要与候选一致时进行：未就绪返回 ErrGateNotReady，摘要不符返回 ErrDigestMismatch，两者都不改动路由。
6. 提交成功后路由指针原子替换为候选版本并进入观察期，观察截止时刻为当前时刻加配置的观察时长；切流只改这一个指针，不引入第二个入口。
7. 观察期内重复提交返回首次结果与原截止时刻，不重置观察期，不重复替换路由。
8. 观察期内健康检查短暂失败时，切换单停在未稳定并等待人工决定，不自动回切，也不清空已记录的截止时刻。
9. 观察截止前确认稳定返回 ErrObservationPending；到期后确认把候选压入稳定版本栈，栈深最多两代，超出弹出最旧一代。
10. 回切只能指向当前稳定版本的上一代：栈里只有一代时返回 ErrNoRollbackTarget，成功时路由指回该版本、它留在栈内，结果给出被出栈的那一代，切换单记为已回退；原候选不自动重新接流，必须重新预热并重新提交。
11. 同一资源已有进行中的切换单时，新切换单被拒绝并返回 ErrCaseInProgress，而不是排队等待；已结束的切换单不影响新单。
12. 快照保存切换单阶段、候选摘要、检查结果、路由、版本栈与观察截止时刻；恢复后观察期按绝对时刻继续，载荷损坏返回 ErrBadSnapshot 且不破坏现有内容。硬性约束：创建、绑定、上报、判定、切流与确认在同一临界区完成，同一资源的路由只能由一个切换单改写；预热结果绑定候选摘要与检查项版本，任一变化即作废；门闩只认全部分项达标，观察期通过才允许压栈；导出不得看到半更新的栈，恢复要么全成要么全不成。另用一段复跑记录说明重复提交流程的截止时刻如何保持不变，并在说明里列清门闩三列与稳定版本栈的进出条件。

## 运行方式

```bash
cd batch54-go-app-config-03
go test ./... -count=1
```

测试位于 `tests/test_config_blue_green_cutover_test.go`，包名 `task`，通过 `impl "gsb/batch54-go-app-config-03"` 引用实现。全程只使用 Go 标准库。
