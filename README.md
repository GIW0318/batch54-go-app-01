# batch54-go-app-file-05

- 模块路径：`gsb/batch54-go-app-file-05`
- 包名：`task`
- 源文件：`file_retention_pruner.go`
- 核心类型：`FileRetentionPruner`

## 题面

季度审计翻到一张清理任务工单：某份合同的第四版还在审计保留名单里，夜间任务却按版本号从旧到新删到只剩最新两版，审计链当场断掉；另一次，候选清单生成后有人给第二版加了保留标记，执行时仍照旧清单删除；还有一次恢复请求直接改写第一版内容，恢复出的文件在历史里找不到来源。问题落在模块 gsb/batch54-go-app-file-05 的 file_retention_pruner.go，包名 task，类型 FileRetentionPruner，负责维护保留策略、裁剪候选、执行前复核与恢复派生。关键方法签名保持如下：

NewFileRetentionPruner(cfg RetentionConfig) *FileRetentionPruner
Config() RetentionConfig
SetNow(now time.Time)
CreateFile(fileID string) (FileRecord, error)
SetPolicy(fileID string, policy RetentionPolicy) (FileRecord, error)
AddVersion(fileID, content string) (FileVersion, error)
HoldVersion(fileID string, version int, reason string) (FileVersion, error)
ReleaseHold(fileID string, version int) (FileVersion, error)
PlanPrune(fileID string) (PrunePlan, error)
ExecutePrune(fileID string) (PruneResult, error)
VersionState(fileID string, version int) (FileVersion, bool)
Versions(fileID string) []FileVersion
RestoreVersion(fileID string, version int) (RestoreRecord, error)
RestoreSource(fileID string, newVersion int) (int, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 创建文件校验标识，空白返回 ErrInvalidFileID，重复返回 ErrFileExists；新增版本内容不得为空，空内容返回 ErrInvalidContent，版本号自增，首个版本为一并成为头版本。
2. 单文件版本数到顶返回 ErrVersionLimit；对不存在的文件新增版本返回 ErrFileNotFound，版本标识不存在返回 ErrVersionNotFound。
3. 保留策略由最近版本数与最小保留天数组成，前者小于一或后者为负返回 ErrInvalidPolicy；策略变更只影响之后生成的候选，不改写已有版本状态。
4. 生成候选时，头版本、带保留标记的版本、被派生版本引用的来源版本都不进入候选；最近版本数与最小保留天数按并集保护，命中任一条件即受保护，不得按交集多删。
5. 候选生成后对应版本进入可裁剪状态并记录清单与当时策略；再次生成时落选的旧候选回到正常状态，清单整体替换而非叠加。
6. 执行裁剪必须先有候选清单，没有清单返回 ErrNoPlan；清单执行一次后即作废，重复执行返回 ErrNoPlan。
7. 执行时逐项复核：已被裁剪、已成为头版本、清单生成后新增保留标记或已成为派生来源的，逐条跳过并写明原因，其余按清单裁剪；跳过者回到正常状态。
8. 裁剪成功清除版本内容、记录裁剪时刻并进入已裁剪；已裁剪版本不参与后续保留计算，也不再可读。
9. 恢复只能从可读版本派生：新版本号为当前最大版本加一，内容复制自来源，记录来源版本号并成为新头版本；来源版本内容、状态与裁剪资格不变，新版本按当前策略重算保留期限，不继承来源保留期。
10. 对已裁剪版本发起恢复一律返回 ErrVersionPruned，不生成新版本；版本数到顶时恢复返回 ErrVersionLimit，原文件不变。
11. 保留标记只能加在可读版本上，已裁剪返回 ErrVersionPruned；重复加标记返回 ErrAlreadyHeld，解除未标记版本返回 ErrNotHeld，标记与解除立即影响后续候选。
12. 快照保存版本、内容、状态、标记、裁剪时刻与来源；恢复后已裁剪版本仍为已裁剪，恢复请求继续被拒，载荷损坏返回 ErrBadSnapshot 且现有文件不变。硬性约束：生成候选、复核与裁剪在同一临界区完成，同一版本同一时刻只能处于一种状态；导出不得看到半裁剪的文件，恢复要么全成要么全不成，重启后已裁剪版本不得复活；单文件版本数与候选范围都是硬上限。

## 运行方式

在题目目录内执行：

```
go test ./... -count=1
```

Go 1.23，仅使用标准库，无外部依赖。
