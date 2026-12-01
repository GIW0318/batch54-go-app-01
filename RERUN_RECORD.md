# 复跑记录：共享执行槽 · 等待边 · 优先级捐赠联动修复

- 模块：`gsb/batch54-go-app-req-03`，包 `task`，类型 `ReqPriorityDonationPool`
- 修复文件：`req_priority_donation_pool.go`
- 审计镜像用例：`zz_audit63786/audit_test.go`（8 个 `TestZZ*` 用例，独立包 `donationaudit`）
- 交接说明：`docs/donation-pool-handoff.md`（导出格式 v1 与恢复顺序）
- 复跑日期：2026-12-02（Asia/Shanghai），对应题面时间 02:17
- 环境：Go `go1.23.4 linux/amd64`，gcc 15.2.0；沙箱默认构建缓存目录只读、`/tmp` tmpfs 已满，复跑改用工作区内 `GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp`

## 1. 复跑命令与结果

```bash
cd /home/admin/feedback/uid63786
export GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp

go test ./tests/ -count=1 -v          # 题面可见套件 15 例
go test ./... -count=1 -v             # 可见 15 例 + 本地审计 8 例，共 23 个 PASS
go test ./... -count=1 -race          # 竞态检测全量通过
go vet ./...                          # 无告警
gofmt -l req_priority_donation_pool.go zz_audit63786/audit_test.go   # 无输出
go test ./zz_audit63786/ -run TestZZThreeTaskCycleReplay -count=1 -v # 成环复跑
```

结果（原始日志在 `artifacts/`）：

```text
$ go test ./tests/ -count=1
ok  	gsb/batch54-go-app-req-03/tests	0.002s

$ go test ./... -count=1
?   	gsb/batch54-go-app-req-03	[no test files]
ok  	gsb/batch54-go-app-req-03/tests	0.002s
ok  	gsb/batch54-go-app-req-03/zz_audit63786	0.008s

$ go test ./... -count=1 -race
?   	gsb/batch54-go-app-req-03	[no test files]
ok  	gsb/batch54-go-app-req-03/tests	1.011s
ok  	gsb/batch54-go-app-req-03/zz_audit63786	1.069s

$ go vet ./... && gofmt -l req_priority_donation_pool.go zz_audit63786/audit_test.go
（无输出，退出码 0）
```

题面可见 15 个用例全部 PASS：`TestSubmitTaskStartsQueued`、`TestAcquireSlotExclusive`、`TestWaitRequiresOccupiedSlot`、`TestWaitEdgeRecordedWithChain`、`TestDonationRaisesHolderEffective`、`TestReleaseRestoresBaseAndHandsOff`、`TestCycleRejectedWithoutPriorityChange`、`TestMediumTaskStaysBehindDonatedHolder`、`TestCancelWaitingTaskRemovesEdge`、`TestCancelQueuedTask`、`TestExportRestoreKeepsGraph`、`TestRestoreRejectsMalformedGraph`、`TestEdgeLimitEnforced`、`TestInvalidReferences`、`TestTaskLimitEnforced`。

本地审计 8 例全部 PASS：`TestZZThreeTaskCycleReplay`、`TestZZStoryDonationHandoff`、`TestZZCancelHolderUnwind`、`TestZZWaiterCancelOnlyRemovesOwnEdge`、`TestZZSnapshotRoundTripAndCorruption`、`TestZZCapsAreHardAndOrdered`、`TestZZConcurrentAcquireSingleWinner`、`TestZZConcurrentMixedStress`。

## 2. 三条任务成环时的拒绝路径（复跑记录）

题面要求用一段复跑记录说明三条任务成环的拒绝路径。该场景由 `TestZZThreeTaskCycleReplay` 逐步构造并断言，下面是 `go test -v` 的真实输出（`artifacts/cycle-replay.log`）：

