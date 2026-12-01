# 复跑记录：门闩 · 观察期 · 稳定版本栈对账

- 模块：`gsb/batch54-go-app-config-03`，包 `task`，类型 `ConfigBlueGreenCutover`
- 修复文件：`config_blue_green_cutover.go`
- 复跑环境：Go `go1.23.4 linux/amd64`；沙箱默认构建缓存只读，复跑时 `GOCACHE=/tmp/gocache`
- 复跑日期：2026-12-02（Asia/Shanghai）

## 1. 复跑命令与结果

```bash
cd /home/admin/feedback/uid63790
export GOCACHE=/tmp/gocache
go test ./... -count=1
go test ./... -count=1 -race
go test ./tests/ -run 'TestDuplicateCutoverKeepsObservation|TestSnapshotRestoreKeepsObservation|TestSubmitCutoverSwitchesRoute' -count=1 -v
gofmt -l config_blue_green_cutover.go   # 无输出
go vet ./...                            # 无告警
```

全量可见套件 15 个用例全部通过（`artifacts/rerun-final-verbose.log`），race 全量通过（`artifacts/rerun-final-race.log`）；重复提交定向复跑输出见 `artifacts/rerun-duplicate-deadline.log`：

```text
=== RUN   TestSubmitCutoverSwitchesRoute
--- PASS: TestSubmitCutoverSwitchesRoute (0.00s)
=== RUN   TestDuplicateCutoverKeepsObservation
--- PASS: TestDuplicateCutoverKeepsObservation (0.00s)
=== RUN   TestSnapshotRestoreKeepsObservation
--- PASS: TestSnapshotRestoreKeepsObservation (0.00s)
PASS
ok  	gsb/batch54-go-app-config-03/tests	0.002s
```

另外按题面 12 条行为与审计场景（进行中单子生命周期、摘要重绑与过期计数、观察失败不回切、截止边界与回切上一代、快照语义损坏与副本隔离、并发创建/提交）编写的本地镜像用例也全部通过 `-race`。

## 2. 重复提交流程：截止时刻如何保持不变

固定时钟基准 `cutoverBaseTime = 2026-08-17T23:40:00Z`，默认 `ObservationPeriod = 5m`。截止时刻是**首次成功切流时写入单子的绝对时刻**，之后所有重复提交只读取、不重算：

| 时钟 `SetNow` | 动作 | 临界区内行为 | `ObservationDeadline` | 路由指针 |
| --- | --- | --- | --- | --- |
| `23:40:00` (t0) | 建单 `case-1/res-1/v1`，绑候选 `v2@sha256:6f1c2a`，上报 `smoke/config/traffic` 三条必检全过，`Gate` 就绪 | `Gate` 把单子从 `warming` 置为 `ready`；路由仍是 `v1`，栈 `[v1]` | 零值 | `v1` |
| `23:40:00` (t0) | 首次 `SubmitCutover(case-1, digest)` | 门闩 `Ready` 且摘要一致；同一把互斥锁内**唯一一次**把路由指针原子替换为 `v2`；进入 `observing`；盖 `CutoverAt=t0`，写死 `Deadline = t0 + 5m = 23:45:00Z` | `23:45:00Z` | `v2` |
| `23:41:00` (t0+1m) | `SetNow` 后再次 `SubmitCutover(case-1, 同一 digest)` | 命中 `state==observing` 的幂等分支：直接返回首次结果的副本 `{Applied:false, AlreadySubmitted:true, ObservationDeadline:23:45:00Z}`；**不**执行 `now+period`、**不**再写路由、**不**改状态 | `23:45:00Z`（原样） | `v2` |
| `23:41:00` | `Observation(case-1)` | `Remaining = Deadline - now = 23:45 - 23:41 = 4m0s`（负数归零） | `23:45:00Z` | `v2` |
| 快照后新服务 `SetNow(23:41)` 并 `Restore(data)` | 快照持久化了绝对截止时刻；`Restore` 不覆盖调用方时钟 | 恢复后 `Observation.Remaining` 仍为 `4m`；恢复后的重复提交同样返回原 `Deadline` | `23:45:00Z` | `v2` |
| `23:45:00` (t0+5m) | `ConfirmStable(case-1)` | `now.Before(Deadline)` 为 false（整点即到期，边界闭合）；候选 `v2` 压栈 → `[v1,v2]`，单子 `stable` | `23:45:00Z` | `v2` |

对应实现要点（`config_blue_green_cutover.go`）：

