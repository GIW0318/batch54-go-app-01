# 拣货波次班次记录与生命周期对照

模块：`gsb/batch54-go-app-fulfill-02`
包：`task`
实现：`fulfill_wave_assigner.go`
类型：`FulfillWaveAssigner`

## 封存快照取值时点

**快照定格点：`SealWave` 持有 `FulfillWaveAssigner.mu` 临界区，完成“波次仍为 `open`”和“成员数达到 `MinPickOrders`”检查后，在状态切换为 `sealed` 的同一临界区内取值。**

该时点写入 `Wave` 的字段为：

- `SealedAt`：取 `SetNow` 设定的班次时钟；未设定时钟时取当前时间。
- `SnapshotMembers`：按 `JoinOrder` 的追加顺序复制当前 `Wave.Members`。
- `SnapshotSlots`：取当前 `Wave.SlotsUsed`，即所有在籍订单 `OrderRef.Slots` 之和。

快照不是 `Export` 时才生成，也不是首次拣货时生成；它在封存成功提交时定格。封存后的加单被拒绝，因此快照成员和快照槽位不会被急单改写。之后允许的整单退出只会更新活账 `Members`、`SlotsUsed`、`TotalLines`，不会回写 `SnapshotMembers` 或 `SnapshotSlots`。

测试中的标准班次示例：时钟为 `2026-06-03T07:30:00Z`，波次 `w1` 属于 `zone-a`，截单时间为 `08:30:00Z`；加入 `o1`（2 行、2 拣货位）和 `o2`（2 行、2 拣货位）后，将时钟拨到 `07:32:00Z` 并封存。此时：

```text
SNAPSHOT_POINT = 2026-06-03T07:32:00Z
SealedAt        = 2026-06-03T07:32:00Z
SnapshotMembers = [o1, o2]
SnapshotSlots   = 4
Live SlotsUsed  = 4
```

## 两个班次的问题与修复对照

| 白板事故 | 错误行为 | 修复后的不变量 | 对应入口 |
| --- | --- | --- | --- |
| 第一班封存后又收两张急单 | 封存后的成员清单和槽位预算仍被追加改写 | 非开放波次不能加单；封存时复制成员与槽位快照，后续加单不进入成员、不改变活账或快照 | `SealWave`、`JoinOrder` |
| 第二班单品缺货，只删除缺的一行 | 剩余行仍按原订单留在波次，复核形成半包 | 缺货按整单退出：删除整个 `OrderRef`，回补该单全部拣货位，减少当前应拣行数；已拣行作为历史保留 | `LeaveOrder`、`RecordPick` |
| 同一张订单同时进入两个波次 | 两个工位分别建立成员并重复拣货 | 订单归属表在同一互斥锁内维护；同一订单只有一个活动归属，重复请求返回已有 `WaveAssignment` 和 `ErrOrderAssigned` | `JoinOrder`、`OrderAssignment` |
| 坏快照恢复可能覆盖现态 | 半解析、半校验后替换内部地图 | 先完整解码并构造新状态，全部校验通过后才整体替换；损坏载荷返回 `ErrBadSnapshot`，现有波次不变 | `Export`、`Restore` |

## 波次生命周期对照

```text
OpenWave
  │  open：可加单，但受截单时刻、库区、订单合法性、订单数和槽位硬上限约束
  ▼
SealWave（成员数 >= MinPickOrders）
  │  sealed：拒绝新订单；封存成员清单与 SnapshotSlots；已有成员可拣货
  │  首次有效 RecordPick：sealed -> picking
  ▼
Picking
  │  每单累计拣货行不得超过 OrderRef.Lines
  │  当前所有在籍订单均拣满：picking -> reviewing
  │  LeaveOrder 可整单退出；若退出后剩余成员恰好全部拣满，也收敛到 reviewing
  ▼
Reviewing
  │  直接拣货或退单返回 ErrWaveState；可 ReopenWave 回到 picking
  │  Reopen 不改成员、槽位、已拣行和封存快照
  ▼
CloseWave
     handed_over：波次终结，成员、已拣行和封存快照只读保留
```

状态与操作矩阵：

