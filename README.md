# batch62-go-safety-auth-05

模块路径：`gsb/batch62-go-safety-auth-05`
包名：`task`
实现文件：`dynamic_client_registrar.go`
用例目录：`tests/`

## 题面

动态注册接口在软件声明签名校验失败时仍创建了调用方；同一软件标识重复提交会生成多个调用方标识；重定向地址数量超过预算时被裁剪保留而不是整单拒绝；调用方记录在多次提交之间不断分叉，下游无法按软件标识稳定识别同一个调用方。范围是 gsb/batch62-go-safety-auth-05 的 dynamic_client_registrar.go，包名 task，核心类型 DynamicClientRegistrar，负责信任密钥、声明验签、重定向预算、调用方收敛与状态迁移。

公开接口：NewDynamicClientRegistrar(cfg RegistrarConfig) *DynamicClientRegistrar；Config() RegistrarConfig；SetNow(now time.Time)；SetTrustKey(keyID string, key []byte) error；VerifyStatement(statement SoftwareStatement) error；Register(statement SoftwareStatement) (ClientMetadata, error)；Lookup(clientID string) (ClientMetadata, bool)；LookupBySoftware(softwareID string) (ClientMetadata, bool)；Restrict(clientID string) (ClientMetadata, error)；Disable(clientID string) (ClientMetadata, error)；Stats() RegistrarStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 信任密钥标识与密钥都必须非空，否则返回 ErrInvalidRequest；未设置信任密钥时注册返回 ErrNoTrustKey，密钥标识未知返回 ErrUnknownKey。
2. 软件声明签名按软件标识、提交顺序的重定向地址、密钥标识、签发时刻与失效时刻的 Unix 秒依次拼接后做 HMAC-SHA256 校验，不匹配返回 ErrBadSignature。
3. 软件标识非空；声明在模块时钟之前签发返回 ErrStatementNotYetValid，已过期返回 ErrStatementExpired；时间比较只使用模块时钟。
4. 重定向地址至少一条；每条必须能被解析、带主机、无用户信息、无片段，协议策略在允许列表内，列表为空时只允许 https，否则返回 ErrInvalidRedirect。
5. 重定向地址数量超过 MaxRedirectURIs 时整单拒绝并返回 ErrRedirectBudget，不创建记录；非正上限表示不限。
6. 同一软件标识首次注册创建调用方记录，状态为 registered，生成非空且在同一进程内唯一的调用方标识，保存软件标识、重定向地址、密钥标识与修订号。
7. 同一软件标识重复注册返回既有记录与既有调用方标识，不新增记录、不改变重定向地址与修订号，即使新声明的重定向地址不同。
8. 已登记软件标识改用另一信任密钥的声明提交时必须拒绝，返回 ErrSoftwareKeyConflict，不得覆盖原记录。
9. 通配主机、空主机或以点开头的主机都不合法；即使重定向总数未超预算，也必须整单拒绝。
10. Restrict 将 registered 记录置为 restricted，重复调用返回原记录；Disable 将记录置为 disabled，重复调用返回原记录；对 disabled 记录再 Restrict 返回 ErrClientDisabled；状态迁移只前进不后退。
11. 未知调用方返回 ErrClientNotFound；并发注册同一软件标识时只创建一个调用方，所有成功调用返回同一标识。
12. 快照保留信任密钥、调用方记录、软件索引与状态；恢复后重复注册仍收敛到原调用方，状态不丢失；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一软件标识的并发注册只能创建一个调用方并返回同一标识（并发/原子）；签名、有效期与重定向预算必须在创建前失败关闭（上限/预算）；同一软件标识重复提交必须收敛到原记录且不新增（幂等/顺序）；信任密钥、调用方状态与软件索引必须随快照往返（快照/恢复）。

请交回签名与预算失败时的拒绝计数、同一软件标识的收敛结果，以及快照恢复后的状态。

## 运行方式

```bash
go test ./...
```
