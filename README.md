# batch54-go-app-io-05 / io_external_id_map

模块路径：`gsb/batch54-go-app-io-05`
包名：`task`
实现文件：`io_external_id_map.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-io-05` 导入实现）

## 题面

同一家供应商的对账单本周丢了两次：同一个外部单号被建出两个内部编号，仓库收到两份出库；另一批单据先按发票、后按收据导入，映射被覆盖，发票记录找不到归属；来源换代后，旧代号的单号仍能查到已不存在的内部对象。工单从两个内部编号写起，落点是外部键的唯一性与代际。问题落在模块 gsb/batch54-go-app-io-05 的 io_external_id_map.go，包名 task，类型 ImportExportExternalIdMap。关键方法签名保持如下：

NewImportExportExternalIdMap(cfg MapConfig) *ImportExportExternalIdMap
Config() MapConfig
SetNow(now time.Time)
RegisterSource(sourceID string) (Source, error)
SourceState(sourceID string) (Source, bool)
Claim(sourceID, externalKey, holder string) (ClaimResult, error)
Release(placeholderID, reason string) (Placeholder, error)
Confirm(placeholderID, internalID, bizType string) (ExternalIdMapping, error)
Lookup(sourceID, externalKey string) (ExternalIdMapping, bool)
ResolveBatch(sourceID string, keys []string) ([]MappingResult, error)
Adjudicate(adjudicationID, decision, internalID string) (Adjudication, error)
PendingAdjudications(sourceID string) []Adjudication
RotateGeneration(sourceID string) (Source, error)
ExpirePlaceholders(now time.Time) (int, error)
MappingCount(sourceID string) int
PlaceholderCount(sourceID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 注册来源校验标识：空白返回 ErrInvalidSourceID，重复返回 ErrSourceExists；新来源代际为一，状态活跃。
2. 占位校验来源、外部键与持有人：未知来源、已下线来源、空白外部键、空白持有人分别返回 ErrSourceNotFound、ErrSourceRetired、ErrInvalidExternalKey、ErrInvalidHolder；占位记录代际与到期时刻。
3. 占位是竞争手段而不是幂等记录：同一来源代际与外部键同时只有一个持有人，其他导入最多等待配置的等待时长；持有人确认后等待方直接解析到同一映射（标记已解析）；持有人释放或占位到期后等待方接手（标记已占位）；超时返回 ErrClaimTimeout，不得返回他人的中间结果。
4. 同一持有人对同一外部键重复占位返回原占位，不新建记录。
5. 确认占位先比对来源代际，已换代返回 ErrStaleGeneration；再校验占位：未知、非持有中、已过期分别返回 ErrPlaceholderNotFound、ErrPlaceholderState、ErrPlaceholderExpired；成功后生成映射并标记占位已确认。
6. 映射唯一键是来源、来源代际、外部键三者组合：已有映射的外部键仍可重新占位并发起再导入；同键同类型确认返回 ErrMappingExists 且映射不变，同键不同类型返回 ErrTypeConflict 并生成待裁决项，原映射指向不变。
7. 映射确认后不可原地改内部标识：保留裁决只关闭裁决项，映射不变；替换裁决把原映射置为已替代，新映射记录替代关系并成为查询结果；替换只切断指向，旧内部标识的对象保留。
8. 裁决项只能处理一次：未知裁决项返回 ErrAdjudicationNotFound，已处理返回 ErrAdjudicationState，非法决定返回 ErrInvalidDecision。
9. 批量解析按当前代际返回每个键的内部标识与命中标记，未知键标记未命中而不报错；来源未知返回 ErrSourceNotFound。
10. 来源换代把代际加一，旧代际映射批量回收，旧代际解析返回未映射；新代际下重新占位并确认得到新的内部标识，不复用旧映射；同一外部键先删后建按新代际处理。
11. 占位到期由显式清理或下一次占位触发，返回释放条数；主动释放带原因，释放后同一键立即可被重新占位。
12. 快照保存来源代际、占位、映射与裁决项，恢复后持有中的占位按时效继续有效，已确认映射仍可解析；载荷损坏返回 ErrBadSnapshot，现有内容不变。硬性约束：占位、确认、释放与换代在同一临界区完成，同一键同一代际同时只有一个持有人；等待、超时与释放后的接手按同一套规则收敛，等待方只能拿到确认后的映射或接手占位；映射与代际持久化，导出不得看到半更新的映射表，恢复要么全成要么全不成；单来源映射数与未释放占位数是硬顶。交付前写清占位生命周期：获取、等待、超时、释放、接手各由谁推进，并发导入最终落到哪个内部标识。

## 运行方式

```bash
go test ./...
```
