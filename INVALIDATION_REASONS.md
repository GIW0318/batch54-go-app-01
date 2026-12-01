# 配置变更审批账：作废原因表与关键结论

模块：`gsb/batch54-go-app-config-04`（包 `task`，类型 `ConfigChangeApprovalLedger`）

所有终态判定都在同一把互斥锁的临界区内完成“检查 + 落库”；审批冻结（候选摘要 + 基线修订号 + 批准时刻 + 72h 到期时刻）与应用比对/写入互不交错。

## 作废 / 拒绝原因表

| # | 原因 | 触发场景 | 状态流转 | 对应错误码 | 落库处置 |
|---|------|----------|----------|------------|----------|
| 1 | 候选漂移（Candidate Drift） | `Apply` 时重算候选值摘要，与批准时冻结的 `FrozenDigest` 不一致（审批页候选 A，落账候选已不是 A） | `approved -> invalidated` | `ErrCandidateDrift` | 立即转已作废；不写新值、修订号不增加 |
| 2 | 基线漂移（Baseline Drift） | 候选摘要一致，但 `CurrentRevision(key) != FrozenRevision`（批准后基线被别的单应用推进；即使内容改回原值，修订号已前进仍算漂移） | `approved -> invalidated` | `ErrBaselineDrift` | 立即转已作废；不写新值、修订号不增加 |
| 3 | 超时未应用（Approval Expired） | 批准后超过绝对到期时刻 `ExpiresAt = ApprovedAt + 72h`（到期整点起算）仍未应用；`Apply` 自检或 `ExpireApprovals(now)` 批量扫描命中 | `approved -> expired` | `ErrApprovalExpired`（应用路径）；清理路径返回过期条数 | 应用调用转已过期并返回错误；清理按绝对到期时刻批量转过期并返回条数；已过期单不再被清理或应用复活 |
| 4 | 自我审批（Self Approval） | 提交人对自己提交的待审批单调用 `Approve` 或 `Reject`（“审批人出差/自己批自己”） | 状态不变，仍为 `pending`（拒绝操作不落终态、不冻结） | `ErrSelfApproval` | 拒绝该次操作；随后可由其他审批人正常批准/驳回 |

补充终态映射：

- 对 `rejected` / `invalidated` / `draft` / `pending` 单调用 `Apply`：返回 `ErrStateConflict`（已驳回单不能再批准或应用）。
- 对 `expired` 单重复 `Apply`：稳定返回 `ErrApprovalExpired`。
- 对 `applied` 单重复 `Apply`（重复点击）：返回首次 `ApplyResult` 且 `Duplicate=true`，修订号不再增加。
- 未知单号：`Approve` / `SubmitForApproval` / `Apply` / `EditDraft` / `Reject` 均返回 `ErrApprovalNotFound`。
- 同键待审批上限 5（`ErrPendingLimit`），TTL 72h，同键修订号只增不减、首次应用为 1。

## 两句话结论

- **基线改回原内容但修订号已前进**：应用闸门比对的是冻结修订号而非当前内容，`CurrentRevision != FrozenRevision` 即判 `ErrBaselineDrift` 并把单子转已作废，绝不按内容相同放行或合并写入。
- **到期与应用相撞**：`Apply` 与 `ExpireApprovals` 在同一临界区串行化，先落终态者为准——清理（或应用自身的到期检查）先到则单子置 `expired`、应用返回 `ErrApprovalExpired`，应用在到期前先提交则置 `applied`、修订号加一而清理跳过该单；另一方看到终态返回明确错误，同一单至多落一次终态、修订号至多跳一格。

## 验证

```bash
go test ./...
go test -race -count=1 ./...
```

- 交付测试：`tests/test_config_change_approval_ledger_test.go`（题面 15 个用例）全部通过。
- 补充回归：`tests/test_config_change_approval_ledger_fix04_extra_test.go` 覆盖候选漂移、内容回退仍漂移、并发重复应用只提交一次、应用/到期竞争单一终态、到期整点边界、快照不可回退已应用/已作废、损坏快照原子性、待审批槽位释放与快照字段往返。
