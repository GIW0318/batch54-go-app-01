# batch54-go-app-io-02 / io_reject_rework_ledger

模块路径：`gsb/batch54-go-app-io-02`
包名：`task`
实现文件：`io_reject_rework_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-02` 导入实现）

## 题面

月末对账会上，财务指出两笔本应只入一次的费用被记了两遍。追溯发现，运营把整份八千行的费用文件重导了一次，只改了三行，导入器却按文件位置重新落库，前面已经通过的七千多行又写了一遍；同一批拒绝行第二次导出回执时行号还变了，修正回来的文件对不上原行。另一头，仓库同事把一条拒绝行挂成豁免，到期没人管，批次却早已被标成完成。问题落在模块 gsb/batch54-go-app-io-02 的 io_reject_rework_ledger.go，包名 task，类型 ImportExportReworkLedger，负责拒绝行台账、返工轮次、回执导出与批次收口。关键方法签名保持如下：

NewImportExportReworkLedger(cfg ReworkConfig) *ImportExportReworkLedger
Config() ReworkConfig
SetNow(now time.Time)
OpenBatch(batchID string, totalRows int) (BatchStatus, error)
RegisterRejects(batchID string, rows []RejectInput) ([]RejectCase, error)
ExportReceipt(batchID string) (Receipt, error)
SubmitCorrection(batchID string, corrections []CorrectionInput) ([]ReworkResult, error)
ReopenReject(rejectID, reason string) (RejectCase, error)
GrantExemption(rejectID string, until time.Time) (RejectCase, error)
RevokeExemption(rejectID string) (RejectCase, error)
Advance(now time.Time) (int, error)
CloseBatch(batchID string) (BatchStatus, error)
Progress(batchID string) (BatchStatus, error)
RejectState(rejectID string) (RejectCase, bool)
ListRejects(batchID string) []RejectCase
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开批次要给出批次号与总行数：空白或总行数非正返回 ErrInvalidBatch，重复批次返回 ErrBatchExists；新批次处于进行中。
2. 登记拒绝行必须落在已开批次上：批次不存在返回 ErrBatchNotFound；行号非正或原因为空白返回 ErrInvalidReject；同一批次同一行号重复登记返回 ErrRejectExists。
3. 每条拒绝行生成稳定标识，包含批次、行号与登记顺序；登记时刻记为创建时刻，重复导出回执与重启恢复后标识不变。
4. 回执只导出未关闭且未处于未到期豁免的行，按行号升序排列，带列定义、稳定标识与生成时刻；导出把拒绝行记为已导出回执；超过单次回执行数硬顶返回 ErrReceiptTooLarge，行状态不变。
5. 重提按拒绝标识匹配原行：未匹配的标识整批拒绝并返回 ErrUnmatchedRow，已匹配的行也不落地；匹配成功把行置为已关闭并记录关闭时刻。
6. 已关闭的拒绝行再次出现在重提中直接忽略并返回已关闭结果，不推进轮次、不改首次关闭时刻。
7. 返工轮次从一计起；已关闭行被下游再次判失败时可以重开，轮次加一并回到待重提，达到轮次硬顶返回 ErrRoundLimit。
8. 豁免只作用于未关闭行，给定绝对到期时刻；到期超过最长豁免窗口返回 ErrExemptionTooLong，豁免中的行提交修正返回 ErrExempted；豁免中的行再次出现在原批次导入拒绝里沿用原拒绝单，不新建。
9. 撤销豁免把行退回待重提并清空到期时刻；豁免到期由推进动作转为待重提并返回处理条数，到期时刻正好等于推进时刻也按已到期处理。
10. 批次收口要求所有拒绝行已关闭或处于未到期豁免：仍有待处理行返回 ErrBatchOpen 并给出计数；满足后批次先到待收口，显式关闭才完成。
11. 重复关闭批次幂等，保留首次完成结果；进度返回总数、已关闭、已豁免与待处理四项计数，四项之和与总行数一致。
12. 快照保存批次、拒绝行、轮次与豁免到期；恢复后按绝对时刻判定豁免，载荷损坏返回 ErrBadSnapshot 且不破坏台账。硬性约束：登记、重提、豁免与收口在同一临界区完成，同一拒绝行只能有一个终态；回执、台账与进度必须读同一份状态，导出不得看到半更新的行；返工轮次、豁免窗口与单次回执行数都是硬顶；重启后按绝对到期时刻恢复，已关闭行不得因重跑被悄悄重新打开。

## 运行

在包目录执行：

```bash
go test ./...
```

`go test ./...` 会编译实现与 tests 下的用例，用例文件保持原样。
