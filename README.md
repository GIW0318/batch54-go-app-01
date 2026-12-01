# batch54-go-app-io-08 / io_amount_normalizer

模块路径：`gsb/batch54-go-app-io-08`
包名：`task`
实现文件：`io_amount_normalizer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-08` 导入实现）

## 题面

月末对账，同一批订单导了两遍，两次的目标金额差了几分钱：第一次按当时汇率算出合计一百零二点三七，第二次改成一百零二点三五，明细行的金额也跟着变，已经落账的十几行被重算；有一次中间一行因为账户校验失败重试，成功之后其余行的金额又整体变了一遍；补导一行新数据时，系统把整批重新分摊，前面已经落账的份额全部作废。问题落在模块 gsb/batch54-go-app-io-08 的 io_amount_normalizer.go，包名 task，类型 ImportExportAmountNormalizer，负责多币种导入的汇率钉住、尾差分摊与补行扩容。关键方法签名保持如下：

NewImportExportAmountNormalizer(cfg NormalizerConfig) *ImportExportAmountNormalizer
Config() NormalizerConfig
CreateBatch(batchID string, lines []ImportLine) (ImportBatch, error)
BatchState(batchID string) (ImportBatch, bool)
RegisterRate(rate RateSpec) error
PinRate(batchID, rateID string) (ImportBatch, error)
PinnedRate(batchID string) (RateSpec, bool)
BuildPlan(batchID string) (AllocationPlan, error)
Plan(batchID string) (AllocationPlan, bool)
ConvertLine(batchID, lineID string) (PlanLine, error)
PostLine(batchID, lineID string) (PlanLine, error)
FailLine(batchID, lineID, reason string) (PlanLine, error)
RetryLine(batchID, lineID string) (PlanLine, error)
Expand(batchID string, lines []ImportLine) (AllocationPlan, error)
Summary(batchID string) (PlanSummary, error)
UpdateRate(rateID string, rate RateSpec) error
Replay(batchID string) (AllocationPlan, error)
Commit(batchID string) (ImportBatch, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建批次校验标识与行清单：空白标识返回 ErrInvalidBatchID，空行集返回 ErrEmptyBatch，行标识为空返回 ErrInvalidLineID，行标识重复返回 ErrDuplicateLine，金额为负返回 ErrInvalidAmount，行数到顶返回 ErrLineLimit；重复批次标识返回 ErrBatchExists，新批次处于已接收、计划版本为零。
2. 登记汇率校验标识、分子分母与舍入模式：标识为空、分子或分母非正返回 ErrInvalidRate，舍入模式只接受 half_up 与 floor，其他返回 ErrInvalidRounding；重复登记同一标识返回 ErrRateExists。
3. 钉住汇率只作用于已接收批次：未知汇率返回 ErrRateNotFound，重复钉住同一汇率幂等，换汇率返回 ErrRatePinned；钉住后批次进入汇率已钉住。
4. 汇率更新只影响之后钉住的批次；已钉住批次的重放与补行继续使用原汇率与原舍入模式，金额不得因汇率更新而变化。
5. 生成分摊计划要求已钉住汇率，未钉住返回 ErrRateNotPinned；计划版本从一递增，每行绑定一个目标金额，生成后批次转入计划已生成。
6. 每行先按汇率换算并向下取整到目标最小单位；整批按钉住的舍入模式汇总取整，汇总与逐行取整之和的差额整笔加到按行标识升序的首行。
7. 汇总恒等于明细之和：计划总额必须等于所有行金额相加，任何落账、失败、重试与扩容路径都不得破坏该等式。
8. 换算只读不改状态，未生成计划返回 ErrPlanNotReady，未知行返回 ErrLineNotFound；落账按绑定金额写入，重复落账返回 ErrLinePosted 且金额与计数不变。
9. 落账失败把行置为失败并保留原因与已绑定金额；重试成功直接使用原份额，不重新换算，也不重新分摊其他行。
10. 补行扩容只为新增行生成新计划版本：新行标识与已有行重复返回 ErrDuplicateLine，空扩容返回 ErrEmptyBatch；旧行金额、状态与绑定关系不变，扩容序号加一。
11. 提交批次要求所有行已落账，否则返回 ErrUnpostedLines；提交后只读，补行与钉住汇率返回 ErrBatchCommitted，计划仍可查询。
12. 导出保存批次状态、钉住汇率、计划版本、行金额与落账状态；恢复后金额与状态一致，载荷损坏返回 ErrBadSnapshot 且现有批次不变。硬性约束：汇率与舍入模式在批次开始时钉住，重试与补行一律复用；分摊按行标识绑定金额，已落账行金额不可变；尾差只落在按行标识升序的首行，汇总与明细恒等；单批行数、计划版本与批次状态持久化都有硬上限，扩容不得回收旧版本。

## 运行方式

```bash
go test ./...
```