```text
=== RUN   TestZZThreeTaskCycleReplay
    audit_test.go:87: clock SetNow = 2026-12-02 02:17:00 CST
    audit_test.go:87: submit cyc-a base=2 / cyc-b base=6 / cyc-c base=5 -> all queued, effective=base
    audit_test.go:87: acquire: cyc-a owns slot-a, cyc-b owns slot-b, cyc-c owns slot-c (single holder each)
    audit_test.go:87: Wait(slot-a, cyc-b) accepted: edge cyc-b -> cyc-a (direct, active)
    audit_test.go:87: Wait(slot-b, cyc-c) accepted: edge cyc-c -> cyc-b (direct, active)
    audit_test.go:87: priorities before closing edge: cyc-a=2 cyc-b=6 cyc-c=5 (donation not invoked)
    audit_test.go:87: Wait(slot-c, cyc-a) REJECTED: wait edge would create a cycle
    audit_test.go:87: result.Cycle (sorted by id) = [cyc-a cyc-b cyc-c]
    audit_test.go:87: cycle path would be cyc-a -> cyc-c -> cyc-b -> cyc-a
    audit_test.go:87: priorities after rejection unchanged: cyc-a=2 cyc-b=6 cyc-c=5
    audit_test.go:87: chains after rejection: cyc-a=[cyc-a] cyc-b=[cyc-b cyc-a] cyc-c=[cyc-c cyc-b cyc-a]
    audit_test.go:87: all three slots still occupied by their original holders; no edge added for cyc-a
--- PASS: TestZZThreeTaskCycleReplay (0.00s)
PASS
ok  	gsb/batch54-go-app-req-03/zz_audit63786	0.002s
```

### 2.1 状态演化表

| 步骤 | 操作（同一临界区内） | 图变化 | 结果 |
| --- | --- | --- | --- |
| t0 | `Submit(cyc-a,2)` / `Submit(cyc-b,6)` / `Submit(cyc-c,5)` | 3 个 `queued` 任务，有效优先级=基础值 | 成功 |
| t1 | `AcquireSlot(slot-a,cyc-a)` 等三次 | 三个槽各有唯一持有者；三任务转 `running` 并记录 `SlotID` | 成功 |
| t2 | `Wait(slot-a, cyc-b)` | 活动边 `cyc-b → cyc-a`（槽 `slot-a` 属主 `cyc-a`） | 成功，`WaitResult.Edge.State=active` |
| t3 | `Wait(slot-b, cyc-c)` | 活动边 `cyc-c → cyc-b` | 成功 |
| t4 | `Wait(slot-c, cyc-a)` | 预检：从 `slot-c` 持有者 `cyc-c` 沿活动边行走 `cyc-c →(slot-b 属主) cyc-b →(slot-a 属主) cyc-a`，正好命中新等待者 `cyc-a`，判定加入 `cyc-a → cyc-c` 会闭合三环 | **拒绝**：`errors.Is(err, ErrWaitCycle)`；`WaitResult.Cycle=["cyc-a","cyc-b","cyc-c"]`（按标识升序） |
| t5 | 拒绝后核对 | 未新增边；`cyc-a` 无出边（`WaitChain(cyc-a)=[cyc-a]`）；两条既有边与三个槽属主原样；三任务有效优先级仍为 2/6/5 | 不变量成立 |

关键实现路径：`Wait` 在写入前调用 `cycleNodesLocked(holderID, waiterID)`（`req_priority_donation_pool.go:318`），命中环时 `sort.Strings(cycle)` 后返回 `WaitResult{Cycle: cycle}, ErrWaitCycle`；该分支位于任何 map 写入与优先级修改之前，所以成环拒绝是纯只读判定。

### 2.2 与题面故事的对应

题面凌晨 02:17 的线性卡链（低优先级报表占槽、高优先级结算等待、中优先级导出争抢）在 `TestZZStoryDonationHandoff` 中完整复跑：`report-low(base1)` 持 `exec-slot`，`settle-high(9)`、`export-mid-1(5)`、`export-mid-2(6)` 三条直接边登记；`Donate` 后持有者有效值抬到 9 且三条来源边记录基础值/捐赠值，等待者有效值不变；晚到的 `export-late(5)` 申请同一槽得 `ErrSlotBusy` 且有效值 5 < 持有者 9；释放后按基础优先级交接 `settle-high → export-mid-2 → export-mid-1`，幸存边逐次重指新持有者，链始终可解析。该用例在 `-race` 下通过。

## 3. 十二条行为与验证对应

