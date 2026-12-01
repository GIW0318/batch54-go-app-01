# batch54-go-app-share-08 / share_guest_pass

模块路径：`gsb/batch54-go-app-share-08`
包名：`task`
实现文件：`share_guest_pass.go`
用例目录：`tests/`（`package task`，经 `gsb/batch54-go-app-share-08` 导入实现）

## 题面

外部客户的安全评审邮件周一早上转到了对接人手里：一位已离职两周的顾问仍能打开共享目录里的报价单；另一位对接人只是临时停职，访客连只读都打不开；更严重的是，访客把自己的通行证转给第三方，第三方用同一凭据写入成功。邮件要求两周内给出结论。问题落在模块 gsb/batch54-go-app-share-08 的 share_guest_pass.go，包名 task，类型 ShareGuestPass，负责外部访客通行证的签发、担保与访问校验。关键方法签名保持如下：

NewShareGuestPass(cfg PassConfig) *ShareGuestPass
Config() PassConfig
SetNow(now time.Time)
RegisterResource(resourceID string) error
DeleteResource(resourceID string) error
TransferResourceOwnership(resourceID, newOwnerID string) error
IssuePass(req PassRequest) (GuestPass, error)
ActivatePass(passID string) (GuestPass, error)
BindResources(passID string, resourceIDs []string) (GuestPass, error)
GetPass(passID string) (GuestPass, error)
RevokePass(passID string) error
SetSponsorStatus(sponsorID, status string) ([]GuestPass, error)
CheckAccess(passID, guestID, resourceID, action string) (AccessDecision, error)
RegrantPass(passID, newGuestID string) error
ReclaimExpired() (int, error)
ExportState() ([]byte, error)
RestoreState(data []byte) error

需要修好的行为：
1. 签发校验通行证标识、访客、发起人、权限级别与到期时刻；空白标识或访客与发起人相同返回 ErrInvalidPass，非法级别返回 ErrInvalidLevel。
2. 到期必须是未来且不超过最长三十天，否则返回 ErrInvalidExpiry 或 ErrPassTooLong；新通行证为待签发，签发后不自动生效。
3. 资源必须先登记，绑定按标识去重，未知资源返回 ErrResourceNotFound；单个访客名下所有未关闭通行证合计最多五十个资源，超限返回 ErrResourceLimit 且不部分绑定。
4. 单个发起人名下通行证总数最多一百，超限返回 ErrSponsorLimit；发起人已离职时签发返回 ErrSponsorDeparted。
5. 激活只作用于待签发通行证，重复激活返回 ErrStateConflict；激活时发起人已离职，通行证转担保失效并拒绝。
6. 访问同时检查通行证状态、绝对到期时刻与发起人在职状态：到期返回 ErrPassExpired，离职返回 ErrGuaranteeLost，已撤销返回 ErrPassRevoked，待签发返回 ErrPassNotActive。
7. 发起人暂停时，其生效中的通行证转只读，读操作允许、写操作返回 ErrReadOnly；暂停期间不能新建分享或通行证。
8. 发起人恢复在职时，只读通行证回到生效中，写权限恢复；离职时生效中与只读通行证全部转担保失效，且不再恢复。
9. 访客身份不符返回 ErrGuestMismatch；动作只允许读或写，其他返回 ErrInvalidAction；资源未绑定返回 ErrResourceNotBound。
10. 访客不得转授：转授调用一律返回 ErrRegrantDenied 且不改变通行证；访客本人也不能作为发起人签发新通行证，返回 ErrGuestCannotGrant。
11. 撤销只作用于尚未到期的待签发、生效中或只读通行证，置为已撤销；重复撤销返回 ErrStateConflict；到期回收幂等，重复回收返回零。
12. 导出恢复包含通行证、发起人状态、资源登记与到期时刻；恢复后访问判断与导出前一致；载荷损坏返回 ErrBadPassState 且不破坏现有数据。硬性约束：每次访问都要同时读取通行证状态、绝对到期时刻与发起人在职状态，不能只看缓存；发起人暂停转只读、恢复转生效中、离职转担保失效三条转换固定，不能互相替代；只读状态下读放行、写拒绝；转授检测与拒绝必须原子，凭据不能复制给其他主体；通行证最长三十天、单访客最多五十个资源、单发起人最多一百张，都是硬上限；通行证、发起人状态与到期时刻重启后不得回退。已绑定资源被删除后，访问该资源返回不存在，通行证对其他资源仍有效；资源所有权转移不改变原发起人的担保判断，也不自动续期。交付时请附一张发起人状态与通行证状态的对照表，标明每次访问实际读取的是通行证状态、到期时刻还是发起人在职状态。

## 运行方式

```bash
go test ./...
```
