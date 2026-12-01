# batch54-go-app-collab-08 / collab_form_wizard

模块路径：`gsb/batch54-go-app-collab-08`
包名：`task`
实现文件：`collab_form_wizard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-08` 导入实现）

## 题面

季度审计抽查三份已通过的报销单，发现审批人签字的版本和员工现在看到的不一样：员工在提交后又补了两处说明，页面显示的是新内容，审批留档却还是旧版本；另一份被退回重填的单子，重填直接改在原来那份上，历史记录里只剩一个版本；还有一份只填了第一页就提交成功，后两页在审批时才被标成缺失。问题落在模块 gsb/batch54-go-app-collab-08 的 collab_form_wizard.go，包名 task，类型 CollabFormWizard，负责多步表单的步骤草稿、提交快照与退回修订。关键方法签名保持如下：

NewCollabFormWizard(cfg WizardConfig) *CollabFormWizard
Config() WizardConfig
StartDraft(formID string, stepIDs []string) (FormDraft, error)
SaveStep(formID, stepID, content string) (FormDraft, error)
ValidateStep(formID, stepID string, valid bool) (FormDraft, error)
Submit(formID string, at int64) (FormSnapshot, error)
ReturnForRevision(formID, reason string) (FormDraft, error)
Approve(formID string) (FormRecord, error)
Reject(formID, reason string) (FormRecord, error)
CurrentDraft(formID string) (FormDraft, bool)
LatestSnapshot(formID string) (FormSnapshot, bool)
SnapshotHistory(formID string) []FormSnapshot
Record(formID string) (FormRecord, bool)
Export() ([]byte, error)
Load(data []byte) error

需要修好的行为：
1. 开始填写校验表单标识与步骤清单：空白标识返回 ErrInvalidForm，步骤为空返回 ErrNoSteps，步骤重复返回 ErrDuplicateStep，步骤数到顶返回 ErrStepLimit；新草稿修订为一，各步骤版本为零、内容为空、未校验。
2. 同一表单同一时刻只允许一份填写中草稿，重复开始返回 ErrDraftExists；已提交、已通过或已驳回的表单再次开始返回 ErrStateConflict，修订只能走退回。
3. 保存步骤只作用于可编辑草稿，未知步骤返回 ErrStepNotFound，内容超过单步上限返回 ErrAnswerTooLarge 且版本不变；成功写入并把该步骤版本加一，同时把校验标记清为未通过。
4. 校验步骤只在可编辑草稿上生效，成功写入结论并推进版本；被校验为不通过的步骤在提交时视同未完成。
5. 提交要求所有步骤都已保存且校验通过：任一缺失或未通过都不生成快照，返回 MissingStepsError 并按步骤顺序列出缺失项，未保存与未通过都计入缺失清单。
6. 提交成功在同一提交点冻结整份答案快照，快照修订等于当前草稿修订并记录提交时刻；表单转入已提交，之后草稿的任何写入都不影响快照。
7. 已提交、已通过或已驳回的表单拒绝保存与校验，返回 ErrSnapshotImmutable；已通过或已驳回的表单再次提交返回 ErrStateConflict，快照内容保持不变。
8. 退回修订只作用于已提交表单，基于最近一份快照新建草稿，修订为快照修订加一，答案从快照复制，表单转为退回修订；原快照继续可查且内容不变。
9. 退回后再次提交生成第二份快照，历史保留全部快照，第一份不受第二份影响；审批人看到的是提交时冻结的那一份。
10. 通过与驳回只作用于已提交表单，驳回要求非空理由，空白理由返回 ErrReasonRequired；重复裁决返回 ErrStateConflict。
11. 导出保存草稿、快照历史与状态；载入后状态、草稿修订、步骤版本与快照内容一致，载荷损坏返回 ErrBadSnapshot 且现有草稿不变。
12. 提交、退回、通过、驳回在同一临界区完成，审批期间基础字典的更新不改变已冻结快照里的答案；单表单步骤数、单步答案大小与快照保留数都是硬上限。硬性约束：提交与快照生成原子，不能出现草稿已改而快照缺失；快照一经生成不可修改，退回只能新建草稿；同一表单并发保存与提交只有一个先后结果，后到一方看到最终状态而不是中间态。

## 运行方式

```bash
go test ./...
```
