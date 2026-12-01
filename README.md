# batch54-go-app-collab-10 / collab_transclusion_ledger

模块路径：`gsb/batch54-go-app-collab-10`
包名：`task`
实现文件：`collab_transclusion_ledger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-10` 导入实现）

## 题面

季度审计翻出三类引用问题：源块改了三次，引用方仍停在第一版；源块被删除后，引用方整段变成空白；同一条引用被两个编辑入口各建了一次，更新计数翻倍。审计画出引用图，发现两篇文档互相引用成环，创建时却没有拦截。问题落在模块 gsb/batch54-go-app-collab-10 的 collab_transclusion_ledger.go，包名 task，类型 CollabTransclusionLedger，负责维护引用图、代际与快照。关键方法签名保持如下：

NewCollabTransclusionLedger(cfg LedgerConfig) *CollabTransclusionLedger
Config() LedgerConfig
RegisterBlock(block Block) (Block, error)
CreateReference(req ReferenceRequest) (ContentReference, error)
BindSource(referenceID, sourceDocID, sourceBlockID string) (ContentReference, error)
DetectCycle(req ReferenceRequest) (CycleCheck, error)
PropagateUpdate(sourceDocID, sourceBlockID, content string) (int, error)
SnapshotReference(referenceID string) (ContentReference, error)
Detach(referenceID, reason string) (ContentReference, error)
ListReferences(targetDocID string) []ContentReference
Resolve(referenceID string) (ResolvedContent, error)
MarkSourceUnavailable(sourceDocID, sourceBlockID string) (int, error)
Reference(referenceID string) (ContentReference, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. RegisterBlock 校验文档、块与命名空间，空白返回 ErrInvalidBlock；同命名空间重复块返回 ErrBlockExists；新块代际为一、可用，块数超限返回 ErrBlockLimit。
2. CreateReference 校验目标文档、块与位置，空白返回 ErrInvalidReference；目标位置已有同一源块引用时返回已有关系，不新增、不重复计更新；目标位置已有其他源块时返回 ErrPositionOccupied。
3. 创建带源块的引用前先在引用图上查环：源块与目标块相同，或源块沿已有引用边可达目标块，返回 ErrCycle 且不留下新边；无环时创建实时引用，代际与内容取源块当前值。
4. 不带源块的引用得到待确认关系，此时 Resolve 返回 ErrReferencePending；BindSource 只对待确认关系生效，绑定前查重查环，成功进入实时引用，失败保持待确认。
5. 引用图上节点是文档加块，边由目标块指向源块；同命名空间内的单文档与跨文档引用共用一张图，DetectCycle 在不改动图的前提下给出是否成环与路径。
6. PropagateUpdate 把源块代际加一、写入新内容，只推进绑定到该源的实时引用，返回条数；快照引用保持原内容与原代际；源块不存在返回 ErrBlockNotFound，不可用返回 ErrSourceUnavailable。
7. SnapshotReference 把实时引用冻结为只读快照，保留当前内容与代际；待确认返回 ErrReferencePending，已快照按幂等返回，已解除关系返回 ErrReferenceDetached。
8. Resolve 对实时引用返回源块当前内容与代际、非只读；对快照引用返回冻结内容与代际、只读；待确认与已解除分别返回 ErrReferencePending 与 ErrReferenceDetached。
9. MarkSourceUnavailable 把绑定到该源块的实时引用降级为只读快照，保留最后内容与代际，返回降级条数；已快照引用不变；源块不可用后再次更新返回 ErrSourceUnavailable。
10. Detach 把待确认、实时或快照引用置为已解除并记录原因，目标位置随即可被新引用占用；重复解除返回 ErrStateConflict，未知引用返回 ErrReferenceNotFound。
11. ListReferences 按位置升序返回目标文档下未解除的引用；Reference 仍可查到已解除关系及其原因；引用总数超限时创建返回 ErrReferenceLimit。
12. 创建、绑定、更新、快照与解除在同一临界区完成；同一目标位置并发创建只有一个关系落地，其余返回同一关系；更新与解析并发时读者看到完整旧代际或完整新代际，不出现半更新。硬性约束：同一目标文档同一位置只能有一个未解除引用，创建与绑定原子，重复引用返回已有关系；创建或绑定前必须在引用图上查环，成环一律拒绝且原引用不变；源块更新与代际推进原子；源块不可用时只降级为只读快照，不清空引用方内容；导出不得看到半更新的引用图，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
