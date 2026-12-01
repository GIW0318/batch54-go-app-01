# 凌晨结算单日志重排与信号归宿对照

模块：`gsb/batch54-go-app-job-06`，包 `task`，类型 `JobSignalWaitGate`（实现：`job_signal_wait_gate.go`）。

说明：工作区内没有独立日志文件，下表三行原始日志按题面给出的周四凌晨 02:17 时间线事实复原为日志行形态；重排顺序、放行编号与丢弃原因对照，均按修复后状态机的实际口径给出。复盘时间取与测试时钟同族的 `2026-05-14（周四）`，门配置与 `tests` 辅助构造一致：缓存上限 3、默认超时 30s、最大超时 2m、信号 TTL 10m。

## 一、凌晨那三行日志（故障现场口径复原）

| 记录 | 时间 | 复原日志行 | 旧系统病灶 |
|------|------|------------|------------|
| L1 早到回调 | 02:16:00 | `callback received gate=GATE-SETTLE-NIGHT-06 signal=APR-SETTLE-20260514-001 stage=before-open result=unhandled` | 审批回调比作业到达等待节点（02:17:00）早一分钟；门尚未打开，早到信号没有缓存落点，直接丢失 |
| L2 补投同一信号 | 02:18:00 | `redelivery gate=GATE-SETTLE-NIGHT-06 signal=APR-SETTLE-20260514-001 result=no-dedup-match` | 补投按编号去重缺失：同一 `signalID` 没有统一索引，重复记录与消费侧匹配脱节，作业“像没收到” |
| L3 清理超时 | 02:19:00 | `gate=GATE-SETTLE-NIGHT-06 writer=cleanup-expire state=timed_out reason=deadline_reached` | 截止时刻已到，清理任务把等待门改为已超时并丢弃缓存 |
| L3' 并发消费 | 02:19:00 | `gate=GATE-SETTLE-NIGHT-06 writer=signal-consume state=released released_by=APR-SETTLE-20260514-001` | 信号消费几乎同时落库并自行改门；两个写者无共同临界区，同一门在日志里同时留下“已放行”和“已超时”两个终态 |

## 二、按门状态重排后的唯一时间线（修复后回放）

状态机：门 `未开门 → waiting(attempt=n) → released | timed_out | cancelled`；信号 `cached → consumed | discarded`。开门、投递、消费、超时、取消全程持有同一把 `g.mu`，状态判断与改写在同一临界区内完成。

```text
02:16:00  DeliverSignal(GATE-SETTLE-NIGHT-06, APR-SETTLE-20260514-001)
          门不存在 → 信号直接入缓存：state=cached
          ReceivedAt=02:16:00，ExpiresAt=02:26:00（SignalTTL=10m 硬上限）
02:17:00  OpenGate(GATE-SETTLE-NIGHT-06, JOB-SETTLE-06, timeout=2m)
          state=waiting，Attempt=1，OpenedAt=02:17:00，Deadline=02:19:00
          开门不清除既有信号表，02:16 的早到记录原样保留
02:18:00  DeliverSignal(GATE-SETTLE-NIGHT-06, APR-SETTLE-20260514-001)  // 审批补投
          按编号命中 02:16 的既有记录 → 返回同一 Signal，缓存条数仍为 1
02:19:00  Deadline 到达；ExpireGate 与 ConsumeSignal 竞争同一临界区，串行后仅一个终态：
          分支 A（消费先得锁）
            Consume 按到达顺序取第一个未过期 cached 信号 = APR-SETTLE-20260514-001
            信号 → consumed；门 → released，ReleasedBy=APR-SETTLE-20260514-001
            Expire 随后读到 released → ErrGateReleased，门状态与放行编号不回退
          分支 B（超时先得锁）
            Expire 判定 now >= Deadline → 门 → timed_out，CloseReason=deadline_reached
            缓存信号全部 → discarded，DiscardReason=gate_timed_out
            Consume 随后读到 timed_out → ErrGateExpired
```

事故当夜日志里 L3 与 L3' 并存，正是旧代码两个无锁写者各自改门造成的丢失更新；修复后两种调度都只允许一个终态（公开用例 `TestConcurrentConsumeAndExpire` 覆盖两种结局之一，`-race` 下重复压测稳定）。

## 三、放行编号与丢弃原因对照

