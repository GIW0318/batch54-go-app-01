# batch54-go-app-req-03

模块路径 `gsb/batch54-go-app-req-03`，包名 `task`，源文件 `req_priority_donation_pool.go`，类型 `ReqPriorityDonationPool`。

## 题面

凌晨两点十七分，值班同学在调度看板上看到三个任务卡成一条线：低优先级的报表整理占着唯一执行槽迟迟跑不完，高优先级的结算校验排在它后面一动不动，旁边还有一批中等优先级的导出任务不停抢走处理器时间。把等待关系画出来才发现，问题不在单点超时，而在槽位、等待边与优先级三者没有联动。问题落在模块 `gsb/batch54-go-app-req-03` 的 `req_priority_donation_pool.go`，包名 `task`，类型 `ReqPriorityDonationPool`，负责在共享执行槽上登记等待、沿直接等待边捐赠优先级，并在释放时按边撤销恢复基础优先级。关键方法签名保持如下：

NewReqPriorityDonationPool(cfg DonationConfig) *ReqPriorityDonationPool
Config() DonationConfig
SetNow(now time.Time)
Submit(taskID string, basePriority int) (DonationTask, error)
AcquireSlot(slotID, taskID string) (DonationSlot, error)
Wait(slotID, waiterID string) (WaitResult, error)
Donate(slotID string) (DonationResult, error)
ReleaseSlot(slotID string) (DonationResult, error)
CancelTask(taskID string) (DonationResult, error)
EffectivePriority(taskID string) (int, error)
WaitChain(taskID string) ([]string, error)
SlotState(slotID string) (DonationSlot, bool)
TaskState(taskID string) (DonationTask, bool)
ExportGraph() ([]byte, error)
RestoreGraph(data []byte) error

需要修好的行为：
1. 提交任务要求标识非空、基础优先级为正且不超过配置上限，重复标识返回 ErrTaskExists，新任务排队且有效优先级等于基础优先级。
2. 一个槽同一时刻只有一个持有者；已被占用时再申请返回 ErrSlotBusy，同一任务已持有别的槽再申请返回 ErrTaskBusy。
3. 登记等待只对已占用的槽生效，空槽返回 ErrSlotIdle；等待者必须是已登记任务，自己等自己返回 ErrWaitSelf，重复登记返回 ErrEdgeExists。
4. 建立等待边前检查成环；成环返回 ErrWaitCycle，把环上任务编号按标识升序放进结果，且不修改任何任务的有效优先级。
5. 捐赠只沿该槽的直接等待边进行，记录来源等待边、等待者基础值与捐赠值；持有者取全部直接等待者基础优先级中的最高者，等待者自身的有效优先级不变，也不跨链继续传递。
6. 释放槽时先把持有者的有效优先级恢复为基础值，再按等待边撤销的逆序清理；同一持有者只恢复一次，重复释放返回 ErrSlotIdle。
7. 释放后由该槽上基础优先级最高的等待者接手；中优先级任务在捐赠生效前不得抢占已有等待者位次，捐赠生效后其有效优先级仍低于持有者。
8. 等待者取消只撤销自己的等待边并标记取消；排队任务取消不改动任何槽；对不存在的任务取消返回 ErrTaskNotFound。
9. 持有者取消时先走释放流程再标记取消；若此前收到过捐赠，必须按等待边逆序撤销并回到基础值，不能把抬高值留给下一个持有者。
10. 等待链按等待者到持有者的方向返回，走到没有等待边为止；中途再次遇到同一编号视为内部错误。
11. 等待边数量、任务数量与优先级上限都是硬顶，超限分别返回 ErrEdgeLimit、ErrTaskLimit、ErrInvalidPriority，已登记内容不受影响。
12. 导出保存任务基础值、有效值、状态、槽归属与等待边来源；恢复后有效优先级与等待链须与导出前一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有图。硬性约束：提交、申请、等待、捐赠、释放与取消在同一临界区完成，同一槽的申请与释放并发时只有一个结果；导出不得看到半更新的等待图，恢复要么全成要么全不成；单槽单持有者、捐赠不跨链跳跃、优先级恢复只执行一次这三条不得放松。另外用一段复跑记录说明三条任务成环时的拒绝路径，并把等待图的导出格式与恢复顺序写进交接说明。

## 运行方式

```bash
cd batch54-go-app-req-03
go test ./... -count=1
```

测试位于 `tests/test_req_priority_donation_pool_test.go`，包名 `task`，通过 `impl "gsb/batch54-go-app-req-03"` 引用实现。全程只使用 Go 标准库。
