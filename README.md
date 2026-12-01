# batch54-go-app-cache-09 / cache_entry_accounting

模块路径：`gsb/batch54-go-app-cache-09`
包名：`task`
实现文件：`cache_entry_accounting.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-cache-09` 导入实现）

## 题面

月末的容量核对表上，三行数字对不上：覆盖写入那一行显示总量比上月少了六单位，账单里却仍在增长；过期回收与显式删除各扣一次，总量成了负数；一批超时重试的写入还留下看不见的半条占用。财务只问一句：这套账按什么记。问题落在模块 gsb/batch54-go-app-cache-09 的 cache_entry_accounting.go，包名 task，类型 CacheEntryAccounting，负责按条目身份而不是按键记录占用，并让覆盖、过期、删除三条路径各自只释放一次。关键方法签名保持如下：

NewCacheEntryAccounting(cfg AccountingConfig) *CacheEntryAccounting
Config() AccountingConfig
BeginWrite(key string, size int64) (EntryReservation, error)
CommitWrite(key string, writeSeq uint64) (EntryRecord, error)
AbortWrite(key string, writeSeq uint64) error
Overwrite(key string, size int64) (OverwriteResult, error)
Expire(key string, writeSeq uint64) (ReleaseResult, error)
Delete(key string, writeSeq uint64) (ReleaseResult, error)
Usage() UsageStats
EntryState(key string, writeSeq uint64) (EntryRecord, bool)
Records() []EntryRecord
Leaks() []EntryRecord
ScanUncommitted() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开始写入校验键与大小：空白键返回 ErrInvalidKey，非正大小返回 ErrInvalidSize，超过单条上限返回 ErrEntryTooLarge；预留后超过总占用上限返回 ErrCapacityExceeded，未释放条目数到顶返回 ErrEntryLimit；任一触顶都拒绝新条目。
2. 提交写入按键与写入序号定位记录，找不到返回 ErrWriteNotFound；提交后条目进入占用中，占用条目数与字节各加一、预留字节相应减少；中止写入退回预留字节并把记录置为已释放、原因记为 aborted，对已提交记录中止返回 ErrStateConflict。
3. 覆盖同一键先登记新条目再释放旧条目，返回释放前后字节与新旧写入序号；总量变化等于新旧字节之差，旧条目仍可按原写入序号查到，原因记为 overwritten。
4. 覆盖的新条目超过单条上限返回 ErrEntryTooLarge，超过总占用上限返回 ErrCapacityExceeded；两种拒绝都不改变旧条目与总量。
5. 过期按身份释放，返回是否本次释放、是否此前已释放以及前后字节；同一身份再次过期只返回已释放不再扣减，原因记为 expired。
6. 删除与过期共用同一套身份判定，原因记为 deleted；先过期后删除只发生一次释放，释放计数只加一次，总占用不得为负。
7. 写入序号与键一起构成身份：用错误的序号过期或删除返回 ErrWriteNotFound，同键其他写入序号不受影响；已释放身份再次释放返回已释放标记而不是报错。
8. 查询条目状态返回占用中或已释放并带上释放原因；已释放条目保留键、写入序号与字节数。
9. 覆盖与过期同时作用于同键时，以先取得写入序号的一方为准，另一方按已释放处理，总量只扣一次；删除后再次写入同键必须分配新的写入序号，旧序号不复用。
10. 启动扫描清理未提交记录并返回条数，预留字节归零、已提交条目不受影响；扫描前读到未提交身份按写入中返回且不计入占用。
11. 写入序号只增不回；快照保存每条记录的身份、状态、字节与序号，恢复后已释放条目不得变回占用中；载荷损坏返回 ErrBadSnapshot 且现有记录不变。硬性约束：开始写入、提交、覆盖、释放与扫描在同一临界区完成，同键覆盖的新旧交换不能被并发释放看到中间态；释放按身份幂等，重复释放不得重复冲账；导出不得看到半释放的条目表，恢复要么全成要么全不成；单条目、总占用与条目数三个上限都是硬顶。

## 运行方式

```bash
go test ./...
```
