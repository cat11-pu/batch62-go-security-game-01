# batch62-go-game-dev-15

模块路径：`gsb/batch62-go-game-dev-15`
包名：`task`
实现文件：`parry_window_arbiter.go`
用例目录：`tests/`

## 题面

玩家在格挡起手的第一帧被命中却没有触发弹反，弹反窗口结束帧的攻击又被算成了弹反；同一段防御里连续弹反三次仍然每次都开启反击窗口，格挡值耗尽后也没有进入破防。防御需要按帧划分弹反窗口与普通格挡，命中帧落在哪个窗口决定结果，弹反成功开启反击窗口，连续弹反超过上限后按普通格挡结算，格挡值耗尽转入破防。范围是模块 `gsb/batch62-go-game-dev-15` 的文件 `parry_window_arbiter.go`，包名 `task`，核心类型 `ParryWindowArbiter`，负责格挡起手、逐帧窗口判定、弹反计数、反击窗口、格挡值与破防。

公开接口：NewParryWindowArbiter(cfg ParryConfig) *ParryWindowArbiter；Config() ParryConfig；SetFrame(frame int64) error；StartBlock(defenderID string) (GuardState, error)；EndGuard(defenderID string) error；IncomingHit(defenderID string, attackNo int64) (HitResult, error)；GuardState(defenderID string) (GuardState, bool)；CounterUntil(defenderID string) (int64, bool)；AdvanceTo(frame int64) error；Stats() ParryStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. StartBlock 要求防御者标识非空；同一防御者在窗口未失效前重复起手返回 ErrAlreadyGuarding；起手时格挡值回到 GuardLimit，连续弹反计数与反击窗口清零，并记录起手帧。
2. 相对帧从起手帧算起：相对帧 0 到 ParryFrames-2 属于弹反窗口，相对帧 ParryFrames-1 起进入普通格挡，达到 ParryFrames+BlockFrames 后窗口失效；攻击帧正好落在弹反窗口结束的那一帧按普通格挡处理。
3. IncomingHit 要求攻击编号为正，防御者没有活动格挡返回 ErrNotGuarding；窗口已经失效返回 ErrGuardExpired 并把该防御者置为非活动，之后必须重新起手。
4. 命中落在弹反窗口且连续弹反次数未达上限时判定为弹反：连续计数加一、扣除 ParryCost、开启截至当前帧加 CounterFrames 的反击窗口，返回结果必须带上反击结束帧。
5. 命中落在普通格挡时判定为格挡，按 BlockCost 扣减格挡值；格挡值仍然大于 0 时继续保持在普通格挡。
6. 连续弹反次数达到 ConsecutiveLimit 后，再落在弹反窗口的命中按普通格挡结算，不再增加连续计数，也不开启新的反击窗口。
7. 格挡值降到 0 或以下时转为破防：格挡值清零、格挡窗口结束、收招帧延长，并且本次命中不开启反击窗口。
8. 格挡值未被耗尽时主动 EndGuard 只结束格挡，不进入破防硬直；结束后的命中返回 ErrNotGuarding，重复结束同样返回 ErrNotGuarding。
9. 同一攻击编号只判定一次，重复提交返回首次结果，不重复扣减格挡值；同一攻击编号被另一名防御者使用时返回 ErrAttackConflict。
10. 反击窗口按当前帧判断，帧号到达结束帧仍然有效，超过结束帧后 CounterUntil 返回 false；EndGuard 不改变已开启的反击窗口。
11. AdvanceTo 只允许帧号前进，倒退返回 ErrFrameBackwards 且状态不变；窗口失效由帧号决定，过期后 GuardState 返回非活动与失效阶段。
12. 快照必须保留当前帧、每名防御者的起手帧、格挡值、连续弹反计数、反击结束帧与已判定攻击编号；恢复后连续计数与反击窗口必须沿用原值；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：命中落在哪个窗口、是否弹反与反击结束帧只由当前帧和起手帧决定，任何调用顺序都必须得到同一结果（帧序/确定性）；格挡值与连续弹反次数都受上限约束，超限失败关闭（上限/预算）；同一攻击编号只判定一次，重复提交不得重复扣减（幂等）；同一次命中的窗口判定、格挡值扣减与反击窗口写入必须原子完成，不能出现已弹反但反击窗口未开启的中间态（原子）。

请交回一次弹反窗口内命中的反击窗口起止帧、一次普通格挡后的格挡值，以及连续弹反超出上限时的结算结果。

## 运行方式

```bash
go test ./...
```

## 包信息

- module: `gsb/batch62-go-game-dev-15`
- package: `task`
- Go: 1.23，仅标准库
