# batch54-go-app-file-07 / file_preview_lineage

模块路径：`gsb/batch54-go-app-file-07`
包名：`task`
实现文件：`file_preview_lineage.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-07` 导入实现）

## 题面

季度内容审计抽查时，审计同事把同一份方案书的三个修订并排打开：点击修订二，页面显示的却是修订三的图表；转换队列迟到的结果把修订三的产物换成了修订一的旧图；另一个分支早已废弃，目录里仍能下载它的预览。问题落在模块 gsb/batch54-go-app-file-07 的 file_preview_lineage.go，包名 task，类型 FilePreviewLineage，负责按内容修订维护预览产物的血缘，并在读取时只沿血缘方向给出结论。关键方法签名保持如下：

NewFilePreviewLineage(cfg PreviewConfig) *FilePreviewLineage
Config() PreviewConfig
SetNow(now time.Time)
SubmitRevision(docID, revisionID, parentRevision string) (Revision, error)
CurrentRevision(docID string) (Revision, bool)
RevisionState(docID, revisionID string) (Revision, bool)
BeginArtifact(docID, revisionID, artifactID string) (PreviewArtifact, error)
CompleteArtifact(docID, revisionID string, size int64) (PreviewArtifact, error)
ArtifactState(docID, revisionID string) (PreviewArtifact, bool)
ResolvePreview(docID, revisionID string) (PreviewResolution, error)
AbandonBranch(docID, revisionID string) (int, error)
PurgeInvalidated(docID string) (int, error)
ArtifactChain(docID string) []PreviewArtifact
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 提交修订校验文档与修订标识，任一空白返回 ErrInvalidRevision；同文档重复修订返回 ErrRevisionExists；父修订不存在返回 ErrParentNotFound，首个修订才允许空父修订，非首个修订的空父修订也返回 ErrParentNotFound。
2. 新修订深度为父修订深度加一、状态为当前，父修订由当前转为被取代；重复提交不改变已有修订与当前指针。
3. 登记产物只接受存在且未废弃的修订，空白产物标识返回 ErrInvalidArtifact，未知修订返回 ErrRevisionNotFound；新产物处于转换中并记录血缘深度。
4. 同一修订重复登记产物返回首次结果，不新建第二条；单文档产物数到顶返回 ErrArtifactLimit。
5. 完成登记的大小必须为正，超过单份产物硬顶返回 ErrArtifactTooLarge 且产物留在转换中；完成后产物可读并记录完成时刻；对已完成产物再次完成返回首次结果。
6. 读取先看请求修订自身产物：自身可读返回精确结果，自身在转换中返回 ErrNotReady；自身缺失时沿父链回溯最近的可用祖先，并在结果里给出实际修订与近似标记。
7. 读取绝不使用子修订或后代分支的产物；请求旧修订时，即使更新的修订有产物，也只能给旧修订自身或其祖先的结果。
8. 废弃分支把指定修订及其全部后代置为已废弃并返回条数，该分支产物全部失效，祖先与其他分支不受影响；当前修订落在该分支内时不再返回当前修订；重复废弃返回零。
9. 清理失效产物只删除已失效产物并回收单文档计数，返回清理条数；可读产物与转换中产物不得被清理。
10. 转换结果迟到只落到它所属的修订，不改变当前修订指针，也不覆盖其他修订的产物。
11. 导出保存修订树、产物状态与当前修订；恢复后血缘、可用性与当前修订一致；载荷无法解析返回 ErrBadSnapshot 且不破坏现有内容。
12. 修订分支废弃与产物完成同时到达时，以先写入者为准，后到的一方返回已废弃或已失效；请求修订本身缺失但其祖先可用时，结果必须标近似而不是直接报无预览。硬性约束：同一修订最多一个可用产物，重复转换幂等；读取只沿祖先链回溯，命中祖先要给出实际修订与近似标记；废弃使该分支产物整体失效，单文档产物数与单份产物大小是硬顶；转换完成、分支废弃与清理在同一临界区完成，导出与恢复要么全成要么全不成。

## 运行方式

在模块目录执行：

```bash
go test ./...
```
