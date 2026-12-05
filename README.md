# batch62-go-safety-auth-07

模块路径：`gsb/batch62-go-safety-auth-07`
包名：`task`
实现文件：`ldap_bind_gate.go`
用例目录：`tests/`

## 题面

目录认证入口在绑定阶段连续出现三类异常：未协商传输保护的连接仍能完成简单绑定；空密码被当作匿名绑定直接放行；引用跳转在同一主机上反复指向自身，连接无法终止。这些问题使目录会话在不可信通道上被建立，也让引用链路失去上界。需要在模块 `gsb/batch62-go-safety-auth-07` 的文件 `ldap_bind_gate.go` 中实现包名 `task`、核心类型 `LdapBindGate` 的绑定闸门，负责 DN 规范化、账户登记、连接状态、绑定裁决与引用跟随。

公开接口：NewLdapBindGate(cfg BindConfig) *LdapBindGate；Config() BindConfig；NormalizeDN(dn string) (string, error)；RegisterAccount(dn, password string) error；RegisterReferral(dn, targetHost string) error；OpenConnection(connID string) error；NegotiateProtection(connID string) error；Bind(connID string, req BindRequest) (BindResult, error)；FollowReferral(connID, targetHost string) (BindResult, error)；CloseConnection(connID string) error；Stats() BindStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. DN 规范化按逗号拆分，每段必须恰好包含一个等号；属性类型与值都去首尾空白、合并内部连续空白并转为小写，再用逗号连接；空段、空属性或空值返回 ErrInvalidDN。
2. 账户登记使用规范化 DN，密码长度必须在 MinPasswordLen 与 MaxPasswordLen 之间，否则返回 ErrPasswordPolicy；重复 DN 返回 ErrAccountExists；账户只保存密码摘要，不保存明文。
3. 连接标识必须非空；重复打开返回 ErrConnectionExists；未知连接返回 ErrConnectionNotFound；关闭一个已关闭连接返回成功，未知连接仍返回 ErrConnectionNotFound。
4. 绑定前必须先协商传输保护；未保护连接发起绑定返回 ErrTransportRequired，并立即关闭该连接，之后对该连接的任何操作都返回 ErrConnectionClosed。
5. 空 DN 或空密码的简单绑定一律按匿名绑定失败关闭，返回 ErrAnonymousBind，且不得进入账户比对；绑定机制只接受 simple 与 sasl，其他机制返回 ErrInvalidRequest。
6. 绑定使用规范化 DN 与账户摘要比对；成功后返回规范化 DN；对同一 DN 重复绑定视为成功且不增加尝试次数；对另一个 DN 绑定返回 ErrAlreadyBound。
7. 密码错误的绑定返回 ErrInvalidCredentials 并消耗一次尝试；尝试次数达到 MaxBindAttempts 时关闭连接并返回 ErrAttemptBudget，关闭后的绑定返回 ErrConnectionClosed。
8. 引用账户的绑定不建立会话，返回 ReferralHost；FollowReferral 只能跟随该连接当前待处理的引用，目标不一致返回 ErrReferralMismatch；引用目标为空时登记返回 ErrInvalidRequest，没有待处理引用时跟随返回 ErrReferralMismatch。
9. 引用目标必须位于 AllowedReferralHosts 且不能等于 LocalHost；不允许的主机返回 ErrReferralNotAllowed，目标等于 LocalHost 的自环返回 ErrReferralLoop，且都不消耗引用次数。
10. 每个连接最多跟随一次引用；重复跟随返回 ErrReferralLimit；跟随成功后连接进入已绑定状态，返回规范化 DN。
11. Stats 统计成功绑定、拒绝、发出的引用与关闭连接数；Reset 清空统计与连接，但保留账户与配置。
12. 快照必须保留配置、账户摘要、引用目标、连接状态与统计；恢复后已绑定连接继续保持已绑定，错误密码仍被拒绝；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：绑定尝试计数、连接状态迁移与统计更新必须原子完成，并发绑定不能出现两个成功会话（原子）；引用只能按待处理结果跟随一次，重复或乱序调用必须失败关闭（幂等/顺序）；尝试次数与引用次数都有明确上限（上限/预算）；连接状态、账户摘要与统计必须随快照往返（快照/恢复）。

请交回未受保护连接绑定后的连接状态、引用跟随的主机判决，以及尝试次数耗尽时的错误与统计。

## 运行方式

```bash
go test ./...
```
