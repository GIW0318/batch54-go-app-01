# batch54-go-app-notify-09 / notify_template_rollout

模块路径：`gsb/batch54-go-app-notify-09`

包名：`task`

实现文件：`notify_template_rollout.go`

用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-09` 导入实现）

## 题面

运营在发布单上给同一份通知模板勾了邮件、短信、站内信三个渠道。邮件变体缺了主题变量却显示已启用；下午回滚后，客服发现历史通知重新打开时换成了新文案；灰度期间同一渠道的两个变体还各给一半用户发了不同内容。问题落在模块 gsb/batch54-go-app-notify-09 的 notify_template_rollout.go，包名 task，类型 NotifyTemplateRollout，负责渠道变体契约、流量指针与通知快照。关键方法签名保持如下：

NewNotifyTemplateRollout(cfg RolloutConfig) *NotifyTemplateRollout
Config() RolloutConfig
SetChannelContract(channel string, required map[string]string) (ChannelContract, error)
ChannelContract(channel string) (ChannelContract, bool)
DraftVariant(spec VariantSpec) (Variant, error)
ValidateContract(templateID, channel, variantID string) (ContractReport, error)
EnableCanary(templateID, channel, variantID string, percent int) (Variant, error)
Promote(templateID, channel, variantID string) (Variant, error)
Rollback(templateID, channel string) (Variant, error)
Retire(templateID, channel, variantID string) error
RenderPreview(templateID, channel, variantID string, vars map[string]any) (RenderResult, error)
Send(req SendRequest) (NotificationRecord, error)
Resend(notificationID string) (NotificationRecord, error)
Variant(templateID, channel, variantID string) (Variant, bool)
RolloutState(templateID, channel string) (ChannelRollout, bool)
Notification(notificationID string) (NotificationRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记渠道契约要求渠道名非空白、必填变量非空，变量类型只能是字符串、数字或布尔；空白渠道返回 ErrInvalidChannel，同一渠道重复登记以后一次为准，类型不合法返回 ErrInvalidContract。
2. 建立渠道变体要求模板、渠道、变体标识、正文非空白，渠道契约已登记且变量类型合法；渠道未登记返回 ErrUnknownChannel，标识或正文空白返回 ErrInvalidVariant，变量类型不合法返回 ErrInvalidContract；同一模板同一渠道同一变体重复建立返回 ErrVariantExists，变体总数超过上限返回 ErrVariantLimit，新变体处于草稿态。
3. 契约校验比对渠道必填变量与变体声明：缺变量写入缺失清单，类型不一致写入不符清单，任一非空返回 ErrContractInvalid 并保持草稿；全部满足才转为已校验。
4. 启用灰度只接受已校验变体，比例必须在一到九十九之间，否则返回 ErrInvalidPercent；变体未校验返回 ErrStateConflict，同一渠道同一时刻只保留一个灰度指针，重复启用另一个变体返回 ErrStateConflict。
5. 发送按请求携带的流量桶选择变体：桶值小于灰度比例走灰度变体，否则走当前全量变体；没有可服务的全量变体且桶值落在灰度之外时返回 ErrNoActiveVariant，桶值非法返回 ErrInvalidBucket。
6. 转全量只接受灰度中的变体，成功后该变体成为全量、原全量转为已停用并记为回滚目标；对非灰度变体转全量返回 ErrStateConflict。
7. 回滚把后续流量切回上一个全量变体，当前全量转为已停用；回滚只改流量指针，不重写已发送通知；没有回滚目标返回 ErrNoRollbackTarget。
8. 停用只作用于草稿、已校验或灰度变体，停用灰度变体同时清空灰度指针；已全量或已停用的变体再次停用返回 ErrStateConflict。
9. 预览按变体声明校验调用方变量：缺变量返回 ErrMissingVariable 并列出缺失项，类型不符返回 ErrVariableType，通过才渲染；预览只读，不改变变体状态与流量指针。
10. 发送把变体号、正文、变量值与渲染结果写入通知快照，变量缺失或类型不符时整条拒绝且不产生记录；同一渠道同一时刻只按一个指针选变体，不允许一次发送命中两个变体。
11. 历史通知重发只读发送时快照，不按当前变体重新渲染；同一模板不同渠道的变体各自独立启用与回滚；灰度比例调整只影响之后的指针读取。
12. 快照保存渠道契约、变体状态、流量指针、回滚目标与通知快照；恢复后保持一致，载荷损坏返回 ErrBadSnapshot 且保留现有内容；硬性约束是同一渠道只有一份全量指针、启用与指针切换原子、发送记录必须绑定快照，变体总数是硬上限。

## 运行方式

```bash
go test ./...
```
