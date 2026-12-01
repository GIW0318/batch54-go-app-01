# 季度接口评审材料 · batch54-go-app-notify-01

模块：`gsb/batch54-go-app-notify-01`（包 `task`，类型 `NotifyDispatchPlanner`）
实现文件：`notify_dispatch_planner.go`
复跑脚本：`scripts/review_replay.sh`（场景程序：`scripts/reviewdemo/main.go`）
原始输出：`artifacts/review-materials.txt`（47 项场景断言）、`artifacts/review-replay.log`（构建/静态检查/全量测试/场景复跑）

## 复跑方式

```bash
bash scripts/review_replay.sh
# 等价于依次执行：gofmt 检查 -> go build ./... -> go vet ./... -> go test ./... -count=1 -> go run ./scripts/reviewdemo
```

脚本退出码为 0 即全部通过；评审场景程序任何断言失败会以非零退出码结束。

## 修复要点（对应退回的三类问题）

- 同一份计划主渠道与备用渠道各发一次：`Dispatch` 只写一条主渠道回执；`Failover` 仅在计划处于 `dispatched`、主渠道无送达证据且调用证据未声明已送达时执行，且全生命周期只接管一次（`Failovers==1` / 状态 `taken_over`），再次接管返回 `ErrFailoverExhausted`；主渠道已有送达回执或证据 `PrimaryDelivered=true` 时返回 `ErrPrimaryDelivered`，不产生第二条触达记录；回执号全局去重，重复返回 `ErrReceiptConflict`。
- 偏好变更后计划跳回旧版本/已确认计划被改写：`Plan` 读取接收人当前偏好版本并把 `PreferenceVersion`、`Primary`、`Backups`、`Devices` 固化进计划；同一意图重复 `Plan` 返回同一生效计划（返回副本标记 `Duplicate`），后续 `SetPreference` 只影响之后新建的意图计划；`Confirm` 后状态机只允许 `planned -> confirmed`，重复确认返回 `ErrStateConflict`，渠道链无任何可改入口。
- 低优先级占用高优先级专用安全通道：规划按偏好顺序筛选，低/普通优先级跳过 `dedicated_high` 渠道并置 `Degraded=true`，降级到普通渠道；候选全部被跳过时返回 `ErrNoEligibleChannel`，绝不借道专用通道；高优先级才可选择专用渠道。
- 对账与设备：超时但实际送达时以证据/回执为准；接管后主渠道迟到成功标记 `Duplicate=true`、`DuplicateTouches+1`，保留两条回执且状态不回退 `dispatched`；设备令牌规划时只保留 `Valid=true` 并保持顺序，全失效时设备列表为空但渠道链仍可派发。
- 持久化：`Snapshot` 导出渠道、偏好（含版本）、意图、计划与全部回执、回执去重表与序列号；`Restore` 先完整解析校验并在局部构建新状态，最后在同一把互斥锁内原子替换；载荷损坏或标记/结构非法返回 `ErrBadSnapshot` 且不破坏当前状态。所有公开方法经同一 `sync.Mutex` 串行化，规划/派发/接管的检查与写入在同一临界区完成。

## 材料一 · 渠道链与回执清单（关键场景实测）

| 场景 | 计划链（primary -> backups） | 状态 | 回执清单 | 结论 |
| --- | --- | --- | --- | --- |
| 主渠道成功即结算 | `push -> [sms]` | `delivered` | `rcpt-primary-1/push/primary/attempt1/已送达`（仅 1 条） | `Failover` 返回 `ErrPrimaryDelivered`，无第二条触达 |
| 主渠道超时接管一次 | `push -> [sms,email]` | `taken_over` | `late-push-rcpt/push/primary/attempt1/已送达`；`attempt-xxxx/sms/backup/attempt2/未送达`（共 2 条） | 接管走首个备用 `sms`；第二次接管 `ErrFailoverExhausted` |
| 超时证据称已送达 | `push -> [sms]` | `dispatched` | 仅 `push/primary` 1 条 | `Failover(Evidence{PrimaryDelivered:true})` 返回 `ErrPrimaryDelivered`，以证据为准不接管 |
| 接管后主渠道迟到成功 | `push -> [sms,email]` | `taken_over`（标记重复触达） | 主回执补记 `late-push-rcpt` 已送达 + 备用 `sms` 回执，保留 2 条 | `Duplicate=true, DuplicateTouches=1`；重复回执号 `ErrReceiptConflict`；不回退 `dispatched` |
| 无备用渠道 | `push -> []` | `dispatched` | 仅主回执 | `Failover` 返回 `ErrNoBackupChannel`，状态与计数不变 |
| 抑制 | `push -> [sms]`（已确认） | `suppressed` | 无派发回执 | `MarkSuppressed` 记录原因；`Dispatch` 返回 `ErrPlanSuppressed`；再 `Confirm` 返回 `ErrStateConflict` |