| 需求 | 实现要点 | 可见/审计用例 |
| --- | --- | --- |
| 1 提交校验 | 标识非空白、`1<=base<=MaxPriority`、重复 `ErrTaskExists` 先于上限、新任务 `queued` 且有效值=基础值 | `TestSubmitTaskStartsQueued`、`TestZZCapsAreHardAndOrdered` |
| 2 单槽单持有者 | 占用槽再申请 `ErrSlotBusy`；任务已持槽再申请 `ErrTaskBusy`；互斥串行 | `TestAcquireSlotExclusive`、`TestZZConcurrentAcquireSingleWinner` |
| 3 等待登记 | 空槽 `ErrSlotIdle`、未知槽 `ErrSlotNotFound`（Wait 无记录槽双哨兵包装，见交接说明 §5）、未知等待者 `ErrTaskNotFound`、自己等自己 `ErrWaitSelf`、重复 `ErrEdgeExists` | `TestWaitRequiresOccupiedSlot`、`TestWaitEdgeRecordedWithChain` |
| 4 成环拒绝 | 建边前沿直接边探路；环上编号升序入 `Cycle`；不改优先级/图 | `TestCycleRejectedWithoutPriorityChange`、`TestZZThreeTaskCycleReplay` |
| 5 直接边捐赠 | 仅遍历本槽活动直接边；记录来源边、`WaiterBase`、`DonatedPriority`；持有者取 `max(自身基础, 等待者基础最大值)`；等待者不变、不跨链 | `TestDonationRaisesHolderEffective`、`TestZZStoryDonationHandoff` |
| 6 释放恢复与逆序清理 | 先恢复持有者基础值（`Restored=1`，仅一次），再按登记逆序撤销胜者边/重指幸存边；重复释放 `ErrSlotIdle` | `TestReleaseRestoresBaseAndHandsOff` |
| 7 最高基础等待者接手 | 交接按基础优先级降序、同值按登记序；捐赠不改变排队位次；中优先级晚到者不能抢槽且有效值低于捐赠后持有者 | `TestReleaseRestoresBaseAndHandsOff`、`TestMediumTaskStaysBehindDonatedHolder`、`TestZZStoryDonationHandoff` |
| 8 等待者/排队取消 | 等待者只撤自己的边并 `canceled`；排队取消不碰槽；未知任务 `ErrTaskNotFound` | `TestCancelWaitingTaskRemovesEdge`、`TestCancelQueuedTask`、`TestZZWaiterCancelOnlyRemovesOwnEdge` |
| 9 持有者取消 | 先走释放流程（恢复+逆序清边+交接）再标记 `canceled`；抬高值回到基础、不留给下任 | `TestZZCancelHolderUnwind`（可见套件无持有者取消用例，由审计覆盖） |
| 10 等待链 | 等待者→持有者方向，无出边即止；未知任务报错；重复编号内部错误防御 | `TestWaitEdgeRecordedWithChain`、`TestEdgeLimitEnforced`、全部 `mustChain` 断言 |
| 11 硬顶 | 任务/活动边/优先级三上限分别 `ErrTaskLimit/ErrEdgeLimit/ErrInvalidPriority`，拒绝不影响已登记内容 | `TestTaskLimitEnforced`、`TestEdgeLimitEnforced`、`TestZZCapsAreHardAndOrdered` |
| 12 导出/恢复 | JSON v1 保存基础/有效/状态/槽归属/边来源与次序；恢复后有效值与链一致；坏载荷 `ErrBadSnapshot` 且现图不变；全成或全不成 | `TestExportRestoreKeepsGraph`、`TestRestoreRejectsMalformedGraph`、`TestZZSnapshotRoundTripAndCorruption` |
| 并发硬约束 | 单一 `sync.Mutex` 覆盖全部入口；导出持锁序列化；恢复先建后换；64  goroutine 抢槽恰一胜；16 goroutine 混合压测 `-race` 干净 | `TestZZConcurrentAcquireSingleWinner`、`TestZZConcurrentMixedStress`、`artifacts/go-test-race.log` |

## 4. 交付物

- `req_priority_donation_pool.go`：完整实现（保持题面全部导出类型、错误哨兵、常量与方法签名不变，仅新增私有索引/快照 DTO/辅助函数与互斥锁）。
- `zz_audit63786/audit_test.go`：8 个本地审计用例（成环复跑、故事全链路、持有者取消逆序撤销、等待者取消范围、快照往返与 9 类损坏、硬顶次序、并发抢槽、混合竞态）。
- `docs/donation-pool-handoff.md`：交接说明（模型、十二条规则、并发保证、导出格式 v1、恢复顺序与校验矩阵、未知槽错误约定、运行方式）。
- `RERUN_RECORD.md`：本复跑记录。
- `artifacts/`：`cycle-replay.log`、`go-test-visible-verbose.log`、`go-test-all-verbose.log`、`go-test-all.log`、`go-test-race.log`、`go-vet-gofmt.log`、`export-sample.json`。

## 5. 复跑结论

题面可见 15 例与本地审计 8 例全部通过，`-race`、`go vet`、`gofmt` 均干净。三条任务成环的关闭边被确定性拒绝，返回升序环编号 `[cyc-a cyc-b cyc-c]`，且拒绝前后优先级与图状态零变化；槽位、等待边与优先级捐赠已通过同一临界区与同一套边序规则联动，单槽单持有者、捐赠不跨链、恢复只执行一次三条不变量由测试与竞态压测共同守住。