- 截止时刻只在首次切流路径赋值一次：`record.ObservationDeadline = now.Add(c.cfg.ObservationPeriod)`，随后 `c.routes[resourceID] = record.CandidateVersion`，两步在同一临界区。
- 观察期内重复提交走 `if record.State == CaseStateObserving { return c.buildResultLocked(record, false, true), nil }`，返回的 `ObservationDeadline` 取自既有记录，绝不重新 `Add`。
- `Observation` 与 `ConfirmStable` 都用绝对时刻比较/求余量，因此 `SetNow` 前移时钟、快照跨进程恢复都不会重置观察期。
- `ReportObservation(caseID, false)` 只置 `Unstable=true` 并等待人工决定：不回切路由、不动版本栈、不清空 `ObservationDeadline`；再次上报健康可清除 `Unstable`。

这正是 `TestDuplicateCutoverKeepsObservation` 与 `TestSnapshotRestoreKeepsObservation` 断言的内容：第二次提交 `AlreadySubmitted==true && Applied==false`，且 `second.ObservationDeadline.Equal(first.ObservationDeadline)`、恢复后 `Remaining==4*time.Minute`。

## 3. 门闩三列：检查行与计数口径

题面故事里“第三行还空着，切上去的却是三小时前的候选”，对应的就是预热检查表第三行（`traffic`）没有当前代有效结果，门闩却被绕过。修复后检查项按名称 upsert（同名最新上报为准），每条结果绑定两个作废键：**候选摘要 `Digest`** 与 **检查项版本 `CheckVersion`**；任一与单子当前值不一致即过期，只计数、不满足门闩。

检查明细表（以标准三行为例）：

| 检查行 `Name` | 必检 `Required` | 上报内容 `Passed` | 绑定 `Digest` / `CheckVersion` | 门闩去向 |
| --- | --- | --- | --- | --- |
| `smoke` | true | true/false | 必须等于 `CandidateDigest` 且版本等于 `CheckVersion` | 有效则进 `Required/Passed/Failed`；过期则进 `Stale`，必检 additionally 进 `Missing` |
| `config` | true | true/false | 同上 | 同上 |
| `traffic` | true | true/false | 同上 | 第三行为空/过期/失败都会让门闩不闭合 |
| 可选检查（`Required=false`） | false | 任意 | 同上 | 只记录；过期计入 `Stale`，不参与就绪判定 |

`GateReport` 的“三列”判定口径：

| 口径列 | 字段 | 计算规则 |
| --- | --- | --- |
| 必检分母/结果列 | `Required` / `Passed` / `Failed` | 仅统计**当前代有效**（摘要与检查版本都匹配）的必检行：`Required` 为总数，`Passed`、`Failed` 按 `Passed` 拆分 |
| 缺口列 | `Missing` | 必检行的最新结果摘要/版本过期（每条计 1）；若当前代一条有效必检都没有（`Required==0` 且无过期必检），兜底计 `1`，即“没有任何必检项” |
| 过期列 | `Stale` | 所有摘要或检查版本与当前候选不一致的最新检查行（含可选），只记作过期 |

就绪判据唯一且严格：

```go
Ready = Required > 0 && Failed == 0 && Missing == 0
```

各场景对账（与可见测试一一对应）：

| 场景 | Required | Passed | Failed | Missing | Stale | Ready |
| --- | --- | --- | --- | --- | --- | --- |
| 建单绑定后未上报任何检查 | 0 | 0 | 0 | 1 | 0 | false（`TestBindCandidateWarmsUp`） |
| `smoke/config/traffic` 三必检全过 | 3 | 3 | 0 | 0 | 0 | true |
| 同上但 `traffic` 失败 | 3 | 2 | 1 | 0 | 0 | false（`TestGateRequiresAllRequiredChecks`） |
| `smoke` 报旧摘要、`config` 报当前摘要 | 1 | 1 | 0 | 1 | 1 | false（`TestGateBindsChecksToDigest`） |
| 同名补报 `smoke` 当前摘要（覆盖旧行） | 2 | 2 | 0 | 0 | 0 | true |
| `AdvanceCheckVersion` 后（版本 1→2，旧结果清空） | 0 | 0 | 0 | 1 | 0 | false |
| 推进后只补报 `smoke` 一条 | 1 | 1 | 0 | 0 | 0 | true（`TestCheckVersionInvalidatesResults`） |

作废触发点：

- `BindCandidate` 发现候选摘要变化：清空该单全部检查结果（旧摘要结果一律作废），单子回到 `warming`。
- `AdvanceCheckVersion`：`CheckVersion+1` 并清空全部检查，必须重新上报（初始 `CheckVersion=1`，推进后为 `2`）。
- `ReportCheck` 要求名称非空且摘要非空，否则 `ErrInvalidCheckName`；摘要与当前候选不一致的结果照常落库但 `Stale=true`，不参与门闩。
- `Gate` 在切流前阶段会把 verdict 回写为 `ready`/`warming`；`SubmitCutover` 不依赖历史状态，而是在同一临界区重新计算门闩。

