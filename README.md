# batch54-go-app-notify-08 / notify_unsubscribe_ledger

模块路径：`gsb/batch54-go-app-notify-08`
包名：`task`
实现文件：`notify_unsubscribe_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-08` 导入实现）

## 题面

季度合规审计翻出一批退订记录：有客户三个月前点了退订，客服系统显示已受理，营销邮件却仍按周发出；另一位客户先退掉整个类别，又补了一条全局退订，系统留下两条互相矛盾的开放请求；还有客户只重订促销类别，系统却把更早的全局退订一起恢复，第二天又收到本该停掉的告警。问题落在模块 gsb/batch54-go-app-notify-08 的 notify_unsubscribe_ledger.go，包名 task，类型 NotifyUnsubscribeLedger，负责退订范围合并、偏好快照与渠道传播待补。关键方法签名保持如下：

NewNotifyUnsubscribeLedger(cfg NotifyConfig) *NotifyUnsubscribeLedger
Config() NotifyConfig
SetNow(now time.Time)
SetPreference(userID, category, channel string, subscribed bool) error
Preferences(userID string) []PrefCell
SubmitUnsubscribe(userID string, scope Scope) (UnsubscribeRequest, error)
MergeScope(existing, incoming Scope) (Scope, error)
ApplyToPreference(requestID string) ([]PrefCell, error)
Propagate(requestID, channel string) (UnsubscribeRequest, error)
MarkPending(requestID, channel, reason string) (UnsubscribeRequest, error)
Resubscribe(userID, requestID string) (ResubscribeResult, error)
GetEffectiveScope(userID string) (EffectiveScope, error)
PendingPropagations(userID string) []PendingPropagation
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 写入偏好按用户、类别、渠道唯一定位，重复写入覆盖原值；查询按类别与渠道排序；空白用户返回 ErrInvalidUser，空白类别或渠道返回 ErrInvalidScope。
2. 提交退订校验范围：全局不带类别与渠道，类别必须带类别且不带渠道，渠道必须带渠道且不带类别；非法范围返回 ErrInvalidScope。
3. 同一用户同一范围同一时刻只有一个开放请求：完全相同范围重复提交返回原请求；已有更宽的全局请求时返回该全局请求，不新建。
4. 范围合并取最宽：全局高于类别，类别高于渠道；同级不同目标无法合并返回 ErrScopeConflict；全局请求建立后，先前的类别与渠道请求标记为已合并。
5. 退订生效写入偏好矩阵，并把被覆盖格子的原始值保存为本次快照；重复生效返回同一快照，不重复改写。
6. 渠道传播失败不回滚退订：退订仍为已生效，偏好矩阵保持未订阅，只把该渠道列为待补并记录原因；多个渠道部分成功时，未成功渠道不得丢失。
7. 传播成功把渠道记为已送达并从待补中移除；未生效的请求不允许传播或标记待补，返回 ErrNotEffective。
8. 重订只恢复本次退订覆盖的格子：按快照恢复，但其他仍生效的退订覆盖同一格子时保持未订阅，不能越过更早的全局退订。
9. 已撤销或已重订的请求再次重订返回 ErrRequestClosed，未知请求返回 ErrRequestNotFound，没有生效的请求不允许重订。
10. 生效范围只统计已生效请求：全局退订时只报全局，不再罗列类别与渠道；否则分别列出类别、渠道与开放请求标识。
11. 快照与恢复包含偏好矩阵、请求、已送达与待补渠道；重启后待补继续、已生效状态不回退；载荷损坏返回 ErrBadSnapshot 且不破坏现有矩阵。硬性约束：同一用户同一范围同一时刻只能有一个开放退订请求，范围合并必须取最宽；退订生效与偏好矩阵写入、快照保存必须原子，不能出现已生效但矩阵没改或快照丢格；渠道传播失败只记待补，不回滚退订、不修改偏好；重启后待补任务继续，退订状态与偏好矩阵不得回退。传播过程中用户重订与待补任务的先后由实现决定，但不得在重订后仍把旧退订传播出去；渠道只成功一半时待补按渠道保留，聚合粒度由实现决定，但不能漏掉未成功渠道。交付时请附一份偏好矩阵前后对照：逐格写明原始值、退订后值、重订后值，以及哪些格子仍被更早的退订压住。

## 运行方式

```bash
go test ./...
```
