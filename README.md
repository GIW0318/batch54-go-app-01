# batch54-go-app-cache-01 / cache_namespace_cutover

模块路径：`gsb/batch54-go-app-cache-01`
包名：`task`
实现文件：`cache_namespace_cutover.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-01` 导入实现）

## 题面

切换方案评审会上，运维把三栏表投在屏幕上：旧空间、新空间、当前相位。表上写着影子读跑了两周，可同一批会话里有人读到新值有人读到旧值；灰度阶段把新空间缺的键回旧空间兜底，两套数据串在一起；更麻烦的是双写只有一侧成功，相位照样往前推，回退时才发现新空间多出一批旧空间没有的键。评审结论是先停掉推进，把相位闸门重做。问题落在模块 gsb/batch54-go-app-cache-01 的 cache_namespace_cutover.go，包名 task，类型 CacheNamespaceCutover。关键方法签名保持如下：

NewCacheNamespaceCutover(cfg CutoverConfig) *CacheNamespaceCutover
Config() CutoverConfig
SetNow(now time.Time)
CreateCutover(spec CutoverSpec) (CutoverState, error)
SetGrayPercent(tenantID string, percent int) (CutoverState, error)
AdvancePhase(tenantID string) (CutoverState, error)
ConfirmDualWrite(tenantID string, oldConfirmed, newConfirmed bool) (DualWriteStatus, error)
CompleteCutover(tenantID string) (CutoverState, error)
Rollback(tenantID, reason string) (CutoverState, error)
WriteKey(tenantID, key, value string) (WriteResult, error)
ReadKey(tenantID, sessionID, key string) (ReadResult, error)
QueryPhase(tenantID string) (CutoverState, bool)
QueryDualWrite(tenantID string) (DualWriteStatus, bool)
SetNamespaceStatus(namespace string, available bool) error
SeedNamespace(namespace, key, value string) (NamespaceStatus, error)
SessionBucket(tenantID, sessionID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建切换校验租户与两个空间，空白分别返回 ErrInvalidCutover 与 ErrInvalidNamespace，两个空间相同返回 ErrNamespaceConflict，重复创建返回 ErrCutoverExists，租户数到顶返回 ErrTenantLimit；新切换单处于影子读、双写、灰度比例十。
2. 影子读读旧空间，灰度读按比例路由，全量读读新空间，已切换读写只走新空间；前三个相位写入为双写，已切换为单写新。
3. 灰度路由使用租户标识与会话标识拼成的固定桶号，取值零到九十九，同一对租户与会话永远落在同一桶；桶号小于当前灰度比例走新空间，否则走旧空间；SessionBucket 返回该桶号，调用方据此复核路由。
4. 灰度比例只允许十、五十、一百三档，其他值返回 ErrInvalidPercent；设置只在灰度读阶段，其他阶段返回 ErrStateConflict，租户未知返回 ErrCutoverNotFound。
5. 读只在一个空间内查找，缺键按未命中返回并给出实际查询的空间，不得跨空间回源；缺键不写负缓存，回退时也没有负缓存需要清理。
6. 双写把同一个键写进两个空间，单侧不可用记未写，另一侧照常写入；DualWriteStatus 记录双写次数、两侧结果、失败侧与确认状态。
7. 推进要求最近一次双写或确认两侧成立，任一侧失败返回 ErrDualWriteFailed，尚未确认返回 ErrDualWritePending，相位停在原处；灰度读进全量读还要求比例已到一百。
8. 确认双写接受外部核对，任一为否返回 ErrDualWriteFailed 并记录失败侧，两侧为是才推进。
9. 完成切换把全量读推进到已切换，写入改为单写新，旧空间保留已有键但不再接收写；重复完成返回 ErrStateConflict。
10. 回退只在回退窗口内允许一次，回退后所有读回到旧空间、写入改为单写旧，新空间已有键不删除但不再被读；重复回退返回 ErrRollbackUsed，窗口外返回 ErrRollbackWindow。
11. 回退后重新推进返回 ErrCutoverRolledBack，必须重建切换单并从影子读开始；比例调整后同一会话按新比例重新判定，不承诺与调整前同相位。
12. 快照保存相位、灰度比例、回退截止、双写确认、两个空间内容与可用状态；恢复后按原相位路由，损坏载荷返回 ErrBadSnapshot 且不破坏现有状态；单空间键数到顶返回 ErrNamespaceFull，写被拒不留下半条记录；预热写入同样受单空间键数上限。硬性约束：读写路由与相位推进必须原子，读方只能看到完整旧相位或完整新相位；双写必须两侧都确认才允许推进，单侧失败停留原相位；回退窗口二十四小时、单命名空间键数上限与灰度三档都是硬边界。

## 运行方式

```bash
go test ./...
```
