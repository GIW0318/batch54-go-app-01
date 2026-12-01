# batch54-go-app-file-04

- 模块路径：`gsb/batch54-go-app-file-04`
- 源文件：`file_version_retirement.go`
- 包名：`task`
- 类型：`FileVersionRetirement`

## 题面

法务部发来下架通报的当天，内容库的回执里写着两行互相矛盾的话：旧版本已经在系统里退役，后台却仍显示有七个人在下载同一份文件；另一份高敏感材料的退役指令下达十分钟后，新会话还在源源不断地打开。值班同学把时间线摊开，从退役受理、会话裁决、宽限到期到残留清单，每一步都能找到对不上的字节。问题落在模块 gsb/batch54-go-app-file-04 的 file_version_retirement.go，包名 task，类型 FileVersionRetirement，负责登记版本退役、裁决在途下载会话、登记残留副本并跟踪通知结果。关键方法签名保持如下：

NewFileVersionRetirement(cfg RetirementConfig) *FileVersionRetirement
Config() RetirementConfig
SetNow(now time.Time)
RegisterVersion(versionID string) (VersionRecord, error)
RetireVersion(versionID, sensitivity string) (RetirementCase, error)
OpenSession(versionID, recipientID string) (DownloadSession, error)
ReportProgress(sessionID string, bytes int64) (DownloadSession, error)
CompleteSession(sessionID string) (DownloadSession, error)
CutSession(sessionID, reason string) (DownloadSession, error)
SweepExpired(now time.Time) (int, error)
RetirementState(versionID string) (RetirementCase, bool)
Sessions(versionID string) []DownloadSession
RegisterResidual(sessionID string) (ResidualCopy, error)
MarkNotified(residualID string) (ResidualCopy, error)
MarkAcknowledged(residualID string) (ResidualCopy, error)
Residuals(versionID string) []ResidualCopy
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记版本校验标识，空白返回 ErrInvalidVersionID，重复登记返回 ErrVersionExists；新版本处于活跃状态并记录登记时刻。
2. 退役校验版本与敏感级别，未知版本返回 ErrVersionNotFound，非法级别返回 ErrInvalidSensitivity；高敏感版本立即进入已退役并切断全部在途会话，普通版本进入退役中并记录宽限截止时刻。
3. 退役受理之后立即拒绝新会话，退役中与已退役版本一律返回 ErrVersionRetired；只有活跃版本能打开会话，空白接收方返回 ErrInvalidRecipientID。
4. 进度上报只作用于开放会话，负数返回 ErrInvalidProgress，小于上次已传字节返回 ErrProgressRegression；会话关闭后上报返回 ErrSessionClosed，迟到字节不得把已切断会话改回已完成。
5. 完成会话只作用于开放会话，成功后记录完成时刻、已传字节与非部分完成标记；重复完成、完成后切断都返回 ErrSessionClosed。
6. 切断会话记录切断原因与当时字节，标记为部分完成；切断后再上报、再完成都返回 ErrSessionClosed，终局只能落一个。
7. 宽限到期清理把退役中版本推进到已退役，并把仍未完成的会话统一转为切断，返回切断条数；到期后完成请求返回 ErrSessionClosed。
8. 残留副本只从已完成会话登记，未完成会话返回 ErrSessionNotCompleted；已完成的会话在退役之后补登记也予受理，同一会话重复登记返回同一副本。
9. 副本清单只增不改，通知状态与副本事实分离：标记通知只改状态与通知时刻，不改接收方与字节；未通知先确认返回 ErrResidualState。
10. 同一接收方重复下载同一版本时，残留清单按会话分别登记，不按接收方合并；导出与恢复后每条会话的副本记录仍然独立。
11. 退役不可撤销，重复退役返回首次结论，不得重置截止时刻或再次切断会话；已退役版本不得回到活跃状态。
12. 导出保存版本、退役结论、会话终局与残留副本；恢复后活跃会话仍为开放、终局会话不复活、通知状态保持，载荷损坏返回 ErrBadSnapshot 且不破坏现有记录。硬性约束：退役裁决、会话完成、切断与到期清理在同一临界区完成，一个会话只能落到一个终局，完成与切断并发时只有一方生效；导出不得看到半更新的会话表，恢复要么全成要么全不成；单版本会话数与宽限时长都是硬上限。交付前把退役受理到残留通知的时间线按事实排一遍。宽限最后一刻的完成、老旧已完成下载的补登记，各写一句判断依据。

## 运行方式

在本目录执行：

```bash
go test ./...
```
