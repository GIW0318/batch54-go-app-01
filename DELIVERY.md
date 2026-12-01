# 交付说明：batch54-go-app-notify-05 / notify_reply_thread

- 实现文件：`notify_reply_thread.go`（包名 `task`，类型 `NotifyReplyThread`），题面给出的全部关键方法签名与导出标识符（错误哨兵、状态/原因常量、`ThreadConfig/Thread/Reply/PendingReply` 字段）保持不变。
- 用例：`tests/test_notify_reply_thread_test.go` 原样未改，包内 15 个用例全部通过；`go vet ./...`、`gofmt -l .`、`go test -race ./...` 均干净。
- 运行：在仓库根目录执行 `go test ./...`。本沙箱默认 `GOCACHE` 指向只读目录时，用 `GOCACHE=/tmp/go-build-cache go test ./...`。
- 另在交付树外（`/tmp/edgecheck`，replace 指向本模块）编写了 16 个补充边界用例并以 `-race` 通过，覆盖同刻排序、引用链命中封闭/满额不回退、过期归档、快照坏载荷原子性、并发去重等题面未直接断言的行为；验证脚本未放入交付树，避免与评测用例的 helper 同名冲突。

## 一、标识链与待归池三出口示意

匹配只认消息标识链（`ParentID` 直接父标识 + `References` 引用链），主题、渠道、发件人一律不参与归属；客户端改写主题不会断链。

```text
                          发件/通知侧（SendNotice）
  ┌────────────────────────────────────────────────────────────────────┐
  │ SendNotice("notice-1", subject, "msg-1")                            │
  │   校验 noticeID/messageID 非空白 → 通知不重复 → messageID 全局不冲突   │
  │   建线程：State=awaiting_reply, ReplyCount=0,                        │
  │           MessageIDs=[ "msg-1" ]   ← 标识表只含原始标识               │
  │   索引：index["msg-1"]="notice-1"；born["msg-1"]=CreatedAt          │
  └───────────────────────────────┬────────────────────────────────────┘
                                  │ 标识链（只传 id，不传主题）
                                  ▼
  回信侧（RecordReply(replyID, parentID, references, subject, channel)）
  ┌────────────────────────────────────────────────────────────────────┐
  │ 0) replyID 已存在？──是──▶ 原样返回第一条记录（跨邮件/网页渠道幂等，  │
  │                            计数与状态不变；同物理信被重新编号成新 id   │
  │                            时 replyID 不同，按两条记录分别落库）       │
  │ 1) 直接父：parentID 命中 index/线程标识表？                           │
  │ 2) 否则 references 从【后向前】扫描，取第一个已知标识命中的线程；      │
  │    一旦命中（含被闸门拦下）就不再向更早引用回退                        │
  │ 3) 准入闸门（同一临界区内连续判定）：                                  │
  │      线程未 closed ?  ReplyCount < MaxRepliesPerThread ?              │
  │      线程内仍保留的回复标识数 < MaxReplyMessageIDs ?                  │
  └──────┬───────────────────────────────────────────────┬─────────────┘
         │ 全部满足                                       │ 无命中 / 闸门不满足
         ▼                                               ▼
  归入线程（ReplyStateThreaded）              ┌──────────────────────────────┐
  · Reply.NoticeID=notice-1, BoundAt=now      │        待归池 Pending         │
  · Thread.ReplyCount++，State=replied         │  Reply.State=pending 全量留存 │
  · replyID 追加进 MessageIDs / index / born   │  ListPending 排序：           │
  · 归属与计数在 n.mu 同一临界区完成            │  ReceivedAt 升序，同刻        │
  · 同一 replyID 只归一个线程                  │  ReplyID 升序                │
         ▲                                     │  Reason 四选一：              │
         │                                     │   no_parent（完全无父消息）   │
         │                                     │   thread_closed（线程已关闭） │
         │                                     │   thread_full（回复数硬顶）   │
         │                                     │   id_budget（标识预算用尽）   │
         │                                     └───┬───────┬──────────┬─────┘
         │                                         │       │          │
```

待归池的三个出口（与题面要求一一对应）：

