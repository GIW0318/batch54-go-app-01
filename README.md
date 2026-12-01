# batch54-go-app-collab-03 / collab_range_suggestion

模块路径：`gsb/batch54-go-app-collab-03`
包名：`task`
实现文件：`collab_range_suggestion.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-03` 导入实现）

## 题面

周三的接口评审会上，前端同学把三条线上反馈摆在桌上：同一段文字的两个建议，后提交的那个先被接受，文档版本只跳了一次，先提交的建议再点接受却直接覆盖；另一个建议在原文被替换后仍然套用，把新内容又盖了回去；还有编辑在建议被拒后继续点接受，状态从已拒变成已接受。讨论最后收敛到一句话：建议要按区间排队，接受前必须确认引用原文还在。问题落在模块 gsb/batch54-go-app-collab-03 的 collab_range_suggestion.go，包名 task，类型 CollabRangeSuggestion。关键方法签名保持如下：

NewCollabRangeSuggestion(cfg SuggestionConfig) *CollabRangeSuggestion
Config() SuggestionConfig
CreateDocument(documentID, content string) (DocumentVersion, error)
Document(documentID string) (DocumentVersion, bool)
Propose(documentID string, proposal Proposal) (Suggestion, error)
Accept(documentID, suggestionID string) (DocumentVersion, error)
Reject(documentID, suggestionID string) (Suggestion, error)
Expire(documentID, suggestionID string) (Suggestion, error)
GetProposal(documentID, suggestionID string) (Suggestion, bool)
ListQueue(documentID string, start, end int) (RangeQueue, error)
PendingCount(documentID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建文档校验标识，空白返回 ErrInvalidDocument，重复返回 ErrDocumentExists；新文档版本为一，内容可以为空。
2. 提交建议校验作者、区间与引用原文：文档不存在返回 ErrDocumentNotFound，作者空白、起点为负、终点小于起点或终点越出正文返回 ErrInvalidProposal；引用原文与区间当前内容不一致返回 ErrQuoteMismatch。
3. 同一文档的待审建议数达到上限时拒绝新建议并返回 ErrPendingLimit，已有建议不得被挤掉，队列顺序也不得改变。
4. 建议按文档与区间入队：同一区间按提交顺序排队，不同区间各自独立；列表返回队首标识与完整待审顺序，空队列队首为空。
5. 只有区间队首可以接受：非队首返回 ErrNotQueueHead，且文档内容、建议状态与队列都不变。
6. 接受前校验引用原文仍在区间内；片段不在或区间越界时建议转为已过期并返回 ErrQuoteExpired，文档版本不增加，也不套用建议文本。
7. 接受成功时套用建议文本并生成新文档版本，建议记录为已接受与该版本号；套用与状态写入必须原子，不能出现文档已改而建议仍待审。
8. 接受后队列下一个待审建议成为队首，可继续接受；同一建议只允许被接受一次，已接受的建议再次接受返回 ErrSuggestionClosed。
9. 拒绝与过期只作用于待审建议，成功后建议变为已拒绝或已过期；对已决策建议再次接受、拒绝或过期返回 ErrSuggestionClosed，状态不被二次改写。
10. 建议只读：已接受、已拒绝或已过期的建议查询时保留原引用区间、原文、建议文本与决策版本，决策版本与文档版本能对应回原区间，不被后续编辑改写。
11. 快照保存文档版本、建议状态与各区间队列顺序；恢复后文档内容、队首和待审顺序一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有文档与队列。
12. 队首建议被拒绝后，队列按剩余提交顺序补齐，不跳号不插队；区间被拆成两段时只按完整原文片段匹配，部分匹配视为不在区间内；同一作者对同一区间连续提交相同建议按独立建议入队，不做静默去重。硬性约束：同一区间的待审建议严格按提交顺序推进，接受与套用在同一临界区完成，并发接受同一建议只能有一个成功；单文档待审建议数是硬上限，超限只拒绝新建议；导出不得看到半套用的文档，恢复要么全成要么全不成。

## 运行方式

```bash
go test ./...
```
