# 履约轨迹账本复核记录

- 模块：`gsb/batch54-go-app-fulfill-03`
- 实现文件：`fulfill_trace_ledger.go`
- 类型：`task.FulfillTraceLedger`
- 复核日期：`2026-12-02`（Asia/Shanghai）

## 验证结果

在模块根目录执行：

```bash
gofmt -l fulfill_trace_ledger.go tests/zz_review_edge_check_test.go
GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp go vet ./...
GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp go test ./... -count=1 -v
GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp go test ./... -count=1 -race
```

结果：

- `gofmt -l` 无输出。
- `go vet ./...` 通过。
- 题面自带的 15 个验收用例全部通过。
- 新增 6 个边界/并发回归用例（`tests/zz_review_edge_check_test.go`）全部通过，合计 21 个用例。
- `go test -race ./...` 通过。
- 日志保存于 `artifacts/fulfill-03-verbose.log`、`artifacts/fulfill-03-test.log`、`artifacts/fulfill-03-race.log`、`artifacts/fulfill-03-vet.log`。

## 复核路径一：签收后的迟到扫描不得回退当前态

以题面中的“已签收后又来重复揽收/派送扫描”为例，账本内的执行顺序如下：

1. `MapNodeCode("carrier-a", "DL", "delivered")` 与 `MapNodeCode("carrier-a", "PU", "picked_up")` 先建立承运商码到标准节点的翻译。标准节点等级固定为 `created < picked_up < in_transit < out_for_delivery < delivered`。
2. 签收扫描 `NodeSeq=5`、发生时刻为 `t+50m` 时命中 `DL -> delivered`。当前态从 `created` 沿标准节点等级单向推进到 `delivered`，并写入一条非忽略的 `scan` 历史。
3. 之后到达的揽收扫描 `PU` 即使带有更大的 `NodeSeq=6` 或更晚的到达时间，也会先通过运单、序号、时刻和双键去重校验，然后进入已映射扫描处理。
4. 处理函数在比较节点等级之前先检查 `record.State == NodeDelivered`：签收是终态，因此该扫描只追加一条 `Ignored=true` 的历史记录，候选节点仍保留为 `picked_up`，返回值为 `State="delivered"`、`Ignored=true`、`Advanced=false`。代码不会把 `record.State` 赋成候选的 `picked_up` 或 `in_transit`。
5. 对“派送扫描早发生、晚到达”的情形，例如 `DL` 在 `seq=5/t+120m` 落账，`OFD` 在 `seq=4/t+90m` 迟到：`ListHistory` 按 `(NodeSeq, OccurredAt)` 排序后返回 `seq=4` 在前、`seq=5` 在后；当前态仍为 `delivered`。
6. 若重复扫描的 `(NodeSeq, OccurredAt)` 与已有键完全相同，`ApplyScan` 在进入字典和历史写入前返回 `Duplicate=true`，不新增历史、不重复计数。
7. 异常旁路同样受终态约束：已签收运单调用 `AddException` 返回 `ErrTerminalState`；`created` 状态调用返回 `ErrExceptionState`；只有 `in_transit` 与 `out_for_delivery` 可以打开异常。异常重复关闭返回 `ErrExceptionClosed`。

因此，页面即使后收到揽收或派送回执，也只能在历史中补一条忽略位次，不能覆盖签收当前态。

## 复核路径二：未知节点码先隔离，补字典后再重放

以题面中“承运商节点码不在字典却被按运输中推进”为例：

1. `ApplyScan` 首先确认运单存在、`NodeSeq > 0`、`OccurredAt` 非零；违规分别返回 `ErrShipmentNotFound`、`ErrInvalidNodeSeq`、`ErrInvalidScanTime`。
2. 校验通过后计算双键 `(NodeSeq, OccurredAt)`。若该键已出现，直接返回重复标记。
3. 若 `carrier/code` 在节点字典中不存在，扫描不会被解释成任何标准节点：
   - 隔离区未满时，事件副本进入该运单的 `Pending` 列表，同时记录去重键；
   - 返回 `ScanResult{State: 当前态, PendingMapping: true}`；
   - 运单 `State` 不变，也不写入 `History`。