```text
   出口① 父消息迟到                         出口② 线程关闭
   ResolveThread(messageID)                 CloseThread(noticeID)
   ─────────────────────────               ─────────────────────────
   · messageID 不在索引 → ErrMessageIDNotFound，池不变
   · 链(ParentID+References)含该 id 的       · 置 State=closed、记 ClosedAt；
     pending 回复按(接收时刻,ReplyID)排序      重复关闭 → ErrThreadClosed
     逐条绑回 index 所属原线程                · 关闭后到达的回复命中原线程：
   · 每条 ReplyCount 只 +1，replyID 入表      进池 reason=thread_closed，
   · 返回本次绑定条数；重复 Resolve 不重复计数 记录不消失、计数不变
   · 恢复快照后该出口依然可用                 · 该线索不再自动归属、不回退；
                                             池内 thread_closed 记录可经
                                             人工侧门 BindOrphan 救回，
                                             或走出口③到期归档
         │                                         │
         ▼                                         ▼
   ReplyState=threaded                     已关闭线程留档（closed + ClosedAt
   （回到正常回复堆，Replies 按绑定时刻升序）   与全部记录保留，GetThread/GetReply
                                             随时可查）

   出口③ 保留窗口到期
   Expire(now)，保留窗口 = ThreadConfig.MessageRetention
   ────────────────────────────────────────────────────────────────
   · age ≥ retention 的标识从线程 MessageIDs、born 与全局 index 清理
     （返回本次清理的标识数；重复调用幂等，第二次返回 0）
   · 父标识在本次被清理的 pending 回复【不丢弃】，只置 ReplyState=archived
   · 归档以保留窗口为准；archived 仍可 GetReply 查询，但离开 ListPending，
     BindOrphan 对 archived 返回 ErrReplyNotPending
   · 从未进入标识表的父消息（通知始终未补录）不会被过期清理，其待归回复
     继续留在池中等待出口①或人工侧门

   人工侧门（题面第 7 条，独立于三出口）：
   BindOrphan(replyID, noticeID)
   · replyID 不存在 → ErrReplyNotFound；reply 非 pending（已 threaded/
     已 archived）→ ErrReplyNotPending；noticeID 不存在 → ErrNoticeNotFound
   · 校验通过即在同一临界区归入并计数（操作员显式裁决，含封闭/满额线索）
```

快照回路：`Snapshot()` 序列化线程（含 `MessageIDs` 标识表、每个标识的入表时刻 `message_born`、`reply_order` 绑定顺序）、全局 `message_index`、全部回复记录（含 `reason`）与待归池（`pending`，snake_case JSON，带 `schema=1`）。`Restore` 先把载荷解析并校验到全新 map（schema、状态枚举、标识/回复唯一、计数与 `reply_order` 一致、threaded 回复归属一致、pending 与池清单一致、索引无跨线程冲突），全部通过后才在锁内整体替换；任何损坏返回 `ErrBadSnapshot`（`errors.Is` 可命中），现网线程/索引/回复/池保持不变——恢复要么全成要么全不成。恢复保留接收方的 `cfg` 与时钟，关闭状态、`ClosedAt`、计数、待归原因均保持，之后出口①③照常工作。

## 二、十二条行为与实现要点 / 用例对应

