# batch62-go-safety-auth-03

模块路径：`gsb/batch62-go-safety-auth-03`
包名：`task`
实现文件：`identifier_canonical_registry.go`
用例目录：`tests/`

## 题面

登录标识在注册与登录两条路径上得到不同结果：全角字母、兼容字符和大小写被分别当成不同标识，同形字符可以抢注他人已确认的标识，折叠后长度增长也绕过了字段上限，同一条标识在不同入口得到不同归属，登录时无法判断应该交给哪个主体。范围是 gsb/batch62-go-safety-auth-03 的 identifier_canonical_registry.go，包名 task，核心类型 IdentifierCanonicalRegistry，负责共享规范化、标识占用、碰撞仲裁、登录解析与登记快照。

公开接口：Normalize(raw string) (string, error)；NewIdentifierCanonicalRegistry(cfg CanonicalConfig) *IdentifierCanonicalRegistry；Config() CanonicalConfig；Register(tenant, raw, principal string) (IdentifierRecord, error)；Confirm(tenant, canonical, principal string) (IdentifierRecord, error)；Reject(tenant, canonical string) (IdentifierRecord, error)；Resolve(tenant, raw string) (IdentifierRecord, error)；Lookup(tenant, raw string) (IdentifierRecord, bool)；Claimants(tenant, canonical string) []string；Stats() IdentifierStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 规范化先做兼容映射：全角 ASCII 折成半角，表意空格折成普通空格，三种点号变体折成句点，零宽字符移除，再统一小写并去掉首尾空白。
2. 规范化后仍含空白、控制字符或结果为空返回 ErrInvalidIdentifier；长度按折叠后的字节数计算，超过 MaxIdentifierBytes 返回 ErrIdentifierTooLong，上限为零表示不限。
3. 租户与主体标识都必须非空，否则返回 ErrInvalidRequest；不同租户下的同名标识互不影响，记录与统计都按租户隔离。
4. Register 首次占用创建 reserved 记录，记录规范化形式、原始形式、持有主体与修订号；同一主体重复提交同一形式返回原记录，修订号不变。
5. 同一主体提交折叠后相同但原始形式不同的标识时归并到同一记录，原始形式去重后追加，修订号递增。
6. 不同主体对同一规范化形式注册时返回 ErrIdentifierCollision，记录转为 disputed，双方都保留为待仲裁方，不得自动确认。
7. Confirm 只能由待仲裁方发起，非待仲裁方返回 ErrNotClaimant；记录为 rejected 时返回 ErrIdentifierRejected；确认成功后状态为 confirmed。
8. 已确认记录不可被其他主体抢占，后续注册返回 ErrIdentifierTaken；同一主体重复确认返回原记录且不改变修订号。
9. Resolve 只返回 confirmed 记录；reserved 或 disputed 返回 ErrIdentifierReserved，rejected 返回 ErrIdentifierRejected，未知返回 ErrIdentifierUnknown。
10. Reject 将记录置为 rejected 并清空待仲裁方；已确认记录不可被拒绝，返回 ErrRecordConfirmed；重复拒绝返回原记录；rejected 记录不得再次注册，但仍可被 Lookup 查到。
11. 并发注册同一规范化形式的不同主体时只有一个成功，其余返回碰撞；待仲裁方集合与统计在并发下保持一致。
12. 快照保留租户、记录状态、待仲裁方、原始形式与修订号；恢复后确认与拒绝结论不变，已确认记录不得恢复成 reserved；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：重复注册与重复确认必须返回原记录且不增加记录数（幂等/顺序）；规范化结果只由输入决定，同一原始形式在任何调用顺序下都必须稳定（确定性）；记录状态、待仲裁方与修订号必须随快照往返（快照/恢复）；折叠后的字节数按上限失败关闭，兼容折叠导致长度增长时也按折叠后长度判定（上限/预算）。

请交回折叠碰撞的待仲裁方名单、确认与拒绝后的解析结果，以及快照恢复后的修订号。

## 运行方式

```bash
go test ./...
```
