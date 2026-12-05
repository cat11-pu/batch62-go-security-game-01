# batch62-go-game-dev-14

模块路径：`gsb/batch62-go-game-dev-14`
包名：`task`
实现文件：`fishing_tension_arbiter.go`
用例目录：`tests/`

## 题面

钓鱼对局里，鱼在挣扎与歇息之间的切换与帧号对不上，玩家在同一帧提交两次收线却只看到其中一次的结算结果，断线和上钩在同一帧发生时系统还错误地发放了渔获。钓鱼对局需要按帧号与阶段表确定鱼的状态，让挣扎期的收线抬高张力、歇息期的收线推进收线进度，并在同一帧的多次操作里只结算编号最小的一次。范围是模块 `gsb/batch62-go-game-dev-14` 的文件 `fishing_tension_arbiter.go`，包名 `task`，核心类型 `FishingTensionArbiter`，负责抛竿、咬钩、收线操作、张力与收线进度双计量、断线与上钩判定。

公开接口：NewFishingTensionArbiter(cfg FishingConfig) *FishingTensionArbiter；Config() FishingConfig；SetFrame(frame int64) error；Cast(playerID, castID string) (FishingSession, error)；Bite(playerID string) (FishingSession, error)；Reel(playerID string, opNo int64) (FishingSession, error)；EndCast(playerID string) (FishingSession, error)；AdvanceTo(frame int64) ([]FishingSession, error)；Session(playerID string) (FishingSession, bool)；Stats() FishingStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 玩家标识与抛竿标识必须非空；同一玩家只能有一条等待咬钩或拉扯中的对局，重复抛竿返回 ErrAlreadyFishing，不同玩家可各自抛竿。
2. Bite 只接受等待咬钩的对局，咬钩后进入拉扯并记录咬钩帧号；未抛竿返回 ErrSessionNotFound，已经在拉扯或已经结束再咬钩返回 ErrNotWaiting。
3. 鱼阶段由咬钩后的帧偏移与阶段表确定，阶段表由挣扎段与歇息段交替组成，每段有固定帧数；偏移按总帧数取模，阶段表耗尽后回到第一阶段而不是停在原地。
4. Reel 只接受拉扯中的对局，操作编号必须为正；操作按帧缓存，同一编号重复提交视为幂等，不重复占用缓存名额。
5. 每帧最多缓存 MaxOpsPerFrame 个操作，超出返回 ErrOpBudget；帧推进时只结算该帧编号最小的一个操作，其余缓存操作丢弃，不产生任何效果。
6. 收线结算发生在帧推进时：先按操作提交帧对应的鱼阶段结算，再把当前帧推进一帧并更新鱼阶段；同一帧的结算结果只取决于该帧阶段与最小操作编号。
7. 挣扎期收线同时抬高张力并推进收线进度；歇息期收线只推进收线进度，张力保持不变（这一条是阶段差异要求）。
8. 张力到达上限时对局转为断线，收线进度到达目标时转为上钩；两者在同一帧同时达到时先判断断线，不发放渔获（这一条是判定顺序要求）。
9. EndCast 可以结束等待咬钩或拉扯中的对局并转为空手结束，不发放渔获；已经断线、上钩或结束的对局再提交操作或结束都返回 ErrSessionClosed。
10. 断线、上钩与空手结束都会释放对局名额，之后可以重新抛竿；统计返回累计抛竿数、当前等待数、当前拉扯数、断线数、上钩数与空手结束数。
11. AdvanceTo 只允许帧号前进，倒退返回 ErrFrameBackwards 且状态不变；推进过程中先结算旧帧缓存，再更新阶段，不得跳过中间阶段。
12. 快照必须保留当前帧、玩家对局、阶段、张力、收线进度、最近结算编号与未结算操作；恢复后继续推进时阶段与结算编号必须从原值延续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：鱼阶段与结算只由帧号、阶段表和操作编号决定，任何调用顺序都必须得到同一结果（帧序/确定性）；张力上限、收线目标与单帧操作数都受预算约束，超限失败关闭（上限/预算）；同一操作编号只结算一次，重复提交不得重复推进（幂等）；一帧的最小操作结算与状态迁移必须原子完成，不能出现已结算但阶段未更新的中间态（原子）。

请交回一次同帧双操作的结算编号、一次断线与一次上钩的最终状态，以及阶段表回绕后的鱼阶段。

## 运行方式

```bash
go test ./...
```

## 包信息

- module: `gsb/batch62-go-game-dev-14`
- package: `task`
- Go: 1.23，仅标准库
