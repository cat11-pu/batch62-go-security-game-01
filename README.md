# batch62-go-game-dev-20

模块路径：`gsb/batch62-go-game-dev-20`
包名：`task`
实现文件：`reconnect_grace_arbiter.go`
用例目录：`tests/`

## 题面

对局席位在玩家短暂掉线后出现状态错乱：宽限期内重连拿回的是托管接管后的实时状态而不是断线帧状态，同一重连请求被重复提交后恢复两次并多扣宽限，宽限用尽后席位没有释放导致新玩家无法入座。席位恢复需要在模块 `gsb/batch62-go-game-dev-20` 的文件 `reconnect_grace_arbiter.go` 中实现包名 `task`、核心类型 `ReconnectGraceArbiter` 的断线宽限裁决器，负责入座、断线快照、托管接管、重连恢复与宽限结算。

公开接口：NewReconnectGraceArbiter(cfg GraceConfig) *ReconnectGraceArbiter；Config() GraceConfig；Join(seat int, playerID string, frame int64, power int, backpack map[string]int) (SeatView, error)；UpdateState(playerID string, power int, backpack map[string]int, frame int64) error；Disconnect(playerID string, frame int64) (SeatView, error)；Reconnect(playerID, requestID string, frame int64) (ReconnectResult, error)；Tick(frame int64) ([]Forfeit, error)；RunBotFrame(playerID string, frame int64) (SeatView, error)；Leave(playerID string, frame int64) error；Seat(seat int) (SeatView, bool)；PlayerState(playerID string) (SeatView, bool)；Backpack(playerID string) (map[string]int, error)；Stats() GraceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 入座要求玩家标识非空、席位非负且不超过 MaxSeats 减一，未知或超出范围的席位返回 ErrInvalidSeat；席位已有玩家返回 ErrSeatTaken，玩家已在场上返回 ErrPlayerExists。
2. 每个玩家有一份共享的宽限帧池，初始值为 GraceFrames；每次断线按 MaxDisconnects 限制次数，超过上限立即按弃权结算并释放席位，返回 ErrDisconnectLimit。
3. UpdateState 只接受在线玩家并保存战力与背包快照的副本；背包查询返回副本，调用方修改返回值不影响内部状态；对非在线玩家更新返回 ErrNotOnline。
4. Disconnect 冻结断线帧的快照，快照包含断线帧号、战力、背包与席位；断线后席位保留并进入托管状态，托管期间席位仍可被观战但不再计入在线人数。
5. Reconnect 在宽限池仍有剩余时把席位、战力与背包一次性还原为断线帧快照，并回到在线状态；恢复不是托管当前状态，托管期间的消耗不写回玩家背包。
6. 同一重连请求编号只恢复一次，重复提交返回第一次的恢复结果，不重复扣减宽限池，也不重复增加恢复计数；请求编号为空返回 ErrInvalidRequest。
7. 宽限池按断线后的帧差扣减，重连时先扣减到当前帧；扣减后池为负即视为过期并按弃权结算，返回 ErrGraceExpired；恰好扣到零的帧仍允许重连。
8. Tick 推进帧号并按帧差扣减所有托管玩家的宽限池，池为负的玩家按弃权结算并释放席位；返回值按席位升序列出被释放的玩家，帧号回退返回 ErrFrameOrder。
9. 弃权后玩家与席位都从场上去除，之后的 Seat 与 PlayerState 返回 false，重连返回 ErrForfeited；弃权计数只增不减，新玩家可以使用释放出的席位。
10. RunBotFrame 只在托管状态可用，每次记录一帧托管但不消耗宽限池、不改变战力与背包；在线玩家调用返回 ErrNotInGrace；Leave 只允许在线玩家，成功后释放席位。
11. 统计返回当前席位数、在线人数、托管人数以及累计弃权数、恢复次数与托管帧数；快照保存席位、断线快照、宽限池、已处理请求与弃权记录，恢复后重复请求仍返回原结果，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：重连恢复一次性还原席位、战力与背包，不出现只恢复一半的中间态（原子）；宽限池与断线次数共用一份预算，扣减只向前，重复请求不重复扣减（上限/预算、幂等）；托管只读取断线帧快照，不写回玩家背包（隔离）；席位、快照与已处理请求必须随快照往返（快照/恢复）。

请交回一次宽限内重连前后的战力与背包、同一请求重复提交后的恢复计数，以及宽限池耗尽后的席位释放结果。

## 运行方式

```bash
go test ./...
```
