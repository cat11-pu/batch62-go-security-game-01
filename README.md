# batch62-go-safety-auth-10

模块路径：`gsb/batch62-go-safety-auth-10`
包名：`task`
实现文件：`jwt_client_auth_cache.go`
用例目录：`tests/`

## 题面

令牌端点在调用方断言流量突增时出现重复认证：同一份断言在一次成功之后又被接受，两个并发请求同时通过一次性标识检查，缓存达到上限后仍继续写入。去重结论在缓存重启后也没有保留，重复断言仍可再次通过。调用方轮换签名密钥后，旧 kid 的断言在允许时限内仍被放行，受众字段指向其他端点也没有被拦住。需要在模块 `gsb/batch62-go-safety-auth-10` 的文件 `jwt_client_auth_cache.go` 中实现包名 `task`、核心类型 `JwtClientAuthCache` 的断言缓存，负责调用方登记、密钥命中、声明校验、一次性标识去重与缓存上限。

公开接口：NewJwtClientAuthCache(cfg AssertionConfig) *JwtClientAuthCache；Config() AssertionConfig；SetNow(now int64)；RegisterClient(clientID string, keys []ClientKey) error；AddKey(clientID string, key ClientKey) error；RetireKey(clientID, kid string) error；SignAssertion(clientID, kid string, a ClientAssertion) (ClientAssertion, error)；Authenticate(a ClientAssertion) (AssertionResult, error)；Seen(clientID, jti string) bool；Prune() int；Stats() CacheStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 调用方标识、kid、一次性标识与受众都必须非空，否则返回 ErrInvalidRequest；同一调用方登记重复 kid 返回 ErrKeyExists，重复登记调用方返回 ErrClientExists。
2. 每个调用方至少登记一个签名密钥；算法仅支持 HS256，空密钥或空 kid 返回 ErrInvalidRequest。
3. SignAssertion 使用调用方已登记密钥计算签名；未知调用方返回 ErrUnknownClient，未知 kid 返回 ErrUnknownKey，已退役 kid 返回 ErrRetiredKey；AddKey 对未知调用方返回 ErrUnknownClient，重复 kid 返回 ErrKeyExists。
4. Authenticate 先做结构校验，再查调用方与密钥，再验签；未知调用方返回 ErrUnknownClient，未知 kid 返回 ErrUnknownKey，签名不匹配返回 ErrSignature。
5. 受众必须与 TokenEndpoint 完全一致，否则返回 ErrAudience；该检查在验签之后执行，不得因为受众错误而跳过签名校验。
6. IssuedAt 晚于当前逻辑时刻加 ClockSkew 返回 ErrNotYetValid；ExpiresAt 不晚于当前逻辑时刻返回 ErrExpired；有效时段长度超过 MaxLifetime 或不为正返回 ErrLifetime。
7. 同一调用方的同一一次性标识在允许保留期内只能成功一次；第二次及以后返回 ErrReplay，且不得刷新保留期，保留期也不得因为拒绝而延长。
8. 一次性标识只在断言允许的时间范围内保留，超出范围后由 Prune 清除；Prune 返回清除条数并计入淘汰数。
9. 缓存条目数不得超过 MaxCacheEntries；满时先清除已过期条目，仍然满则返回 ErrCacheFull，且不得写入新条目。
10. 成功结果携带调用方、一次性标识与过期时刻；Seen 只查询当前缓存，不触发淘汰。
11. Stats 统计当前缓存条数、接受数、拒绝数与淘汰数；Reset 清空缓存与统计，但保留调用方密钥登记与逻辑时刻。
12. 快照必须保留配置、调用方密钥、缓存条目、统计与逻辑时刻；恢复后已用一次性标识仍然拒绝重复，未过期断言继续有效；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：检查重复与写入缓存必须在同一临界区完成，同一断言并发认证只能成功一次（原子）；一次性标识去重按调用方隔离，重复请求必须失败关闭（幂等/顺序）；缓存条目数与断言有效时段都有硬上限（上限/预算）；快照必须保留去重结论，恢复后不能重放已接受的断言（快照/恢复）。

请交回同一断言并发认证的成功计数、缓存满时的拒绝结论，以及快照恢复后重复一次性标识的判决。

## 运行方式

```bash
go test ./...
```
