# batch54-go-app-file-08 / file_job_scratch_quota

模块路径：`gsb/batch54-go-app-file-08`
包名：`task`
实现文件：`file_job_scratch_quota.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-file-08` 导入实现）

## 题面

磁盘告警后的第二天，运维在记录本上清出一串作业临时目录：转码作业跑完只删了整个目录，三份通过校验的输出视频和中间文件一起没了；另一个作业把中间切片标成输出，第二天它出现在正式区，下游拿它当成品；崩溃作业留下三百多兆临时目录，谁也不敢删，新作业写不进去。记录本最后一句是：清目录的脚本只看大小，不看产物角色。问题落在模块 gsb/batch54-go-app-file-08 的 file_job_scratch_quota.go，包名 task，类型 FileJobScratchQuota，负责作业临时区的写配额、产物角色标记、结束清理、孤儿认领与过期清空。关键方法签名保持如下：

NewFileJobScratchQuota(cfg ScratchConfig) *FileJobScratchQuota
Config() ScratchConfig
SetNow(now time.Time)
OpenScratch(jobID string) (JobScratch, error)
RegisterArtifact(jobID, name, role string, bytes int64) (ScratchArtifact, error)
MarkRole(jobID, name, role string) (ScratchArtifact, error)
PromoteOutputs(jobID string) (CleanupReport, error)
FinishScratch(jobID string) (CleanupReport, error)
Quota(jobID string) (QuotaState, error)
Artifacts(jobID string) []ScratchArtifact
MarkOrphans() []JobScratch
ClaimOrphan(jobID, claimant string) (JobScratch, error)
ExpireOrphans() []JobScratch
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 开临时区校验标识与并发数：空白返回 ErrInvalidJobID，重复返回 ErrScratchExists，打开中达到 MaxJobs 返回 ErrScratchLimit；新临时区为打开、配额为零并记录创建时刻。
2. 登记先扣配额：配额按产物条数，达到 ArtifactQuota 返回 ErrQuotaExceeded，原有产物保持可读，不得驱逐最旧产物。
3. 登记校验名称、角色与字节数：名称空白或字节为负返回 ErrInvalidArtifact；角色非中间、输出、诊断返回 ErrInvalidRole；同名重复返回 ErrArtifactExists；临时区不存在返回 ErrScratchNotFound。
4. 新产物为已写入并记录登记时刻；MarkRole 只改已写入产物，产物缺失返回 ErrArtifactMissing，角色非法返回 ErrInvalidRole。
5. PromoteOutputs 只提升输出角色，按名称升序返回清单；中间与诊断保持原状态，提升阶段不归还配额。
6. FinishScratch 先提升输出，成功后才删除中间；有输出进入已提升，无输出进入已清理；报告给出提升、删除、保留清单与归还条数；提升因同名占用失败时整批中止，中间不提前删除，作业可重试。
7. 诊断按登记时间从新到旧保留，直到 DiagnosticMax 条或 DiagnosticBytes 字节上限；超限诊断删除，保留项为保留状态。
8. 结束清理归还全部配额；重复结束返回 ErrScratchFinished 且不二次删除；已提升、已清理、已过期或正在结束的临时区不接受新登记。
9. 打开超过 OrphanAfter 未结束的临时区由 MarkOrphans 标为孤儿；未到期、已结束或已认领的不标记。
10. ClaimOrphan 只接受孤儿，认领者空白返回 ErrInvalidClaimant；成功后回到打开并记录认领者，已有产物保持；非孤儿返回 ErrScratchNotOrphan，同一孤儿只允许一个认领者成功。
11. ExpireOrphans 清空未认领的孤儿：产物删除、配额归还、状态已过期；已认领或已结束不受影响，过期后不可再认领。
12. 快照保存临时区状态、产物角色、已用配额与正式区名称占用；恢复后角色、配额与结束语义不变；载荷损坏返回 ErrBadSnapshot 且不替换现有内容。硬性约束：开临时区、登记、标记角色、提升与结束清理在同一临界区完成，结束清理不能看到半个产物清单，同一产物只能被提升一次；作业配额、诊断条数与诊断总字节都是硬上限，超限拒绝而不是驱逐；恢复要么全成要么全不成，产物角色与已用配额不得失真。先把两份中间产物和一份输出走完结束清理，再单独核对配额拒绝与孤儿认领。

## 运行方式

```bash
go test ./...
```
