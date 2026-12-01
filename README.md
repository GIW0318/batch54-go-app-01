# batch54-go-app-share-02

模块路径 `gsb/batch54-go-app-share-02`，包名 `task`，核心文件 `share_move_authz_txn.go`，类型 `ShareMoveAuthzTxn`。

## 题面

<!-- prompt:start -->
季度权限审计报告里有一条很难解释的记录：市场部把一个项目文件夹拖进了自己的子目录，界面提示成功，半小时后这个分支的成员开始能看到本不该看到的合同；同一次批量调整里，另一个节点被移进自己的子树，系统既不报错也没有回滚，事后没人说得清当时是拒绝还是执行了一半。审计只留下一条结论：这次调整没有留下可复算的记录。问题落在模块 gsb/batch54-go-app-share-02 的 share_move_authz_txn.go，包名 task，类型 ShareMoveAuthzTxn，负责把资源移动做成一次授权重算事务。关键方法签名如下：

NewShareMoveAuthzTxn(cfg ShareConfig) *ShareMoveAuthzTxn
Config() ShareConfig
AddResource(resourceID, parentID string) (ResourceNode, error)
Node(resourceID string) (ResourceNode, bool)
GrantManager(resourceID, principalID string) error
SubmitMove(resourceID, toParentID, moverID string) (MoveRequest, error)
PrecheckCycle(txnID string) (PrecheckResult, error)
PrecheckAuthority(txnID string) (PrecheckResult, error)
Preflight(txnID string) (PrecheckResult, error)
ExecuteMove(txnID string) (MoveResult, error)
SubmitBatch(specs []MoveSpec, moverID string) (BatchResult, error)
EffectiveGrants(resourceID, principalID string) (bool, error)
ChainDigest(resourceID string) (string, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记资源校验标识、父资源、节点数与树深：空标识、重复、父资源不存在、超节点数、超深度分别返回 ErrInvalidResource、ErrResourceExists、ErrResourceNotFound、ErrResourceLimit、ErrDepthLimit。
2. 授权只登记在某一个资源上，生效时沿父链继承；管理权判定要看整条父链，而不是只查目标节点自身；授权只加不减，撤销走单独入口，不在移动里顺带处理。
3. 提交移动只登记事务，校验资源存在、目标父资源存在、移动者非空、资源不是根、目标不等于原父；分别返回 ErrResourceNotFound、ErrInvalidMover、ErrMoveRoot、ErrInvalidMove；事务标识由服务分配，提交后可反复查询阶段。
4. 成环预检判断目标父节点是否落在被移动子树内（含资源自身），命中返回 CycleOK 为假并给出原因，事务进入 rejected；预检失败只改事务阶段，不改任何资源的父节点。
5. 越权预检判断移动者对目标父节点是否有管理权，没有则 AuthorityOK 为假；预检结果只记录判定，不写缓存，失败不改变树结构。
6. 预检合并在一次调用里跑完两项判定，任一失败返回 ErrWouldCycle 或 ErrNoAuthority，不得留下已切换的父链；两项都过才把事务推进到 prechecked；两项结果都要留在事务上，便于事后审计。
7. 执行前必须已预检，否则返回 ErrPrecheckRequired；执行原子切换父节点、刷新受影响子树的深度与父链摘要，事务进入 completed，重复执行返回 ErrTxnCompleted；切换与重算要么都成功，要么都不发生。
8. 受影响子树按标识升序返回，摘要按新父链计算；父链摘要变化即视为权限缓存未命中；摘要相同的缓存条目视为仍然有效，只有摘要变化才重算。
9. 批量移动包在一个事务里，任一项成环或越权整批不生效并返回 ErrBatchRejected，不得留下半棵新树；批量条数超上限返回 ErrBatchLimit；成功时按提交顺序逐项生效，失败时一项都不生效。
10. 有效权限查询返回某主体对某资源是否有管理权，按当前父链即时计算，不接受过期结果。
11. 导出与恢复保留资源树、授权与事务阶段，恢复后事务可继续查询，损坏数据返回 ErrBadSnapshot。硬约束：提交前完成成环与越权两项预检，任一失败整单拒绝且树不变；移动者必须对目标父节点有管理权，权限不能靠移动获得；父链切换与子树缓存重算在同一事务，读侧只看到旧树或新树；批量全有或全无，单次最多一千个节点、树深三十二层。
<!-- prompt:end -->

## 运行方式

在包目录执行：

```
go test ./...
```

模块声明见 `go.mod`，测试位于 `tests/test_share_move_authz_txn_test.go`。
