# batch54-go-app-notify-03 / notify_preference_matrix

模块路径：`gsb/batch54-go-app-notify-03`
包名：`task`
实现文件：`notify_preference_matrix.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-notify-03` 导入实现）

## 题面

通知偏好矩阵的评审会上，客服主管拿出一张截图：用户明明在设置里关掉了营销短信，当晚还是收到了营销短信，后台解释只有一句组织默认开启。另一个租户更奇怪：同一组偏好，先设类别再设渠道和反过来设，解析结果居然不一样。还有一次，组织把某个类别锁住后，用户的历史选择被整行删掉，解锁后只能从头再选。问题落在模块 gsb/batch54-go-app-notify-03 的 notify_preference_matrix.go，包名 task，类型 NotifyPreferenceMatrix。关键方法签名保持如下：

NewNotifyPreferenceMatrix(cfg PreferenceConfig) *NotifyPreferenceMatrix
Config() PreferenceConfig
SetUserPreference(userID, category, channel string, enabled bool) error
SetOrgPolicy(category, channel string, enabled bool) error
SetCategoryDefault(category string, enabled bool) error
SetChannelDefault(channel string, enabled bool) error
Resolve(userID, category, channel string) (Resolution, error)
LockCategory(userID, category string) error
UnlockCategory(userID, category string) error
Locked(userID, category string) bool
Explain(userID, category, channel string) (Explanation, error)
GetMatrix(userID string) ([]MatrixCell, error)

需要修好的行为：
1. SetUserPreference 校验用户、类别与渠道，空白返回 ErrInvalidPreference；同一用户同一类别-渠道只保留一个当前值，重复写入按覆盖处理，不得产生重复格子。
2. 类别按用户登记，单用户类别数超上限返回 ErrCategoryLimit；渠道全局登记，渠道总数超上限返回 ErrChannelLimit；两项上限判定都先于写入。
3. SetOrgPolicy 写入类别-渠道的组织强制值，对所有用户生效；组织强制存在时用户仍可写入自己的值，只是解析不采用，原值必须保留供解锁后回退。
4. SetCategoryDefault 与 SetChannelDefault 分别写类别默认与渠道默认；两者只作为继承层，不覆盖用户值；从未登记过的渠道按关闭处理。
5. Resolve 按组织强制、用户覆盖、类别默认、渠道默认的顺序取值，并返回命中的来源；四级都没有时返回关闭且来源为渠道；结果同时给出该格子是否被组织锁定。
6. LockCategory 只把该用户该类别标成组织锁定，用户原值原样保留；锁定期间该类别所有渠道的用户写入返回 ErrLocked；锁不影响其他用户，也不影响同一用户的其他类别。
7. UnlockCategory 解除锁定；用户有原值时解析回到用户值；用户从未设置时解析回到类别或渠道的继承默认，不得留下组织的临时值。
8. Explain 固定按四级顺序给出每一层是否存在、取值与是否命中，命中层必须与 Resolve 的来源一致；GetMatrix 返回该用户全部已登记类别与渠道的组合，按类别、渠道升序，并带来源与锁定标志。
9. 同一组设置无论写入顺序如何，Resolve 与 GetMatrix 的结果必须一致；组织强制与用户值同时存在时，顺序只影响存储位置，不影响解析结论。
10. 解析与投递读取同一份当前值，读取侧不得看到只写了一半的格子；单用户类别数与全局渠道数都是硬上限。
11. 锁定、用户写入以及同一用户多设备对同一格子的写入都在同一临界区完成；并发时要么写入成功后再锁定，要么锁定后写入被拒，多设备合并只保留一个当前值，不得出现写入成功但值丢失。硬性约束：四级取值优先级固定为组织强制高于用户覆盖、用户覆盖高于类别默认、类别默认高于渠道默认；组织锁定只禁止用户写，不删除用户原值；解析与投递读取必须原子；类别数、渠道数两项上限均为硬顶，超限一律拒绝而不是挤掉旧值。

## 运行方式

```bash
go test ./...
```