| 凌晨记录 | 编号 | 修复后记录归宿 | 放行编号 / 丢弃原因 | 解释哪一次等待 |
|----------|------|----------------|----------------------|----------------|
| L1 早到回调 | `APR-SETTLE-20260514-001` | 门未开即缓存，随后被消费 | 门 `ReleasedBy=APR-SETTLE-20260514-001`；信号 `State=consumed` | 解释 02:17 作业开门后无信号可消费、空等到超时的第一次等待：旧代码早到信号没有存放处 |
| L2 补投 | `APR-SETTLE-20260514-001`（同编号） | 去重返回 L1 同一记录，不新增缓存；放行后再投返回 `consumed` 记录 | 不产生第二次放行；同一编号只能放行一次 | 解释“补投同一信号，作业又像没收到”：旧代码缺少按编号去重与统一缓存索引 |
| L3 清理超时 | 门 `GATE-SETTLE-NIGHT-06` | 门置 `timed_out`，缓存信号全部丢弃 | 门 `CloseReason=deadline_reached`；信号 `DiscardReason=gate_timed_out`（`DiscardReasonTimeout`） | 解释截止 02:19 那次超时等待的终态，是清理任务的合法动作 |
| L3' 并发消费 | 门 `GATE-SETTLE-NIGHT-06` 与首个有效信号 | 门置 `released`，其余缓存保留 | `ReleasedBy=<到达顺序第一个未过期编号>`；本时间线即 `APR-SETTLE-20260514-001` | 解释日志中“已放行”那一行；它与 L3 竞争同一把锁，败者返回对应终态错误 |
| 信号自身有效期（行为 9） | 例 `APR-SETTLE-20260514-002` | 消费清扫时 `now >= ExpiresAt`，跳过并置丢弃 | `DiscardReason=signal_ttl_expired`（新增常量 `DiscardReasonSignalExpired`） | 解释“信号仍在缓存但已过有效期”的空消费：返回 `ErrNoSignalPending`，门保持 waiting |
| 人工取消（行为 8） | 例取消原因 `operator stopped` | 门置 `cancelled`，缓存全部丢弃 | 门 `CloseReason=operator stopped`；信号 `DiscardReason=gate_cancelled`（`DiscardReasonCancelled`） | 解释值班/运维主动终止的等待；重复取消返回 `ErrGateCancelled` |
| 重试重开（行为 11） | 同一 `gateID` 的新 attempt | 仅 `timed_out`/`cancelled` 可重开：Attempt+1、清空上一轮信号、重算 Deadline | 新轮次放行编号属于新 attempt；上一轮丢弃记录随清缓存移除 | 解释作业重试时上一次缓存不继承，避免旧编号、旧丢弃原因污染新等待 |

## 四、三条记录如何闭环解释三次等待

- **L1 → 第一次等待（早到丢失）**：回调早一分钟到达时门不存在。修复后 `DeliverSignal` 对未开门的 gateID 直接落缓存并记录 `ReceivedAt/ExpiresAt`（`job_signal_wait_gate.go:196`）；`OpenGate` 新建门时保留既有信号表（`job_signal_wait_gate.go:188`），02:17 开门后 L1 立即可消费。
- **L2 → 第二次等待（补投无效）**：投递先按信号编号全状态扫描去重（`job_signal_wait_gate.go:206`），同编号永远返回同一条记录，缓存计数不出现中间态；缓存触顶时重复编号仍返回既有记录（`job_signal_wait_gate.go:222`）；门放行后同编号返回 `consumed` 记录，`ReleasedBy` 不回退（`job_signal_wait_gate.go:305`）。
- **L3/L3' → 第三次矛盾（同门既放行又超时）**：`ConsumeSignal` 与 `ExpireGate` 都在同一临界区内先判状态再改写（`job_signal_wait_gate.go:267`、`job_signal_wait_gate.go:312`）。消费只取到达顺序第一个未过期缓存信号并一次性完成“信号 consumed + 门 released + 记录 ReleasedBy”；超时到点一次性完成“门 timed_out + CloseReason + 全缓存 discarded”。并发下只有一个写者成功，另一个得到 `ErrGateReleased` 或 `ErrGateExpired`。
- **重启口径**：`Snapshot` 在锁内导出部门状态、Attempt、Deadline、CloseReason、ReleasedBy 与每个信号的 State/ExpiresAt/DiscardReason（`job_signal_wait_gate.go:384`）；`Restore` 先反序列化到临时结构并完整构建新映射，全部校验通过后才整体替换，坏载荷返回 `ErrBadSnapshot` 且旧状态原样保留（`job_signal_wait_gate.go:412`）。恢复后已放行门再消费返回 `ErrGateReleased`，已消费信号不会再次放行。

## 五、验证结果

- `go test ./...`：`gsb/batch54-go-app-job-06/tests` 的 15 个用例全部通过。
- `go test -race ./...`：全部通过；`TestConcurrentConsumeAndExpire` 等并发用例 `-count=20` 重复运行稳定，无数据竞争。
- `gofmt -l` 无输出，`go vet ./...` 无告警。
- 题面三个盲区（信号 TTL 过期清扫、终态后新编号拒绝而同编号返回旧记录、重试清缓存且 Attempt+1）以及混合状态快照往返、恢复后 TTL 硬上限，均已用临时用例验证符合行为 1–12。