| 需求 | 实现要点 | 包内用例 |
| --- | --- | --- |
| 1 通知校验与建线程 | 空白 `noticeID`→`ErrInvalidNoticeID`、空白 `messageID`→`ErrInvalidMessageID`；通知重复→`ErrNoticeExists`；messageID 跨通知复用→`ErrMessageIDConflict`；新线程 `awaiting_reply`、计数 0、`MessageIDs=[原始标识]`、`CreatedAt`=时钟 | `TestSendNoticeCreatesAwaitingThread`、`TestSendNoticeRejectsSharedMessageID` |
| 2 回复标识去重 | 以 `ReplyID` 为唯一键，命中即返回首条记录副本（含原 channel/时刻），不再路由、计数不变 | `TestDuplicateReplyAcrossChannelsCountsOnce` |
| 3 直接父归属 | 先查 `ParentID` 的全局索引且属本线程；开放且两个预算未满才 `attachLocked`：计数+1、状态转 `replied`、`ReplyID` 进标识表 | `TestDirectParentReplyAttaches`、`TestReferenceChainRoutesToKnownAncestor` |
| 4 引用链与命中即止 | 直接父未命中才按 `References` 逆序匹配；首个命中线程若 closed/满/预算尽，记对应原因入池，不继续更早回退 | `TestReferenceChainRoutesToKnownAncestor`；补充用例 `TestEdgeChainHitBlockedNoFallback`、`TestEdgeDirectParentClosedPrecedesChain` |
| 5 无父入池、主题不参与 | 链上无任何已知标识 → pending/`no_parent`，不建线程不丢弃；subject 相同但 id 不匹配照样入池 | `TestUnknownParentGoesPending`、`TestSubjectAloneDoesNotRoute` |
| 6 迟到父消息解析 | `ResolveThread(id)` 匹配链含该 id 的 pending 回复并绑回所属线程，每条计数一次；id 不存在→`ErrMessageIDNotFound` 且池不变；重复解析不重复计数 | `TestLateParentResolvesPendingReply`、`TestResolveUnknownMessageRejected`；补充 `TestEdgeResolveBindsMultipleInOrder` |
| 7 人工绑定 | `BindOrphan` 只接受 pending；成功归入计数；已归入/已归档→`ErrReplyNotPending`；通知不存在→`ErrNoticeNotFound`；未知回复→`ErrReplyNotFound` | `TestBindOrphanManual`；补充 `TestEdgeBlankReplyAndUnknownBind`、`TestEdgeExpireArchivesPendingParentCleaned` |
| 8 关闭线程 | `CloseThread` 置 `closed` 与 `ClosedAt`；重复关闭→`ErrThreadClosed`；关闭后命中回复入池 `thread_closed` 且记录/计数保留 | `TestClosedThreadSendsRepliesToPending`；补充 `TestEdgeBindOrphanClosedThreadAllowed` |
| 9 硬上限溢出 | 回复数≥`MaxRepliesPerThread`→`thread_full`；线程内仍保留的回复标识数≥`MaxReplyMessageIDs`→`id_budget`；新回复入池，不挤掉已有回复 | `TestReplyCapOverflowGoesPending`、`TestReplyMessageIDBudgetOverflow` |
| 10 排序 | 待归池 `ReceivedAt` 升序、同刻 `ReplyID` 升序；线程回复按绑定时刻稳定升序（同刻保持绑定追加顺序） | `TestPendingListOrderedByReceipt`；补充 `TestEdgePendingTieBreakReplyID` |
| 11 快照/恢复 | 四类状态全量序列化；恢复后待归可再绑定、关闭态与计数保持；截断/坏 JSON/校验不一致→`ErrBadSnapshot` 且旧数据不动 | `TestSnapshotRestoreKeepsThreadsAndPending`；补充 `TestEdgeSnapshotRestoreLifecycleAndBadPayloads`、`TestReproAtomic` |
| 12 重编号与保留到期 | 去重只认 `ReplyID`，两渠道新编号即两条记录；`Expire` 按保留窗口清理超龄标识，其父被清理的 pending 回复转 `archived` 而非丢弃 | 补充 `TestEdgeRenumberedChannelsSeparateRecords`、`TestEdgeExpireArchivesPendingParentCleaned`、`TestEdgeExpireDoesNotArchiveUnrelatedPending`、`TestEdgeSnapshotRestoreThenExpireArchive` |
| 并发/原子性 | 单把 `sync.Mutex` 覆盖所有公开方法；归属判定+计数+索引+入序在同一临界区；导出切片均返回拷贝；64 协程同 `ReplyID` 只落一条、32 协程同通知只成一条 | `go test -race ./...`；补充 `TestEdgeConcurrentRecordAndResolve`、`TestEdgeConcurrentSameReplyIDDedup`、`TestEdgeConcurrentSameNoticeSend` |

## 三、几个裁决口径

- **标识预算口径**：`MaxReplyMessageIDs` 限制的是“单通知保留的回复标识数”，通知自身的原始 `MessageID` 是锚点、不占该预算；每个成功归入的回复把自己的 `ReplyID` 加入标识表，预算按线程当前仍在表内（未被保留期清理）的回复标识计数。因此题面 `MaxReplyMessageIDs:1` 时第一条回复可归入并让其 `ReplyID` 可供 `reply-2` 直接父引用，第二条因预算尽记 `id_budget`，与给定用例一致。
- **`Expire` 返回值**：返回本次从标识表清理的消息标识数（与方法注释 “removes message ids older than the retention window” 及本批 `Expire` 惯例一致）；归档回复数是同一遍扫描的副作用，归档以“该回复链上的父标识在本次被清理”为准，重复执行幂等。
- **人工/补偿路径不受自动准入闸门拦截**：`ResolveThread`（父消息迟到补偿）与 `BindOrphan`（操作员绑定）是显式恢复动作，按题面第 6、7 条成功即归入并计数；第 9 条的硬上限约束的是 `RecordReply` 自动归属路径——超限回复一律先进池，绝不挤掉已有记录。
- **时钟**：`SetNow` 注入确定性时钟；未调用时回退 `time.Now()`。快照不保存/不覆盖接收方时钟与配置，恢复到同配置的新实例后行为连续。

## 四、验证结果

```text
$ GOCACHE=/tmp/go-build-cache go test ./... -count=1 -v
... 15/15 给定用例 --- PASS（含 TestSnapshotRestoreKeepsThreadsAndPending 的坏载荷原子性断言）
ok  gsb/batch54-go-app-notify-05/tests

$ GOCACHE=/tmp/go-build-cache go test -race ./... -count=1
?   gsb/batch54-go-app-notify-05             [no test files]
ok  gsb/batch54-go-app-notify-05/tests       （race 干净）

$ go vet ./...        # 无输出
$ gofmt -l .          # 无输出
$ go build ./...      # 通过

交付树外补充边界套件（/tmp/edgecheck，16 用例）：go test -race ./... 全部 PASS
```
