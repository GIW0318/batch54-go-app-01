# 配额对账结论与校正单治理说明（gsb/batch54-go-app-req-04）

## 对账结论与校正单关闭条件

对账以节点当前快照（中心最新下发、版本最高的配额快照）的上限为基准，取该节点最近一次非重复上报的累计用量计算带符号偏差 `deviation = reported - limit`，并先比对上报所挂快照版本与当前版本：若版本不一致，无论偏差大小一律判定为 `version_drift`（版本漂移），对账结论的 `Version`/`Limit` 取当前快照、`Deviation` 按最新上报值对当前上限计算，校正单记录当前版本；版本一致时按阈值作最终越线判定——`deviation > OveruseThreshold` 判 `over_use`（超用，累计用量越过中心上限），`deviation < -UnderuseThreshold` 判 `under_use`（少用，消耗显著低于下发额度、配额闲置），偏差落在阈值内（含恰好等于阈值）判 `aligned`（对齐），节点保持 `active` 且不开单。上报回执 `UsageReport.Kind` 使用含边界的同口径分类（`deviation >= OveruseThreshold` 即标超用、`deviation <= -UnderuseThreshold` 即标少用），用于在记账当下提示贴边风险，供对账引用；是否冻结开单以对账的严格越线判定为准。凡 `over_use`、`under_use`、`version_drift` 三类非对齐结论，`Reconcile` 在同一临界区内完成“写结论—冻结节点—生成校正单”，`Reconciliation.OrderID` 与 `NodeState.CorrectionID` 指向同一张单，单据状态为 `generated`；同一节点同一快照版本只产生一次对账结论与一张校正单，重复 `Reconcile` 返回原结论并置 `Duplicate=true`，不再开第二张单（新版本推进后可对新版本另行结论与开单）。校正单是单向状态机：仅允许 `generated -> confirmed`（`ConfirmCorrection` 记录 `ConfirmedAt`，重复确认或对已确认/已关闭单确认返回 `ErrCorrectionState`）与 `confirmed -> closed`（`CloseCorrection` 记录 `ClosedAt`，跳过确认直接关闭、重复关闭返回 `ErrCorrectionState`）；未知单号的确认/关闭返回 `ErrCorrectionNotFound`。校正单关闭是解冻的硬前置：`UnfreezeNode` 只要发现该节点仍有 `generated` 或 `confirmed` 的未关闭单即返回 `ErrCorrectionOpen`，全部单据 `closed` 后节点才恢复 `active`；关单动作本身不删除任何快照、上报与对账记录。

## 冻结恢复与旧版本迟报的归属

冻结是账目闸门而非清账：对账冻结与显式 `FreezeNode` 写入相同的 `frozen` 状态（重复冻结幂等且不刷新 `FrozenAt`），冻结期间 `DeductLocal` 一律返回 `ErrNodeFrozen`，但 `ReportUsage` 不受冻结阻挡——节点仍可补报，只是补报按其所声明的快照版本分别记账。解冻仅在校正单全部关闭后执行，解冻后快照历史（旧单 `superseded`、当前单 `issued`/`reconciled` 状态保留）、各版本上报序列、对账结论与校正单全部原样保留；本地扣减按快照版本分别累计（`Deducted` 挂在当时生效的版本上，新快照下发后从新版本重新累计，不跨版本合并），冻结前已发生的扣减始终归属于原版本账目，解冻后的重复对账对同一节点同一版本返回原结论（`Duplicate=true`），按原版本口径完成补对账而不重开单据、不改变归属。

旧版本迟报遵循“谁的版本记谁的账”：`ReportUsage(nodeID, version, used)` 仅在该版本快照存在时受理（未知版本返回 `ErrSnapshotNotFound`），回执偏差用该版本快照自身的 `Limit` 计算并给出超用/少用/对齐初步结论；同一版本的累计上报必须单调不减，小于同版本上次上报返回 `ErrUsageRegression`，与上次等值的重复上报返回同一回执并标记 `Duplicate=true`，且不移动“最新上报”指针。新快照下发后到达的旧版本上报（含两次快照之间积压的迟报）始终记入旧版本上报序列，绝不并入当前版本；它会成为节点按到达顺序的最新上报，`Reconcile` 取当前快照与该最新上报时，一旦发现其版本落后于当前版本即判 `version_drift`，按当前版本冻结并开校正单（单据 `Version` 为当前版本），而迟报自身的超用/少用判定与偏差仍保留在旧版本回执和旧版本账目中，形成“旧账归旧版本、漂移归当前版本治理”的归属链。

## 并发与持久化约束

- 下发快照、本地记账、上报、对账、冻结、开单、校正单流转、导出与恢复均在同一把互斥锁的临界区内完成；`Reconcile` 的结论、冻结与开单不可被其他操作交错，快照版本严格递增、只进不退，单节点快照数受 `MaxSnapshotsPerNode` 硬上限约束（超限返回 `ErrSnapshotLimit`）。
- `ExportLedger` 在临界区内生成包含节点状态、快照历史、各版本上报、对账结论与校正单（含冻结与在途单关联）的一致载荷，不会读到半更新账目。
- `RestoreLedger` 先完整解码并校验载荷（格式标识、版本链严格递增、上报单调、对账/单据跨引用与状态机时间戳一致、冻结与未关闭校正单一致、活跃节点不得有在途单），任一损坏返回 `ErrBadSnapshot` 且不替换现有账；校验通过后一次性整体替换，恢复后 `frozen` 节点保持冻结、在途校正单与 `NodeState.CorrectionID` 一致，重启或恢复都不会自动放行冻结节点。
