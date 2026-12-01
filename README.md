# batch54-go-app-coord-03 / coord_document_section_lock

模块路径：`gsb/batch54-go-app-coord-03`
包名：`task`
实现文件：`coord_document_section_lock.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-coord-03` 导入实现）

## 题面

周四下午的协作服务值班记录里，两条告警前后脚跳出来：同一段产品需求文档，Alice 刚保存完，Bob 的整段内容又把它盖了回去；另一条是 Alice 明知自己还在写，锁却被系统收回，页面没有任何提示。把两人的保存时间对齐后发现，问题不在前端提示，而在锁的授予、续期和收回没有统一口径。问题落在模块 gsb/batch54-go-app-coord-03 的 coord_document_section_lock.go，包名 task，类型 CoordDocumentSectionLock，负责按文档段落授予编辑锁、续期、释放和强制收回。关键方法签名保持如下：

NewCoordDocumentSectionLock(cfg LockConfig) *CoordDocumentSectionLock
Config() LockConfig
SetNow(now time.Time)
Acquire(sectionID, holder, sessionID string) (LockGrant, error)
Heartbeat(sectionID, holder string, epoch int) (LockGrant, error)
Release(sectionID, holder string, epoch int) error
SaveSection(sectionID, holder string, epoch int, content string) (SaveResult, error)
BeginForcedRelease(sectionID, adminID string) (ReclaimNotice, error)
CompleteForcedRelease(sectionID, adminID string) (SectionEditLock, error)
LockState(sectionID string) (SectionEditLock, bool)
Locks() []SectionEditLock
Content(sectionID string) (SectionContent, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 申请锁校验段落与持锁会话：空白段落返回 ErrInvalidSection，空白持锁者或会话返回 ErrInvalidHolder；跟踪段落数到顶返回 ErrSectionLimit；新段落首次授予代际为一。
2. 同一段落同一时刻只允许一个有效锁：锁处于已授予或通知中时，其他会话申请返回 ErrLockHeld 且不改变持锁者与代际；锁过期后申请成功，代际在原值上加一。
3. 心跳只接受当前持锁者与当前代际：非持锁者返回 ErrNotHolder，旧代际返回 ErrStaleEpoch；到期后的心跳返回 ErrLockExpired 并把锁标记为已过期。
4. 保存必须携带持锁者与代际：代际不符返回 ErrStaleEpoch，释放、过期或收回后的保存返回 ErrLockReleased 或 ErrLockExpired；成功保存按段落累加版本并记录保存者。
5. 段落锁被新持锁者取得后，原持锁者用旧代际保存必须被拒，且拒绝要能定位当前持锁者；不得把旧内容写进段落，新持锁者的保存继续按自己的代际累加版本。
6. 释放只接受当前持锁者与当前代际，成功后锁回到空闲；重复释放返回 ErrLockReleased，失败不改变持锁者与到期时刻。
7. 管理员强制释放先进入通知中：锁保留原持锁者与代际，记录提交截止时刻；窗口内原持锁者仍可保存和主动释放，其他会话申请返回 ErrLockHeld。
8. 提交窗口未结束前完成强制释放返回 ErrGraceActive；窗口结束后才允许收回，收回时代际加一、清空持锁者，原持锁者的旧代际保存一律拒绝。
9. 空闲或已收回的段落再次申请时沿用历史代际并加一，代际只增不减；通知中重复发起强制释放返回 ErrStateConflict。
10. 锁表与段落内容按段落原子更新：授予、续期、保存与收回在同一临界区完成，并发申请同一段落只能有一个成功，同一代际并发保存只允许一个落盘。
11. 快照保存锁状态、持锁者、会话、代际、到期时刻、通知截止时刻与段落内容版本；恢复后状态与内容一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有锁表。
12. 持锁者在窗口内保存后失去连接时，本次保存仍按当时代际有效，释放确认不回溯已落盘内容；同一用户两个标签页按两个持锁会话处理，第二个标签页申请返回 ErrLockHeld。硬性约束：同一段落只允许一个有效锁，授予与代际推进必须原子；导出不得看到半更新的锁表，恢复要么全成要么全不成，重启后已过期或已收回的锁不得重新生效；跟踪段落数、租约时长与强制释放窗口都是硬上限。

## 运行方式

```bash
go test ./...
```
