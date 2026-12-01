# batch54-go-app-coord-05 / coord_campaign_budget_lease

模块路径：`gsb/batch54-go-app-coord-05`
包名：`task`
实现文件：`coord_campaign_budget_lease.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-05` 导入实现）

## 题面

季度预算拆到活动后，财务在月底对账发现三处对不上：活动说额度早用完了，池里还挂着一截没动过的余额；同一张花费凭证被补录两次，活动支出凭空多出一笔；活动结束两周，未花额度仍占在名下，下季度申请只能排队。发放、花费、召回三条链路各记各的账，没有围绕租约和凭证收口。问题落在模块 gsb/batch54-go-app-coord-05 的 coord_campaign_budget_lease.go，包名 task，类型 CoordCampaignBudgetLease，负责建预算池、发租约、记花费、召回结算与到期回收。关键方法签名保持如下：

NewCoordCampaignBudgetLease(cfg LeaseConfig) *CoordCampaignBudgetLease
Config() LeaseConfig
SetNow(now time.Time)
CreatePool(poolID string, amount int64) (BudgetPool, error)
PoolState(poolID string) (BudgetPool, bool)
GrantLease(poolID, leaseID, campaignID string, amount int64) (CampaignBudgetLease, error)
RecordSpend(leaseID, voucherID, campaignID string, amount int64) (SpendVoucher, error)
CommitVoucher(voucherID string) (SpendVoucher, error)
RecallLease(leaseID string) (CampaignBudgetLease, error)
SettleLease(leaseID string) (LeaseSettlement, error)
ExpireLease(leaseID string) (LeaseSettlement, error)
LeaseState(leaseID string) (CampaignBudgetLease, bool)
Vouchers(leaseID string) []SpendVoucher
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建池校验标识与金额：空白标识、非正金额、重复建池分别返回 ErrInvalidPoolID、ErrInvalidAmount、ErrPoolExists；新池可分配额度等于总额，状态为可分配。
2. 发租约校验池、租约、活动与金额：空白租约、空白活动、超限金额、未知池、重复租约分别返回 ErrInvalidLeaseID、ErrInvalidCampaignID、ErrInvalidAmount、ErrPoolNotFound、ErrLeaseExists。
3. 发放从池里扣可分配额度并计入已租出，总量不得超过池总额：余额不足返回 ErrInsufficientPool，池面不动；成功发放记录授予与到期时刻，到期为当前时刻加配置租约时长。
4. 同一池未结算租约数达到上限后继续发放返回 ErrLeaseLimit；租约结算或到期后名额释放，可继续发放。
5. 花费凭证只做预扣：凭证活动与租约活动不一致返回 ErrCampaignMismatch，超出剩余额度返回 ErrLeaseBudget；首次预扣把租约从已授予推进到花费中。
6. 同一凭证标识重复提交返回首次登记的凭证，不重复预扣；换一个金额提交返回 ErrVoucherConflict，账面不动。
7. 入账把凭证从待扣推进到已扣，已花增加、预扣与剩余同步减少；再次入账原样返回已扣结果，不重复扣减；池的已花口径只在结算或回收时变化。
8. 召回只作用于已授予或花费中的租约，进入召回冻结，额度从已租出转入待回收；冻结之后到达的凭证返回 ErrLeaseFrozen，已花与凭证列表不变。
9. 结算只作用于召回冻结的租约：已花保留，未花退回可分配额度，租约进入已结算；冻结前已提交、尚未入账的凭证按未花处理，结算时一并退回并在结果里列出凭证标识。
10. 到期回收处理到期的已授予、花费中或召回冻结租约，未花额度全部回池并进入已到期；到期时仍有未入账凭证的，先按未花退回再回收，凭证不得留在待扣；对已结算或已到期租约再次回收返回 ErrLeaseState。
11. 租约到期后提交的凭证返回 ErrLeaseExpired，账面不变，额度仍挂在租约名下直到回收；对已结算租约提交凭证返回 ErrLeaseState。
12. 快照保存池、租约、凭证与结算结果，恢复后已结算与召回冻结状态不变，未入账凭证仍可入账；载荷损坏返回 ErrBadSnapshot，现有账本不受影响。硬性约束：发放与池扣减、结算与回池、到期与回收在同一临界区完成，并发发放不得把可分配额度扣成负数；导出不得看到半更新的账本，恢复要么全成要么全不成，重启后召回冻结的租约不得重新接受花费；单租约金额、单池租约数与凭证金额是硬上限。交付前把差额口径写进说明：池总额始终等于可分配、已租出、待回收与已花之和，每次结算或回收后重新核对。

## 运行方式

```bash
go test ./...
```

## 差额口径

预算池始终满足：

```text
Total = Available + Leased + PendingReturn + Spent
```

- `Available`：尚可发放的额度。
- `Leased`：已发放、仍在授予或花费中，且尚未召回的额度。
- `PendingReturn`：已召回冻结、等待结算或到期回收的额度。
- `Spent`：已结算或已到期回收后确认保留的已花额度。

发放只做 `Available -> Leased`，预扣/入账不改变池面；结算和到期回收再按已扣凭证把额度拆到 `Spent` 与 `Available`，并把待扣凭证按未花退回。每次结算或回收后都按上式复核。
