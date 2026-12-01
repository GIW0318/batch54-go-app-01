# batch54-go-app-job-01 / job_dependency_generation

模块路径：`gsb/batch54-go-app-job-01`
包名：`task`
实现文件：`job_dependency_generation.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-job-01` 导入实现）

## 题面

月度经营报表在结算日出现两套数字：同一张下游报表里，一半卡片用补跑前的口径，另一半已经换成补跑后的口径；补跑只影响直接下游，隔两跳的汇总表仍挂着旧结果；还有一次补跑撞上下游正在运行的批次，交上来的结果按旧输入记账，却已经被继续引用。问题落在模块 gsb/batch54-go-app-job-01 的 job_dependency_generation.go，包名 task，类型 JobDependencyGeneration，负责登记作业节点、声明依赖、提交输出代际、传播失效并按就绪集调度运行。关键方法签名保持如下：

NewJobDependencyGeneration(cfg GraphConfig) *JobDependencyGeneration
Config() GraphConfig
RegisterNode(nodeID string) (DependencyNode, error)
AddDependency(nodeID, upstreamID string) error
SubmitOutput(nodeID, fingerprint string) (OutputGeneration, error)
PropagateInvalidation(nodeID string) (int, error)
ReadyNodes() []string
StartNode(nodeID string) (RunTicket, error)
SubmitResult(nodeID, runID, fingerprint string) (OutputGeneration, error)
FailNode(nodeID, runID, reason string) (DependencyNode, error)
SkipNode(nodeID string) (DependencyNode, error)
Node(nodeID string) (DependencyNode, bool)
Generations(nodeID string) []OutputGeneration
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记节点校验标识与总数上限，空白标识返回 ErrInvalidNodeID，重复标识返回 ErrNodeExists，超过上限返回 ErrNodeLimit；新节点处于新鲜状态、代际为零、没有上下游边。
2. 声明依赖要求两端都已登记，自依赖返回 ErrSelfDependency，形成环返回 ErrCycle，重复声明返回 ErrDependencyExists；环声明不得留下新边，声明后按输入可用情况把节点置为就绪或过期。
3. 提交输出按内容指纹生成代际：首次提交产生代际 1；与当前指纹相同时只登记为重复提交，代际号、提交序号与下游状态都不变。
4. 指纹不同时产生新代际，旧代际标记为被替换，节点回到新鲜；代际号单调递增，历史保留每条代际的指纹与状态。
5. 失效传播覆盖全部传递下游，不能只到直接下游；传播后输入齐备的下游进入就绪，输入缺失的留在过期，重复传播不重复计数。
6. 就绪集只包含可以立即启动的节点，按标识升序返回；运行中、已跳过和依赖未产出输出的节点都不在其中。
7. 启动只接受就绪节点，返回运行标识与启动时的输入代际快照；重复启动返回 ErrAlreadyRunning，未就绪返回 ErrNotReady，未知节点返回 ErrNodeNotFound。
8. 提交结果必须带运行标识与输入快照：运行标识不匹配返回 ErrRunMismatch，上游代际在运行期间变化时返回 ErrGenerationChanged，本次结果作废，节点回到就绪等待下一次运行。
9. 结果指纹与当前代际相同时不产生新代际，节点回到新鲜且不触发下游失效；不同时产生新代际并传到全部传递下游。
10. 下游正在运行时上游提交相同指纹，本次运行继续有效，不因重复提交被打断；只有指纹变化才会让在跑结果作废。
11. 一个节点有多个上游，其中一个被跳过时，下游不因跳过本身过期；跳过保留原代际，下游仍按该代际满足输入。
12. 失败提交把节点置为失败并保留原因，失败节点可重新启动；导出保存节点、依赖边、代际与运行状态，恢复要么全成要么全不成，载荷损坏返回 ErrBadSnapshot 且不破坏当前图。硬性约束：登记、依赖声明、输出提交与失效传播在同一临界区完成，导出不能看到半更新的图；相同指纹提交既不产生新代际也不触发下游过期；同一节点同时只有一个运行实例，运行结果必须绑定启动时的输入代际；恢复后状态、依赖边与代际不得回落到初始值。交付物按三部分收口：依赖图与代际导出的对照记录、失效传播的运行输出，以及相同指纹提交的边界口径说明。

## 运行方式

```bash
cd batch54-go-app-job-01
go test ./...
```

## 实现收口与复跑

- 图状态、代际历史、运行票据和快照均由同一把互斥锁保护；登记、加边、提交代际与传递失效在同一个临界区完成，`Snapshot` 不会导出半更新图。
- 指纹相同的输出提交是幂等重复：不新增代际、不推进提交序号、不传播失效；指纹变化才追加单调代际，旧代际标记为 `superseded`，并遍历全部传递下游。
- 运行票据保存 `RunID`、节点当前基础代际和全部直接上游的启动代际；提交结果校验运行标识与输入代际，变化时返回 `ErrGenerationChanged` 并重新排队。
- 跳过节点保留原输出代际，多上游下游仍可按该代际满足输入；失败节点保留原因和原输出，并可直接重新启动。
- 快照采用带结构与一致性校验的 JSON DTO；恢复先在临时对象上完整校验，成功后整体替换，损坏或语义不一致的载荷返回 `ErrBadSnapshot` 且不破坏当前图。

交付记录位于 `artifacts/deliverables/`，可用以下命令复跑：

```bash
go run ./examples/delivery-records export
go run ./examples/delivery-records invalidation
go run ./examples/delivery-records duplicate
go test ./... -count=1 -race
```

只使用 Go 标准库，`go build ./...`、`go vet ./...`、`gofmt -l .` 均须干净。
