# batch54-go-app-collab-01 / collab_comment_thread

模块路径：`gsb/batch54-go-app-collab-01`
包名：`task`
实现文件：`collab_comment_thread.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-01` 导入实现）

## 题面

审计同事把评论区的问题画成一棵树：根评论下面挂着十二条回复，根评论被解决之后，新回复仍能加进来，线程状态和回复数对不上；另一位同事删掉根评论，整棵回复树一起消失，几条回复在审计日志里成了无主记录；还有一次重开只改了根评论，已经显示解决的回复依旧挂着解决标记。三处问题都在根与枝的关系上。问题落在模块 gsb/batch54-go-app-collab-01 的 collab_comment_thread.go，包名 task，类型 CollabCommentThread。关键方法签名保持如下：

NewCollabCommentThread(cfg ThreadConfig) *CollabCommentThread
Config() ThreadConfig
CreateThread(spec ThreadSpec) (Thread, error)
Reply(threadID, parentID, author, body string) (Comment, error)
Resolve(threadID, commentID string) (Thread, error)
Reopen(threadID, commentID string) (Thread, error)
Close(threadID string) (Thread, error)
DeleteRoot(threadID, rootID string, plan MigrationPlan) (DeleteResult, error)
MigrateReplies(threadID, rootID string, plan MigrationPlan) (MigrationResult, error)
GetThread(threadID string) (Thread, bool)
Comments(threadID string) []Comment
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建线程校验线程标识、文档标识与作者，空白返回 ErrInvalidThread，重复返回 ErrThreadExists，线程数到顶返回 ErrThreadLimit；根评论序号为一、深度为零，线程为开放、回复数为零、下一序号为二、版本为一。
2. 回复校验作者与正文，空白返回 ErrInvalidComment；父评论必须属于同一线程，否则返回 ErrCommentNotFound；回复序号在线程内单调递增，深度为父深度加一。
3. 回复数达到上限返回 ErrReplyLimit，深度超过上限返回 ErrDepthLimit，两者都不得改动原树与计数。
4. 线程已解决时回复返回 ErrThreadResolved，必须先重开；线程已关闭后到达的回复返回 ErrThreadClosed，计数与树保持关闭时的样子。
5. 解决只接受根评论，传入回复返回 ErrNotRoot，评论未知返回 ErrCommentNotFound；开放或已重开的线程解决后，根评论与整棵回复树一起进入已解决。
6. 重开只接受根评论与已解决线程，其他状态返回 ErrStateConflict，关闭线程返回 ErrThreadClosed；重开后整棵回复树回到开放语义，不再显示已解决。
7. 关闭只接受已解决或已重开的线程，开放线程关闭返回 ErrStateConflict；关闭后评论一并进入已关闭，重复关闭返回 ErrThreadClosed。
8. 删除根评论必须携带迁移计划，计划要写清新根与每条回复的新父节点；缺少新根或缺少任一回复的新父节点返回 ErrMigrationIncomplete，并列出未迁移回复。
9. 迁移计划里的新根必须是本线程的回复，目标父节点必须是本线程现存评论，且不能指向被删除的根；否则返回 ErrMigrationInvalid；让回复成为自身后代的计划返回 ErrMigrationCycle，失败时原树不变。
10. 删除根评论与回复迁移在同一提交点完成：删除后新根成为线程根、每条回复挂到计划指定的父节点，回复数不变、序号不重用、线程状态不变、版本加一。
11. MigrateReplies 执行同样的计划校验与改挂，但不删除原根；不同版本文档引用同一根评论时必须各自建立线程，线程不跨文档共享评论。
12. 快照保存线程状态、根评论、回复父子关系与序号；恢复后解决、重开与关闭状态保持一致，损坏载荷返回 ErrBadSnapshot 且不破坏现有线程。硬性约束：回复计数与状态变更、删除与迁移都必须原子完成，任何时刻不得出现无主回复；解决与重开沿整棵回复树传播，不能只改根评论；单线程回复数、深度与线程数都是硬上限，超限拒绝并保留原树。

## 运行方式

```bash
go test ./...
```
