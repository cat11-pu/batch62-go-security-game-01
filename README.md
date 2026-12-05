# batch62-go-game-dev-18

模块路径：`gsb/batch62-go-game-dev-18`
包名：`task`
实现文件：`map_rotation_arbiter.go`
用例目录：`tests/`

## 题面

地图轮换在连续对局中出现重复与争议：上一轮刚打完的地图下一轮又被选中，票数相同的两张地图谁胜出取决于投票先后，候选不足时直接复用最近一轮而不是先放宽排除范围。轮换裁决需要在模块 `gsb/batch62-go-game-dev-18` 的文件 `map_rotation_arbiter.go` 中实现包名 `task`、核心类型 `MapRotationArbiter` 的轮换裁决器，负责地图登记、连续不重复窗口、投票加权与单帧锁定。

公开接口：NewMapRotationArbiter(cfg RotationConfig) *MapRotationArbiter；Config() RotationConfig；RegisterMap(spec MapSpec) error；BeginRound(frame int64) (RoundView, error)；Vote(playerID, mapID string, frame int64) error；Leave(playerID string, frame int64) error；Select(frame int64) (RoundView, error)；Advance(frame int64) (RoundView, error)；CurrentRound() RoundView；History() []RoundRecord；Stats() RotationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 地图标识必须非空且唯一，权重必须为正；重复登记返回 ErrMapExists，非法登记返回 ErrInvalidMap；轮换表按登记顺序保存，登记失败不改变现有地图。
2. 每轮开始时在所有已登记地图中排除最近 NoRepeatWindow 轮已经选中的地图；候选数不足 MinCandidates 时先把窗口减少一轮再重新计算，最近一轮用过的地图最后才被纳入。
3. BeginRound 只在上一轮已经完成加载后允许，重复开始返回 ErrRoundState；没有任何地图时返回 ErrNoMaps；本轮候选集在开始时固定，轮中新增地图不进入候选。
4. 投票只在本轮投票阶段接受，玩家与地图标识都必须非空，地图必须属于本轮候选，否则返回 ErrInvalidRequest 或 ErrMapNotCandidate；同一玩家再次投票替换自己的旧票，不累计。
5. 投票离开的玩家票保留到本轮结束，不从计票撤回；Leave 对没有投票的玩家返回 ErrNoVote，对已投票玩家只记录离开。
6. 得分按地图权重乘以票数计算；Select 在单帧内锁定唯一地图，票数相同按地图标识升序，票数为零时按轮换表顺序取首个候选。
7. 一轮只能锁定一次，重复 Select 返回 ErrRoundLocked；锁定后不再接受投票或新玩家加入本轮，BeginRound 返回 ErrRoundState。
8. Advance 只在已锁定后允许，完成加载并把轮次加一并回到可开始状态；未锁定就推进返回 ErrRoundState；CurrentRound 返回轮次、阶段、候选、得分、已选地图与是否放宽过窗口。
9. 所有操作使用同一个帧号序列，帧号不得小于已处理的最大帧，否则返回 ErrFrameOrder；投票、锁定与推进不依赖真实时钟或随机源。
10. History 按完成顺序返回每轮次与地图标识；统计返回完成轮数、累计投票次数、锁定次数、放宽窗口轮数与离开玩家数。
11. 快照保存地图表、轮换历史、当前轮候选、投票、锁定与帧号；恢复后本轮候选与投票保持不变，已锁定轮不可重新开始，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：一轮只产生一个锁定结果，锁定与投票切换不出现两个已选地图（原子）；候选窗口与候选数都有上限，候选不足只能逐级放宽而不能越级复用最近一轮（上限/预算）；票数相同按地图标识排序，同一输入在任何到达顺序下结果一致（确定性/帧序）；轮换历史与当前轮投票必须随快照往返（快照/恢复）。

请交回两张地图票数相同时的锁定结果、候选窗口收缩前后的候选列表，以及一次快照往返后的本轮得分。

## 运行方式

```bash
go test ./...
```