提交侧的两道闸（都在改路由之前）：门闩未就绪 → `ErrGateNotReady`；门闩就绪但入参摘要与候选不一致 → `ErrDigestMismatch`。两条错误路径都不改动路由，摘要拒绝后单子仍为 `ready`、门闩仍就绪（`TestSubmitRejectsWrongDigest`、`TestSubmitBeforeGateReady`）。

## 4. 稳定版本栈：进入与退出条件

栈是**资源级**状态，按最旧→最新排列，默认深度上限 `MaxStackDepth=2`（构造时 `0` 或 `>2` 归一为 `2`，`1` 允许）。它与路由指针、切换单三者通过同一把锁和同一条生命周期对齐：

| 动作 | 前置条件 | 栈变化 | 路由 / 单子变化 |
| --- | --- | --- | --- |
| `CreateCase`（新资源） | caseID/resourceID/baseVersion 去空白后非空；caseID 唯一；该资源无 `idle/warming/ready/cutover/observing` 进行中单（否则 `ErrCaseInProgress`） | 初始化为 `[baseVersion]`，只含基线一代 | `Route=baseVersion`；新单 `idle`；重复 caseID → `ErrCaseExists`；已结束单（`stable/rolled_back/aborted`）不阻挡新单 |
| `CreateCase`（已有资源） | 上一单已结束 | **栈与路由保持不动**，历史代不被新单重置 | 新单记录自身 `BaseVersion` |
| `BindCandidate` / `ReportCheck` / `Gate` | 单子尚未提交（`observing` 及以后拒绝绑定/推进，`ErrCaseState`） | 栈不变 | 单子进入/回到 `warming`，门闩闭合时 `ready` |
| `SubmitCutover` 首次成功 | 实时门闩就绪且摘要一致 | **栈不变**（候选此时还不是稳定版） | 唯一路由指针替换为候选；单子 `observing`；盖绝对截止时刻 |
| `Observation` / `ReportObservation` | 观察期单子 | 栈不变 | 健康失败仅置 `Unstable`，不自动回切、不清截止时刻 |
| `ConfirmStable` **入栈** | 单子 `observing` 且 `now >= ObservationDeadline`；提前返回 `ErrObservationPending` 且一切不变 | `append(候选)`；超过深度则只保留最新两代、弹出最旧：`[v1,v2]` 压 `v3` → `[v2,v3]`（`TestStackDepthCappedAtTwo`） | 单子 `stable`；路由仍指向候选 |
| `Rollback(resourceID)` **出栈** | 资源存在；`len(stack)>=2`。资源不存在 → `ErrResourceNotFound`；只有一代 → `ErrNoRollbackTarget`，无任何改动 | 弹出栈顶（当前稳定代 = “被出栈的那一代”，作为 `CutoverResult.Version` 返回）；前驱代保留在栈内：`[v1,v2] → [v1]` | 唯一路由指针指回前驱 `v1`；产生被弹栈顶的 `stable` 单子置为 `rolled_back`（`TestRollbackPopsPreviousStable`） |
| 回切之后 | — | 被弹出的原候选已离栈 | 原候选**不**自动重新接流；必须为同一资源新建切换单，重新绑定摘要、重新上报、过门闩、重新提交 |
| `Snapshot` / `Restore` | — | 栈随快照整体序列化；`Stack()`/`CaseState()` 返回副本，外部改不到内部 | 快照在同一临界区导出，看不到半更新栈；`Restore` 先完整解析与构建新状态，再一次性换入；损坏载荷（截断 JSON、错误顶层类型、坏时间、未知 schema 等）→ `ErrBadSnapshot`，现有内容原样保留 |

对齐后的闭合链条：

```text
参数/唯一标识/进行中单校验
   → 绑定候选（摘要+检查版本绑定）
   → 三列门闩全达标（Required>0 且 Failed=0 且 Missing=0）
   → Submit：门闩 + 摘要双校验通过，才替换唯一路由指针并写绝对观察截止
   → 观察期：重复提交幂等返回首次截止；健康失败只标记不自动回切
   → 到期 Confirm：候选才入稳定栈，栈深最多两代、旧代挤出
   → Rollback：仅当栈≥2，弹当前稳定代、路由回指留栈的上一代，单子记 rolled_back
```

任一环节不闭合，后续动作一律拒绝且不改动路由/栈；创建、绑定、上报、判定、切流、确认、回切、快照/恢复全部在同一把 `sync.Mutex` 临界区内完成，因此同一资源的路由同一时刻只能被一个切换单改写。

## 5. 交付物

- `config_blue_green_cutover.go`：按上述契约完成全部 17 个方法，仅使用 Go 标准库。
- `artifacts/rerun-final-verbose.log`：`go test ./... -count=1 -v` 全量记录。
- `artifacts/rerun-final-race.log`：`go test ./... -count=1 -race` 记录。
- `artifacts/rerun-duplicate-deadline.log`：重复提交/快照截止时刻定向复跑记录。
- 本文件：`RERUN_RECORD.md`。
