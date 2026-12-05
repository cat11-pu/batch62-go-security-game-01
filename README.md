# batch62-go-safety-net-04

模块路径：`gsb/batch62-go-safety-net-04`
包名：`task`
实现文件：`snmp_usm_guard.go`
用例目录：`tests/`

## 题面

权威引擎重启后启动计数回退，认证请求仍被放行；发现报文和认证报文使用不同引擎标识时，时间窗被错误刷新，用户凭据的本地化密钥也与引擎标识脱节。需要在模块 gsb/batch62-go-safety-net-04 的文件 snmp_usm_guard.go 中实现包名 task、核心类型 SnmpUsmGuard 的用户安全模型守卫：以权威引擎标识与启动计数建立时间基准，按引擎标识派生用户密钥，并在时间窗外或失败预算耗尽时失败关闭。

公开接口：NewSnmpUsmGuard(cfg UsmConfig) *SnmpUsmGuard；Config() UsmConfig；SetNow(now time.Time)；Discover(engineID string, boots int, engineTime int64) (EngineState, error)；AddUser(userName, credential string) (UsmUser, error)；RemoveUser(userName string) error；LocalizeKey(userName string) (string, error)；Authenticate(req UsmRequest) (AuthResult, error)；LookupEngine() (EngineState, bool)；LookupUser(userName string) (UsmUser, bool)；Stats() UsmStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 引擎标识必须非空，启动计数与引擎时间不能为负；非法发现返回 ErrInvalidRequest，且不改变已有引擎状态。
2. 首次发现记录权威引擎标识、启动计数与引擎时间并标记为已发现；发现属于未认证报文，不增加认证失败计数。
3. 用户标识与凭据必须非空；未发现引擎时添加用户返回 ErrEngineUnknown；用户数受 MaxUsers 限制，超过返回 ErrUserBudget。
4. 本地化密钥由用户凭据与当前权威引擎标识共同派生；同一凭据在不同引擎标识下得到不同密钥；LocalizeKey 返回当前引擎下的密钥。
5. 认证请求的引擎标识必须等于当前权威引擎标识，否则返回 ErrEngineMismatch；用户必须存在，未知用户返回 ErrUserNotFound，且不改变失败计数。
6. 请求启动计数小于当前启动计数属于启动计数回退：请求被丢弃并返回 ErrBootRegression，不能按时间戳新旧放行，引擎进入需要重新发现的状态，重新发现前拒绝后续认证。
7. 请求启动计数大于当前值时视为引擎重启，接受新的启动计数并以请求携带的引擎时间作为新基准；用户本地化密钥继续按同一引擎标识有效。
8. 请求引擎时间与当前引擎时间之差超过 TimeWindow 返回 ErrOutsideWindow，认证失败计数加一；时间窗只比较引擎时间，不读取系统时钟。
9. 本地化密钥不匹配返回 ErrAuthMismatch 并增加该用户的连续失败计数；连续失败达到 MaxAuthFailures 后用户被锁定，之后即使提交正确密钥也返回 ErrUserLocked。
10. 认证成功清零该用户的连续失败计数并增加接受计数；发现与认证分别计数；Stats 给出用户数、接受数、拒绝数、发现数、失败数与锁定用户数。
11. 快照保留引擎标识、启动计数、引擎时间、已发现标记、全部用户凭据与本地化密钥、连续失败计数与累计统计；恢复后时间窗、锁定与密钥派生结果不变；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：引擎发现、用户登记、失败计数与认证必须原子完成，同一用户的并发失败必须被完整计数并只锁定一次（并发/原子）；引擎标识、启动计数、引擎时间、用户凭据、本地化密钥与累计统计必须随快照往返（快照/恢复）；用户数与连续失败次数都有硬上限，达到后必须失败关闭（上限/预算）；同一凭据与同一引擎标识必须始终派生出同一本地化密钥（确定性）。

请交回启动计数回退前后的引擎状态、时间窗外的认证返回，以及快照恢复后本地化密钥与锁定计数的核对结果。

## 运行方式

```bash
go test ./...
```