渠道登记校验实测：空白名称 `ErrInvalidChannel`；非法类别（如 `legacy`）`ErrInvalidChannel`；重复名称 `ErrChannelExists`；超过配置容量 `ErrChannelLimit`。类别仅接受 `standard` 与 `dedicated_high`。

## 材料二 · 偏好版本定格记录

| 意图 | 计划 | 规划时版本 | 渠道链 | 偏好随后变更 | 结果 |
| --- | --- | --- | --- | --- | --- |
| `intent-freeze` | `plan-0001` | v1 | `push -> [sms]`，设备仅保留有效 `dev-a` | 接收人升到 v2 `[sms,email]` | 已确认计划仍为 v1 / `push -> [sms]`，不变 |
| `intent-new-version` | `plan-0002` | v2 | `sms -> [email]` | — | 新计划采用最新 v2 |
| `intent-freeze` 重复规划 | 同一 `plan-0001` | v1 | 同链 | — | 返回同一 PlanID 且 `Duplicate=true`（同一通知同一接收人唯一生效计划） |

`SetPreference` 版本必须严格递增：首版版本 0 返回 `ErrPreferenceVersion`；同版本/旧版本返回 `ErrPreferenceVersion`；空白接收人 `ErrInvalidPreference`；空渠道 `ErrInvalidPreference`；未知渠道 `ErrUnknownChannel`；渠道全部不可用 `ErrInvalidPreference`。

## 材料三 · 低优先级降级结论

| 意图优先级 | 偏好候选顺序 | 规划结果 | `Degraded` |
| --- | --- | --- | --- |
| low | `safety(dedicated_high,可用)`, `sms(standard,可用)` | 跳过 `safety`，主渠道 `sms`，无备用 | `true` |
| normal | 同上 | 跳过 `safety`，主渠道 `sms` | `true` |
| high | `safety`, `sms` | 主渠道 `safety`，备用 `[sms]` | `false` |
| low | 仅 `safety(dedicated_high)` | `Plan` 返回 `ErrNoEligibleChannel`，不生成计划 | — |

结论：低/普通优先级在规划阶段即与高优先级专用通道隔离，安全通道只承载高优先级告警；降级事实落在计划 `Degraded` 标记上供评审与审计。

## 材料四 · 备用接管与恢复脚本复跑

`scripts/review_replay.sh` 复跑结果（退出码 0）：

- `gofmt -l .` 无输出；`go build ./...` 通过；`go vet ./...` 通过。
- `go test ./... -count=1`：`tests` 包 21 个用例全部通过——原始 15 条验收用例（未改动）+ 新增 6 条盲区/原子性用例（`TestBlindSpotEvidenceDeliveredBlocksFailover`、`TestBlindSpotLatePrimaryAfterTakeover`、`TestBlindSpotBackupDeliveryThenLatePrimary`、`TestBlindSpotDeviceTokensCompaction`、`TestBlindSpotSnapshotPreservesTakeover`、`TestBlindSpotConcurrentDispatchIsAtomic`）。
- `go test -race ./...` 全部通过（32  goroutine 并发派发同一已确认计划：恰有 1 次成功、31 次 `ErrAlreadyDispatched`，回执仅 1 条）。
- `go run ./scripts/reviewdemo`：47 项断言全部 `[PASS]`，输出 `REVIEW_DEMO_RESULT: PASS`。
- 恢复复跑：对含“主+备两条回执、已接管”的计划快照后恢复到全新 planner，状态 `taken_over`、`Failovers=1`、链 `push -> [sms,email]`、`PreferenceVersion=1`、两条回执（含迟到送达号）全部一致；恢复后再次接管仍 `ErrFailoverExhausted`；损坏载荷 `{"plans":[{"plan_id":` 返回 `ErrBadSnapshot` 且原计划状态保持 `taken_over`。

## 交付文件

- `notify_dispatch_planner.go`：完整实现（保持题面全部类型、错误哨兵、常量与方法签名）。
- `tests/test_review_blindspots_test.go`：行为 10–12 与并发原子性的回归用例。
- `scripts/reviewdemo/main.go`：评审材料场景程序（自带断言）。
- `scripts/review_replay.sh`：一键复跑脚本。
- `artifacts/review-materials.txt`：场景程序完整材料输出。
- `artifacts/review-replay.log`：脚本完整复跑日志。
