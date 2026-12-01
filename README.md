# batch54-go-app-share-10

模块路径：gsb/batch54-go-app-share-10
包名：task
源文件：share_grant_propagation.go
测试文件：tests/test_share_grant_propagation_test.go
核心类型：ShareGrantPropagation

## 题面

协作文档服务事故复盘会开一半，运营把两份文档并排投影：左边是编辑者被降为只读后，旧会话仍保存成功，把同事刚改的正文整段覆盖；右边是另一位协作者的升级申请还没确认，系统就按新级别放行写入；同一场事故里，管理员自降为查看后，页面仍留着管理入口。三处现象都落在权限视图与服务端当前级别的判定上。问题落在模块 gsb/batch54-go-app-share-10 的 share_grant_propagation.go，包名 task，类型 ShareGrantPropagation。关键方法签名保持如下：

NewShareGrantPropagation(cfg ShareConfig) *ShareGrantPropagation
Config() ShareConfig
SetNow(now time.Time)
AddCollaborator(resourceID, collaboratorID, level string) (GrantView, error)
SetLevel(resourceID, collaboratorID, level, actorID string) (GrantView, error)
Downgrade(resourceID, collaboratorID, level, actorID string) (GrantView, error)
RequestUpgrade(resourceID, collaboratorID, level, actorID string) (GrantChange, error)
ConfirmUpgrade(changeID string) (GrantChange, error)
RejectUpgrade(changeID string) (GrantChange, error)
ValidateWrite(resourceID, collaboratorID, sessionID string, body string) (WriteDecision, error)
PendingUpgrades(resourceID string) []GrantChange
GrantFor(resourceID, collaboratorID string) (GrantView, bool)
SetResourceBody(resourceID, body string) error
ResourceBody(resourceID string) (string, error)
ConflictCopies(resourceID string) []ConflictCopy
Changes(resourceID string) []GrantChange
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 添加协作者校验资源、主体与级别，空白返回 ErrInvalidCollaborator，未知级别返回 ErrInvalidLevel，重复添加返回 ErrCollaboratorExists，未知资源或主体返回 ErrCollaboratorNotFound；视图版本从一始，刷新状态一致；单资源协作者到顶返回 ErrCollaboratorLimit。
2. 设置级别以服务端级别为基准：更低级别立即生效，视图版本加一并标记待刷新，同时生成一条已生效降级单，记录原级别、目标级别与发起人。管理员自降为查看同样立即生效，管理入口随级别消失，不保留隐藏入口。
3. 更高级别不由该动作直接生效，返回 ErrConfirmationRequired，当前级别与视图版本不变；升级必须走申请与确认两步。
4. 显式降级只接受更低级别，同级返回 ErrLevelUnchanged，更高返回 ErrNotDowngrade；级别未变不生成变更单。
5. 发起升级要求目标更高，同级返回 ErrLevelUnchanged；变更单进入待确认，记录发起人、原级别与目标；同一协作者最多一条待确认，超出返回 ErrPendingUpgradeExists。
6. 确认只作用于待确认单，确认后级别改为目标、视图版本加一，变更单记为已生效并记录时刻；重复确认返回 ErrChangeState。
7. 拒绝把单记为已拒绝并记录拒绝时刻，级别不变；已拒绝或已生效的变更单不能再确认。
8. 写入判定只读服务端级别，不信任会话缓存：编辑或管理级别放行；查看与评论拒绝，结果带上当前级别原因。
9. 被拒绝的写入不修改正文，按会话标识存为冲突副本并返回标识；同一会话同一内容重试不重复生成副本，副本按会话与提交时刻可追溯。
10. 降级只影响被变更的协作者，同资源其他协作者级别、视图版本与写入能力不变；降级后旧会话的写入同样按服务端级别拒绝。
11. 确认时若服务端级别已不等于变更单记录原级别，变更单记为拒绝并返回 ErrChangeStale，不把过期升级覆盖到新级别。
12. 快照保存正文、视图、变更单与副本；恢复后级别、版本、待确认单与副本一致，载荷损坏返回 ErrBadSnapshot 且现有内容不变。两路同时确认同一变更单只能一路成功，另一路返回状态冲突。硬性约束：级别判定、变更单写入、正文与副本必须原子，降级在一次提交内同时影响后续写入判定；导出不得看到已降级但视图未更新的中间态，恢复要么全成要么全不成；单资源协作者五百、单主体待确认升级一条，超限必须拒绝；视图刷新失败以服务端级别为准，不得回退旧缓存。交付时把两名协作者会话对比：一人降级后旧会话被拒且正文未变，另一人同资源写入仍成功；再列变更单流水，说明哪条升级待确认、哪条降级已生效。

## 运行方式

在本题目录下执行：

```bash
cd /mnt/d/CC-领域专项/工作区/batch54-go-app/batch54-go-app-share-10
go test ./... -count=1
```

go build ./... 与 go vet ./... 可用于检查编译与静态问题。
