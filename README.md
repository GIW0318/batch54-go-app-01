# batch54-go-app-fulfill-03

模块路径 `gsb/batch54-go-app-fulfill-03`，包名 `task`，源文件 `fulfill_trace_ledger.go`，类型 `FulfillTraceLedger`。

## 题面

月底履约审计抽了二十张运单，其中四张的状态对不上：一张已经签收的运单，在重复揽收扫描之后又显示运输中；一张派送扫描比签收晚到，页面把签收盖掉了；还有两张的承运商节点码不在字典里，系统却直接按运输中推进。审计意见写得很直接：运单状态只能单向走，历史可以补，当前态不能被后到的扫描拉回去。问题落在模块 `gsb/batch54-go-app-fulfill-03` 的 `fulfill_trace_ledger.go`，包名 `task`，类型 `FulfillTraceLedger`，负责节点字典、运单账本、异常旁路与待映射隔离。关键方法签名保持如下：

NewFulfillTraceLedger(cfg LedgerConfig) *FulfillTraceLedger
Config() LedgerConfig
SetNow(now time.Time)
RegisterShipment(shipmentID, waybill string) (Shipment, error)
TransferWaybill(shipmentID, newWaybill string) (Shipment, error)
ApplyScan(shipmentID string, scan ScanEvent) (ScanResult, error)
MapNodeCode(carrier, code, node string) (NodeMapping, error)
GetState(shipmentID string) (string, error)
AddException(shipmentID, exceptionID, reason string) (Exception, error)
ResolveException(shipmentID, exceptionID, note string) (Exception, error)
ListHistory(shipmentID string) ([]HistoryEntry, error)
PendingScans(shipmentID string) []ScanEvent
ReapplyQuarantined(shipmentID string) (int, error)
ExportLedger() ([]byte, error)
RestoreLedger(data []byte) error

需要修好的行为：
1. 登记运单要求两个标识非空，重复运单号返回 ErrShipmentExists，新运单处于已建单。
2. 节点字典按承运商与节点码登记标准节点，标准节点只允许已建单、已揽收、运输中、派送中、已签收五种，其他返回 ErrInvalidNode；同一承运商映射条数有硬顶，超出返回 ErrMappingLimit。
3. 同一运单同一节点序号由两个承运商映射到不同标准节点时，以先落账的为准，后到的只记忽略记录，不改变当前态。
4. 扫描事件要求运单存在、节点序号为正、发生时刻非零，违规分别返回 ErrShipmentNotFound、ErrInvalidNodeSeq、ErrInvalidScanTime。
5. 命中字典且标准节点高于当前节点时单向推进；等于或低于时只写历史并标记忽略，任何情况下都不得倒退。
6. 同一运单按节点序号与发生时刻双键去重，键相同的重复扫描只落一条，返回重复标记，事件计数不翻倍。
7. 迟到扫描只补历史位次，历史按节点序号升序、同序号按时刻升序返回，当前态不动。
8. 未知节点码进入待映射隔离区并返回待映射，不改变运单状态，也不写历史；隔离条数超顶返回 ErrQuarantineLimit，已有事件不被挤掉。
9. 补齐字典后重新应用隔离事件，命中标准节点才推进状态并转入历史，未命中继续留在隔离区；重复应用同一条隔离事件不得重复计数。
10. 签收是终态，之后任何扫描只写忽略记录，异常旁路也不能把已签收拉回；异常只允许在运输中或派送中打开，其他状态返回 ErrExceptionState，已签收返回 ErrTerminalState。
11. 已关闭的异常重复关闭返回 ErrExceptionClosed；异常旁路与待映射隔离区并存时，历史位次仍按双键排序，异常记录不占隔离名额。
12. 换单后旧运单号的迟到扫描不计入新运单历史，只留一条忽略记录；单运单历史条数有硬顶，超出按节点序号压缩，首条、末条与异常记录必须保留。硬性约束：扫描应用、映射补齐、异常登记与导出在同一临界区原子完成，同一运单的并发推进与去重不能交错；节点序号单调与签收终态是硬规则，迟到事件只能补历史；单运单历史条数、单承运商字典条数与隔离区条数都是硬顶，超限按压缩或拒绝处理。导出保存运单状态、历史、异常与隔离区，恢复后当前态与历史位次一致；载荷损坏返回 ErrBadSnapshot 且现有账本不变。另写一段复核记录，说明签收后迟到扫描与未知码隔离各自走到哪一步，并在说明里讲清节点字典与运单账本各管什么。

## 运行方式

```bash
cd batch54-go-app-fulfill-03
go test ./... -count=1
```

测试位于 `tests/test_fulfill_trace_ledger_test.go`，包名 `task`，通过 `impl "gsb/batch54-go-app-fulfill-03"` 引用实现。全程只使用 Go 标准库。
