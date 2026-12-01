# batch54-go-app-collab-07 / collab_board_orderer

模块路径：`gsb/batch54-go-app-collab-07`
包名：`task`
实现文件：`collab_board_orderer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-07` 导入实现）

## 题面

迭代复盘的时间线上，同一张卡在十分钟里被三次拖动：第一次从待办拖进进行中，第二次又被另一个同事从待办拖进待审，列里出现了两条同名列位次；第三次拖到完成列，进行中明明只剩一个空位却拒绝了。问题落在模块 gsb/batch54-go-app-collab-07 的 collab_board_orderer.go，包名 task，类型 CollabBoardOrderer，负责看板列的稀疏位次、在制品上限与重排。关键方法签名保持如下：

NewCollabBoardOrderer(cfg BoardConfig) *CollabBoardOrderer
Config() BoardConfig
SetNow(now time.Time)
CreateCard(spec CardSpec) (Card, error)
MoveCard(cardID, fromColumn, toColumn, beforeCardID string) (Card, error)
Reorder(column string, cardIDs []string) (Column, error)
SetWipLimit(column string, limit int) (Column, error)
Rebalance(column string) (Column, error)
GetColumn(column string) (Column, error)
ListCards(column string) ([]Card, error)
CardState(cardID string) (Card, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建卡校验标识与列名，空白返 ErrInvalidCardID，未知列返 ErrUnknownColumn，重复返 ErrCardExists；卡进入目标列尾部，位次为尾部位次加固定间隔。
2. 列在制品上限只统计非完成列，达到上限时建卡或移入返 ErrWIPLimit；完成列不限在制品；达到上限的列仍然允许卡片移出。
3. 移动必须带期望源列，卡已不在源列返 ErrCardMoved；移动与目标列上限校验在同一临界区完成，卡不会同时出现在两列。
4. 位次是稀疏序号，插入取相邻两卡位次的中点；插到列首取首卡位次的一半；相邻位次没有整数间隙时先整列重排再插入，中点没有整数间隙时不得落到相邻位次，必须触发整列重排。
5. 重排保持列内相对顺序，位次从固定间隔重新分配且唯一，重排代数加一；重排只改位次不改卡片状态。
6. 整列重排可由外部显式触发，返回重排后的列；同一列连续重排时代数单调递增；重排只作用于目标列，不移动卡片所属列。
7. 重排列表要求与本列当前卡片集合完全一致，缺卡、多卡、重复或未知卡返 ErrReorderMismatch，且不改变任何位次。
8. 下调在制品上限不删除已有卡片，只把列标记为超限；超限列拒绝新卡进入，已有卡可以移出。
9. 完成列不计在制品，但重开必须回到待审列，直接移回进行中返 ErrReopenPath；回到待审仍受待审列上限约束。
10. 并发移动同一张卡时只有一个成功，另一个返 ErrCardMoved；任何列内不得出现重复位次，卡片总数守恒。
11. 导出包含各列卡片、位次、在制品上限与重排代数；恢复后顺序、位次与代数一致，损坏载荷返 ErrBadSnapshot。
12. 调高上限或卡片移出后，列的超限标记按当前数量重新计算；上限为零表示不限，完成列始终不标记超限。硬性约束：卡片同一时刻只在一列，移动与目标列上限校验原子；位次在事务内取相邻间隙，间隙耗尽触发整列重排，重排保持相对顺序且位次唯一；位次只需列内唯一，卡片移出后原位次作废，不回收给新卡；并发移动同一张卡只能有一个成功，源列与目标列的更新不得交错；导出不得看到半更新的列，恢复后位次与重排代数不得回落到初始值。验收时重点看两件事：同一列内没有重复位次，并发拖动同一张卡只有一次成功。

## 运行方式

```bash
go test ./...
```
