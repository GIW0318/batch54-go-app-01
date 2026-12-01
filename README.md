# batch54-go-app-tenant-10 / tenant_split_offline

模块路径：`gsb/batch54-go-app-tenant-10`
包名：`task`
实现文件：`tenant_split_offline.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-tenant-10` 导入实现）

## 题面

集团拆分启动会上，资源归属表投在墙上：文件服务按成本中心对半分，两个目标租户各要一半；共享凭据和对外域名被两边同时圈走；财务提醒冻结窗口内仍有对账作业写入。会议纪要只落一句：冻结后源租户只读，归属唯一的资源才能复制，校验通过再封存。问题落在模块 gsb/batch54-go-app-tenant-10 的 tenant_split_offline.go，包名 task，类型 TenantSplitOffline，负责计划、归属、冻结、分批复制、校验与封存。关键方法签名保持如下：

NewTenantSplitOffline(cfg SplitConfig) *TenantSplitOffline
Config() SplitConfig
SetNow(now time.Time)
CreatePlan(planID, sourceTenant, leftTenant, rightTenant string) (SplitPlan, error)
RegisterResource(planID, resourceID, kind string) error
MapResource(planID, resourceID, side string) (ResourceMapping, error)
ValidateMapping(planID string) (MappingReport, error)
Freeze(planID string) (SplitPlan, error)
SourceWrite(planID, resourceID string) error
BeginCopy(planID string) (SplitPlan, error)
CopyBatch(planID, side string, batchIndex int, resources []string, digests map[string]string) (BatchResult, error)
VerifyCopies(planID string) (CopyVerification, error)
Seal(planID string) (SplitPlan, error)
AssignHeld(planID, resourceID, side string) (ResourceMapping, error)
ArchiveView(planID, side string) ([]ArchiveItem, error)
PlanState(planID string) (SplitPlan, bool)
HeldResources(planID string) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. CreatePlan 校验计划标识与三个租户名，空白、目标重复或目标等于源返回 ErrInvalidPlan，重复计划返回 ErrPlanExists；新计划处于 draft，资源数为零。
2. RegisterResource 登记源租户资源清单，空白标识或类型返回 ErrInvalidResource，重复登记返回 ErrResourceExists，清单总数超限返回 ErrResourceLimit；未登记资源不可归属。
3. MapResource 把资源归属到左或右，非法侧返回 ErrInvalidSide，未登记资源返回 ErrResourceNotFound；同侧重复归属按幂等返回，跨侧归属返回 ErrResourceMapped。
4. 凭据、域名、配额三类共享资源只能归属一侧，第二次归属到另一侧返回 ErrSharedResource，已落下的归属不变；文件类资源走普通唯一归属。
5. ValidateMapping 统计总数、已归属数、未归属清单与共享冲突，未全部归属时 Complete 为假；校验把计划推进到 mapping，未归属资源按标识升序返回。
6. Freeze 只接受已完成校验且至少一条归属的计划，冻结原子生效并记录冻结时刻；重复冻结返回 ErrStateConflict；冻结前写入计入快照，冻结后写入返回 ErrSourceFrozen。
7. BeginCopy 只接受已冻结计划，进入 copying；未冻结或未校验返回 ErrStateConflict；复制阶段不再接受归属变更。
8. CopyBatch 只接受复制中的计划与合法侧，批次号从零递增，单批资源数不超过上限；资源必须已登记并归属该侧，否则返回 ErrResourceNotFound 或 ErrResourceMapped。
9. 同一侧同一批次号重放必须携带同一资源集合与摘要：一致时标记为重放、不重复计数；资源集合不同返回 ErrBatchConflict，摘要不同返回 ErrDigestMismatch；同一资源被另一个批次再次复制返回 ErrResourceCopied。
10. VerifyCopies 校验每个已归属资源都在本侧复制，缺失返回 ErrVerificationPending 并列出缺失清单；全部覆盖且批次摘要一致时 Matched 为真，计划进入 verifying；未通过校验不得封存。
11. Seal 只接受已校验计划，封存源租户并记录时刻，未归属资源进入挂起清单；重复封存返回 ErrStateConflict；封存后源租户归档只读，归档视图按侧返回本侧资源。
12. AssignHeld 只接受封存后的挂起资源，指派到一侧后该资源只出现在该侧归档视图，再次指派到另一侧返回 ErrResourceMapped；Snapshot 保存计划、归属、批次与挂起清单，Restore 后复制可续跑，载荷损坏返回 ErrBadSnapshot 且不破坏现有内容。硬性约束：冻结原子生效，冻结时刻之后源租户拒绝一切写入，冻结窗口内到达的写入不得混进任何一侧；每资源唯一归属，共享凭据与域名不得同时复制；复制按侧与批次号幂等，计数与摘要全部校验通过才允许封存；计划状态、归属、批次与挂起清单要么整体导出要么不导出，恢复后未完成批次按原编号续跑。

## 运行方式

```bash
go test ./...
```
