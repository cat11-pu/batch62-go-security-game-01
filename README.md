# batch62-go-safety-auth-17

模块路径：`gsb/batch62-go-safety-auth-17`
包名：`task`
实现文件：`siop_holder_binder.go`
用例目录：`tests/`

## 题面

自签发身份令牌在依赖方完成认证后，主体已经更换了新的持有者密钥，旧令牌却仍能通过；同一个挑战值还被另一个依赖方重复使用，并发校验时同一个挑战被消费了两次。需要在模块 gsb/batch62-go-safety-auth-17 的文件 siop_holder_binder.go 中实现包名 task、核心类型 SiopHolderBinder 的持有者密钥绑定，负责主体密钥登记、换钥、挑战签发、令牌校验与主体撤销。

公开接口：Fingerprint(key HolderKey) (string, error)；NewSiopHolderBinder(cfg HolderConfig) *SiopHolderBinder；Config() HolderConfig；RegisterHolder(subject string, key HolderKey) (HolderRegistration, error)；RotateHolderKey(subject string, currentKey, newKey HolderKey) (HolderRegistration, error)；IssueChallenge(subject, relyingParty string) (Challenge, error)；ChallengeStatus(challengeID string) (Challenge, bool)；VerifyToken(token SelfIssuedToken) (HolderAssertion, error)；RevokeSubject(subject string) error；Stats() HolderStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 指纹由密钥标识、算法与密钥材料共同决定；密钥标识或材料为空返回 ErrInvalidRequest，同一把密钥的指纹必须稳定。
2. 主体首次登记生成第一代绑定；同一主体用相同密钥重复登记视为成功；用另一把密钥登记返回 ErrKeyMismatch，原绑定保持不变。
3. 换钥必须同时提供当前密钥和新密钥；当前密钥指纹不符返回 ErrKeyMismatch，新旧指纹相同返回 ErrInvalidRequest；换钥成功后代号加一并清空该主体所有未消费挑战。
4. 未登记主体签发挑战返回 ErrSubjectUnknown，依赖方标识为空返回 ErrInvalidRequest；挑战标识与挑战值都必须非空，挑战值由主体、依赖方与序号确定，换钥后序号继续递增。
5. 每个主体未消费的挑战数量受 MaxActiveChallenges 约束，达到预算返回 ErrChallengeBudget；非正预算表示不限制。
6. 校验令牌要求主体、依赖方、挑战值、公钥标识、公钥材料和签名都非空，任一为空返回 ErrInvalidRequest。
7. 令牌携带的持有者公钥指纹必须与主体已登记指纹一致，且公钥标识必须一致；不一致返回 ErrKeyNotRegistered，换钥后旧公钥也必须被拒，不得仅凭签名成立就放行。
8. 校验必须找到同一主体下挑战值匹配的记录；找不到返回 ErrChallengeNotFound，已消费返回 ErrChallengeConsumed。
9. 挑战所属依赖方与令牌依赖方不一致时返回 ErrChallengeMismatch，挑战保持未消费。
10. 签名覆盖主体、依赖方、挑战值与公钥标识组成的规范串，签名不符返回 ErrSignatureInvalid；只有签名通过后才消费挑战并返回断言，断言中的代号必须与当前登记一致。
11. 已消费挑战不能被第二次校验；撤销主体后其登记与全部挑战都被移除，之后签发和校验都返回 ErrSubjectUnknown。
12. 快照必须保留登记、密钥材料、代号、挑战序号、未消费与已消费挑战以及校验计数；恢复后未消费挑战仍可校验，已消费挑战仍被拒绝，换钥代号不得回退；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一挑战的并发校验只能有一个成功，其余必须得到 ErrChallengeConsumed（并发/原子）；挑战只能消费一次，重复与乱序不得绕过（幂等/顺序）；登记、挑战与计数必须随快照往返（快照/恢复）；未消费挑战按主体计数，达到预算必须失败关闭（上限/预算）。

验收：交回同一主体换钥前后令牌校验的差异、同一挑战并发校验的成功次数，以及恢复后已消费挑战的拒绝结论。

## 运行方式

```bash
go test ./...
```
