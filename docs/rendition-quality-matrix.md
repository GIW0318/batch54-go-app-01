# 文件派生质量门：档位·判定·降级标记对照表

模块 `gsb/batch54-go-app-file-02`，类型 `FileRenditionQualityGate`（`file_rendition_quality_gate.go`）。
提交、判定、隔离、重试与读取解析全部在同一把互斥锁的临界区内完成。

## 一、规格档位 ↔ 质量判定 ↔ 降级标记对照

| 请求规格可用产物 | 判定来源 | Resolve 结果 ActualSpec | Degraded 标记 | Reason |
|---|---|---|---|---|
| 本档 exact（摘要一致且宽/高/码率全部达标） | 本档精确产物 | = 请求规格 | false | 空 |
| 本档 degraded（摘要一致但尺寸或码率未达标） | 本档降级产物 | = 请求规格 | true | 具体短板（如 `width 1920 below target 3840`） |
| 本档无可用产物，更低档存在 exact | 回退：更低档中档位最高的精确产物 | = 实际低档规格 | true | 标明请求规格不可用、实际服务规格 |
| 本档无可用产物，更低档仅 degraded | 回退：更低档中档位最高的降级产物 | = 实际低档规格 | true | 实际规格 + 该产物的降级原因 |
| 本档 quarantined / retrying / rejected，且无任何更低档可用 | 无 | —（返回 ErrRenditionMissing） | — | — |

回退铁律：只降不升——绝不向更高档位取档；回退结果必带 ActualSpec、Degraded=true 与原因。
历史保留：请求规格后来补出 exact 后，新读取返回精确结果；此前已返回的降级结果不改写。

## 二、提交判定规则（SubmitRendition）

| 条件 | 结果 |
|---|---|
| 轮次 ≤ 0、摘要或期望摘要为空 | ErrInvalidRendition |
| 字节数 > 规格 MaxBytes 或 > 全局 MaxProductBytes | ErrProductTooLarge，不留任何记录 |
| 同资产同规格同轮次重复提交 | ErrRenditionExists |
| 未经重试流程提高轮次 | ErrRenditionState |
| 摘要 ≠ 期望摘要 | 状态 quarantined，写明原因，正常返回记录（不报错），不参与任何读取 |
| 摘要一致，宽/高/码率全部达标 | 状态 exact |
| 摘要一致，任一指标不达标 | 状态 degraded，写明降级原因 |
| 单资产规格数触顶 MaxSpecsPerAsset | ErrSpecLimit（各资产独立计数） |

## 三、隔离与重试处置记录

| 环节 | 处置 |
|---|---|
| 隔离（quarantined） | 校验和不符即隔离，记录原因；隔离产物对读取完全不可见 |
| 重试（retrying） | 仅 quarantined/retrying 可发起；Retries 累计 +1，新产物必须提交到下一轮（Round+1），旧轮次提交返回 ErrRenditionState |
| 重试上限 | Retries 达到 MaxRetries 再重试：状态转 rejected，返回 ErrRetryLimit，该规格此后不参与读取 |
| 拒绝（rejected） | 终态；再重试返回 ErrRenditionState |
| 导出/恢复 | 快照保存规格、各资产产物、轮次、重试次数与隔离原因；恢复先全量校验再原子替换，载荷损坏返回 ErrBadSnapshot 且现有内容不变 |

本次投诉对应处置：
1. 高清自动落档无提示 → 回退结果现强制携带 Degraded 标记与原因（对照表第一节）。
2. 校验和不符仍按精确档提供 → 摘要比对失败直接隔离，不参与读取（第二节）。
3. 精确档恢复后仍读旧降级结果 → Resolve 每次实时判定，本档 exact 优先，历史降级结果不改写（第一节）。
