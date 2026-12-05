# batch62-go-safety-auth-01

模块路径：`gsb/batch62-go-safety-auth-01`
包名：`task`
实现文件：`mixup_issuer_binder.go`
用例目录：`tests/`

## 题面

多授权服务器接入后，回调请求携带的签发方与登录发起时的签发方不一致时，系统仍然用回调里的签发方地址换取授权码并建立会话，导致一个签发方的授权码被送到另一个签发方的令牌端点；签发方字段缺失的旧版应答也被当作合法回调，登录事务在作废后还能被重新使用，已发出的会话凭据无法确认归属。范围是 gsb/batch62-go-safety-auth-01 的 mixup_issuer_binder.go，包名 task，核心类型 MixupIssuerBinder，负责签发方登记、登录事务发起、回调校验、授权码换取与事务快照。

公开接口：NewMixupIssuerBinder(cfg MixupConfig) *MixupIssuerBinder；Config() MixupConfig；SetNow(now time.Time)；RegisterIssuer(issuer, authorizationEndpoint, tokenEndpoint string) error；Issuer(issuer string) (IssuerInfo, bool)；BeginLogin(issuer string) (LoginTransaction, error)；HandleCallback(state, iss, code string) (CallbackReceipt, error)；Exchange(receipt CallbackReceipt) (Session, error)；LookupTransaction(state string) (LoginTransaction, bool)；Invalidate(state string) error；Stats() MixupStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 签发方标识、授权端点与令牌端点都必须非空，否则返回 ErrInvalidRequest；重复登记返回 ErrIssuerExists，未登记签发方返回 ErrIssuerUnknown；登记成功后 Issuer 返回首次登记的端点，不被后续重复登记覆盖。
2. BeginLogin 只在已登记签发方上创建事务，state 与 nonce 非空，状态为 initiated，创建时刻取当前模块时钟；事务存活期为正时同时记录到期时刻。
3. 同一签发方的未完成事务受 MaxPendingPerIssuer 限制，达到上限返回 ErrTransactionBudget 且不创建事务；非正上限表示不限。
4. HandleCallback 要求 state 与 code 非空，否则返回 ErrInvalidRequest；未知 state 返回 ErrStateUnknown；已过期事务被作废并返回 ErrTransactionInvalid。
5. 回调签发方必须与事务发起时完全一致；不一致时事务立即作废且不可复活，返回 ErrIssuerMismatch，不得换取授权码；签发方缺失按不一致处理，不能回落到默认签发方。
6. 同一个 state 的回调只能被接受一次，重复投递返回 ErrCallbackConsumed，不改变事务状态，也不重复计数。
7. 回调接受后事务进入 callback，回执记录 state、签发方、授权码与该签发方登记的令牌端点；回执任一项与事务不一致时 Exchange 返回 ErrIssuerMismatch。
8. Exchange 只能对 callback 状态的事务执行一次；成功后事务进入 bound，会话绑定该签发方与令牌端点；再次换取返回 ErrExchangeConsumed。
9. Invalidate 可作废 initiated 或 callback 状态事务，未知 state 返回 ErrStateUnknown；已 bound 或已作废事务返回 ErrTransactionInvalid；作废事务不计入未完成数。
10. 同一浏览器并行发起两个签发方的登录且回调顺序与发起顺序相反时，两个事务仍各自按自身签发方独立校验与换取。
11. 快照保留签发方、事务状态、已消费标记、序号与作废计数；恢复后未完成事务可继续回调或换取，已消费事务不得重新换取，新事务不得复用恢复前的 state。
12. Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且现有内容不变；Stats 返回签发方数、未完成数、会话数与作废数。

硬约束：同一事务的并发回调只能有一个成功，并发换取也只能有一个成功（并发/原子）；重复回调与重复换取必须返回已消费且不改变状态（幂等/顺序）；签发方、事务状态、已消费标记与序号必须随快照往返，恢复后不得复活作废事务（快照/恢复）；未完成事务按签发方计数，达到上限失败关闭（上限/预算）。

请交回签发方错配与缺失时的作废记录、重复回调的消费计数，以及快照恢复后的换取结论。

## 运行方式

```bash
go test ./...
```
