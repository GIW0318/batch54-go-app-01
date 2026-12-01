# batch54-go-app-event-02 / event_sse_frame_writer

模块路径：`gsb/batch54-go-app-event-02`
包名：`task`
实现文件：`event_sse_frame_writer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-event-02` 导入实现）

## 题面

值班手册的实时通道排障页上，最近补了三条新记录：一次心跳之后客户端游标前进了十几位，重连时直接跳过一段事件；一次慢连接把新帧写进了尚未收尾的帧里，客户端解析出一段半截数据；还有一次发号进程重启，新旧号段接在一起，客户端拿到重复编号后整段丢弃。问题落在模块 gsb/batch54-go-app-event-02 的 event_sse_frame_writer.go，包名 task，类型 EventSseFrameWriter，负责发号、逐连接写帧、心跳与续传判定。关键方法签名保持如下：

NewEventSseFrameWriter(cfg SSEConfig) *EventSseFrameWriter
Config() SSEConfig
SetNow(now time.Time)
OpenConnection(connID string) (SSEConnection, error)
CloseConnection(connID string) (SSEConnection, error)
ConnectionState(connID string) (SSEConnection, error)
AllocateEventID() int64
RegisterEpochStart(start int64) error
WriteEvent(connID, event string, data []string) (SSEFrame, error)
BeginFrame(connID, event string) (SSEFrame, error)
AppendData(connID, data string) (SSEFrame, error)
CompleteFrame(connID string) (SSEFrame, error)
AbortFrame(connID, reason string) (SSEFrame, error)
WriteHeartbeat(connID string) (SSEFrame, error)
WriteRetry(connID string, retryMillis int) (SSEFrame, error)
Resume(connID string, lastEventID int64) (ResumeResult, error)
LastCompleteEventID(connID string) (int64, error)
Backlog(connID string) (BacklogInfo, error)
Stats(connID string) (SSEStats, error)
Transcript(connID string) ([]string, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 建立连接校验标识：空白返回 ErrInvalidConnectionID，重复返回 ErrConnectionExists；新连接为空闲、游标为零；关闭后的连接不再接受写入，重复关闭返回 ErrConnectionClosed。
2. 事件号由进程内唯一发号器单调分配；写出一条完整事件帧后该连接游标推进到该号，投递计数加一，发号器不因关闭连接而回退。
3. 心跳与 retry 指令属于控制帧：不申请事件号，不推进游标，不增加投递计数，只增加控制帧计数。
4. 一帧由 id、事件名、若干 data 行与结束空行组成；结束空行写出后才算完整，写出前查询游标不前进，只有完整帧才推进游标。
5. 开始写帧时写者被占用，同一连接同一时刻只有一个写者；期间到达的新事件进入积压队列，不插入正在写的帧，恢复后按到达顺序整帧写出。连接状态在空闲、写出中、排空与关闭之间转移。
6. 积压按帧数与字节数双顶：任一触顶返回 ErrBacklogFull，且不占用事件号；完成当前帧后按序排空积压，积压归零。
7. 关闭连接时未写完的帧整帧丢弃，游标停在最后完整帧，投递计数不变；已排队的帧一并丢弃。
8. 帧被中止后，该连接下一次写事件前先写出一个保留 id 的重置标记；重置标记不占号、不推进游标、不计入投递计数，只计重置次数。
9. 续传请求携带的上次事件号落在发号器可见范围内时返回继续，从该号之后补齐；超出尾部或早于当前号段起点时返回重置并下发重置标记。
10. 发号器重启后必须显式登记新号起点，起点不大于当前尾部返回 ErrEpochOverlap；新起点之前的号一律按重置处理，新号从登记起点开始分配。
11. 写出阻塞超过配置时限的连接进入排空：拒绝新帧、丢弃积压；排空时限到达后连接关闭，未完成帧整帧丢弃，游标不动。
12. 导出保存发号器起点、尾部、各连接游标、积压与计数；恢复后新号从原尾部之后继续，续传判定与恢复前一致；载荷损坏返回 ErrBadSnapshot 且现有连接不变。硬性约束：发号与写帧在同一临界区协调，同一连接任何时刻只有一个写者；控制帧与重置标记绝不占用事件号；积压帧数、积压字节数、阻塞时限与排空时限都是硬上限；恢复要么全成要么全不成，已写完的游标不得回退。交付时留下发号、写帧、重连三条路径的接线说明，并把半帧与重置标记的处理补进那页排障手册。

## 运行方式

```bash
go test ./...
```

交付文档：`docs/realtime-channel-runbook.md`（发号、写帧、重连三条路径的接线说明，以及半帧与重置标记的排障口径）。
