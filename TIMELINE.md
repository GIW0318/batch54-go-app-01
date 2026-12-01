# 时间轴样例：周三容量评审

场景固定在 **2026-03-04（周三）UTC**，调度配置 `Capacity=10, MaxJobs=20, MaxReservations=20, Horizon=4h`。
同一份样例由可运行程序 `examples/timeline/main.go` 驱动（内含逐项自检），完整控制台输出见 `artifacts/timeline-output.txt`，
导出的计划快照见 `artifacts/timeline-plan.json`。

复现：

```bash
go test ./...            # 15 个题面用例 + 7 个补充契约用例全部通过（含 -race）
go run ./examples/timeline
```

## 时间轴

| 时刻 | 动作 | 对象 / 记录 | 结果与关键时刻 |
| --- | --- | --- | --- |
| 09:30 | `SetNow(09:30)` 后提交 | `big-10am`（9 单位，预计 60m，最坏 60m） | `queued`，原始提交信息保留 |
| 09:30 | 提交 | `edge-30m`（2 单位，预计 20m，最坏 30m） | `queued` |
| 09:30 | 提交 | `short-25m`（2 单位，预计 20m，最坏 25m） | `queued` |
| 09:30 | `CreateReservation("big-10am", 10:00)` | `resv-1` | 窗口按最坏时长 = **10:00–11:00**，`pending`；`big-10am` → `reserved` |
| 09:30 | `FindGaps("edge-30m")` | `G1` | 候选 `Start=09:30 End=10:00 Units=2 NextReservationID=resv-1` |
| 09:30 | `TryFillGap("edge-30m", G1)` | 无记录 | **被拒** `ErrFillWouldDelayReservation`：最坏结束 `09:30+30m=10:00` 与 `resv-1.Start` 相等（等于也不行）；`edge-30m` 仍 `queued`，`Fills()` 为空，不留半条占位 |
| 09:30 | `FindGaps("short-25m")` + `TryFillGap` | `fill-1` | **成功**：最坏结束 `09:55 < 10:00` 严格早于预留启动；`fill-1` = `active`，窗口 **09:30–09:55(worst)**；`short-25m` → `filling` |
| 09:30 / 09:55 / 10:00 | `CapacityAt` | — | 分别为 **2 / 2 / 11**：`fill-1` 在最坏结束 09:55 后不自动消失；10:00 时 `fill-1`(2) + `resv-1`(9) = 11 > 容量 10，正是评审会暴露的矛盾 |
| 10:00 | `SetNow(10:00)`；`StartByReservation(resv-1)` | `resv-1` | 到点但容量不足 → 返回 `ErrReservationBlocked`；`resv-1` → **`failed`**，`BlockingJobID=short-25m`，原因记录在案；窗口原样保持 **10:00–11:00**（不顺延、不取消）；`big-10am` → 回到 `queued` |
| 10:05 / 10:10 | `CapacityAt` | `fill-1` | 10:05 仍为 **2**（填入未释放，持续占容量） |
| 10:10 | `ReleaseFill("short-25m", 10:10)` | `fill-1` | 按实际结束释放：`State=released, ReleasedAt=10:10`；`short-25m` → `completed`；`CapacityAt(10:10)=0`；`resv-1` 仍为 `failed`，释放不会让它复活 |
| 11:00 | `CreateReservation("edge-30m", 11:00)` → `MarkReservationFailed(...)` | `resv-2` | 窗口 **11:00–11:30** `pending` 后被手动标记 `failed`，`BlockingJobID=review-chair`，`Reason="周三评审会手动搁置，等待下一轮"`；`edge-30m` → `queued` |
| 11:30 | `CreateReservation("big-10am", 11:30)`；`SetNow(11:30)`；`StartByReservation` | `resv-3` | 失败回队的 `big-10am` 凭原规格新建预留，窗口 **11:30–12:30**；启动成功 → `used`，`StartedAt=11:30`（按原预留时刻记录）；`big-10am` → `running`；`CapacityAt(11:30)=9` |
| 11:30 | `ExportPlan` → 新调度器 `RestorePlan` | 全量计划 | 恢复后 3 个作业 / 3 条预留 / 1 条填入，状态、窗口、链接一致；恢复实例上 `CapacityAt(10:00)=2`（已释放填入的历史区间 `[09:30,10:10)`）、`CapacityAt(11:30)=9`；损坏载荷 `{"jobs":` 返回 `ErrBadPlan`，现有计划不被破坏 |

## 占位与导出计划时刻对照

导出 JSON（`artifacts/timeline-plan.json`）中每个占位都能与上表时刻一一对应：

