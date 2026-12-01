# batch54-go-app-collab-09 / collab_merge_request

模块路径：`gsb/batch54-go-app-collab-09`
包名：`task`
实现文件：`collab_merge_request.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-09` 导入实现）

## 题面

合并评审的白板上写着三样东西：锁定的目标版本号、一组冲突区间、一个只能按一次的合入按钮。评审进行到一半，目标分支又落了两次提交，白板上的版本号成了旧值，看板却毫无提示；有人把冲突只解决一半就点了合入，文档里留下未消解的标记。问题落在模块 gsb/batch54-go-app-collab-09 的 collab_merge_request.go，包名 task，类型 CollabMergeRequest。关键方法签名保持如下：

NewCollabMergeRequest(cfg MergeConfig) *CollabMergeRequest
Config() MergeConfig
SetNow(now time.Time)
RegisterDocument(documentID string) (Document, error)
RegisterBranch(documentID, branchID string) (Branch, error)
RecordBranchChange(documentID, branchID string, changed LineRange) error
AdvanceTarget(documentID string, changed []LineRange) (Document, error)
OpenRequest(requestID, documentID, branchID string) (MergeRequest, error)
ResolveConflict(requestID, conflictID string) (MergeRequest, error)
ApproveMerge(requestID, approver string) (MergeRequest, error)
Merge(requestID string) (MergeResult, error)
Close(requestID, reason string) (MergeRequest, error)
GetRequest(requestID string) (MergeRequest, bool)
ListConflicts(requestID string) []Conflict
ListOpenRequests(documentID, branchID string) []MergeRequest
DocumentState(documentID string) (Document, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记文档与分支：文档标识空白返回 ErrInvalidDocumentID，重复返回 ErrDocumentExists；分支重复返回 ErrBranchExists，文档不存在返回 ErrDocumentNotFound。新文档目标版本为一，新分支基点取登记时的版本。
2. 记录分支改动与推进目标：行区间起点小于一或终点小于起点返回 ErrInvalidRange；推进目标使版本加一并记下改动区间，未给区间表示只推进版本。
3. 发起合并锁定目标版本与合并基点：空白请求标识返回 ErrInvalidRequestID，文档或分支不存在返回 ErrDocumentNotFound 或 ErrBranchNotFound；同一分支已有非终态请求时返回已有请求，不生成第二份，新标识不登记。
4. 冲突按区间算：把基点之后每个目标版本的改动区间与分支改动区间求交，交集逐个成为冲突，标识按起点升序编为 conflict-1、conflict-2；有冲突的进入冲突待解决，没有冲突的进入已打开。冲突数或非终态请求数超上限分别返回 ErrTooManyConflicts 与 ErrOpenRequestLimit。
5. 消解冲突逐项进行，只作用于冲突待解决的请求：标识不存在返回 ErrConflictNotFound，重复消解返回 ErrConflictResolved，状态不符返回 ErrRequestState；全部消解后回到已打开。
6. 审批要求没有未消解冲突，否则返回 ErrConflictsUnresolved；审批人空白返回 ErrInvalidApprover；通过后进入可合入并记录审批人，重复审批返回 ErrRequestState。
7. 合入只作用于可合入请求，未审批或已终态返回 ErrRequestState；合入前重新比对目标版本，目标已前进则请求置为已失效并返回 ErrRequestInvalidated，不写入任何内容，失效请求不占名额，可对同一分支重新发起。
8. 合入成功在同一提交点完成三件事：目标版本加一、分支改动并入新版本、基点前移并清空分支改动；返回合入前后版本与已消解冲突数。
9. 同一分支同一目标同一时刻只有一个非终态请求；进入已合入、已关闭或已失效后名额释放，关闭把非终态请求置为已关闭并记录原因。
10. 目标版本在合入提交后立即前进、冲突区间被目标后续提交删除、合并完成后同一分支继续提交，都不提供原地刷新，也不复用原请求。
11. 快照保存文档版本、分支基点、分支改动与冲突的逐项消解标记；恢复后锁定版本、基点与消解状态一致；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：发起、消解、审批、合入与关闭在同一临界区完成，同一分支的并发发起只能落下一份非终态请求；合入的版本比对与写入在同一提交点，比对失败不得留下任何版本或基点变化；导出不得看到半合入的版本，恢复要么全成要么全不成；单文档非终态请求数与单请求冲突数都是硬顶。

## 运行方式

```bash
go test ./...
```
