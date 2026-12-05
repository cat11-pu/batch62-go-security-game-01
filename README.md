# batch62-go-safety-net-03

模块路径：`gsb/batch62-go-safety-net-03`
包名：`task`
实现文件：`mqtt_reauth_arbiter.go`
用例目录：`tests/`

## 题面

连接完成增强认证后，重新认证请求只要带对原因码就能换用另一种认证方法继续会话；认证失败后连接方仍能发布消息，会话也没有被撤销。需要在模块 gsb/batch62-go-safety-net-03 的文件 mqtt_reauth_arbiter.go 中实现包名 task、核心类型 MqttReauthArbiter 的会话守卫：连接时固定认证方法，重认证沿用同一方法，任何不匹配都断开并撤销会话。

公开接口：NewMqttReauthArbiter(cfg MqttConfig) *MqttReauthArbiter；Config() MqttConfig；BeginConnect(peerID, method string) (AuthChallenge, error)；ContinueAuth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error)；BeginReauth(peerID, method, reasonCode string) (AuthChallenge, error)；ContinueReauth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error)；Publish(peerID, topic string, payload []byte) error；Disconnect(peerID, reason string) error；Lookup(peerID string) (SessionInfo, bool)；Stats() MqttStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接方标识与认证方法必须非空；继续认证与继续重认证的原因码与载荷也必须非空；空值返回 ErrInvalidRequest；同一连接方重复开始连接返回 ErrSessionExists；会话总数受 MaxSessions 限制，超过返回 ErrSessionBudget。
2. BeginConnect 返回挑战，挑战包含固定方法、原因码与期望载荷；方法在会话内保持不变，后续认证与重认证都必须使用该方法。
3. ContinueAuth 的原因码或载荷与挑战不一致时立即断开并撤销会话，返回 ErrAuthMismatch；匹配时会话进入就绪。
4. 只有就绪会话可以发布；认证中或重认证中的会话发布返回 ErrSessionNotReady，已断开的会话发布返回 ErrSessionClosed；发布成功后计入会话发布计数。
5. 重认证只能从就绪状态开始；发起重认证时方法不等于连接时固定的方法返回 ErrMethodMismatch 并断开撤销会话；原因码为空返回 ErrInvalidRequest。
6. 重认证进行中，同一连接方再次发起重认证返回 ErrReauthInFlight；重认证进行中更换认证方法属于失败，必须立即断开并撤销会话。
7. 重认证成功后会话回到就绪，重认证次数加一，方法保持不变；重认证失败（原因码或载荷不匹配）立即断开并撤销会话，之后的发布、重认证与继续认证都返回 ErrSessionClosed。
8. 每个会话的重认证次数受 MaxReauths 限制；达到上限后再发起返回 ErrReauthBudget 并断开撤销会话。
9. 认证或重认证过程中连接方发布的消息不得进入发布路径，也不得被缓冲后补发，这些消息必须被拒绝。
10. 断开是幂等的：已断开的会话再次断开返回成功；已撤销会话的标识在快照恢复后不得回到就绪。
11. 快照保留固定方法、状态、重认证次数、发布计数与待处理挑战；恢复后未完成的交换可以按原挑战继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有会话不变。

硬约束：同一会话的状态迁移、挑战下发与撤销必须原子完成，并发重认证只能有一个进入进行中（并发/原子）；断开与重复断开必须幂等，任何失败都必须先撤销再返回（幂等/顺序）；会话总数与每会话重认证次数都有硬上限，达到后必须失败关闭（上限/预算）；固定方法、状态、重认证次数与待处理挑战必须随快照往返，恢复后已撤销会话不得复活（快照/恢复）。

请交回重认证方法不一致后的会话状态、重认证失败后的发布结果，以及恢复快照后固定方法与重认证次数的核对值。

## 运行方式

```bash
go test ./...
```
