# batch54-go-app-share-04 / share_publication_two_phase

模块路径：`gsb/batch54-go-app-share-04`
包名：`task`
实现文件：`share_publication_two_phase.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-04` 导入实现）

## 题面

客服转来一条检索工单：一份上周设为私有的方案文档，今天仍能在搜索框里被同事搜到，工程师按 ID 打开却是无权限；两条读路径给出了相反的答案。值班同学先比对了可见性记录与索引条目，发现前者写着私有，后者却还停在可搜索。继续翻记录，同一份文档两次点公开生成了两条索引条目；另一次撤回时索引删除报错，后台只留下一行没有下文的错误日志。问题落在模块 gsb/batch54-go-app-share-04 的 share_publication_two_phase.go，包名 task，类型 SharePublicationTwoPhase，负责公开申请、发布检查、索引前置写入、可见性提交与撤回补偿。关键方法签名保持如下：

NewSharePublicationTwoPhase(cfg PublishConfig) *SharePublicationTwoPhase
Config() PublishConfig
SetNow(now time.Time)
SetIndexFault(fail bool)
ApplyPublication(resourceID string) (Publication, error)
RunChecks(resourceID string, checks []CheckItem) (Publication, error)
WriteIndex(resourceID string) (IndexEntry, error)
ConfirmIndexSearchable(resourceID string) (IndexEntry, error)
CommitVisibility(resourceID string) (Publication, error)
Withdraw(resourceID string) (Publication, error)
ReadByID(resourceID string) (ReadResult, error)
SearchRead(resourceID string) (ReadResult, error)
IndexEntryOf(resourceID string) (IndexEntry, bool)
PublicationState(resourceID string) (Publication, bool)
CompensationTasks() []CompensationTask
RetryCompensation(taskID string) (CompensationTask, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 申请公开时资源标识为空白返回 ErrInvalidResource，新记录进入检查中并记录申请时刻；检查中重复申请返回 ErrStateConflict；已公开资源再次申请返回原记录，不新增索引条目。
2. 发布检查为空返回 ErrNoChecks，超过十项返回 ErrTooManyChecks；检查项连同结果一起留存，全部通过才算通过，任一项失败保持未通过。
3. 重新执行检查会整体替换上次结果，旧结果同时作废，只以最近一次为准；资源公开之后再改检查项不影响已公开状态，只在下次提交时使用。
4. 写索引要求检查已通过，否则返回 ErrChecksFailed；索引写入失败返回 ErrIndexWriteFailed，可见性保持检查中，两条读路径都不可见。
5. 索引条目写入后处于挂起态并带内容摘要与写入时刻，此时还不能被搜到；同一资源已有条目时再次写索引返回 ErrIndexExists，一个资源最多一条条目。
6. 确认索引可搜索把挂起推进到可搜索，重复确认返回同一条目；没有条目时确认返回 ErrIndexNotFound。
7. 提交可见性要求检查通过且索引可搜索，缺检查返回 ErrChecksFailed，索引仍挂起返回 ErrIndexNotSearchable；成功后状态为已公开并记录公开时刻。
8. 按 ID 读只看可见性，已公开才返回可见；搜索读同时要求可见性与索引可搜索，两条路径互不代替；未登记的资源两条路径都不可见且不报错。
9. 撤回只在已公开状态可用，其他状态返回 ErrStateConflict，未登记资源返回 ErrResourceNotFound；顺序固定为先提交私有，再移除索引。
10. 移除索引失败时可见性仍为私有，搜索立刻不可见，并留下一条待处理的补偿记录、在公开记录上写入补偿编号；补偿只重试删除索引，不恢复公开。
11. 导出保存可见性、索引条目、检查结果与补偿记录，恢复后已公开资源的搜索读仍可见；载荷损坏返回 ErrBadSnapshot，当前内容保持不变。硬性约束：提交可见性与索引确认在同一临界区完成，同一资源最多一条索引条目，公开与撤回的顺序不可颠倒；导出不得看到半公开状态，恢复要么全成要么全不成；每条资源的检查项数以十为硬上限。

## 运行方式

```bash
go test ./...
```
