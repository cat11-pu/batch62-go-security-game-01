# batch62-go-safety-auth-12

模块路径：`gsb/batch62-go-safety-auth-12`
包名：`task`
实现文件：`jarm_reply_verifier.go`
用例目录：`tests/`

## 题面

授权完成后的回调被重复使用仍然换到了新的授权码；签发方与受众不匹配也没有被拒绝；过期判断只看到达时刻，时间范围被悄悄放宽；同一回调同时携带明文授权码与签名应答时，明文授权码反而被优先采用，签名校验形同虚设。

范围是 gsb/batch62-go-safety-auth-12 的 jarm_reply_verifier.go，包名 task，核心类型 JarmReplyVerifier，负责待处理授权登记、签名应答校验、一次性约束与授权码换取。

公开接口：NewJarmReplyVerifier(cfg JarmConfig) *JarmReplyVerifier；Config() JarmConfig；SetNow(now time.Time)；RegisterSigningKey(keyID, secret string) error；RevokeSigningKey(keyID string) error；BeginAuthorization(state, nonce string) (PendingAuthorization, error)；AbandonAuthorization(state string) error；LookupAuthorization(state string) (PendingAuthorization, bool)；HandleCallback(rawQuery string) (AuthGrant, error)；ConsumeCode(code string) (TokenSet, error)；Stats() JarmStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 签名密钥标识必须非空，密钥材料至少十六字节，否则返回 ErrInvalidKey；同一标识重新登记时原子替换旧密钥，计数不增加；撤销未登记的标识返回 ErrUnknownSigningKey。
2. BeginAuthorization 要求 state 与 nonce 都非空，重复的 state 返回 ErrStateExists；MaxPending 为正时限制待处理授权数，超过返回 ErrPendingBudget；非正表示不限。
3. AbandonAuthorization 把待处理授权置为放弃并释放预算，重复放弃视为成功；已使用返回 ErrStateUsed，未登记返回 ErrStateUnknown；放弃与已使用的 state 不得再次开始。
4. HandleCallback 只接受恰好一个 reply 与一个 state 的查询串，缺失或重复返回 ErrBadRequest；查询串同时出现明文授权码、令牌或错误参数时返回 ErrPlainParamsMixed，不得回退到明文参数。
5. reply 必须是三段式紧凑签名应答，头部与载荷用无填充 URL 安全 base64；头部算法只接受 HS256，其他算法返回 ErrAlgorithmRejected；标识为空或未登记返回 ErrUnknownSigningKey；结构无法解析返回 ErrBadReply。
6. 签名材料是头部编码、点号、载荷编码依次拼接后的字节，用登记密钥做 HMAC-SHA256 并做常量时间比较，不匹配返回 ErrBadSignature；校验失败不得消费待处理授权。
7. 载荷必须带非空的签发方、受众、主体、签发时刻、到期时刻、一次性标识、nonce 与 state；签发方或受众与配置不一致分别返回 ErrIssuerMismatch 与 ErrAudienceMismatch；state 与查询或待处理值不一致返回 ErrStateMismatch，nonce 不一致返回 ErrNonceMismatch。
8. 当前时刻早于签发时刻返回 ErrReplyNotYetValid；当前时刻不早于到期时刻返回 ErrReplyExpired；到期时刻不晚于签发时刻返回 ErrBadReply；MaxAge 为正时有效时间窗不得超过它，超过返回 ErrReplyWindowTooLong。
9. 一次性标识在成功校验后立即记为已消费，待处理授权同时置为已使用；同一应答再次回调、或同一授权在有效时间窗内收到第二次回调，都必须返回 ErrReplyReplay，并发回调只能有一次成功。
10. 成功校验生成唯一授权码，作为一次性凭据返回授权结果；ConsumeCode 只成功一次并返回令牌集，重复换取返回 ErrCodeConsumed，未知授权码返回 ErrUnknownCode；统计分别记录待处理、已消费应答、已消费授权码与拒绝次数。
11. 快照保留待处理、已使用与已放弃的授权、已消费的一次性标识、授权码状态、计数与配置；签名密钥不进入快照，恢复后必须重新登记才能处理回调；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有内容保持不变。

硬约束：待处理授权的使用与一次性标识的消费必须在一次加锁内完成，并发回调只能有一个成功（并发/原子）；快照往返后已消费应答与授权码不得复活，待处理授权可继续处理（快照/恢复）；同一应答与同一授权码都只允许使用一次，重复提交返回固定错误（幂等/顺序）；待处理授权数量与有效时间窗受硬性配额约束，超出即失败（上限/预算）。

结果中请列出一次完整回调校验到换取授权码的结论、待处理授权在预算边界上的计数，以及恢复快照后未消费授权的继续处理结果。

## 运行方式

```bash
go test ./...
```
