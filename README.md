# batch54-go-app-job-06 / job_signal_wait_gate

模块路径：`gsb/batch54-go-app-job-06`
包名：`task`
实现文件：`job_signal_wait_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-06` 导入实现）

## 题面

周四凌晨两点十七分，值班同学把夜间结算单按分钟摊在桌上：外部审批回调在作业到达等待节点前一分钟就进了系统，作业却一直等到超时；审批方补投同一信号，作业又像没收到；清理任务与信号消费几乎同时落库，同一张等待门在日志里既显示已放行又显示已超时。记录指向同一处：早到的信号没有地方存，存下之后没有按编号去重，超时与放行各自改门。问题落在模块 gsb/batch54-go-app-job-06 的 job_signal_wait_gate.go，包名 task，类型 JobSignalWaitGate，负责为作业阶段维护等待门与信号缓存。关键方法签名保持如下：

NewJobSignalWaitGate(cfg GateConfig) *JobSignalWaitGate
Config() GateConfig
SetNow(now time.Time)
OpenGate(gateID, jobID string, timeout time.Duration) (SignalGate, error)
DeliverSignal(gateID, signalID, payload string) (Signal, error)
CachedSignals(gateID string) []Signal
DiscardedSignals(gateID string) []Signal
ConsumeSignal(gateID string) (Signal, error)
ExpireGate(gateID string) (SignalGate, error)
CancelGate(gateID, reason string) (SignalGate, error)
GateState(gateID string) (SignalGate, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开等待门校验门与作业标识，空白返回 ErrInvalidGate；等待中或已放行的门重复打开返回 ErrGateExists；超时为负或超过上限返回 ErrInvalidTimeout，为零取默认值；新门处于等待中、尝试序号为一，截止时刻为当前时刻加超时。
2. 投递信号校验门与信号标识，空白返回 ErrInvalidSignal；门未打开时信号直接进入缓存并记录到达时刻与有效期；同一门重复投递同一编号返回已有记录，不新增缓存。
3. 缓存条数受配置上限约束，触顶后新信号返回 ErrSignalCacheFull，已有信号不受影响；重复编号仍返回已有记录。
4. 消费只作用于等待中的门，按到达顺序取第一个可用缓存信号，标为已消费、门置为已放行并记录放行编号，其余缓存保留。
5. 没有可用信号时消费返回 ErrNoSignalPending 且门保持等待中；门不存在返回 ErrGateNotFound，三种终态分别返回对应错误。
6. 同一信号编号只能放行一次；门放行后再次投递该编号返回已消费记录，门状态与放行编号不得回退。
7. 超时只作用于截止时刻已到的等待门，未到返回 ErrNotDue；到点后门置为已超时，缓存信号全部转为已丢弃并记录原因，重复触发返回 ErrGateExpired。
8. 取消等待只作用于等待中的门，记录取消原因并把缓存信号全部转为已丢弃；其它终态返回对应错误，重复取消返回 ErrGateCancelled。
9. 缓存信号带自己的有效期，消费时跳过已过期的记录并记为丢弃；没有可用信号时按无信号处理，门保持等待中。
10. 门一旦进入已超时、已取消或已放行，新编号信号不再进入缓存而返回 ErrGateClosed；同一编号重复投递仍返回已有记录。
11. 作业重试重新打开同一门时，已超时或已取消的门尝试序号加一、清空上一次缓存并重新计算截止时刻；仍在等待中或已放行的门返回 ErrGateExists。
12. 快照保存门状态、尝试序号、截止时刻、关闭原因、放行编号以及每个信号的状态、有效期与丢弃原因；恢复后不变，载荷损坏返回 ErrBadSnapshot；消费与超时并发时只有一个能改写门状态。硬性约束：开门、投递、消费、超时与取消在同一临界区完成，信号去重与缓存计数不得出现中间态；缓存条数、有效期与门超时都是硬上限；导出不得看到半更新的门，恢复要么全成要么全不成，重启后已消费信号不得再次放行。交付时把凌晨那三行日志按门状态重新排一遍，并附上放行编号与丢弃原因的对照，说明哪一条记录解释了哪一次等待。

## 运行方式

```bash
go test ./...
```
