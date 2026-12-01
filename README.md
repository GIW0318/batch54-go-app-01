# batch54-go-app-req-09 / req_weighted_permit_pool

模块路径：`gsb/batch54-go-app-req-09`
包名：`task`
实现文件：`req_weighted_permit_pool.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-09` 导入实现）

## 题面

月末对账，许可池的三列账第一次对不上：申请成本合计 47，已授予成本合计 41，剩余额度却只记 3；另一栏里两个批次各释放一次，余额只回来一份；容量下调当天，三个正在跑的大批任务被中途收走许可，重试后互相踩踏。三处各按各的口径记账。问题落在模块 gsb/batch54-go-app-req-09 的 req_weighted_permit_pool.go，包名 task，类型 ReqWeightedPermitPool，负责按请求声明的并发成本整块授予许可。关键方法签名保持如下：

NewReqWeightedPermitPool(cfg PermitPoolConfig) *ReqWeightedPermitPool
Config() PermitPoolConfig
SetNow(now time.Time)
SetCapacity(capacity int) (PermitPoolStatus, error)
Request(requestID string, cost int) (WeightedPermitRequest, error)
TryGrant() ([]WeightedPermitRequest, error)
Release(requestID string) (WeightedPermitRequest, error)
Cancel(requestID string) (WeightedPermitRequest, error)
ExpireWaiters(now time.Time) (int, error)
Status() PermitPoolStatus
Waiters() []WeightedPermitRequest
RequestState(requestID string) (WeightedPermitRequest, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 请求标识为空白返回 ErrInvalidRequestID；成本不在 1 到 8 之间返回 ErrInvalidCost；容量非正返回 ErrInvalidCapacity；同一标识在排队或持有期间重复申请返回 ErrRequestExists。
2. 申请先进入排队，再按整块规则尝试授予：余额放得下声明成本时当场转为持有并记录授予时刻，放不下就继续排队；不得为消除余额碎片而授出小于声明成本的额度。
3. 剩余额度等于容量减去已授予成本总和；已授予成本只随释放减少。TryGrant 只授予整块放得下的等待者，返回本轮实际授予的申请，无人可授予时返回空结果，已在持有的许可不被抢占。
4. 释放按申请成本归还，只对持有中的申请执行；重复释放返回 ErrAlreadyReleased，余额不再增加；对排队、已取消或已超时的申请释放返回 ErrNotGranted。
5. 取消只作用于排队中的申请，取消后不再参与授予；重复取消返回 ErrAlreadyCanceled；对持有中的申请取消返回 ErrNotCancelable。
6. 等待超时按配置的等待上限计算，达到上限仍未获授予的申请转为已超时并离开队列，ExpireWaiters 返回本轮条数；已超时的申请不得再被授予，也不占等待人数。
7. 排队人数达到配置上限后，新申请返回 ErrWaiterLimit；已排队的申请仍可取消或超时退出，上限释放后新申请可继续进入。
8. 容量下调只拒绝新申请，不回收已授予许可：已授予成本高于新容量时池进入超额态，Status 的 Overcommitted 为真，期间新申请返回 ErrPoolOvercommitted，TryGrant 不授予任何等待者。
9. 持有者陆续释放、已授予成本回落到新容量以内时超额态解除；此后按新容量继续授予，容量上调不得凭空放大已授予成本。
10. Status 给出容量、已授予成本、剩余额度、等待人数与阶段：剩余额度为零为耗尽，不足容量四分之一为高水位，其余为有余量；Waiters 按到达先后列出排队申请，授予顺序按成本与等待时长综合决定，取舍写进说明。
11. 快照保存容量、已授予成本与全部申请记录，恢复后持有与排队状态一致；载荷损坏返回 ErrBadSnapshot 且不破坏现有账目；重启后等待时长按入队时刻继续计算。硬性约束：申请、授予、释放、取消与容量调整在同一临界区完成，任何时刻已授予成本总和不超过容量，下调造成的超额态只能靠释放消解；释放按成本归还且幂等，同一申请只归还一次；恢复要么全成要么全不成，重启后已授予成本与等待队列不得失真；等待人数与单请求成本都是硬上限。

## 运行方式

```bash
go test ./...
```
