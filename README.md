# batch62-go-safety-auth-02

模块路径：`gsb/batch62-go-safety-auth-02`
包名：`task`
实现文件：`scram_channel_binder.go`
用例目录：`tests/`

## 题面

通道绑定迁移后，认证方把传输层绑定数据从 client-final 的证明里去掉仍然能通过服务端校验；迭代次数被下调到历史下限以下也未被拒绝；nonce 回显被削短后仍被接受；认证失败后交换仍停留在待认证，调用方无法判断上一次证明是否已经被拒绝。范围是 gsb/batch62-go-safety-auth-02 的 scram_channel_binder.go，包名 task，核心类型 ScramChannelBinder，负责凭据登记、server-first 下发、client-final 校验、通道绑定一致性与一次性认证。

公开接口：NewScramChannelBinder(cfg ScramConfig) *ScramChannelBinder；Config() ScramConfig；SetNow(now time.Time)；RegisterCredential(cred ScramCredential) error；Credential(id string) (ScramCredential, bool)；Begin(credentialID, clientFirstBare, clientNonce string, channelBinding []byte) (ServerFirst, error)；Finish(exchangeID, clientFinal string) (AuthResult, error)；Lookup(exchangeID string) (ServerFirst, bool)；Abort(exchangeID string) error；Stats() ScramStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 凭据标识、盐与盐化密码都必须非空，迭代次数为正，否则返回 ErrInvalidRequest；重复登记返回 ErrCredentialExists，未知凭据返回 ErrCredentialUnknown；凭据登记后不可被同名覆盖。
2. Begin 要求 clientFirstBare 与 clientNonce 非空，否则返回 ErrInvalidRequest；声明迭代次数低于 MinIterations 返回 ErrWeakIterations，不建立交换。
3. RequireChannelBinding 为真且绑定数据为空时拒绝并返回 ErrBindingRequired；绑定数据超过 MaxBindingBytes 返回 ErrBindingTooLarge。
4. Begin 下发的 server-first 以 r=、s=、i= 三个字段拼装，盐使用标准 base64；combined nonce 以 client nonce 为前缀并追加服务端材料，服务端 nonce 每次交换都不同且非空。
5. Finish 要求 exchangeID 存在且未过期，为空返回 ErrInvalidRequest；未知返回 ErrExchangeUnknown，过期返回 ErrExchangeExpired 并作废，不推进认证，过期后 Abort 也返回 ErrExchangeUnknown。
6. client-final 必须同时包含 c、r、p 三个字段，缺少任一字段返回 ErrMalformedFinal，字段之间不得出现空值。
7. c 字段 base64 解码后必须与发起时的绑定数据逐字节一致，不一致返回 ErrChannelBindingMismatch；即使 proof 按替换后的 c 计算且完全匹配，也不得接受；认证方在 c 字段声明支持绑定却给出空绑定数据时同样按不一致拒绝。
8. r 字段必须与 combined nonce 完全一致，少尾部、追加或替换都返回 ErrNonceMismatch。
9. p 字段按 SCRAM-SHA-256 校验：认证消息由 client-first-bare、server-first 消息与去掉 p 的 client-final 依次以逗号连接，证明不匹配返回 ErrProofMismatch；服务端签名使用 Server Key 对同一认证消息计算 HMAC-SHA-256，盐化密码由凭据直接提供，本模块不负责从口令推导，认证消息的拼接顺序固定，任何字段替换都必须改变证明结果。
10. 证明通过后返回服务端签名，交换标记为已认证；同一交换再次 Finish 返回 ErrExchangeConsumed；并发 Finish 只有一个成功，拒绝计数在每次失败后递增。
11. 快照保留凭据、未完成交换、已认证标记与拒绝计数；恢复后未完成交换可继续认证，已认证交换不得重放，新交换不得复用旧标识，交换序号继续递增，未完成交换的服务端 nonce 与绑定数据保持原值。
12. Abort 作废未完成交换，重复 Abort 返回 ErrExchangeUnknown；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一交换的并发 Finish 只能产生一个已认证结果（并发/原子）；绑定数据长度与迭代下限必须在进入交换前失败关闭（上限/预算）；nonce 回显与重复 Finish 必须保持顺序与一次性，证明失败不得吞掉交换，成功一次后必须立刻关闭（幂等/顺序）；凭据、交换状态与已认证标记必须随快照往返（快照/恢复）。

请交回绑定数据被替换与迭代不足时的拒绝结论、服务端签名比对结果，以及快照恢复后的重放结论。

## 运行方式

```bash
go test ./...
```
