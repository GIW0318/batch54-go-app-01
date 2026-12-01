# batch54-go-app-req-06 / req_shed_level_table

模块路径：`gsb/batch54-go-app-req-06`
包名：`task`
实现文件：`req_shed_level_table.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-req-06` 导入实现）

## 题面

容量评审会的投影上只剩一张三列的表：档位、准入比例、在飞上限。运维照着这张表手工改网关开关，很快乱了：比例已经降到五成，在飞计数却还按旧上限放行；值班长把危急调回正常，半分钟后一条旧指令又把网关推回危急；已经进场的请求在切档瞬间被一起撤掉，调用方先收到成功再收到失败。表还在，执行顺序和计数口径却各说各话。问题落在模块 gsb/batch54-go-app-req-06 的 req_shed_level_table.go，包名 task，类型 ReqShedLevelTable，负责把外部下发的减载档位执行准确，并在准入时核对比例与在飞上限。关键方法签名保持如下：

NewReqShedLevelTable(cfg ShedConfig) *ReqShedLevelTable
Config() ShedConfig
SetNow(now time.Time)
ApplySignal(sig LevelSignal) (SignalAck, error)
CurrentLevel() string
Generation() uint64
Table() []ShedLevel
Admit(reqID string) (Admission, error)
Release(reqID string) error
InFlight() int
Signals() []LevelSignal
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 初始档位为正常、代际为零；Table 按正常、警戒、严重、危急的顺序返回配置行副本，调用方改动不影响内部状态。
2. 档位信号必须带代际：代际不大于当前值的信号只写入审计，返回未生效并标记 stale_generation；代际更大时切换当前档位并记录生效时刻。
3. 档位值不在表内时返回 ErrUnknownLevel，当前档位与审计都不变；来源与签发时刻原样入审计，审计条数超过配置上限时淘汰最旧。
4. 准入先取当前档位这一行，再同时核对准入比例与在飞上限；在飞已达上限时返回拒绝，LimitItem 为 in_flight，Reason 同时写出命中的档位与限制项。
5. 比例按累计额度判定：每次判定累加本档比例，额度达到一百才放行一次并扣减；比例为零时全部拒绝，比例为一百时只受在飞上限约束。
6. 放行记录请求标识并使在飞加一；Release 只接受当前在飞的请求，未知或已释放的标识返回 ErrNotAdmitted，在飞计数不得减到负数。
7. 切档只改变后续准入的判定依据，已在飞的请求不撤销、不重判，在飞计数也不因切档清零；切档后新请求按新档位的比例与上限判定。
8. 请求标识为空白时返回 ErrInvalidRequestID；判定结果带当时档位、代际与判定时刻，拒绝原因供客服解释。
9. 并发准入与释放交错时，判定只依赖同一临界区内已提交的在飞计数，放行数不得超过当前档位的在飞上限，同一请求只产生一条判定。
10. 快照保存当前档位、代际、在飞请求集合、各档比例额度与信号审计；恢复后档位、计数与审计一致，已放行请求仍可释放。
11. 快照载荷损坏时返回 ErrBadSnapshot，当前档位、在飞集合与审计都保持原样。
12. 同一代际的档位信号被重复下发时，不重新计算生效时刻，只作为重复记录进审计。硬性约束：档位信号只认更大代际，旧代际进审计不进判定；比例与在飞上限同表同判定一起检查；准入、释放、切档与快照在同一临界区完成，导出不得看到半更新的在飞集合；每档比例额度、在飞上限与审计条数都是硬顶。本次交付把档位表、准入判定与在飞计数三条线一起收口：信号代际的先后、拒绝原因的具体项、切档时在飞请求的去向都要能从返回值里看出来。

## 运行方式

```bash
go test ./...
```
