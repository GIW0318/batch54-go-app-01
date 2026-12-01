# batch54-go-app-collab-06 / collab_locale_pipeline

模块路径：`gsb/batch54-go-app-collab-06`
包名：`task`
实现文件：`collab_locale_pipeline.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-collab-06` 导入实现）

## 题面

多语言巡检周报上，英文站点已挂出新退款政策，法文站点仍显示旧的七日时效；同一次发布里，德文还没审完就被标成已发布；内容团队回滚源稿后，读者端只剩空白译文。源版本、译文版本与发布指针被当成了一个东西。模块 gsb/batch54-go-app-collab-06 的 collab_locale_pipeline.go，包名 task，类型 CollabLocalePipeline。关键方法签名保持如下：

NewCollabLocalePipeline(cfg LocaleConfig) *CollabLocalePipeline
Config() LocaleConfig
SetNow(now time.Time)
RegisterSource(contentID string) (SourceRecord, error)
SourceVersion(contentID string) (SourceRecord, error)
RollbackSource(contentID string, version int) (SourceRecord, error)
StartTranslation(contentID, locale string, sourceVersion int, text string) (TranslationRecord, error)
SubmitTranslation(contentID, locale string, version int) (TranslationRecord, error)
Approve(contentID, locale string, version int) (TranslationRecord, error)
PublishLocale(contentID, locale string, version int) (TranslationRecord, error)
MarkStale(contentID, locale string) (LocaleStatus, error)
Fallback(contentID, locale string) (TranslationRecord, error)
LocaleStatus(contentID, locale string) (LocaleStatus, bool)
Locales(contentID string) []LocaleStatus
Versions(contentID, locale string) []TranslationRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记源内容校验标识：空白 ErrInvalidContent；首次版本一，之后每次原子加一并更新时刻；查询不存在的内容 ErrContentNotFound。
2. 开始翻译要求内容已登记、语言非空、源版本等于当前：语言空白 ErrInvalidLocale，源版本非正 ErrInvalidSourceVersion，不符 ErrStaleSource；草稿按语言递增版本号，绑定传入源版本并保存正文。
3. 提交翻译只接受草稿，成功后待审；版本不存在 ErrVersionNotFound，状态不符 ErrStateConflict。
4. 审核只接受待审，成功后已审；重复审核或审草稿 ErrStateConflict，版本不存在 ErrVersionNotFound；已审但未发布的语言在状态汇总里仍显示待审。
5. 发布只接受已审且源版本等于当前：源版本已前进 ErrSourceAdvanced；发布只移动该语言的发布指针，其他语言版本与指针一律不变。
6. 源版本前进时，引用旧源版本且已发布的译文原子标为过期，发布指针保留，上一发布版本不删；审核中的译文在源版本前进后归属哪个版本由实现约定，但不得当成已发布。
7. 手动标记过期只作用于已有发布指针的语言；没有已发布译文 ErrNoPublished；标记后指针与正文保留，Fallback 仍返回最后一版。
8. Fallback 没有已发布译文 ErrNoPublished；有指针时返回该版本正文，即使过期也照常返回，绝不返回草稿或待审内容。
9. 回滚源版本只接受比当前小的正版本，否则 ErrInvalidSourceVersion；回滚后与该源版本匹配且曾发布的译文恢复为已发布，无匹配则保持过期，不删除版本。
10. 每种语言同一源版本可有多个草稿，合并先后不在此约束；版本数按语言封顶，超出只淘汰最旧草稿，已发布、上一发布、待审与已审都不淘汰，无草稿可淘汰 ErrVersionLimit。
11. 单内容语言数到顶后新语言 ErrLocaleLimit；某语言发布失败不影响其他语言已完成的发布，失败后重试从哪一步开始由实现约定。
12. 快照保存源版本、各语言译文版本、正文、发布指针、上一发布版本与过期标记；恢复后过期仍过期，Fallback 仍取到最后一版；损坏 ErrBadSnapshot 且内容不变。硬性约束：源版本推进与过期标记同一提交点，不能出现源版本已新、译文还显示已发布；发布只写本语言指针，跨语言零联动；过期不删正文与指针，回退始终有内容；单内容语言数与单语言版本数是硬上限，淘汰只针对最旧草稿；同语言同源版本的多个草稿合并先后不作要求，但不得互相覆盖已发布版本。交付时用一条“英文发布、法文待审、源稿回滚”的时间线说明三种指针各走到哪一步，并附上过期译文的回退读法，说明回滚时如何保住已发布版本。

## 运行方式

```bash
go test ./...
```