4. 同一隔离区达到 `MaxQuarantinePerShipment` 后，新的未知事件返回 `ErrQuarantineLimit`；容量检查发生在追加之前，因此已有隔离事件不会被挤掉。相同双键的重复未知事件先走去重，不会重复占用隔离名额。
5. 后续调用 `MapNodeCode(carrier, code, node)` 补齐字典。该方法只接受五种标准节点，非法节点返回 `ErrInvalidNode`；同一承运商新增码数达到 `MaxMappingsPerCarrier` 时返回 `ErrMappingLimit`。已存在的 `carrier/code` 键允许更新映射，且不重复占用条数；更新只影响之后的扫描，不改写已落账历史。
6. 调用 `ReapplyQuarantined(shipmentID)` 时，在同一把账本锁内逐条检查隔离事件：
   - 仍未命中字典的事件继续留在隔离区；
   - 已命中的事件复用普通已映射扫描规则：等级更高且非终态才推进并写入非忽略历史；等级相等/更低、签收终态或同序号跨承运商冲突时写入忽略历史；
   - 成功处理的事件从隔离区移除，返回计数加一；
   - 再次调用时列表为空，返回 `0`，同一条隔离事件不会重复计数。
7. 导出快照保存节点字典、运单当前态、历史、异常、隔离区、双键去重集合和同序号节点归属。恢复时先完整反序列化并校验到临时快照，再在临界区内整体替换；任何 JSON 损坏、版本错误或关键字段不一致都返回 `ErrBadSnapshot`，且原账本不发生半更新。

## 节点字典与运单账本的职责边界

| 组件 | 管什么 | 不管什么 |
| --- | --- | --- |
| 节点字典 `mappings[carrier][code]` | 维护“某承运商的某个节点码对应哪个标准节点”；校验五种标准节点；执行单承运商映射条数硬顶；支持既有码更新。 | 不保存运单当前态、历史、异常、隔离区或去重键；映射变化不回改历史。 |
| 运单账本 `shipments[id]` | 保存运单/运单号索引、当前标准节点、排序后的历史、异常生命周期、待映射隔离、双键去重、同序号首个落账节点和历史压缩。 | 不定义承运商码的翻译表；只消费字典命中结果，并强制单向推进、签收终态、迟到补历史和容量规则。 |
| 异常记录 | 作为 `exception` 历史与异常对象保存在运单账本中；只允许在运输中/派送中打开，签收返回 `ErrTerminalState`；不占用隔离名额。 | 不改变标准节点等级，也不能绕过终态。 |
| 待映射隔离区 | 暂存字典无法翻译的扫描，等待映射补齐后重放；受单运单隔离条数硬顶约束。 | 不推进状态、不写正式历史；未补齐前不参与状态机。 |

两条审计问题由此被分开封堵：字典负责“代码是否可解释”，账本负责“可解释事件能否改变当前态”。即使字典后补或事件迟到，账本中的等级比较、终态判断、双键去重、序号冲突和历史排序仍然是最终硬规则。

## 其他硬性约束落点

- 所有公开方法共用 `FulfillTraceLedger.mu`；扫描应用、字典登记、异常登记/关闭、隔离重放、导出与恢复替换均在同一临界区内完成，同一运单的并发推进和去重不会交错。
- 历史超过 `MaxHistoryPerShipment` 时按 `(NodeSeq, OccurredAt)` 排序后压缩，保留首条、末条和全部异常记录；压缩后长度不超过硬顶。
- 同一运单同一 `NodeSeq` 被两个承运商映射到不同标准节点时，以先进入账本的节点归属为准；后到事件只写忽略记录。
- `TransferWaybill` 更新运单号索引后，携带旧运单号且非空的迟到扫描会被单独记为忽略记录，不进入新运单的节点推进；同一双键重复提交仍只落一条。
- 本次改动保持全部既有导出类型、错误哨兵、常量和方法签名不变；原始测试文件未修改。
