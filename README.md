# batch54-go-app-file-02 / file_rendition_quality_gate

模块路径：`gsb/batch54-go-app-file-02`
包名：`task`
实现文件：`file_rendition_quality_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-02` 导入实现）

## 题面

一条播放器投诉被转到质检组：用户点开高清版本，画面自动落到较低清晰度，页面上没有任何降级提示；同一天，另一个资产的校验和报告与产物对不上，坏文件仍被当成精确档对外提供；还有一处精确档恢复后，调用方仍在拿旧的降级结果。问题落在模块 gsb/batch54-go-app-file-02 的 file_rendition_quality_gate.go，包名 task，类型 FileRenditionQualityGate，负责登记规格契约、判定产物质量、隔离不合格产物并处理读取回退。关键方法签名保持如下：

NewFileRenditionQualityGate(cfg RenditionConfig) *FileRenditionQualityGate
Config() RenditionConfig
SetNow(now time.Time)
RegisterSpec(spec RenditionSpec) error
Specs() []RenditionSpec
Spec(name string) (RenditionSpec, bool)
SubmitRendition(assetID, specName string, item RenditionItem) (Rendition, error)
RetryRendition(assetID, specName string) (Rendition, error)
Resolve(assetID, requestedSpec string) (RenditionResolution, error)
Rendition(assetID, specName string) (Rendition, bool)
AssetMatrix(assetID string) []Rendition
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记规格要求名称非空、档位为正、目标尺寸或码率至少一项为正、单产物字节上限为正、校验算法非空；重复名称返回 ErrSpecExists，数量触顶返回 ErrSpecLimit。
2. 提交产物要求轮次为正、摘要与期望摘要非空；同一资产同一规格同一轮次只接受一个产物，重复提交返回 ErrRenditionExists；未走重试流程就提高轮次返回 ErrRenditionState。
3. 产物字节超过规格上限或全局上限返回 ErrProductTooLarge，不留下任何记录。
4. 摘要与期望摘要不符时产物直接隔离，状态为 quarantined 并写明原因，提交仍返回隔离记录而不报错，隔离产物不参与任何读取。
5. 摘要相符且实际尺寸与码率都达到规格目标时判定为精确；达不到目标但其余合格时判定为降级，写明降级原因。
6. 读取时请求规格的精确产物优先，命中即返回精确结果；同一规格的降级产物可用，但必须带降级标记与原因。
7. 请求规格没有可用产物时，只向更低档位回退，取更低档位中最高的精确产物；更低档位只有降级产物时，也只在结果里标明实际规格与降级原因，绝不向上取档。
8. 回退结果必须携带实际规格、降级标记与原因；请求规格的产物后来补出并判定精确后，同一请求再次读取应返回精确结果，此前返回过的降级结果按历史保留，不改写为精确。
9. 隔离产物可发起重试：重试进入 retrying 并累计次数，新产物必须提交到下一轮；重试次数超过上限时转为 rejected 并返回 ErrRetryLimit，之后的读取不再使用该规格。
10. 同一资产的规格数量触顶返回 ErrSpecLimit；不同资产各自计数，互不挤占。
11. 导出保存规格、各资产产物、轮次、重试次数与隔离原因；恢复后矩阵、隔离状态与重试计数一致，恢复后的读取与恢复前同口径；载荷损坏返回 ErrBadSnapshot 且现有内容不变。
12. 单个资产的规格矩阵按档位从高到低返回，含每条产物的状态与原因，供质检核对。硬性约束：提交、判定、隔离、重试与读取解析在同一临界区完成；同一资产同一规格同一轮次只允许一个产物；回退只降不升，降级标记必须随结果返回；规格数、重试次数与单产物字节数都是硬上限；导出不得出现半隔离状态，恢复要么全成要么全不成。收尾时把规格档位、质量判定与降级标记的对应关系写成一页对照表，连同隔离与重试的处置记录一并交付。

## 运行方式

```bash
go test ./...
```
