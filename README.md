# batch62-go-safety-auth-18

模块路径：`gsb/batch62-go-safety-auth-18`
包名：`task`
实现文件：`credential_removal_gate.go`
用例目录：`tests/`

## 题面

账号在移除一个弱凭据后，另一个强凭据也在同一时刻被移走，最终只剩一个未验证的恢复通道；同一弱凭据被两笔请求同时移除时，两笔都提交成功；另一次操作把最后一个强因子删掉，账号再也无法完成强认证。需要在模块 gsb/batch62-go-safety-auth-18 的文件 credential_removal_gate.go 中实现包名 task、核心类型 CredentialRemovalGate 的凭据移除闸门，负责账号凭据集合、强度分类、再认证授权、移除请求与提交裁决。

公开接口：NewCredentialRemovalGate(cfg GateConfig) *CredentialRemovalGate；Config() GateConfig；CreateAccount(accountID string) error；AddCredential(accountID, credentialID string, kind CredentialKind, verified bool) error；AccountSummary(accountID string) (AccountSummary, error)；IssueReauthGrant(accountID, credentialID string) (string, error)；RequestRemoval(accountID, requestID string, credentialIDs []string) error；PendingRequest(requestID string) (RemovalRequest, bool)；ApproveRemoval(requestID, grantID string) (RemovalResult, error)；RevokeRequest(requestID string) error；Stats() GateStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 账号标识与凭据标识必须非空，重复账号返回 ErrAccountExists，未知账号返回 ErrAccountNotFound。
2. 凭据种类只允许 passkey、security_key、password、recovery_code；其他取值返回 ErrInvalidRequest，同一账号内重复凭据返回 ErrCredentialExists。
3. passkey 与 security_key 计为强因子；password 计为弱因子；只有已验证的 recovery_code 才计入恢复通道，未验证的恢复凭据按弱因子计数；验证状态只在创建凭据时记录，后续不随移除改变。
4. 再认证授权只能针对已存在的强因子签发；弱因子、未知凭据和未知账号分别返回 ErrInvalidRequest、ErrCredentialNotFound 与 ErrAccountNotFound。
5. 每个账号未消费的授权数量受 MaxActiveGrants 约束，达到预算返回 ErrGrantBudget；非正预算表示不限制。
6. 移除请求要求请求标识非空、凭据列表非空、列表内无空项且无重复；任一凭据不存在返回 ErrCredentialNotFound。
7. 同一请求标识重复提交相同账号与相同凭据集合视为成功；集合不同返回 ErrRequestConflict；不同请求标识可以提交相同集合。
8. 提交移除必须携带属于该账号且未消费的授权；授权缺失、已消费或属于其他账号都返回 ErrGrantInvalid，账号凭据集合不变；授权只在提交成功时消费，提交失败时保持未消费。
9. 提交时按整笔请求计算移除后的剩余集合：既没有强因子也没有已验证恢复通道时返回 ErrLastFactor，整笔请求保持待处理，授权不消费。
10. 提交成功后一次删除请求中的全部凭据并消费授权，结果记录移除列表与剩余强度；同一请求再次提交返回同一结果，不重复删除也不重复计数。
11. 撤销请求只删除待处理记录，未知或已提交的请求返回 ErrRequestNotFound；已提交结果不能被撤销，撤销不存在的请求也不得影响其他请求。
12. 快照必须保留账号、凭据、授权消费状态、待处理请求、已提交结果与计数；恢复后待处理请求可以继续提交，已提交请求重放结果一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：并发提交两笔各自只移除一个强因子的请求时，只能有一笔成功，另一笔必须得到 ErrLastFactor（并发/原子）；同一请求重复提交只生效一次（幂等/顺序）；账号、授权与结果必须随快照往返（快照/恢复）。

验收：交回两笔并发移除后的剩余强度、被拒绝请求的待处理状态，以及恢复后已提交结果的回放结论。

## 运行方式

```bash
go test ./...
```
