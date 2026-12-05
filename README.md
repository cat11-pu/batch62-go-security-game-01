# batch62-go-safety-auth-11

模块路径：`gsb/batch62-go-safety-auth-11`
包名：`task`
实现文件：`sshd_userauth_sequencer.go`
用例目录：`tests/`

## 题面

同一会话连续提交错误密码后仍接受新尝试，失败计数从不归零；公钥探测查询被当成一次失败，操作方还没提交签名就被断开；部分成功后应答里仍列出已经完成的方法；方法集合为空时，空方法探测的应答内容与存在方法时明显不同，服务端配置因此被暴露。

范围是 gsb/batch62-go-safety-auth-11 的 sshd_userauth_sequencer.go，包名 task，核心类型 SshdUserauthSequencer，负责会话建立、方法协商、部分成功、失败预算与断开墓碑。

公开接口：NewSshdUserauthSequencer(cfg UserauthConfig) *SshdUserauthSequencer；Config() UserauthConfig；SetNow(now time.Time)；Begin(sessionID string, offered []string) (SessionInfo, error)；NextMethod(sessionID string) (string, error)；Methods(sessionID string) ([]string, error)；ProbePublicKey(sessionID, keyID string) (ProbeResult, error)；SubmitSignature(sessionID, keyID, signature string) (AuthOutcome, error)；SubmitPassword(sessionID, password string) (AuthOutcome, error)；SubmitNone(sessionID string) (AuthOutcome, error)；Info(sessionID string) (SessionInfo, bool)；Disconnect(sessionID string) error；Stats() UserauthStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 会话标识必须非空；Begin 登记对端提供的方法，只在允许列表与提供列表的交集内按配置优先级保留方法；重复开始返回 ErrSessionExists，已断开的标识返回 ErrSessionClosed。
2. Required 为必须完成的不同方法数，非正按一处理；Required 大于非空交集的方法数时 Begin 返回 ErrInvalidRequest 且不创建会话；交集为空时仍建立空方法会话；MaxSessions 为正时限制同时存活会话数，超过返回 ErrSessionBudget。
3. ProbePublicKey 只判断密钥是否在允许集合内，不完成认证也不减少失败预算；允许的密钥返回可继续，未登记的返回不可继续；公钥方法已完成时返回 ErrMethodCompleted，未协商时返回 ErrMethodNotOffered。
4. SubmitSignature 要求同一会话先针对同一密钥完成探测，否则返回 ErrProbeRequired；签名材料为会话标识、换行与密钥标识的拼接字节，以该密钥共享密钥做 HMAC-SHA256 后取无填充 URL 安全 base64，不匹配返回 ErrBadSignature、消耗一次失败预算并作废探测。
5. SubmitPassword 只接受已协商未完成的方法；密码正确时完成该方法，密码为空或错误时返回 ErrBadPassword 并消耗一次失败预算；方法未协商返回 ErrMethodNotOffered。
6. 方法成功后失败预算回到配置上限；已完成数小于 Required 时进入部分成功，Methods 只返回尚未完成且仍协商的方法，NextMethod 返回优先级最高项，已完成方法不得再出现。
7. 已完成数达到 Required 时会话进入已认证并记录时钟；再提交任何方法返回 ErrAlreadyAuthenticated，Methods 返回空列表，已认证计数加一。
8. 预算归零的提交返回 ErrBudgetExhausted 并把会话转入断开；断开后的提交一律返回 ErrSessionClosed，Methods 不再列出方法；MaxFailures 非正表示不设失败预算。
9. SubmitNone 属于探测，不完成认证也不消耗失败预算，返回剩余方法；方法集合为空时，该应答必须与存在方法时保持同一形态，不得让对端据此判断服务端是否配置了方法。
10. Info 返回会话状态、已完成与剩余方法、失败与探测次数；Stats 返回存活会话数、部分成功数、已认证数、断开墓碑数、累计失败数与累计探测数；Disconnect 对存活会话置为断开，重复断开成功。
11. 快照保留会话状态、已完成与剩余方法、失败与探测计数、探测过的密钥、断开墓碑与上限；恢复后已断开的标识不得重新开始，失败计数不得回满；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，现有内容保持不变。

硬约束：同一会话并发提交只能一次成功推进，成功与失败计数须一步内更新（并发/原子）；会话状态、墓碑与探测记录必须随快照往返，恢复后不得回退（快照/恢复）；每个方法只能完成一次，已认证与已断开的会话必须拒绝后续提交（幂等/顺序）；存活会话数与失败预算受硬性配额约束，触顶后的新请求直接失败（上限/预算）。

交付时给出方法协商后的剩余方法次序、部分成功前后剩余方法的变化，以及失败预算耗尽时的断开结论与后续提交结果。

## 运行方式

```bash
go test ./...
```
