# batch54-go-app-collab-02 / collab_anchor_relocator

模块路径：`gsb/batch54-go-app-collab-02`
包名：`task`
实现文件：`collab_anchor_relocator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-02` 导入实现）

## 题面

版本对照页上线第一天，评审人就发现三条评论挂错了地方：一条本来指着付款条款的评论跳到页脚，另一条干脆停在标题上，还有一条在文档大改后仍显示有效，点开却落在相邻段落。开发同学把引用文本复制出来一搜，发现同一句话在新版本里出现了两次，旧代码默认取了第一处。错挂比丢失更难解释，这次要把重定位的默认答案改成找不到。问题落在模块 gsb/batch54-go-app-collab-02 的 collab_anchor_relocator.go，包名 task，类型 CollabAnchorRelocator，负责评论锚点的绑定、版本重定位、孤儿标记与人工恢复。关键方法签名保持如下：

NewCollabAnchorRelocator(cfg AnchorConfig) *CollabAnchorRelocator
Config() AnchorConfig
SetNow(now time.Time)
CommitVersion(docID string, version int, content string) (VersionCommit, error)
CurrentVersion(docID string) (int, error)
AttachAnchor(spec AnchorSpec) (Anchor, error)
Relocate(anchorID string) (Anchor, error)
MarkOrphan(anchorID, reason string) (Anchor, error)
Restore(anchorID string, start, end int) (Anchor, error)
Detach(anchorID string) (Anchor, error)
GetAnchor(anchorID string) (Anchor, bool)
ListOrphans(docID string) []Anchor
AnchorsForComment(docID, commentID string) []Anchor
AnchorAtVersion(anchorID string, version int) (Anchor, bool)
Snapshot() ([]byte, error)
RestoreState(data []byte) error

需要修好的行为：
1. 提交版本要求版本号递增且内容非空：重复或回退版本返回 ErrVersionMismatch，超长内容返回 ErrContentTooLarge；版本提交与锚点重定位作为一次动作对外呈现，报告按标识升序给出重定位与转孤儿清单。
2. 绑定锚点要求文档已有当前版本、区间落在内容内且引用文本与区间一致：版本不符返回 ErrVersionMismatch，区间非法返回 ErrInvalidRange，文本不符返回 ErrQuoteMismatch；锚点不存在返回 ErrAnchorNotFound。
3. 同一评论在同一文档同一版本只有一个锚点，重复标识或重复评论绑定返回 ErrAnchorExists；锚点记录引用文本、前后文、区间、版本与创建时刻。
4. 重定位先找引用文本的唯一精确匹配：恰好一处时更新区间与版本，锚点保持 active，前后文一并保留。
5. 精确匹配出现多处时一律转孤儿，不取第一处；孤儿保留旧区间、旧版本与原因，状态为 orphan。
6. 精确匹配为零时按相似度阈值尝试模糊匹配：达到阈值且唯一才更新区间，低于阈值或并列最优转孤儿；得分恰好等于阈值时按未达到处理。
7. 孤儿不参与后续版本的自动重定位，版本提交只报告不移动；孤儿列表按标识返回，可被人工恢复；对已处于孤儿的锚点重复标记返回 ErrAnchorState。
8. 人工恢复由调用方给出目标区间：区间非法或跨越段落分隔返回 ErrInvalidRange，与同文档其他活跃评论区间重叠返回 ErrRangeOccupied，失败时孤儿状态与旧区间保持不变。
9. 恢复成功后锚点转 active、版本更新为当前版本，并再次参与后续重定位。
10. 解除绑定把 active 或 orphan 锚点转为 detached，此后重定位返回 ErrAnchorState；已解除的锚点不再计入占用区间。
11. 按版本取回锚点要返回该版本当时的区间与状态；未写过的版本返回不存在，不新建记录；版本回滚只读取旧锚点，不重建锚点。
12. 快照保存文档版本、内容与锚点历史；恢复后当前版本、孤儿与占用关系一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有锚点。硬性约束：版本提交与锚点重定位在同一临界区完成，读方看不到一半新一半旧的区间；同一评论同一版本只能有一个锚点，占用检查与恢复必须原子；快照恢复要么全成要么全不成，载荷损坏不得清空已有锚点。

## 运行

在包目录执行：

```bash
go test ./...
```

`go test ./...` 会编译实现与 tests 下的用例，用例文件保持原样。
