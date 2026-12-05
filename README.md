# batch62-go-safety-sys-08

模块路径：`gsb/batch62-go-safety-sys-08`
包名：`task`
实现文件：`signal_delivery_guard.go`
用例目录：`tests/`

## 题面

跨进程信号投递上线后，一个普通用户向另一用户的进程发送终止信号仍然成功；进程号被复用时信号打到了刚启动的新进程；配额耗尽后的投递还写入了半个信号状态。审计发现投递路径只校验了目标进程号是否存在，没有核对发送者凭据、目标句柄代际与信号类别。范围是 gsb/batch62-go-safety-sys-08 的 signal_delivery_guard.go，包名 task，核心类型 SignalDeliveryGuard，负责目标登记、代际校验、凭据裁决、信号分类与配额推进。

公开接口：NewSignalDeliveryGuard(cfg SignalConfig) *SignalDeliveryGuard；Config() SignalConfig；GrantManager(cred ProcCredential) error；RevokeManager(cred ProcCredential) error；RegisterTarget(state TargetState) (TargetRecord, error)；Target(targetID string) (TargetRecord, bool)；MarkExited(targetID string) error；Reap(targetID string) error；Deliver(req SignalRequest) (DeliveryReceipt, error)；Quota(targetID string) (QuotaState, bool)；Stats() SignalStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 目标标识、用户与会话都必须非空，否则返回参数错误；同一目标在未回收前重复登记返回目标已存在。
2. 每个目标按登记次数推进代际，目标退出并回收后再次登记得到下一代；代际只增不减。
3. 只有已退出未回收的目标才能被回收；未退出返回目标仍在运行，未知目标返回目标不存在。
4. 投递要求目标、代际与信号类别齐全，代际必须等于当前代际，落后或超前都按代际不符拒绝且不投递。
5. 终止类信号只允许同会话发送者或具备管理凭据的发送者发出；跨用户、跨会话且无管理凭据的请求一律拒绝。
6. 普通信号允许同用户发送者或管理凭据发送者发出；跨用户且无管理凭据时拒绝。
7. 管理凭据在投递时按当前登记状态求值；凭据被撤销后同一发送者的请求不得继续按管理身份放行。
8. 终止类与普通类配额分开计算，只有投递成功才推进对应配额；拒绝、代际不符与参数错误都不消耗配额。
9. 配额耗尽后继续投递返回配额耗尽，目标状态、输入缓冲与统计中的成功计数都不变，不做截断投递。
10. 目标处于已退出未回收状态时，终止类信号按幂等成功处理且不重复计配额；普通信号返回目标已退出。
11. 快照保留目标、代际序列、管理凭据、两类配额与成功计数；恢复后已退出标记、配额和代际继续有效，新登记不得复用旧代际。
12. 恢复拒绝空载荷或无法识别的载荷并保持现有状态；Stats 返回活动目标数、已退出数、两类投递数与拒绝数。

硬约束：代际校验、凭据裁决与配额推进在同一临界区完成，并发投递不得超发（并发/原子）；配额耗尽与凭据不足必须失败关闭，不得部分投递（上限/预算）；同一目标同一代际的成功投递计数只增一次，重复登记与重复回收不改变代际（幂等/顺序）；目标代际、已退出标记与配额必须随快照往返（快照/恢复）。

请交回代际落后与跨用户终止的拒绝记录、两类配额的消耗差异，以及快照恢复后的代际与配额结论。

## 运行方式

```bash
go test ./...
```
