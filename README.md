# batch54-go-app-req-04

- 模块路径：`gsb/batch54-go-app-req-04`
- 源文件：`req_quota_reconciliation_guard.go`
- 包名：`task`
- 类型：`ReqQuotaReconciliationGuard`

## 题面

对账会上，财务把中心配额清单和网关节点自报用量并排投影，差额连续三个月没有收敛：有的节点报上来的累计用量比中心下发的上限多出一截，却一直没有被拦住；有的节点整期只用了零头，下期仍拿到全量额度；还有一批节点在换了新快照之后继续按旧版本上报，中心按新版本算出来的偏差完全对不上。问题落在模块 gsb/batch54-go-app-req-04 的 req_quota_reconciliation_guard.go，包名 task，类型 ReqQuotaReconciliationGuard，负责下发配额快照、接收节点上报、按版本对账，并在偏差越线时冻结节点、开出校正单。这一版不发放可召回租约，只治理快照与账目偏差。关键方法签名保持如下：

NewReqQuotaReconciliationGuard(cfg ReconciliationConfig) *ReqQuotaReconciliationGuard
Config() ReconciliationConfig
SetNow(now time.Time)
IssueSnapshot(nodeID string, limit int64, version int) (QuotaSnapshot, error)
DeductLocal(nodeID string, amount int64) (NodeUsage, error)
ReportUsage(nodeID string, version int, used int64) (UsageReport, error)
Reconcile(nodeID string) (Reconciliation, error)
FreezeNode(nodeID string) (NodeState, error)
UnfreezeNode(nodeID string) (NodeState, error)
GenerateCorrection(nodeID string) (CorrectionOrder, error)
ConfirmCorrection(orderID string) (CorrectionOrder, error)
CloseCorrection(orderID string) (CorrectionOrder, error)
NodeState(nodeID string) (NodeState, error)
SnapshotHistory(nodeID string) []QuotaSnapshot
Corrections(nodeID string) []CorrectionOrder
ExportLedger() ([]byte, error)
RestoreLedger(data []byte) error

需要修好的行为：
1. 下发快照校验节点、上限与版本，空白节点返回 ErrInvalidNodeID，非正上限返回 ErrInvalidLimit，版本非正返回 ErrInvalidVersion；版本不大于该节点当前版本返回 ErrStaleVersion。
2. 新快照下发后旧快照进入已废弃，历史按版本保留；本地扣减改用新快照的上限与版本。
3. 本地扣减校验节点与数量，无快照返回 ErrNoSnapshot，非正数量返回 ErrInvalidAmount；本地扣减不做强制封顶，超用留给对账发现。
4. 上报用量按节点与快照版本记账，未知版本返回 ErrSnapshotNotFound，负数返回 ErrInvalidUsage，小于同版本上次上报返回 ErrUsageRegression；相同数值重复上报返回同一回执并标记重复；两次快照之间的旧版本上报仍记旧版本，不并入当前版本。
5. 上报回执按差给出超用、少用或对齐三类结论，供对账直接引用。
6. 对账取当前快照与最新上报，无上报返回 ErrNoUsageReport；偏差超过超用或少用阈值，节点冻结并开校正单；阈值内对齐。
7. 最新上报的快照版本与当前版本不一致时判为版本漂移，无论偏差大小都冻结并开校正单，校正单记录当前版本。
8. 同一节点同一快照版本只产生一次对账结论与一张校正单，重复对账返回原结论并标记重复，不得再开第二张单。
9. 冻结节点拒绝本地扣减并返回 ErrNodeFrozen；显式与对账冻结一致，重复冻结幂等。
10. 校正单只允许已生成到已确认、已确认到已关闭；跳过确认或重复操作返回 ErrCorrectionState；未知单号返回 ErrCorrectionNotFound；只为已冻结且有偏差的节点开单，无偏差返回 ErrNoDeviation，未知节点返回 ErrNodeNotFound。
11. 解冻要求没有未关闭的校正单，否则返回 ErrCorrectionOpen；解冻后历史快照、上报与校正单不得被清空；冻结期间本地已发生的扣减，解冻后按原版本补对账。
12. 导出保存节点、快照历史、各版本上报、对账结论与校正单；恢复校验载荷，损坏返回 ErrBadSnapshot 且不破坏现有账，恢复后冻结与在途校正单一致。硬性约束：下发快照、记账、对账、冻结与开单在同一临界区完成，同一节点的对账与开单不得交错，快照版本只进不退；导出不能看到半更新的账，恢复要么全成要么全不成，重启后已冻结节点不得因为恢复而自动放行；单节点快照数与校正单状态都是硬约束。把超用、少用、版本漂移三类对账结论和校正单的关闭条件写成一段说明。冻结恢复与旧版本迟报的归属，另开一节交代。

## 运行方式

在本目录执行：

```bash
go test ./...
```
