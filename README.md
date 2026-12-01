# batch54-go-app-fulfill-09 / fulfill_remedy_casefile

模块路径：`gsb/batch54-go-app-fulfill-09`
包名：`task`
实现文件：`fulfill_remedy_casefile.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-fulfill-09` 导入实现）

## 题面

客服把三张工单钉在同一块板上：同一件破损商品被立案两次，仓库发了两次补件；另一单补发已经出库，客户又收到改判的退款；季度核算时发现赔付额度按次累加，单案上限和订单年度上限都形同虚设。三张单子归到同一处：异常案没有唯一键，方案批准后还能改，执行也不看已经走到哪一行。问题落在模块 gsb/batch54-go-app-fulfill-09 的 fulfill_remedy_casefile.go，包名 task，类型 FulfillRemedyCasefile，负责按订单行、异常类型与发生节点立唯一案，锁定方案并按行水位执行。关键方法签名保持如下：

NewFulfillRemedyCasefile(cfg RemedyConfig) *FulfillRemedyCasefile
Config() RemedyConfig
SetNow(now time.Time)
OpenCase(req OpenCaseRequest) (RemedyCase, bool, error)
Triage(caseID, severity string) (RemedyCase, error)
ProposeRemedy(caseID string, lines []RemedyLine) (RemedyCase, error)
ReviseRemedy(caseID string, lines []RemedyLine) (RemedyCase, error)
Approve(caseID, approver string) (RemedyCase, error)
ExecuteLine(caseID, lineID, receipt string) (RemedyCase, error)
CloseCase(caseID, reason string) (RemedyCase, error)
FindByKey(key CaseKey) (RemedyCase, bool)
CaseState(caseID string) (RemedyCase, bool)
Cases(orderID string) []RemedyCase
Quota(orderID string) OrderQuota
Snapshot() ([]byte, error)
Restore(data []byte) error

需要修好的行为：
1. 立案校验订单、订单行、异常类型与发生节点；异常类型只允许短少、破损、丢失，节点只允许打包、在途、签收；订单行清单为空、重复或超过单案行数上限返回 ErrInvalidCase。
2. 唯一键由订单行、异常类型与发生节点组成；命中未关闭案时返回原案与创建标记 false，不新增案卷；不同节点或异常类型算不同键。
3. 定级只作用于已立案，严重度只允许低中高三档，非法值返回 ErrInvalidSeverity；重复定级返回 ErrCaseState。
4. 方案把补发与退款折算成同一额度口径，逐行记录数量、单价与金额合计；方案行数、行标识唯一性、数量与单价都要校验，非法返回 ErrInvalidCase 或 ErrInvalidRemedyType。
5. 单案额度与订单年度额度共享补发和退款成本；方案合计超过任一额度时转人工并返回 ErrQuotaExceeded，不保留可执行方案，也不允许先执行一部分绕过上限。
6. 方案批准后锁定：批准记录批准人，把方案成本一次性占用到订单年度额度；重复批准或对未提交方案的案卷批准返回 ErrCaseState。
7. 转人工的案卷可以重新提交更小的方案回到待批；批准后的任何改选返回 ErrPlanLocked，原方案与已执行行不变。
8. 执行按行水位推进：只能执行水位指向的下一行，行标识不存在返回 ErrLineNotFound，已执行行再次执行返回 ErrLineExecuted，越序执行返回 ErrLineOrder；执行要带回执，回执空白返回 ErrInvalidCase。
9. 全部行执行完毕案卷进入已执行；执行中案卷不能关闭，关闭需要原因，关闭后同一唯一键可以重新立案。
10. FindByKey 只返回未关闭案；关闭后查询不到；不同订单的案卷互不影响，CaseState 与 Cases 按案卷标识返回。
11. 额度查询给出订单年度上限、已占用与剩余；未占用过额度的订单返回上限与全额剩余；成本按方案批准时占用，关闭或重新立案都不重复占用。
12. 快照保存案卷状态、方案、批准人、执行水位与订单已占用额度；恢复后水位、锁定与额度一致，载荷损坏返回 ErrBadSnapshot 且不破坏现有案卷。硬性约束：同一唯一键只允许一个未关闭案，立案与去重在同一临界区完成；批准与额度占用同批写入，任何时刻订单已占用额度不超过年度上限；执行水位只前进不回退，已执行行不得改选或重复执行；快照恢复要么全成要么全不成，重启后锁定方案与水位不得失真。

## 运行方式

```bash
go test ./...
```
