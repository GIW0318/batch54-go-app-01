# batch54-go-app-file-01

## 题面

财务把本月的隔离存储账单发过来时，运维发现同一份发布会素材被算成了十几份：四个租户反复上传同一个文件，每次上传都新建一条扫描任务，也都占了一份隔离容量。更麻烦的是扫描器从第一版升到第二版以后，一份已经判过干净的可执行文件仍然按旧结论放行，而它明明属于高风险类目。问题落在模块 `gsb/batch54-go-app-file-01` 的文件 `file_digest_scan_registry.go`，包名 `task`，核心类型 `FileDigestScanRegistry`。关键方法签名保持不变：
NewFileDigestScanRegistry(cfg ScanConfig) *FileDigestScanRegistry
Config() ScanConfig
SetNow(now time.Time)
RegisterUpload(req UploadRequest) (DigestEntry, error)
StartScan(digest string) (ScanTask, error)
ScanTaskFor(digest string, version int) (ScanTask, bool)
AdvanceScannerVersion() (int, error)
ReportVerdict(digest string, version int, kind string) (DigestEntry, error)
VerdictFor(digest string) (DigestVerdict, error)
ReleaseUpload(digest, tenantID string) (DigestEntry, error)
QuarantineBytes() int64
Evict(digest string) error
EntryState(digest string) (DigestEntry, bool)
Refs(digest string) []UploadRef
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 登记上传校验摘要、租户、声明类型与字节数，同一摘要只建一条摘要条目，容量按唯一摘要字节计；重复上传只增加引用，不重复占额。
2. 同一摘要同一扫描器版本只允许一个扫描任务，重复启动返回同一个任务；摘要不存在返回 ErrDigestNotFound，感染态摘要返回 ErrDigestInfected。
3. 扫描任务记录摘要、扫描器版本与创建时刻，摘要从待扫描进入扫描中；不同摘要或不同版本各自独立建任务。
4. 回报结论要求版本等于当前扫描器版本，版本不符返回 ErrVersionMismatch；没有对应版本的扫描任务返回 ErrScanTaskNotFound。
5. 结论为干净或感染分别把摘要置为干净、感染，并记录所用扫描器版本；查询裁决返回状态、结论、版本与风险级别，未扫描或扫描中返回空结论。
6. 推进扫描器版本后，高风险类目下按旧版本判干净的摘要转为待重扫，版本查询仍显示旧结论版本；重新启动扫描并回报新版本结论后恢复干净。
7. 低风险类目的旧版本结论可以沿用，但查询结果必须带出所用版本；高风险类目不得沿用旧版本放行。
8. 释放上传引用只移除对应租户的引用；仍有其他引用时摘要继续可读，隔离容量不变。
9. 最后一个引用释放后摘要进入可驱逐且容量归还；驱逐无引用摘要成功，驱逐仍有引用的摘要返回 ErrDigestInUse。
10. 感染结论后新上传登记被拒，并返回 ErrDigestInfected；已有引用不被立即删除，仍可按只读方式查询感染结论。
11. 风险级别取该摘要所有登记声明类型中最严格的一档；扫描中途有更严格类型登记时，结论按更严格档位裁决。
12. 快照保存摘要条目、引用集合、扫描任务、结论版本与当前扫描器版本，恢复后容量与引用计数一致；载荷损坏返回 ErrBadSnapshot 且现有登记不变。硬约束：同一摘要的引用增减、任务合并、结论落库与容量归还在同一临界区完成，并发登记同一摘要只能产生一个扫描任务且容量只计一次；高风险结论只在当前扫描器版本有效；隔离容量与引用计数必须同时收敛，不能出现容量已归还但引用还在的情况。账单要能按唯一摘要逐条解释：每个摘要一行，写清引用数、占用字节、结论版本和是否待重扫。把上传次数当成计费单位，账单就永远对不上。

## 运行方式

```bash
go test ./...
```

模块路径 `gsb/batch54-go-app-file-01`，包名 `task`，源码文件 `file_digest_scan_registry.go`，测试位于 `tests/test_file_digest_scan_registry_test.go`。只使用标准库。
