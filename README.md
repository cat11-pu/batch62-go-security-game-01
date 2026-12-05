# batch62-go-safety-auth-14

模块路径：`gsb/batch62-go-safety-auth-14`
包名：`task`
实现文件：`tenant_session_switcher.go`
用例目录：`tests/`

## 题面

切换租户后旧会话标识仍能访问原租户；目标租户的成员关系已经撤销，切换却依然成功；切换失败时源会话被直接作废，用户只能重新认证；目标租户要求更高的保证级别时，新会话反而沿用了更低的保证级别。

范围是 gsb/batch62-go-safety-auth-14 的 tenant_session_switcher.go，包名 task，核心类型 TenantSessionSwitcher，负责租户访问关系、会话建立、租户切换、保证级别比较与会话标识作废。

公开接口：NewTenantSessionSwitcher(cfg TenantConfig) *TenantSessionSwitcher；Config() TenantConfig；SetNow(now time.Time)；GrantAccess(tenantID, subjectID string, requiredAssurance int) error；RevokeAccess(tenantID, subjectID string) error；AccessFor(tenantID, subjectID string) (TenantAccess, bool)；OpenSession(tenantID, subjectID string, assurance int) (TenantSession, error)；Validate(sessionID string) (TenantSession, error)；Switch(sessionID, targetTenantID string) (SwitchResult, error)；RevokeSession(sessionID string) error；Sessions(subjectID string) []TenantSession；Stats() TenantStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 租户标识与主体标识都必须非空，保证级别只能取零到三，否则返回 ErrInvalidRequest；同一租户与主体的访问关系重复登记返回 ErrAccessExists；AccessFor 返回该关系的副本。
2. 撤销访问关系要求关系存在，否则返回 ErrAccessUnknown；撤销只阻止后续建立会话与切换，已经建立的会话继续有效，再次撤销返回 ErrAccessUnknown。
3. OpenSession 要求访问关系存在且有效，主体会话保证级别不低于该关系要求，否则返回 ErrAssuranceTooLow；MaxSessionsPerSubject 为正时限制同一主体的活跃会话数，超过返回 ErrSessionBudget。
4. 会话标识按单调序号生成，任何情况下不得重复使用；Validate 对未知、已作废或已撤销的标识返回 ErrSessionInvalid，对受限会话返回带受限标记的副本。
5. Switch 先校验源会话有效且未受限，源会话受限返回 ErrSessionRestricted；再校验目标租户访问关系存在，目标要求高于源会话保证级别时返回 ErrAssuranceTooLow，源会话保留但受限标记置为真。
6. 目标租户访问关系不存在时返回 ErrAccessMissing，同样保留源会话并置为受限；切换在校验与提交之间若访问关系被撤销，必须整体回退，不得留下半成品会话，也不得让源会话失效。
7. 切换成功时创建全新会话标识，租户改为目标租户，保证级别沿用源会话且不得降低，源会话在同一临界区内立即作废；结果同时带回新会话与源会话标识。
8. 切换成功后源会话标识再校验返回 ErrSessionInvalid，再用它发起切换同样返回 ErrSessionInvalid；每次成功切换只增加一次切换计数。
9. 同一主体的活跃会话上限按当前有效会话计数，切换使源会话作废并新增一个会话，净数量不变，因此在上限处切换仍然成功；受限会话也计入上限。
10. MaxSwitchHistory 为正时只保留最近若干条切换历史，超出部分从历史中删除，但作废墓碑必须永久保留，旧会话标识不得因为历史被裁剪而重新有效；统计给出关系数、活跃会话数、受限会话数、作废会话数、切换数与历史条数。
11. 快照保留访问关系、活跃与受限会话、作废墓碑、切换历史、会话序号、计数与配置；恢复后旧标识仍然无效、受限标记与序号继续生效，下一会话编号不得回退；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有内容保持不变。

硬约束：切换中的关系校验、源会话作废与新会话建立必须在一次加锁内完成，并发切换只能有一个成功（并发/原子）；快照往返后作废墓碑、受限标记与会话序号不得回退（快照/恢复）；同一源会话只能成功切换一次，旧标识的后续校验必须稳定失败（幂等/顺序）；主体会话数与切换历史受硬性配额约束，超额请求直接失败（上限/预算）。

需要交付一次成功切换前后的会话标识与保证级别、失败切换后源会话的受限状态，以及恢复快照后旧标识的校验结论。

## 运行方式

```bash
go test ./...
```
