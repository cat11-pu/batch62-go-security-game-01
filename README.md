# batch62-go-safety-net-07

模块路径：`gsb/batch62-go-safety-net-07`
包名：`task`
实现文件：`nts_cookie_guard.go`
用例目录：`tests/`

## 题面

时间请求出现重放：同一份 Cookie 被两个并发请求同时使用，两次都拿到时间应答；Cookie 用尽后请求方仍发出未受保护的时间请求，并接受未经服务端认证的应答。更麻烦的是，重新协商期间旧关联的 Cookie 仍被算作可用，导致新关联建立后第一批请求就发生序号错乱。范围是 gsb/batch62-go-safety-net-07 的 nts_cookie_guard.go，包名 task，核心类型 NtsCookieGuard，负责密钥交换后的关联状态、一次性 Cookie 集合、服务端认证校验和时间请求的消耗。

公开接口：NewNtsCookieGuard(cfg NtsConfig) *NtsCookieGuard；Config() NtsConfig；BeginKeyExchange(associationID string) error；CompleteKeyExchange(associationID string, auth ServerAuth, cookies []Cookie) error；CookieCount() int；RotateCookies(cookies []Cookie) error；TimeRequest(associationID, cookieID string, auth ServerAuth) (TimeRequest, error)；AssociationState() string；PendingCookies() []string；RevokeAssociation() error；Stats() NtsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. BeginKeyExchange 要求关联标识不能为空白，否则返回 ErrInvalidAssociation；成功进入协商中并清空旧 Cookie；重复发起保持协商中但再次清空。协商中的关联不接受任何时间请求，避免半建立的关联被当成已关联使用。
2. CompleteKeyExchange 只在协商中且关联标识一致时接受，否则返回 ErrNotNegotiating；服务端认证的密钥标识与证明都不能为空白，否则返回 ErrServerAuth 且仍留在协商中。
3. 一次装载的 Cookie 数量必须落在 1 到 MaxCookies 之间，超出上限返回 ErrCookieBudget，数量为零返回 ErrNoCookies；集合内标识重复返回 ErrCookieDuplicate，失败时不改变状态。
4. 完成交换后进入已关联；每个 Cookie 只可使用一次，时间请求必须携带集合内且未使用过的标识，未知标识返回 ErrCookieUnknown。消耗顺序不影响结论，但同一标识在同一关联内永远只能成功一次。
5. 已使用过的 Cookie 再次出现返回 ErrCookieReused，并计入被拒绝复用；同一 Cookie 被并发请求同时使用时只能有一个请求成功。
6. 每个时间请求都重新校验服务端认证；认证不一致返回 ErrServerAuth，且不得消耗 Cookie、不得增加已发送计数。
7. 集合为空时的时间请求必须失败关闭并转入协商中，返回 ErrNoCookies，绝不发送未受保护的时间请求。
8. RotateCookies 只在已关联时接受；新增集合不得为空、不得与现有或自身重复、总数不得超过上限，超限返回 ErrCookieBudget 且原集合不变；成功追加后仍保持已关联。轮转只追加，不替换现有 Cookie，也不改变已消耗集合。
9. PendingCookies 按序号升序、序号相同按标识升序返回未使用 Cookie；Stats 报告持有数、已发送请求数、已消耗数、被拒绝复用数与重新协商次数。
10. 快照保留关联标识、服务端认证、Cookie 集合、已消耗标识与计数；恢复后已消耗的 Cookie 不得重新可用，未消耗的按原序号继续使用。恢复后的关联标识、服务端认证与 Cookie 序号必须与快照完全一致，不能重新编号。
11. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有状态保持不变；RevokeAssociation 清空关联与 Cookie，之后的时间请求返回 ErrNotAssociated。

硬约束：同一 Cookie 的并发消耗必须原子，只能产生一个成功请求（原子）；Cookie 持有量受 MaxCookies 约束，超限时整次装载或轮转失败关闭（上限/预算）；关联、认证、Cookie 与已消耗集合必须随快照往返，恢复后不得复活已用凭据（快照/恢复）。任何失败分支都不得扣减持有量或增加已发送计数。

请交回同一 Cookie 并发使用时的成功计数、空集合时请求的发送标记，以及快照恢复后被消耗 Cookie 的再次使用结论。

## 运行方式

```bash
go test ./...
```
