# batch54-go-app-collab-04 / collab_review_panel

模块路径：`gsb/batch54-go-app-collab-04`
包名：`task`
实现文件：`collab_review_panel.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-04` 导入实现）

## 题面

内容审核的合议功能灰度一周后被叫停：一名审核员先后投了维持和改判，门槛却按两票算，直接形成终局；合议开着的四十分钟里，运营还能提交新的下架动作，事后追责时已经下发的处置又被要求撤回；另一场合议只有一票就点了结案，系统照样执行。三件事都指向轮次与执行开关没有对齐。问题落在模块 gsb/batch54-go-app-collab-04 的 collab_review_panel.go，包名 task，类型 CollabReviewPanel。关键方法签名保持如下：

NewCollabReviewPanel(cfg PanelConfig) *CollabReviewPanel
Config() PanelConfig
SetNow(now time.Time)
OpenPanel(itemID, panelID string, members []string) (ReviewPanel, error)
CastVote(panelID, memberID, verdict string) (ReviewPanel, error)
ChangeVote(panelID, memberID, verdict string) (ReviewPanel, error)
Tally(panelID string) (PanelTally, error)
Conclude(panelID string) (ReviewPanel, error)
FreezeEnforcement(itemID string, frozen bool) (EnforcementState, error)
SubmitAction(itemID, actionID, kind string) (EnforcementAction, error)
GetPanel(panelID string) (ReviewPanel, bool)
ActivePanel(itemID string) (ReviewPanel, bool)
Enforcements(itemID string) (EnforcementState, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开轮校验内容、合议号与成员：空内容 ErrInvalidItemID、空合议号 ErrInvalidPanelID、成员不足下限或重复 ErrInvalidMembers；同号重复开轮 ErrPanelExists，同一内容已有进行中轮次 ErrPanelActive；新轮次按内容累计轮号，状态为合议中。
2. 开轮与执行冻结原子发生：该内容立即拒绝新的处置动作并返回 ErrEnforcementFrozen，已经下发的动作保留原状态不回收，读取已下发清单仍可见；被冻结拒绝的动作不进入清单。
3. 投票只接受本轮成员，非成员 ErrNotPanelMember，非法票型 ErrInvalidVerdict；同一成员同一轮第一次投票计一票，重复投返回 ErrAlreadyVoted。
4. 改票只覆盖该成员的原票，不增加票数，也不新增成员记录；未投过票返回 ErrNoVote；改票与首次投票一样校验成员与票型。
5. 计票按成员去重，给出维持、改判、发回三类票数与总票数、门槛和是否达标；重复改票不改变总票数。
6. 结案只在票型达到门槛时成立：未达门槛返回 ErrThresholdNotMet，轮次保持合议中且执行继续冻结，不得提前执行也不得进入下一轮；达标后形成终局、记录终局票型与结案时刻。
7. 结案后解冻该内容的执行开关，此后新处置动作可以提交并记为已下发；终局只形成一次，重复结案返回 ErrPanelClosed。
8. 已结案的轮次拒绝投票与改票，均返回 ErrPanelClosed；结案前已投的票与改票历史按成员保留最后票。
9. 手动冻结与开轮冻结共用同一开关：冻结只拦新动作，解冻后动作可继续提交；重复提交同一动作号返回 ErrActionExists，被冻结拒绝的动作不落库。
10. 内容已有进行中轮次时不允许另开一轮；终局形成后可对同一内容开新一轮，轮号按历史轮次递增，成员可重新指定，上一轮终局与票型保留可查。
11. 快照保存轮次、成员、票、终局与执行冻结状态及已下发动作；恢复后合议中轮次仍冻结、票数不变、可继续投票与结案；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：开轮与冻结、结案与解冻必须原子完成，同一内容同一时刻只有一个进行中轮次；同一成员同一轮只计一票，改票只替换不累加；冻结只阻止新处置，不回收已下发动作；终局未达门槛不得执行；快照恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
