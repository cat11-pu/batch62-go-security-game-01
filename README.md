# batch62-go-safety-auth-15

模块路径：`gsb/batch62-go-safety-auth-15`
包名：`task`
实现文件：`unverified_account_reclaimer.go`
用例目录：`tests/`

## 题面

抢先注册的邮箱账号在真正所有者验证后仍能用原密码登录；收回只改写邮箱字段，旧会话和恢复通道继续有效；同邮箱未验证账号在收回后还能复活；验证码在到期时刻仍被接受。

范围是 gsb/batch62-go-safety-auth-15 的 unverified_account_reclaimer.go，包名 task，核心类型 UnverifiedAccountReclaimer，负责未验证账号登记、休眠推进、断言签发与邮箱归属验证。

公开接口：NewUnverifiedAccountReclaimer(cfg ReclaimConfig) *UnverifiedAccountReclaimer；Config() ReclaimConfig；SetNow(now time.Time)；Register(email string) (Account, error)；LookupAccount(accountID string) (Account, bool)；AddCredential(accountID, credentialID, secret string) error；VerifyCredential(accountID, credentialID, secret string) error；AddRecoveryChannel(accountID, channelID, destination string) error；RecoveryChannels(accountID string) ([]RecoveryChannel, error)；OpenSession(accountID string) (AccountSession, error)；ValidateSession(sessionID string) (AccountSession, error)；RevokeSession(sessionID string) error；IssueVerification(email string) (Verification, error)；VerifyEmail(accountID, verificationID, code string) (Account, error)；Sweep() int；Stats() AccountStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Register 对邮箱去空白、转小写并去掉结尾点，缺少本地部分或域名返回 ErrInvalidEmail；同一邮箱已有已验证账号时返回 ErrEmailTaken；未验证账号之间不互相阻止，编号按单调序生成。
2. 账号从生成代次一开始，LookupAccount 返回副本；未验证账号可绑定凭据、恢复通道并建立会话，休眠与已收回账号不得再绑定或建立会话。
3. AddCredential 要求账号存在且为未验证或已验证，凭据标识与密钥都非空，重复标识返回 ErrCredentialExists；凭据只保存摘要，快照不得出现明文密钥。
4. VerifyCredential 对未知凭据或错误密钥返回 ErrCredentialInvalid，对休眠账号返回 ErrAccountDormant，对已收回账号返回 ErrAccountReclaimed；验证成功不改变状态。
5. AddRecoveryChannel 要求渠道标识与目标地址非空，重复渠道返回 ErrChannelExists；RecoveryChannels 只返回仍然有效的渠道，休眠账号返回 ErrAccountDormant，已收回账号返回 ErrAccountReclaimed。
6. OpenSession 只对未验证或已验证账号开放，并按账号限制活跃会话数，超过返回 ErrSessionBudget；会话编号按单调序生成；收回或撤销后旧会话标识一律返回 ErrSessionInvalid。
7. DormantAfter 为正时，未验证账号在登记时刻加该时长后进入休眠，Sweep 返回本次转入休眠的账号数，边界时刻按已休眠处理，重复清扫返回零；休眠账号仍可被验证收回。
8. IssueVerification 要求邮箱存在未验证或休眠账号，否则返回 ErrAccountNotFound；邮箱已有已验证账号返回 ErrEmailTaken；MaxPendingVerifications 为正时限制未使用断言数，超过返回 ErrVerificationBudget；断言编号、验证码按单调序号生成，到期时刻为签发时刻加 VerificationTTL。
9. VerifyEmail 先校验断言存在、未使用、邮箱一致、未到期、验证码匹配，再检查账号状态；断言未登记返回 ErrVerificationNotFound，已使用返回 ErrVerificationUsed，邮箱不一致返回 ErrEmailMismatch，到期返回 ErrVerificationExpired，验证码错误返回 ErrBadVerification 且不消费断言；账号已验证返回 ErrAlreadyVerified，已收回返回 ErrAccountReclaimed。
10. 验证成功时整体收回：同邮箱其他未验证或休眠账号全部转为已收回，凭据、会话与恢复通道一并失效；完成验证的账号代次加一并转为已验证，验证前绑定的凭据、会话与恢复通道也全部作废，必须重新绑定；该过程不可逆。
11. 快照保留账号状态、代次、凭据摘要及其有效性、恢复通道、会话、已使用断言、序号与统计；未使用断言可继续验证，已收回状态不得复活，已验证账号不得退回未验证；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，现有内容不变。

硬约束：验证成功时的断言消费、同邮箱账号收回、凭据与会话作废必须一次加锁完成，不得出现只收回一半的账号（并发/原子）；快照往返后已收回账号、已使用断言与账号代次不得回退（快照/恢复）；同一断言只能使用一次，重复验证必须返回固定错误且不改变状态（幂等/顺序）；活跃会话数与未使用断言数受硬性配额约束，超额即失败（上限/预算）。

最后请给出验证成功后的账号状态与凭据清单、收回前后活跃会话的校验结论，以及恢复快照后未验证账号的继续验证结果。

## 运行方式

```bash
go test ./...
```
