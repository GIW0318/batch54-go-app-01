# batch54-go-app-file-10 / file_moderation_binding

模块路径：`gsb/batch54-go-app-file-10`
包名：`task`
实现文件：`file_moderation_binding.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-10` 导入实现）

## 题面

凌晨，作者小唐发来投诉：上一篇稿子被拒后，他把两段说明改掉重新提交，页面仍挂着 rejected；而另一位同事的新稿还压在待审队列里，却因为上一版留下的通过决定提前公开。复核时又发现，同一份修订被重复点击提交，后台开出两个案件，两个审核员各批了一半。说到底是三本账没有绑在一起。问题落在模块 gsb/batch54-go-app-file-10 的 file_moderation_binding.go，包名 task，类型 FileModerationBinding，负责把投稿修订、审核案件与内容可见性绑在同一条链上。关键方法签名保持如下：

NewFileModerationBinding(cfg ModerationConfig) *FileModerationBinding
Config() ModerationConfig
SetNow(now time.Time)
SubmitRevision(submissionID, authorID, contentDigest, note string) (Revision, error)
OpenCase(submissionID string, revision int) (ModerationCase, error)
ClaimCase(caseID, reviewerID string) (ModerationCase, error)
SubmitDecision(caseID, reviewerID, decision, reason string) (DecisionReceipt, error)
CaseState(caseID string) (ModerationCase, bool)
Visibility(submissionID string) (Visibility, error)
Revisions(submissionID string) []Revision
Cases(submissionID string) []ModerationCase
PendingCases() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交修订校验投稿、作者、内容摘要与说明长度，分别返回 ErrInvalidSubmissionID、ErrInvalidAuthorID、ErrInvalidContentDigest 与 ErrNoteTooLong；同一投稿的修订号从一递增，新修订到达时旧案立即失效，同时为新修订开出待审案件。
2. 每个修订只允许一个活跃案件，重复开案返回同一个案件；旧修订失效后再开新案返回 ErrRevisionSuperseded；修订号不存在返回 ErrRevisionNotFound。
3. 领取只接受待审案件，领取后案件进入审核中并记录审核人；重复领取或对已决定案件领取返回 ErrCaseState，案件不存在返回 ErrCaseNotFound。
4. 提交决定只接受该案件的领取人，非领取人返回 ErrNotCaseReviewer，案件必须处于审核中；决定只接受通过与拒绝，其他值返回 ErrInvalidDecision；案件、修订与可见性必须在同一提交点一起更新。
5. 可见性只由最新修订的有效决定推导：最新修订待审、无决定或被拒时不可见，最新修订通过后可见；旧修订的通过不能让新修订提前公开。
6. 旧修订上的迟到决定返回 ErrCaseSuperseded，不能改变新修订的可见性，旧案件只保留审核记录；旧决定不得作为新修订的审核结果被复用。
7. 待审案件数、单作者修订数与单修订说明长度都是硬顶，触顶后提交修订返回 ErrPendingCaseLimit 或 ErrAuthorRevisionLimit，且不生成案件。
8. 修订历史按修订号升序返回，案件历史按所审修订升序返回；案件记录所审修订号，失效案件保留失效时刻。
9. 快照保存修订、案件、审核人、决定与可见性推导所需字段；恢复后待审、已通过、被拒与失效状态保持一致；载荷损坏返回 ErrBadSnapshot 且当前内容不变。
10. 新修订提交与决定提交并发时，先取得投稿提交点的一方生效，另一方按案件失效或状态冲突返回；任何时刻都不得出现案件已决定而可见性未更新的中间态。两条边界要写进说明：作者提交的新修订内容与旧修订完全相同时，仍必须递增修订号并重新审核，不能复用旧通过；案件被领取后修订发生变化，领取人的决定提交必须因案件失效而失败。硬性约束：提交修订、开案、领取与决定在同一临界区完成，决定提交原子更新案件与可见性；新修订到达使旧案件立即失效，旧决定只留审计；待审案件数、单作者修订数与单修订说明长度都是硬顶；导出不得看到半更新可见性，恢复要么全成要么全不成。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
