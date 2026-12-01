# 订阅投递闸门说明

本文说明 `event_subscription_verifier.go` 中修订、验证挑战与投递闸门的协作方式。若本文与实现存在歧义，以 `Deliver` / `Deliverable` 返回的 `DeliveryDecision.Revision` 为准。

## 修订何时生效

1. 创建订阅时生成修订 1，状态为 `candidate`，订阅处于 `pending_verification`，生效水位 `ActiveRevision` 为 0。
2. 发起验证会把挑战绑定到订阅当前修订号。挑战只能使用一次，并且在 `ChallengeTTL` 到期后失效；到期本身不会推进状态或生效水位。
3. 只有当前修订号、当前未使用的挑战且挑战未过期时，提交验证结果才会进入判定。通过时该修订记录变为 `active`，`ActiveRevision` 原子推进到该修订，订阅进入 `active`；失败时返回 `ErrVerificationFailed`，订阅回到 `pending_verification`，生效水位保持不变。
4. 更新过滤器要求传入当前修订号，成功后生成下一修订并清空当前挑战。新修订先作为 `candidate` 等待验证，订阅回到 `pending_verification`；旧修订的挑战立即不可用。验证新修订通过后，旧的活动修订记录变为 `superseded`，`ActiveRevision` 推进到新修订。
5. 暂停和恢复只接受当前修订号。暂停不推进生效水位，恢复也不改写修订；恢复后投递判定使用恢复时的同一生效修订号。
6. 所有状态变更都在同一临界区完成。创建、验证、更新、暂停、恢复、归档和投递判定不会看到某次修订更新的一半状态。

## 暂停期事件去了哪里

- 订阅处于 `paused` 时，`Deliver` 不投递事件，而是把事件原样写入该订阅的暂存区。事件 ID 和原序号 `Seq` 均不改写，暂存区按到达顺序保存。
- 单订阅暂存容量不超过 500 条，且受配置值约束。暂存区已满时，丢弃最旧一条并让跳过计数加一，新到达事件仍然入区。
- `Resume` 按暂存顺序返回所有补投事件并清空暂存区。补投事件沿用原序号，订阅回到 `active`；之后 `Deliver` / `Deliverable` 返回恢复时的生效修订号。
- 暂停订阅直接归档时，暂存条目全部清空，并计入跳过计数。归档后暂存查询为空，所有投递及后续变更均被拒绝。

## 跳过计数为什么增加

`SkipCount` 统计被丢弃、不会再补投的事件数：

- 暂停期暂存区已满时，每丢弃一条最旧事件，计数加一。
- 暂停订阅归档时，暂存区中尚未恢复的事件全部丢弃，计数一次性增加相应条数。
- 正常恢复并补投不会增加跳过计数；暂存区未满时不会增加跳过计数。

## 投递判定

- `active`：`Delivered=true`、`Staged=false`，`Revision` 为已提交的 `ActiveRevision`。
- `paused`：`Delivered=false`、`Staged=true`，`Revision` 仍为已提交的 `ActiveRevision`；事件由 `Deliver` 写入暂存区。
- `pending_verification` 或 `verifying`：`ErrNotDeliverable`，不会放行旧修订的投递。
- `archived`：`ErrArchived`；归档后只允许状态、修订、暂存和跳过计数查询。

`Revision` 始终取自一次已提交的生效水位，不混用新旧修订的条件或状态。硬上限为单订阅暂存 500 条、单租户 200 个订阅、挑战有效期 24 小时；配置值超过上限时按上限处理。
