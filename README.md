# batch54-go-app-notify-10

模块路径：gsb/batch54-go-app-notify-10
包名：task
源文件：notify_campaign_audience.go
测试文件：tests/test_notify_campaign_audience_test.go
核心类型：NotifyCampaignAudience

## 题面

次日清晨，增长运营把两个活动并排放进运行手册复盘：A 活动冻结受众后，新注册用户仍收到昨天的通知；B 活动与 A 有三百人重叠，当天各收两条，额度按两份扣；暂停 A 后恢复，已收到的人又收一遍；取消 C 活动时，已发通知被一并撤回，重开后墓碑用户却再次收到。四条记录指向受众、额度与墓碑。问题落在模块 gsb/batch54-go-app-notify-10 的 notify_campaign_audience.go，包名 task，类型 NotifyCampaignAudience。关键方法签名保持如下：

NewNotifyCampaignAudience(cfg NotifyConfig) *NotifyCampaignAudience
Config() NotifyConfig
SetNow(now time.Time)
CreateCampaign(campaignID string, audience []string) (Campaign, error)
FreezeAudience(campaignID string) (Campaign, error)
DedupeAcrossCampaigns(campaignID string) (DedupeReport, error)
Start(campaignID string) (Campaign, error)
SendBatch(campaignID, batchID string) (BatchDispatch, error)
CompleteBatch(campaignID, batchID string, delivered int) (Campaign, error)
Pause(campaignID string) (Campaign, error)
Resume(campaignID string) (Campaign, error)
Cancel(campaignID string) (Campaign, error)
Reopen(campaignID string) (Campaign, error)
AddAudienceMember(campaignID, userID string) error
CampaignState(campaignID string) (Campaign, bool)
DailyUsage(day string) (QuotaUsage, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建活动校验标识与受众，空白标识返回 ErrInvalidCampaignID，重复返回 ErrCampaignExists，空成员返回 ErrInvalidAudience；受众按稳定身份去重排序，活动进入草稿，活动数到顶返回 ErrCampaignLimit。
2. 跨活动去重只作用于草稿，找出同日其他活动已覆盖成员写入排除集，返回被排除与剩余两份名单；被排除成员不占本活动额度，其他活动的受众与已发集合都算覆盖。
3. 冻结受众把剩余成员固化为有序集合，之后新增成员返回 ErrAudienceFrozen；冻结与启动可同步完成，启动后不再接受增量。
4. 启动只作用于草稿或已冻结受众，草稿启动先冻结再进入发送中；重复启动、已暂停或已取消返回 ErrCampaignState，一个活动同时只有一个实例。
5. 发送批次按受众顺序取未发送、未进墓碑、当日未被其他活动覆盖成员，单批不超上限并记录派发时刻；同时只允许一个批次在途，另一批次返回 ErrBatchInFlight，重复批次标识返回 ErrBatchExists。
6. 同一用户同一天跨活动只占一次额度；发送前按当日共享额度预占，余额不足返回 ErrQuotaExhausted，活动保持发送中并置等待标记，不发半批也不预占。
7. 批次回执把实际送达成员写入已发集合，未送达部分释放预占；全部成员发送完毕且无在途批次时活动自动完成，不重复生成批次。
8. 暂停只停未发批次：有在途批次时活动保持发送中并标记暂停中，新批次返回 ErrCampaignPausing；在途回执后进入已暂停，无在途时暂停立即生效。
9. 恢复只作用于暂停活动，从已发集合之后继续，已发成员不重发；不改变受众、墓碑与当日额度占用。
10. 取消把未发成员写入墓碑，已发通知保留且不回滚；在途批次作废并释放，取消后发送返回 ErrCampaignState。
11. 重开只作用于取消活动，回到受众已冻结，保留墓碑与已发集合；重开后启动按两者对账，墓碑成员不再发送，无可发成员返回 ErrNoRecipients，已发成员不因重开再次收到。
12. 快照保存活动、受众、已发集合、墓碑、在途批次与当日额度；恢复后各集合与额度一致，载荷损坏返回 ErrBadSnapshot 且现有活动不变。两路同时启动只能一个成功，另一个看到已启动状态。硬性约束：创建、冻结、启动、暂停、取消与批次写入在同一临界区完成，冻结与启动原子；导出不得看到半更新集合，恢复要么全成要么全不成；单日额度、单批上限与活动数都是硬上限，额度不足只能等待，不能超发；已发通知不回滚，墓碑成员不得再次发送。交付时附一张受众对账表：活动、冻结人数、排除人数、已发人数、墓碑人数四列须能对上；再写清恢复后为何不会重发已发成员。

## 运行方式

在本题目录下执行：

```bash
cd /mnt/d/CC-领域专项/工作区/batch54-go-app/batch54-go-app-notify-10
go test ./... -count=1
```

go build ./... 与 go vet ./... 可用于检查编译与静态问题。
