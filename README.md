# batch54-go-app-job-09 / job_priority_aging_queue

模块路径：`gsb/batch54-go-app-job-09`

包名：`task`

实现文件：`job_priority_aging_queue.go`

用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-09` 导入实现）

## 题面

凌晨两点的值班日志里，一条低优先级对账作业从二十三点排队到零点四十，期间高优先级任务不断插队，它每次都只差几个名额；值班同学手动把它提到队首，第二天启动记录里它却仍占着最高档，后续作业全被它压住。问题落在模块 gsb/batch54-go-app-job-09 的 job_priority_aging_queue.go，包名 task，类型 JobPriorityAgingQueue，负责按基础优先级排队、按等待时长折算老化档位，并在超过饥饿上限时临时提升。关键方法签名保持如下：

NewJobPriorityAgingQueue(cfg AgingConfig) *JobPriorityAgingQueue
Config() AgingConfig
Advance(elapsed time.Duration) error
Clock() time.Duration
Enqueue(jobID string, basePriority int) (AgingEntry, error)
Head() (AgingEntry, error)
EffectivePriority(jobID string) (int, error)
Promote(jobID string) (AgingEntry, error)
Start(jobID string) (AgingEntry, error)
Complete(jobID string) (AgingEntry, error)
Cancel(jobID string) (AgingEntry, error)
EntryState(jobID string) (AgingEntry, bool)
Pending() int
Starving() []string
QueueState() string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 入队要求作业标识非空白、基础优先级在零到配置上限之间，空白标识返回 ErrInvalidJobID，超出范围的优先级返回 ErrInvalidPriority；重复标识返回 ErrJobExists，队列已满返回 ErrJobLimit；新条目处于排队态，入队时刻取当前老化时钟，有效优先级等于基础优先级。
2. 推进老化只接受非负时长，负值返回 ErrClockBackwards 且时钟不动；时钟只增不减，多次推进按累计值计算。
3. 有效优先级等于基础优先级加上等待时长除以档位时长取整，封顶为最高档；等待从入队时刻起算，查询队首与查询有效优先级都不得追加年龄。
4. 等待时长达到饥饿上限时自动进入最高档并标记为饥饿提升，基础优先级保持不变；未达上限时按档位正常增长。
5. 多个作业同时超过饥饿上限时都应进入最高档；出队按有效优先级从高到低选择，前端只依据这一次计算结果，不允许在读取时改写条目。
6. 手动提升把排队作业直接放到最高档并记录来源，受手动提升名额约束，名额用完返回 ErrPromotionLimit；手动提升不改变基础优先级。
7. 启动只接受排队中的作业，成功后进入运行态、清除临时提升，有效优先级回到基础值，同时保留提升来源供复盘；重复启动返回 ErrJobState，标识不存在返回 ErrJobNotFound。
8. 完成只接受运行中的作业并进入完成态；取消可作用于排队、老化、提升或运行中的作业，进入取消态，标识不存在返回 ErrJobNotFound；已完成或已取消的作业再次完成或取消返回 ErrJobState。
9. 队列压力状态在无饥饿风险时为正常，最早等待达到饥饿上限一半时为有风险，任一条目处于提升档时为强制提升；饥饿清单按标识列出已超过上限的作业。
10. 待处理数只统计仍在排队的作业；条目查询返回入队时刻、已等待时长、提升标记与来源的完整副本，调用方修改副本不影响队列。
11. 快照保存时钟、每个条目的入队时刻、状态、提升来源与名额占用；恢复后等待时长按原起点续算，不得因为恢复而重复累加，载荷损坏返回 ErrBadSnapshot 且保留现有队列。
12. 硬性约束：老化只随单调时钟前进，任何查询都不得推进时钟或累加年龄；提升只影响排队顺序，启动必须清除临时提升；作业总数与手动提升名额都是硬上限；并发入队、推进与启动在同一临界区完成，导出不得出现半更新条目，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
