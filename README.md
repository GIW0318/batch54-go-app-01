# batch54-go-app-notify-01 / notify_dispatch_planner

模块路径：`gsb/batch54-go-app-notify-01`
包名：`task`
实现文件：`notify_dispatch_planner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-01` 导入实现）

## 题面

季度接口评审上，通知网关的投递计划被退回：同一份计划在评审环境主渠道和备用渠道各发一次，接收人收到两条一样的短信；运营改了偏好，已确认计划仍按旧偏好选渠道，新计划又跳回旧版本；低优先级通知还占用只留给高优先级的安全通道，真正的告警排不进去。问题落在模块 gsb/batch54-go-app-notify-01 的 notify_dispatch_planner.go，包名 task，类型 NotifyDispatchPlanner，负责登记渠道、维护接收人偏好、规划并确认渠道链、派发与备用接管。关键方法签名保持如下：

NewNotifyDispatchPlanner(cfg NotifyConfig) *NotifyDispatchPlanner
Config() NotifyConfig
RegisterChannel(channel NotifyChannel) error
SetPreference(pref Preference) (Preference, error)
PreferenceFor(recipient string) (Preference, bool)
CreateIntent(intentID, recipient, priority string) (NotifyIntent, error)
Plan(intentID string) (DispatchPlan, error)
Confirm(planID string) (DispatchPlan, error)
Dispatch(planID string) (DispatchReceipt, error)
RecordDelivery(planID, channel, receiptID string) (DispatchPlan, error)
Failover(planID string, evidence FailoverEvidence) (DispatchReceipt, error)
MarkSuppressed(planID, reason string) (DispatchPlan, error)
GetPlan(planID string) (DispatchPlan, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记渠道校验名称与类别，空白名称返回 ErrInvalidChannel，类别只接受普通与高优先级专用，重复名称返回 ErrChannelExists，超限返回 ErrChannelLimit。
2. 设置偏好要求接收人非空（为空返回 ErrInvalidPreference）、版本严格递增、至少一个可用渠道，未知渠道返回 ErrUnknownChannel，版本不增返回 ErrPreferenceVersion；偏好只影响之后新规划的计划。
3. 创建意图校验标识与优先级，空白标识返回 ErrInvalidIntent，优先级只接受低、普通、高，接收人无偏好返回 ErrPreferenceNotFound；同一标识重复创建返回原意图并标记重复。
4. 规划读取接收人当时的偏好版本，筛掉停用与不可用渠道，再排主渠道与备用链；结果固定偏好版本，之后变更不改变已规划计划。
5. 低与普通优先级不得选择高优先级专用渠道，规划时跳过并在计划上标记降级；候选全部被跳过后返回 ErrNoEligibleChannel，而不是占用专用通道。
6. 确认把渠道链定格，之后主渠道、备用链与偏好版本不可改；未规划或已确认的计划再次确认返回 ErrStateConflict；抑制只作用于已规划或已确认计划，抑制后派发返回 ErrPlanSuppressed。
7. 派发只走主渠道，未确认计划返回 ErrStateConflict，重复派发返回 ErrAlreadyDispatched，主渠道不可用返回 ErrChannelUnavailable；派发写入一条主渠道回执。
8. 主渠道已有送达回执时不得启用备用渠道，接管请求返回 ErrPrimaryDelivered，且不产生第二条触达记录；回执按回执号去重，重复回执返回 ErrReceiptConflict。
9. 备用接管只在已派发、主渠道失败且无送达证据时发生，一次后计划进入已接管；再次接管返回 ErrFailoverExhausted，无可用备用返回 ErrNoBackupChannel。
10. 主渠道超时但实际已送达时，迟到回执与备用接管的对账以证据为准，已接管的计划不再重复派发备用渠道，也不重复记账。
11. 备用接管后主渠道迟到成功时，计划标记重复触达并保留两条回执，后续以首次送达为结算依据，不把计划改回已派发。
12. 同一接收人多个设备令牌部分失效时，计划只保留有效令牌并重排列表，令牌全失效时仍可按渠道链派发，但设备列表为空。硬性约束：同一通知同一接收人只有一个生效计划，规划与派发原子，确认后渠道链不可改；偏好版本在规划时定格，之后变更只影响新计划；备用渠道只在主渠道失败或超时且没有送达时接管一次，低优先级不能占用专用渠道；导出保存渠道、偏好、计划与回执，恢复后状态与渠道链不变，载荷损坏返回 ErrBadSnapshot。评审需要的材料是渠道链与回执清单、偏好版本定格记录、低优先级降级结论；备用接管与恢复用脚本复跑后一并附上。

## 运行方式

```bash
cd batch54-go-app-notify-01
go test ./...
```

只使用 Go 标准库，`go build ./...`、`go vet ./...`、`gofmt -l .` 均须干净。
