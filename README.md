# batch54-go-app-job-04 / job_output_generation_publisher

模块路径：`gsb/batch54-go-app-job-04`
包名：`task`
实现文件：`job_output_generation_publisher.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-04` 导入实现）

## 题面

周四凌晨的产物对账会上，下游服务把两次取数结果并排放在屏幕上：调度端显示运行已经产出新版本，下游拿到的却还是前一晚的旧结果；重试跑完以后，旧结果被新结果直接盖掉，想回退到上一版已经找不到入口；值班同学连着点了两次发布，发布记录里多出一条重复事件，下游的可见版本也跳了一次。根因是作业输出只有一份裸文件，没有代际，也没有把“哪一代已经通过校验、哪一代对下游可见”记录成可查的状态。问题落在模块 gsb/batch54-go-app-job-04 的 job_output_generation_publisher.go，包名 task，类型 JobOutputGenerationPublisher，负责登记每次运行产生的输出代际、校验摘要、发布与回滚下游可见代际，并保留旧代际供按代际读取。关键方法签名保持如下：

NewJobOutputGenerationPublisher(cfg GenerationConfig) *JobOutputGenerationPublisher
Config() GenerationConfig
SetNow(now time.Time)
OpenGeneration(runID string, gen int64, digest string, size int64) (Generation, error)
ValidateGeneration(runID string, gen int64, observedDigest string) (Generation, error)
Publish(runID string, gen int64) (PublishResult, error)
Rollback(runID string, gen int64) (RollbackResult, error)
Downstream(runID string) (DownstreamView, error)
ReadPublished(runID string, gen int64) (Generation, error)
CurrentGeneration(runID string) (int64, error)
GenerationState(runID string, gen int64) (Generation, bool)
Generations(runID string) ([]Generation, error)
PublishLog(runID string) ([]PublishEvent, error)
RunCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开代际校验运行标识、代际号、摘要与字节数：空白运行标识返回 ErrInvalidRunID，代际号不为正返回 ErrInvalidGeneration，摘要为空白返回 ErrInvalidDigest，字节数为负返回 ErrInvalidSize；同一运行内代际号重复返回 ErrGenerationExists，低于当前最大代际返回 ErrGenerationRegression；首个代际处于已记录状态，创建时刻取当前时钟。
2. 单运行代际数达到上限后开新代际返回 ErrGenerationLimit；新运行数达到上限后为其他运行开代际返回 ErrRunLimit，已有运行重试不受名额影响。
3. 校验按观测摘要比对声明摘要：一致时状态落到已校验并记录校验时刻，重复校验按幂等返回；不一致返回 ErrValidationFailed 并把状态置为校验失败，已失败代际再次校验返回 ErrValidationClosed，只能新建代际重试。
4. 发布只接受已校验代际，其余状态返回 ErrNotValidated；代际不存在返回 ErrGenerationNotFound，运行不存在返回 ErrRunNotFound。
5. 首次发布把该代际置为下游当前代际，发布结果给出代际号、前一代际为零、发布时刻取当前时钟，并追加一条发布事件。
6. 同一代际重复发布按幂等处理：返回已发布标记，发布时间沿用首次发布时刻，发布事件不增加，代际的发布次数不变。
7. 发布更新的代际后，下游视图切换到新代际；旧代际仍可按代际读取，内容与发布时刻不变并标记只读。
8. 更老且仍处于已校验的代际在新代际发布后再发布返回 ErrGenerationSuperseded，不得把下游可见代际倒退。
9. 回滚只接受曾经发布过的代际，未发布代际返回 ErrNotPublished；回滚把下游当前代际切到目标代际并返回起止代际，目标已是当前时返回未回滚且不变。
10. 回滚后下游视图与按代际读取同步反映当前代际：当前代际非只读，其余已发布代际只读；回滚不改变各代际原有发布时间。
11. 代际清单按代际号升序返回，带摘要、字节数、状态、只读标记、创建/校验/发布时刻与发布次数；发布记录按实际发布顺序追加，回滚不写入发布记录。
12. 快照保存运行、代际、当前可见代际与发布记录，恢复后下游视图与重复发布幂等保持一致；载荷损坏返回 ErrBadSnapshot，现有状态不变。硬性约束：开代际、校验、发布、回滚与恢复在同一临界区完成，同一代际并发发布只产生一条发布事件与一个发布时间；同一运行的代际号严格递增，发布记录只追加不重写，已发布旧代际不得被改写；导出不得出现半发布状态，恢复要么全成要么全不成；单运行代际数、运行总数与摘要/字节校验都是硬顶。

## 运行方式

```bash
go test ./...
```
