# 实时通道排障手册：发号、写帧与续传

适用模块：`gsb/batch54-go-app-event-02`，实现文件 `event_sse_frame_writer.go`。

## 接线说明

### 发号路径

- `AllocateEventID`、`WriteEvent`、`BeginFrame`、积压入队和续传判定都在 `EventSseFrameWriter.mu` 的同一临界区内完成，调用方不要在外部再拼装第二个发号器。
- 事件号只从 `nextID` 单调分配；`tailID` 记录当前已见过的最大事件号。连接关闭、帧中止或排空丢弃都不会回退发号器。
- 入积压前先按待写帧的完整字节数检查 `MaxBacklogFrames` 与 `MaxBacklogBytes`，任一触顶直接返回 `ErrBacklogFull`，此时尚未调用发号器。
- `WriteHeartbeat`、`WriteRetry`、`reset` 标记均走控制帧提交路径，不分配事件号、不改游标、不计入 `EventsDelivered`。

### 写帧路径

- `BeginFrame` 只占用写者和暂存 `id`、事件名与 data 行；`CompleteFrame` 才把 `id`、`event`、全部 data 行和结束空行一次性提交到转录并推进游标。查询 `Transcript` 不会看到半帧。
- 帧未完成时，新的 `WriteEvent` 只进入整帧积压队列，不插入当前帧。`CompleteFrame` 提交当前帧后按到达顺序排空积压，积压帧数和字节数归零。
- 同一连接只有一个写者。帧未完成时 `BeginFrame`、`WriteHeartbeat`、`WriteRetry` 返回 `ErrWriterBusy`；`AppendData` 只能作用于当前打开的帧。
- `CloseConnection` 和排空关闭都会丢弃未完成帧与积压，游标停在最后完整事件，投递计数不变；已分配的事件号仍然保持消耗。

### 重连与续传路径

- 将客户端 `Last-Event-ID` 交给 `Resume`。`epochStart <= lastEventID <= tailID` 时返回 `continue`，`ResumeAfter` 即客户端已有游标，服务端从该号之后补齐。
- 小于当前号段起点或大于尾部时返回 `reset`，并即时写出保留 `id: 0` 的 `reset` 标记。该标记不申请事件号、不推进游标、不增加投递计数，只增加 `ResetMarkers`。
- 发号进程重启后必须先调用 `RegisterEpochStart(newStart)`；`newStart <= tailID` 返回 `ErrEpochOverlap`。登记前的号统一按重置处理，新号从 `newStart` 开始。
- `Restore` 会恢复发号起点/下一号/尾部、连接状态、游标、积压、转录与计数。载荷校验全部通过后才整体替换；任何解析或语义错误返回 `ErrBadSnapshot`，现有连接保持不变。

## 半帧处理

1. 先查 `ConnectionState`：若 `State == writing`，记下 `OpenEventID`；再查 `Backlog` 与 `Transcript`。`Transcript` 中只有已写完整帧，未出现结束空行的半帧不会混入。
2. 慢连接期间不要手工把新事件写到当前帧；调用 `WriteEvent` 让其进入积压，保持“整帧入队、整帧排空”。
3. 发送阻塞超过 `BlockTimeout` 后，连接转入 `draining`：新帧一律返回 `ErrConnectionDraining`，积压立即丢弃；排空窗口从阻塞超时点起算，到达 `DrainTimeout` 即关闭。
4. 排空关闭时未完成帧整帧丢弃，游标与投递计数保持最后一次完整帧的状态；不要根据已发出的 `OpenEventID` 回退发号器。
5. 主动中止使用 `AbortFrame`：半帧不落转录、不推进游标，只把连接标记为待重置。下一次事件写出前必须先写重置标记。

## 重置标记处理

- 标记固定为保留号 `id: 0`、事件名 `reset`；若来自 `AbortFrame(reason)`，可带一行 `data: <reason>` 便于排障。标记自身不计投递、不占号。
- 中止后的第一次事件写出会先落 `reset`，再按序写积压和当前新事件；事件号仍按发号器顺序继续，因此客户端可能看到从旧游标到新号之间的跳号，这是预期的“重置后重新同步”。
- 续传请求超出尾部或早于当前号段时，`Resume` 直接写出同一个重置标记。客户端收到后应丢弃旧游标并从后续事件重新建立位置。
- 检查是否重复或错位：`Stats.ResetMarkers` 应随标记增加一次；`LastCompleteEventID` 与 `EventsDelivered` 此时都不应变化。若帧写入计数异常，再核对 `Transcript` 中 `id: 0` 是否位于事件帧之前。

## 现场排查顺序

1. `ConnectionState`：确认是 `online`、`writing`、`draining` 还是 `closed`。
2. `Backlog`：确认帧数/字节是否触顶，积压是否已按序排空。
3. `Stats`：对齐 `EventsDelivered`、`ControlFrames`、`ResetMarkers`、`FramesWritten`。
4. `Transcript`：按完整帧检查 `id`、`event`、data 与结束空行，重点确认没有半帧插入和重置标记位置。
5. `Snapshot`/`Restore`：只在恢复流程中使用；损坏载荷不会改动运行中的连接状态。