| 占位 ID | 类型 / 作业 / 单位 | 关键时刻（导出字段） | 终态 |
| --- | --- | --- | --- |
| `resv-1` | 预留 / `big-10am` / 9 | `Start=2026-03-04T10:00:00Z`，`End=2026-03-04T11:00:00Z` | `state=failed`，`BlockingJobID=short-25m`，窗口未改动 |
| `resv-2` | 预留 / `edge-30m` / 2 | `Start=2026-03-04T11:00:00Z`，`End=2026-03-04T11:30:00Z` | `state=failed`，`BlockingJobID=review-chair`，带中文原因 |
| `resv-3` | 预留 / `big-10am` / 9 | `Start=2026-03-04T11:30:00Z`，`End=2026-03-04T12:30:00Z`，`StartedAt=2026-03-04T11:30:00Z` | `state=used` |
| `fill-1` | 填入 / `short-25m` / 2 | `Start=2026-03-04T09:30:00Z`，`WorstEnd=2026-03-04T09:55:00Z`，`ReleasedAt=2026-03-04T10:10:00Z` | `state=released` |
| （被拒的 edge 填入） | — | 不产生 `fill-*` 记录 | 导出 `fills` 只有 `fill-1`，证明拒绝路径不落占位 |

作业侧链接同样可核对：`big-10am.ReservationID="resv-3"`（运行中）、`short-25m.FillID="fill-1"`（已完成）、
`edge-30m` 与失败后的 `big-10am` 均为 `queued` 且 `ReservationID=""`（失败预留仍保留在 `reservations` 中，窗口原样）。

## 三处矛盾的修复对应

- **半小时短作业塞进 09:30–10:00**：填隙一律以 `JobSpec.WorstCase` 计算最坏结束，并要求 `WorstEnd < 最近待生效预留启动`（严格小于，相等拒绝，`ErrFillWouldDelayReservation`）；容量在 `[Start, WorstEnd)` 区间做峰值累计，超限返回 `ErrCapacityExceeded` 且全部校验通过后才写状态。
- **短作业实际跑到 10:10，10:00 预留被悄悄顺延**：填入占位在 `ReleaseFill` 之前始终计入容量，不会按 `WorstEnd` 自动消失；`StartByReservation` 到点容量不足时把预留置 `failed`、记录阻塞作业（本例为 `short-25m`）、作业回队并返回 `ErrReservationBlocked`，预留 `Start/End` 保持原值；释放填入后失败预留也不自动复活，需要时由作业凭原提交信息新建预留（样例中的 `resv-3`）。
- **同一作业同时挂预留和填入、容量扣两次**：作业状态机保证只有一个有效占位——非 `queued` 作业不能建预留/填隙，分别返回 `ErrJobAlreadyOccupied`；容量核算只遍历预留窗口与填入占位各一次，失败/释放的占位按状态与区间正确退出计数。

## 导出计划快照

```json
{
  "version": 1,
  "config": {
    "Capacity": 10,
    "MaxJobs": 20,
    "MaxReservations": 20,
    "Horizon": 14400000000000
  },
  "jobs": [
    {
      "ID": "big-10am",
      "State": "running",
      "Units": 9,
      "Estimate": 3600000000000,
      "WorstCase": 3600000000000,
      "ReservationID": "resv-3",
      "FillID": ""
    },
    {
      "ID": "edge-30m",
      "State": "queued",
      "Units": 2,
      "Estimate": 1200000000000,
      "WorstCase": 1800000000000,
      "ReservationID": "",
      "FillID": ""
    },
    {
      "ID": "short-25m",
      "State": "completed",
      "Units": 2,
      "Estimate": 1200000000000,
      "WorstCase": 1500000000000,
      "ReservationID": "",
      "FillID": "fill-1"
    }
  ],
  "reservations": [
    {
      "ID": "resv-1",
      "JobID": "big-10am",
      "Units": 9,
      "Start": "2026-03-04T10:00:00Z",
      "End": "2026-03-04T11:00:00Z",
      "State": "failed",
      "StartedAt": "0001-01-01T00:00:00Z",
      "BlockingJobID": "short-25m",
      "Reason": "capacity unavailable at reserved start 2026-03-04T10:00:00Z"
    },
    {
      "ID": "resv-2",
      "JobID": "edge-30m",
      "Units": 2,
      "Start": "2026-03-04T11:00:00Z",
      "End": "2026-03-04T11:30:00Z",
      "State": "failed",
      "StartedAt": "0001-01-01T00:00:00Z",
      "BlockingJobID": "review-chair",
      "Reason": "周三评审会手动搁置，等待下一轮"
    },
    {
      "ID": "resv-3",
      "JobID": "big-10am",
      "Units": 9,
      "Start": "2026-03-04T11:30:00Z",
      "End": "2026-03-04T12:30:00Z",
      "State": "used",
      "StartedAt": "2026-03-04T11:30:00Z",
      "BlockingJobID": "",
      "Reason": ""
    }
  ],
  "fills": [
    {
      "ID": "fill-1",
      "JobID": "short-25m",
      "Units": 2,
      "Start": "2026-03-04T09:30:00Z",
      "WorstEnd": "2026-03-04T09:55:00Z",
      "ReleasedAt": "2026-03-04T10:10:00Z",
      "State": "released"
    }
  ]
}
```
