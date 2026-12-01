# batch54-go-app-req-02 / req_fanout_budget_tree

模块路径：`gsb/batch54-go-app-req-02`
包名：`task`
实现文件：`req_fanout_budget_tree.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-02` 导入实现）

## 题面

月度容量复核时，一张按父子层级展开的调用配额表被摊在会议桌上：同一层的两个分支各自显示已用满额，父节点余额却成了负数；另一个请求的子调用失败后额度没有回账，后续分支全被误拒；最末一行写着封口之后仍挂上了新分支。问题落在模块 gsb/batch54-go-app-req-02 的 req_fanout_budget_tree.go，包名 task，类型 ReqFanoutBudgetTree，负责为一次入站请求维护可分割的调用配额树，管住预留、归还、结算与封口。关键方法签名保持如下：

NewReqFanoutBudgetTree(cfg BudgetConfig) *ReqFanoutBudgetTree
Config() BudgetConfig
CreateRoot(rootID string, budget int64) (CallBudgetNode, error)
AddChild(parentID, childID string) (CallBudgetNode, error)
Reserve(nodeID string, amount int64) (ReservationEpoch, error)
RetryReservation(nodeID string, epoch, extra int64) (ReservationEpoch, error)
SettleReservation(nodeID string, epoch, used int64) (ReservationEpoch, error)
ReturnReservation(nodeID string, epoch int64) (ReservationEpoch, error)
Seal(nodeID string) (SealReport, error)
SealTree() (SealReport, error)
Balance(nodeID string) (int64, error)
NodeState(nodeID string) (CallBudgetNode, bool)
Children(nodeID string) []string
Reservations(nodeID string) []ReservationEpoch
TreeState() string
NodeCount() int
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建根校验标识与额度：空白标识返回 ErrInvalidNodeID，额度非正返回 ErrInvalidAmount，重复建根返回 ErrNodeExists；根节点初始可预留，余额等于给定额度。
2. 挂子节点要求父节点存在且未封口；标识重复返回 ErrNodeExists，单节点子数、总节点数与深度触顶分别返回 ErrChildrenLimit、ErrNodeLimit、ErrDepthLimit。
3. 预留只能由子节点向父节点发起：根节点发起返回 ErrNoParent，金额非正返回 ErrInvalidAmount，超过单次上限返回 ErrReservationTooLarge；父余额不足返回 ErrInsufficientBudget，余额保持原值，不得出现负余额。
4. 预留成功后父余额与子额度在同一临界区内一减一增，代际从一单调递增且跨节点不复用；预留记录按代际顺序返回，节点随之从可预留进入已预留，向子节点分出额度后为执行中，全部结清为已结算。
5. 结算传入实际用量，用量必须在零与预留额度之间，否则返回 ErrInvalidAmount 且预留保持有效；未用部分回到父节点余额。
6. 归还等同按零用量结算；同一代际只能结算或归还一次，重复操作返回 ErrReservationSettled 且不重复加余额；代际不存在返回 ErrReservationNotFound。
7. 节点的子预留尚未结清时，结算或归还返回 ErrNodeBusy，避免把已经分出去的额度重复回账。
8. 封口从指定节点向下逐层生效并返回封住的节点数；对已封口节点再次封口返回 ErrNodeSealed；封口后拒绝新子节点，余额与子节点清单不变。
9. 封口沿子树生效，封口节点及其后代不再接受新增预留；已有预留仍可按代际结算或归还，归还只回账，不把节点或分支改回可预留。
10. 树状态随根节点封口与未结预留变化：无封口为活跃，根已封口但仍有未结预留为封口中，全部结清后才算已封口。
11. 导出保存节点、余额、封口状态、预留代际与已结算用量；恢复后已封口节点不得重新挂子节点，未结预留按原代际继续结算；载荷损坏返回 ErrBadSnapshot 且现有树不变。
12. 同一子调用带旧代际重试追加额度时，代际一致才并入原预留，代际已结算或不存在则拒绝，不新开一笔预留。硬性约束：父余额扣减、子额度增加与预留落账在同一临界区完成，同层并发预留的总额任何时刻不得超过父余额；封口、结算与归还不得交错；导出不得看到半更新的树，恢复要么全成要么全不成；节点数、子数、深度与单次预留额度都是硬上限。交付时把父子余额、代际与封口状态的对应关系整理成一页纸，附上并发预留与恢复后的复核记录。

## 运行方式

```bash
go test ./...
```
