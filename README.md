# batch54-go-app-job-08 / job_reservation_gap_scheduler

模块路径：`gsb/batch54-go-app-job-08`
包名：`task`
实现文件：`job_reservation_gap_scheduler.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-08` 导入实现）

## 题面

周三的容量评审会上，排期表暴露出三处矛盾：一个预计半小时的短作业被塞进九点半到十点之间，十点的大作业预留因此起不来；另一个短作业预计十点结束、实际跑到十点十分，十点的预留被悄悄顺延；同一个作业还同时挂着预留和填入占位，容量扣两次。问题落在模块 gsb/batch54-go-app-job-08 的 job_reservation_gap_scheduler.go，包名 task，类型 JobReservationGapScheduler，负责排队作业、未来容量预留与空隙填入。关键方法签名保持如下：

NewJobReservationGapScheduler(cfg SchedulerConfig) *JobReservationGapScheduler
Config() SchedulerConfig
SetNow(now time.Time)
SubmitJob(spec JobSpec) (JobRecord, error)
CreateReservation(jobID string, start time.Time) (Reservation, error)
FindGaps(jobID string) ([]GapCandidate, error)
TryFillGap(jobID string, gap GapCandidate) (FillRecord, error)
StartByReservation(reservationID string) (JobRecord, error)
MarkReservationFailed(reservationID, blockingJobID, reason string) (Reservation, error)
ReleaseFill(jobID string, actualEnd time.Time) (FillRecord, error)
CapacityAt(at time.Time) (int, error)
ExportPlan() ([]byte, error)
RestorePlan(data []byte) error

需要修好的行为：
1. 提交作业校验标识、单位数、预计与最坏时长；空白或重复标识返回 ErrInvalidJob 或 ErrJobExists，单位非正、最坏为零、预计超过最坏返回 ErrInvalidJob；新作业排队，总数到顶 ErrJobLimit。
2. 建预留只作用于排队作业；已有预留或填入占位返回 ErrJobAlreadyOccupied；开始不晚于当前返回 ErrInvalidReservation，单位超容量或叠加超限返回 ErrCapacityExceeded；窗口按最坏时长计算，预留待生效，作业转已预留。
3. 查空隙只给排队作业；返回当前到最近占位边界之间能容纳该作业的窗口，终点是下一个预留启动时刻或已有占位边界；无窗口返回空列表而不是错误。
4. 填入使用最坏时长：空隙的最坏结束必须严格早于最近预留的启动时刻，等于也不行；否则返回 ErrFillWouldDelayReservation，作业与占位不变。
5. 填入要在开始到最坏结束的区间核对容量：与已有预留和未释放填入累计不得超过总容量，超出返回 ErrCapacityExceeded，且不得留下半条占位。
6. 同一作业同一时刻只能有一个有效占位：已有预留不能填入，已填入不能建预留，重复填入返回 ErrJobAlreadyOccupied。
7. 填入成功时作业转填入中并记录占位；ReleaseFill 按实际结束时刻释放容量，作业转完成；结束早于开始或重复释放返回 ErrStateConflict。
8. 按预留启动不能提前：当前早于预留开始返回 ErrReservationNotDue 且状态不变；到点或之后容量足够时作业转运行、预留转已使用，并按原时刻记录启动。
9. 预留到点仍无容量，例如填入超时未释放，预留标记失败并记录阻塞作业，作业回到排队；不得静默顺延或取消，失败预留的窗口保持原样。
10. MarkReservationFailed 只能标记待生效预留，记录阻塞作业与原因；已使用的预留或重复标记返回 ErrStateConflict。
11. CapacityAt 返回某一时刻被未释放填入与已生效或已使用预留占用的单位数；作业完成或占位释放后占用相应减少。
12. 导出恢复包含作业、预留与填入占位；恢复后状态、窗口与占位一致；载荷损坏返回 ErrBadPlan 且不破坏现有计划。硬性约束：提交、建预留、填隙、启动与释放都在同一把调度锁内完成，查空隙与导出只能看到完整旧计划或新计划；占位在释放前一直计入容量，不能按最坏结束时刻自动消失；重启后作业状态、预留与占位不得回落；容量、作业数与预留数是硬上限，超限必须拒绝。填入作业远快于预计时不提供运行中提前终止，只能由 ReleaseFill 结束；预留失败后作业回到队列的哪个位置不做规定，但必须回到排队并保留原提交信息。交付时请附一份时间轴样例：提交、找空隙、填入被拒或成功、预留失败与释放，每个占位都能在导出计划里对上时刻。

## 运行方式

```bash
go test ./...
```

## 时间轴样例

`TIMELINE.md` 附周三容量评审的完整时间轴（提交、找空隙、填入被拒/成功、预留失败、释放、导出恢复），
每个占位都可在 `artifacts/timeline-plan.json` 中对上时刻；可运行复现：

```bash
go run ./examples/timeline
```
