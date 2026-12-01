# batch54-go-app-share-09 / share_revocation_lineage

模块路径：`gsb/batch54-go-app-share-09`

包名：`task`

实现文件：`share_revocation_lineage.go`

用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-09` 导入实现）

## 题面

安全事件复盘会按时间线回放：十四点零二分误点撤销分享，十四点零三分根分享已封，十四点零五分外部仍能用十分钟前发出的下载地址打开文件，十四点二十分复查发现预览会话还在，撤销状态却显示完成；更糟的是一次重复点击把撤销时间线又推了一遍。问题落在模块 gsb/batch54-go-app-share-09 的 share_revocation_lineage.go，包名 task，类型 ShareRevocationLineage，负责以分享为根维护派生血缘、封根、逐层收回与收敛判定。关键方法签名保持如下：

NewShareRevocationLineage(cfg LineageConfig) *ShareRevocationLineage
Config() LineageConfig
Advance(elapsed time.Duration) error
RegisterRoot(rootID string) (DerivationNode, error)
Derive(rootID, parentID, credentialID, kind string, revocable bool, lifetime time.Duration) (DerivationNode, error)
Lineage(rootID string) []DerivationNode
LineageState(rootID string) (LineageReport, bool)
Credential(credentialID string) (DerivationNode, bool)
SealRoot(rootID string) (DerivationNode, error)
RevokeLayer(rootID string) (LayerRevocation, error)
Revoke(rootID string) (LineageReport, error)
CheckConvergence(rootID string) (LineageReport, error)
Unclosed(rootID string) []DerivationNode
DeleteCredential(credentialID string) error
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记分享根要求标识非空白，空白标识返回 ErrInvalidRoot，重复登记返回 ErrRootExists；根节点处于生效态、层级为零，作为整棵血缘的封根与撤销对象。
2. 登记派生要求根已存在且处于生效态，父节点必须属于同一血缘，凭据标识唯一，类型只能是下载地址、预览会话、子分享或短期令牌；根不存在返回 ErrRootNotFound，凭据标识空白返回 ErrInvalidCredential，类型不合法返回 ErrInvalidKind，父节点不存在返回 ErrParentNotFound，重复凭据返回 ErrCredentialExists。
3. 派生层级按父节点加一，超过配置的五层上限返回 ErrDepthLimit；单分享凭据数超过一万返回 ErrCredentialLimit；封根后新建派生一律返回 ErrRootSealed。
4. 下载地址、预览会话、子分享可主动失效；短期令牌不可主动失效，登记时必须给出正寿命，节点记录绝对收敛时刻，寿命为零或为负返回 ErrInvalidLifetime。
5. 血缘查询包含根节点，按层级从近到远、同层按凭据号升序返回；凭据查询返回完整节点副本。
6. 封根只作用于生效中的根，成功后根转为已封根；封根必须先于任何派生收回，根不存在返回 ErrRootNotFound，重复封根返回 ErrStateConflict，已撤销的根不可再封。
7. 逐层收回只接受已封根，先处理当前最浅的一层全部可收回凭据，同一层并行处理；可主动失效的转已收回，不可主动失效的转待收敛；该层没有待处理凭据返回 ErrLayerNotReady，待收敛节点不阻塞更深的层。
8. 撤销先封根，再按层推进到没有可收回凭据，最后做收敛检查；只有全部节点已收回或已收敛时根分享才转已撤销，仍有待收敛节点时根保持已封根，不得提前完成。
9. 收敛检查把绝对收敛时刻已到的待收敛节点转已收敛，再判定血缘是否闭合；未到时刻的节点保持待收敛，根分享也保持已封根。
10. 未封闭清单按层级与凭据号列出仍可用的节点；血缘状态给出根状态、已收回与待收敛清单及是否闭合。
11. 重复撤销同一分享幂等，血缘只闭合一次；凭证被手工删除时节点标记为已收回，不阻塞全封闭；撤销期间已发出的不可主动失效下载地址标记待收敛并禁止续签，到期后自然收敛。
12. 快照保存根状态、节点状态、收敛时刻与时钟；恢复后封根仍阻断新派生，收敛按原绝对时刻继续，载荷损坏返回 ErrBadSnapshot 且保留现有血缘；硬性约束是封根先于收回、按层由近及远、全封闭才转已撤销，层级与凭据数都是硬上限，血缘与收敛时刻持久化。

## 运行方式

```bash
go test ./...
```
