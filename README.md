# batch62-go-safety-auth-19

模块路径：`gsb/batch62-go-safety-auth-19`
包名：`task`
实现文件：`domain_claim_verifier.go`
用例目录：`tests/`

## 题面

同一邮箱域名先后被两个租户声明，先完成的验证却把后完成的声明一起改成了已验证；挑战记录在验证后被清理，自动加入随即失效；撤销一个冻结声明时把另一个租户的域名归属也删掉了；自动加入还把尚未验证的域名直接放行。需要在模块 gsb/batch62-go-safety-auth-19 的文件 domain_claim_verifier.go 中实现包名 task、核心类型 DomainClaimVerifier 的域名声明验证，负责声明发起、TXT 挑战校验、冲突裁决、自动加入策略与撤销。

公开接口：NewDomainClaimVerifier(cfg VerifierConfig) *DomainClaimVerifier；Config() VerifierConfig；BeginClaim(tenantID, domain string) (DomainClaim, error)；Claim(tenantID, domain string) (DomainClaim, bool)；VerifyClaim(tenantID, domain string, txtRecords []string) (DomainClaim, error)；AutoJoin(domain string) (string, bool)；RevokeClaim(tenantID, domain string) error；ClaimsByTenant(tenantID string) []DomainClaim；Stats() ClaimStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 租户标识与域名都必须非空；域名统一去除首尾空白并转为小写，缺少点号、含空白、含 @ 或斜杠的域名返回 ErrInvalidRequest。
2. 每个租户的声明数量受 MaxClaimsPerTenant 约束，新增声明超预算返回 ErrClaimBudget；非正预算表示不限制。
3. 同一租户对同一域名重复发起声明返回同一挑战值与同一状态，不新增记录；不同租户可以对同一域名同时持有待验证声明，挑战值必须不同。
4. 未声明的租户或域名查询返回 false；声明记录必须保留租户、域名、状态与挑战值；未持有声明的租户列出结果为空。
5. 验证待处理声明时，挑战值必须以完整字符串出现在本次发布的 TXT 记录中，记录可以有多条，只要其中一条完全匹配即可；缺失或不匹配返回 ErrChallengeMismatch，声明保持待验证。
6. 首个通过挑战的租户转为已验证，并成为该域名的自动加入归属；AutoJoin 只返回当前已验证归属。
7. 域名已有已验证归属时，另一租户即使挑战通过也转为冻结并返回 ErrDomainFrozen；冻结声明不得覆盖原归属。
8. 已验证声明重复验证视为成功并返回原记录，不重复改变状态；冻结声明重复验证返回 ErrDomainFrozen。
9. 撤销待验证声明直接删除记录；撤销已验证声明同时删除域名归属，使 AutoJoin 立即返回 false；撤销待验证声明不得影响其他租户的同域名声明。
10. 只有声明所属租户可以撤销；冻结声明撤销返回 ErrNotOwner，原归属保持不变。
11. 撤销后再次发起声明必须生成新的挑战值，旧挑战值不能再通过验证；新挑战通过后重新建立归属。
12. 快照必须保留全部声明、已验证归属、挑战序号与状态；恢复后待验证声明仍可用原挑战通过，冻结与撤销结论不得改变；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变，归属与计数也不得变化。

硬约束：同一域名的冲突裁决必须原子完成，只能有一个租户转为已验证，另一方冻结（原子/顺序）；重复发起、重复验证与撤销必须幂等（幂等/顺序）；声明、归属与挑战序号必须随快照往返（快照/恢复）。

验收：交回两个租户竞争同一域名后的状态与归属、撤销前后自动加入的返回值，以及恢复后冻结声明的验证结论。

## 运行方式

```bash
go test ./...
```