| 当前状态 | `JoinOrder` | `RecordPick` | `LeaveOrder` | `ReopenWave` | `CloseWave` |
| --- | --- | --- | --- | --- | --- |
| `open` | 允许，需通过截单/库区/容量校验 | `ErrWaveState` | `ErrWaveState` | `ErrWaveState` | `ErrWaveState` |
| `sealed` | `ErrWaveNotOpen` | 允许；首次拣货进入 `picking` | 允许 | `ErrWaveState` | `ErrWaveState` |
| `picking` | `ErrWaveNotOpen` | 允许，受累计行数限制 | 允许整单退出 | `ErrWaveState` | `ErrWaveState` |
| `reviewing` | `ErrWaveNotOpen` | `ErrWaveState`，需先重开 | `ErrWaveState` | 允许，退回 `picking` | 允许，进入 `handed_over` |
| `handed_over` | `ErrWaveState` | `ErrWaveState` | `ErrWaveState` | `ErrWaveState` | `ErrWaveState` |

未知波次统一返回 `ErrWaveNotFound`。非成员拣货或退单返回 `ErrOrderNotMember`；拣货数量非正返回 `ErrInvalidPick`；累计超过订单行数返回 `ErrPickOverflow`。

## 拣货位与行数回补对照

每个波次维护以下活账：

```text
SlotLimit    = WaveConfig.SlotsPerWave
SlotsUsed    = Σ 当前在籍订单 OrderRef.Slots
Remaining    = SlotLimit - SlotsUsed
TotalLines   = Σ 当前在籍订单 OrderRef.Lines
PickedLines  = 本波次所有成功拣货回执的累计行数（含已整单退出订单的历史拣货）
```

加单时先做硬上限检查，再提交：

```text
len(Members) >= MaxOrdersPerWave                 -> ErrWaveFull
SlotsUsed + order.Slots > SlotLimit               -> ErrSlotBudget
now >= Cutoff                                     -> ErrCutoffPassed
order.Zone != Wave.ZoneID                         -> ErrZoneMismatch
order.ID 空白或 Lines <= 0 或 Slots <= 0          -> ErrInvalidOrder
```

整单退出时按同一订单的原始 `OrderRef` 回补：

```text
Members      删除 orderID
orders       删除 orderID
SlotsUsed   -= order.Slots        # 拣货位回补库区，SlotBudget.Remaining 等额增加
TotalLines  -= order.Lines        # 当前应拣行数减少
PickedLines 不变                  # 已拣历史只增不减
picked[orderID] 保留              # 保留该退出单的逐单历史
assignments 删除 orderID          # 释放活动归属，允许加入另一个开放波次
SnapshotMembers / SnapshotSlots  不变
```

以槽位预算测试为例：配置 `SlotsPerWave=10`，加入 `o1`（2 行、3 位）和 `o2`（2 行、1 位）后封存，快照为 `SnapshotMembers=[o1,o2]`、`SnapshotSlots=4`。随后 `o1` 缺货整单退出：

```text
退出前：SlotsUsed=4，Remaining=6，SnapshotSlots=4
退出后：Members=[o2]，SlotsUsed=1，Remaining=9，SnapshotSlots=4
```

退出后即使成员数低于 `MinPickOrders`，波次也不会自动解散；是否继续拣货或进入复核只由状态机和当前在籍订单完成情况决定。

## 并发与恢复边界

- 所有公共方法都通过同一个 `sync.Mutex` 串行化；加单、封存、整单退出的检查与提交在同一临界区完成。
- 同一订单并发加入两个开放波次时，第一个请求写入 `assignments` 和波次成员；第二个请求在锁内看到已有归属，返回该归属与 `ErrOrderAssigned`，不会新增成员。
- 返回的 `Wave` 和成员列表均为深拷贝，调用方修改返回值不会污染 assigner 内部状态。
- `Export` 在锁内生成完整 JSON，包含波次状态、封存快照、当前订单明细、逐单已拣行和活动归属；不存在返回半个波次的路径。
- `Restore` 先解析并校验版本、标识唯一性、状态枚举、成员/订单/槽位/行数一致性、快照子集和归属索引；全部通过后才替换内部地图。任何损坏或不一致载荷都返回 `ErrBadSnapshot`，原波次和归属保持不变。

## 验证记录

```bash
go test ./... -count=1
go test -race ./... -count=5
go vet ./...
```

当前工作区 15 个测试全部通过，race 检测无数据竞争，`gofmt` 与 `go vet` 无输出。
