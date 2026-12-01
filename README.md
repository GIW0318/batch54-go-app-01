# batch54-go-app-config-02 / config_change_set_timetable

模块路径：`gsb/batch54-go-app-config-02`
包名：`task`
实现文件：`config_change_set_timetable.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-config-02` 导入实现）

## 题面

配置中心的发布单被压成一页排期表，表头只有六列：组号、键清单、生效时刻、组版本、组状态、提交序号。值班同学按这六列复盘了两件事：一个包含三个键的组到点后只切了两个键，第三个键写入失败，留下了半组新值；另一个组里有键在排期后被单独修订，到了生效时刻旧目标值又把新修订盖了回去。问题落在模块 gsb/batch54-go-app-config-02 的 config_change_set_timetable.go，包名 task，类型 ConfigChangeSetTimetable，负责组建、排期、整组取消、单键修订、推进到期组与重启补推进。关键方法签名保持如下：

NewConfigChangeSetTimetable(cfg TimetableConfig) *ConfigChangeSetTimetable
Config() TimetableConfig
SetNow(now time.Time)
BuildSet(setID string, targets map[string]string) (ConfigChangeSet, error)
Schedule(setID string, effectiveAt time.Time, version int) (ConfigChangeSet, error)
CancelSet(setID string) (ConfigChangeSet, error)
ReviseKey(key, value string) (KeyRevision, error)
DeleteKey(key string) error
Advance(now time.Time) (AdvanceReport, error)
Value(key string) (string, bool)
Values() map[string]string
SetState(setID string) (ConfigChangeSet, bool)
PendingSets() []ConfigChangeSet
KeyOwner(key string) (string, bool)
RebuildIndex() error
Export() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 组建校验组号、键清单与目标值：空白组号返回 ErrInvalidSet，重复组号返回 ErrSetExists，键清单为空返回 ErrEmptySet，键数超过单组上限返回 ErrSetTooLarge，空白键或空白值返回 ErrInvalidKey；新组为草稿、版本为零、键清单排序保存。
2. 排期只接受草稿组：版本非正返回 ErrInvalidVersion，生效时刻不晚于当前时刻或超过最长提前量返回 ErrInvalidScheduleTime；成功后组为已排期并记下版本与时刻。
3. 同一键同一时刻最多属于一个待生效组，排期时逐键校验；冲突返回 ErrKeyConflict，本组保持草稿，占用键仍归先排期的组。
4. 取消只对已排期组生效：整组转已取消并释放全部键占用；对已生效或其他状态取消返回 ErrStateConflict。
5. 组生效必须原子：到期推进时组内所有键一起切换为目标值，或一个都不切换；推进成功后组为已生效，记录生效时刻，重复推进不再应用同一组。
6. 推进按生效时刻与提交序号排序，同一时刻的多组按提交先后处理；未到生效时刻的组保持已排期，键值不变。
7. 组内任一键在生效前被单独修订时，修订立即成为该键的当前值，整组转已失效并释放键占用，调用方收到 ErrChangeSetInvalidated；组内其余键保持旧值，到点后不再生效，需要改就重新组排。键在生效前被下线删除时同样整组失效，不跳过该键继续生效；组的生效与单键修订落在同一毫秒时，按提交序号在前者执行，后到的一侧返回冲突。
8. 不在任何待生效组里的键可以直接修订，返回新值与递增的修订序号；修订不建组也不占用键。
9. 已生效组不可取消、不可重排，只能以新的组号和新的生效时刻为同一批键排下一组。
10. 重启恢复按持久化的组与当前时刻补推进一次：跨过生效时刻的组只生效一次并标记迟到，迟到组不得在后续推进中重放。
11. 迟到判定使用配置的宽限：推进时刻晚于生效时刻加宽限即为迟到，未超过宽限按正常生效处理。
12. 导出保存组、键目标值、版本、状态、键占用与当前值；恢复后索引重建、待生效组可继续推进；载荷损坏返回 ErrBadSnapshot 且现有内容不变。硬性约束：组生效在同一临界区完成，键值要么整组切换要么全不切换；同一键任何时刻最多属于一个待生效组；单组键数、待生效组数、最长提前量与迟到宽限都是硬上限；恢复要么全成要么全不成，已生效组不得回退为待生效。把组版本、生效时刻与提交序号的裁决顺序写成排期约定，随实现一并交付。

## 运行方式

```bash
go test ./...
```

## 排期约定

1. 只有草稿组可以排期；先裁决组状态，再要求组版本为正，并检查生效时刻严格晚于当前时刻且不超过最长提前量。
2. 已排期组按键占用；同一键只能属于一个待生效组。排期先整组校验全部键，再一次性占用，冲突时本组保持草稿，原占用不变。
3. 提交序号在组建组时分配并递增。推进只选择生效时刻不晚于推进时刻的已排期组，按生效时刻升序执行；生效时刻相同时按提交序号升序执行，提交序号仍相同时用组号保证确定性。组版本不参与同刻重排，只记录该组排期时提交的版本。
4. 单键修订或删除与组生效落在同一毫秒时，先提交的组优先；后到的单键操作返回状态冲突，不修改组与当前值。组尚未到生效毫秒时，单键修订/删除则立即执行并整组失效。
