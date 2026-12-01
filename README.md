# batch54-go-app-file-03

模块路径 `gsb/batch54-go-app-file-03`，包名 `task`，源文件 `file_archive_entry_admission.go`，类型 `FileArchiveEntryAdmission`。

## 题面

客服转来一张解压工单：用户上传的素材包里只有一个文件名带路径穿越，整包展开却全部作废，前几个已经写好的文件也一起消失；重新上传后，上一个失败条目占掉的预算没有回来，排在后面的合法文件被挡在门外；运维重启展开进程，已经成功的文件又被写了一遍。工单上写着三行诉求：坏条目只管自己，成功的要留下，重启不能重写。问题落在模块 `gsb/batch54-go-app-file-03` 的 `file_archive_entry_admission.go`，包名 `task`，类型 `FileArchiveEntryAdmission`，负责归档条目逐条准入、立即落盘、失败回滚与部分成功清单。关键方法签名保持如下：

NewFileArchiveEntryAdmission(cfg AdmissionConfig) *FileArchiveEntryAdmission
Config() AdmissionConfig
SetNow(now time.Time)
CreateJob(jobID, archiveName string, declaredEntries int) (AdmissionJob, error)
DeclareBudget(jobID string, entries int, bytes int64, maxDepth int) (AdmissionJob, error)
AdmitEntry(jobID string, spec EntrySpec) (AdmissionEntry, error)
MarkWritten(jobID, entryID string, writtenBytes int64) (AdmissionEntry, error)
CommitEntry(jobID, entryID string) (AdmissionEntry, error)
RollbackEntry(jobID, entryID, reason string) (AdmissionEntry, error)
FinishJob(jobID string, fatal bool) (AdmissionReport, error)
BudgetUsage(jobID string) (Usage, error)
ResumeJob(jobID string) (AdmissionJob, error)
JobState(jobID string) (AdmissionJob, bool)
ListEntries(jobID string) ([]AdmissionEntry, error)
ExportJob(jobID string) ([]byte, error)
RestoreJob(data []byte) error

需要修好的行为：
1. 创建作业要求标识与归档名非空，重复标识返回 ErrJobExists，新作业处于规划中并记录声明的条目数；实际条目多于声明时，多出的按失败登记，不静默忽略，也不动已提交条目。
2. 声明预算要求条目数、字节数与路径深度为正，超过全局硬顶返回 ErrBudgetExceedsLimit；只有规划中的作业可以声明，成功后进入展开中。
3. 准入要求作业处于展开中、条目标识在作业内唯一，并按路径段数检查深度；重复标识返回 ErrEntryExists，作业状态不符返回 ErrJobState。
4. 路径深度超过本次预算返回 ErrDepthExceeded；条目数或已预留字节任一项超顶返回 ErrEntryBudget 或 ErrByteBudget；失败时不得留下半份预留。
5. 准入成功即原子预留字节并把条目置为已准入；已准入但未落盘的条目不对外可见，不出现在成功清单里；清单按准入顺序返回。
6. 登记落盘要求条目已准入，写盘前拒绝绝对路径与上跳段并返回 ErrPathEscape，实际字节不得超过预留值，成功后置为已写入并对外可见。
7. 提交把已写入条目置为已提交；已提交条目不可回滚，回滚返回 ErrCommittedEntry，已提交条目的可见内容不受后续条目失败影响。
8. 回滚只作用于已准入或已写入条目，成功置为已回滚并归还预留字节一次；重复回滚返回 ErrEntryState，归还后同额度的下一条目可以正常准入。
9. 路径穿越、深度超限、预算不足的条目都登记进失败清单，不影响此前已提交条目；两个条目归一化后同名时，后到条目按失败处理，先前条目可见。
10. 收尾分两种：非致命收尾按是否存在失败条目给出已完成或部分完成；致命收尾回滚未提交条目并把作业置为已中止，已提交条目仍可见。
11. 恢复中断作业时，已提交条目原样保留、不重写，处于已准入或已写入的条目按未提交回滚并归还预算，作业回到展开中可继续。
12. 导出保存作业状态、预算、条目状态与可见性；恢复后账目一致，损坏返回 ErrBadSnapshot 且不破坏现有作业。硬性约束：准入、落盘、提交、回滚与收尾在同一临界区完成，预留与归还不能只做一半；每个失败条目只归还一次预算；条目数、展开字节与路径深度三项独立硬顶，任一项触顶都不能绕过。另用一段复跑记录说明失败条目归还预算后的账目，并在说明里写清成功条目为什么不会被失败条目连坐。

## 运行方式

```bash
cd batch54-go-app-file-03
go test ./... -count=1
```

测试位于 `tests/test_file_archive_entry_admission_test.go`，包名 `task`，通过 `impl "gsb/batch54-go-app-file-03"` 引用实现。全程只使用 Go 标准库。
