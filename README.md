# batch62-go-safety-auth-20

模块路径：`gsb/batch62-go-safety-auth-20`
包名：`task`
实现文件：`lockout_state_registry.go`
用例目录：`tests/`

## 题面

认证失败计数原本只按主体累计，攻击者换一个来源就继续尝试；来源已经锁定，主体维度却仍能通过认证；阈值下调后，历史计数被立即算成锁定。需要在模块 gsb/batch62-go-safety-auth-20 的文件 lockout_state_registry.go 中实现包名 task、核心类型 LockoutStateRegistry 的双维度锁定，负责主体与来源计数、锁定判定、访问结论、一次性解锁凭据与阈值调整。

公开接口：NewLockoutStateRegistry(cfg LockoutConfig) *LockoutStateRegistry；Config() LockoutConfig；SetThresholds(subjectThreshold, sourceThreshold int) error；RecordFailure(subjectID, sourceID string) (FailureVerdict, error)；CheckAccess(subjectID, sourceID string) (AccessDecision, error)；AuthenticateSuccess(subjectID, sourceID string) error；IssueUnlockCredential(subjectID string) (string, error)；UnlockSubject(subjectID, credential string) error；ClearSource(sourceID string) error；Counts(subjectID, sourceID string) (FailureCounts, bool)；Stats() LockoutStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 主体标识与来源标识都必须非空，空值返回 ErrInvalidRequest，也不得产生任何计数。
2. 每次失败同时给主体计数与来源计数各加一，返回两个计数与两个锁定标志；两个维度各自按自己的阈值独立判定。
3. 主体计数达到主体阈值后主体进入锁定；来源计数达到来源阈值后来源进入锁定；另一个维度未达阈值时保持未锁定，锁定后继续失败仍累加计数并保持锁定。
4. 检查访问时，任一维度锁定都必须拒绝；返回结论同时给出两个维度是否锁定以及各自剩余次数，剩余次数不得为负。
5. 认证成功只把主体计数清零并清除主体锁定，来源计数与来源锁定保持不变；主体或来源已锁定时成功认证返回 ErrSubjectLocked 或 ErrSourceLocked。
6. 解锁凭据只能针对已锁定主体签发；未锁定返回 ErrNotLocked，同一主体已有未使用凭据返回 ErrUnlockPending。
7. 解锁凭据必须一次性使用；凭据不存在或不属于该主体返回 ErrUnlockInvalid，已使用返回 ErrUnlockConsumed。
8. 解锁成功清零主体计数并清除主体锁定，来源计数与来源锁定不受影响；未知主体或凭据对不上时不得改动任何状态。
9. 清理来源要求来源已存在，未知来源返回 ErrSourceUnknown；清理后来源计数归零、来源锁定解除。
10. 新主体或新来源的跟踪数量受 MaxTrackedSubjects 与 MaxTrackedSources 约束，超预算返回 ErrTrackingBudget 且两个计数都不增加；非正预算表示不限制；预算只限制新维度，已跟踪维度的失败继续累加。
11. 阈值调整要求两个阈值都为正，否则返回 ErrInvalidRequest；调整后现有计数保留，不因调整本身产生新的锁定，之后的失败才按新阈值判定。
12. 快照必须保留两个维度的计数与锁定、凭据使用状态、凭据序号与阈值；恢复后锁定的主体和来源保持锁定，未使用的解锁凭据仍可消费，已使用的仍被拒绝；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一对主体与来源的并发失败必须原子累加，不能丢计数（并发/原子）；解锁凭据只能消费一次，重复使用必须失败关闭（幂等/顺序）；计数、锁定与凭据必须随快照往返（快照/恢复）；跟踪维度数量必须受预算约束（上限/预算）。

验收：交回并发失败后的两个维度计数、解锁凭据二次使用的结论，以及恢复后仍被锁定的维度清单。

## 运行方式

```bash
go test ./...
```
