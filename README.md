# batch62-go-safety-net-09

模块路径：`gsb/batch62-go-safety-net-09`
包名：`task`
实现文件：`connect_tunnel_auth.go`
用例目录：`tests/`

## 题面

正向代理隧道在未完成认证时就建立成功，目标地址落在准入集合之外也能连通，同一份凭据可以无上限地开启并行隧道，隧道关闭后计数不回落。还有隧道关闭后预算没有释放，新的目标被无谓拒绝，而统计里的开启数量仍停在旧值。范围是 gsb/batch62-go-safety-net-09 的 connect_tunnel_auth.go，包名 task，核心类型 ConnectTunnelAuth，负责凭据登记、挑战与认证、目标准入、隧道建立与关闭。

公开接口：NewConnectTunnelAuth(cfg TunnelConfig) *ConnectTunnelAuth；Config() TunnelConfig；AddCredential(credentialID, secret string) error；AddTarget(target string) error；RemoveTarget(target string) error；Challenge(credentialID string) (Challenge, error)；Authenticate(credentialID, challengeID, proof string) error；OpenTunnel(credentialID, target string) (Tunnel, error)；CloseTunnel(tunnelID string) error；TunnelByID(tunnelID string) (Tunnel, bool)；CredentialState(credentialID string) (CredentialInfo, bool)；RevokeCredential(credentialID string) error；Stats() TunnelStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. AddCredential 要求标识与密钥都不能为空白，重复标识返回 ErrCredentialExists；AddTarget 要求目标不能为空白，重复登记视为成功，RemoveTarget 对未知目标返回 ErrTargetUnknown。移除目标只影响后续新建隧道，已经开启的隧道保持原状。
2. Challenge 只对已登记凭据发放，未知凭据返回 ErrCredentialUnknown；同一凭据的新挑战会作废此前未完成的挑战。
3. Authenticate 只接受该凭据当前挑战，旧挑战返回 ErrChallengeStale；应答与登记密钥不一致返回 ErrBadProof；成功认证后挑战作废，重复使用同一挑战返回 ErrChallengeStale。认证成功后再次发起挑战会把凭据重新置为未认证，必须重新应答。
4. OpenTunnel 要求凭据已认证，否则返回 ErrNotAuthenticated 且不创建隧道；目标不在准入集合时返回 ErrTargetDenied 且不创建隧道。
5. 同一凭据对同一目标重复开启返回既有隧道，不重复计数；只有新目标才占用并行预算。返回的隧道标识必须与首次开启一致，重复调用不得改变隧道状态。
6. 并行隧道按凭据计数，达到 MaxParallelTunnels 后新的不同目标返回 ErrTunnelBudget，既有隧道保持开启；上限非正表示不限制。
7. CloseTunnel 对未知隧道返回 ErrTunnelUnknown；重复关闭视为成功且不重复减少计数；关闭后同一目标可重新开启并获得新隧道标识。关闭动作只释放该隧道占用的预算，其他目标的隧道不受影响。
8. RevokeCredential 关闭该凭据全部隧道、清空认证与未完成挑战；未知凭据返回 ErrCredentialUnknown；撤销后重新开启隧道必须重新挑战与认证。
9. CredentialState 返回认证状态与当前开启隧道数；Stats 报告凭据数、已认证数、准入目标数、开启隧道数、关闭隧道数。统计中的认证数只计算当前仍处于已认证状态的凭据。
10. 快照保留凭据、认证状态、准入集合、开启隧道与统计；未完成挑战不进入快照，恢复后旧挑战不得再用于认证。恢复后的隧道标识与目标必须原样保留，不能重新分配。
11. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有状态保持不变；并发开启同一目标只产生一个隧道，并发撤销与开启不得留下半关闭状态。

硬约束：认证、准入、预算与隧道创建必须原子完成，失败时不得留下隧道或占用预算（原子）；同一凭据的并行隧道数量受上限约束，超限拒绝新隧道且不动既有隧道（上限/预算）；同一凭据同一目标重复开启必须幂等（幂等/顺序）。隧道标识在同一模块内不得复用，关闭后的标识不能再次指向新隧道。

请交回认证成功后目标越界的拒绝结论、预算耗尽时既有隧道的保留数量，以及快照恢复后旧挑战的认证结果。

## 运行方式

```bash
go test ./...
```
