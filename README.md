# batch62-go-game-dev-13

模块路径：`gsb/batch62-go-game-dev-13`
包名：`task`
实现文件：`weapon_heat_governor.go`
用例目录：`tests/`

## 题面

同一把武器连续射击到热量上限后仍然能继续开火，停火后的第一帧热量立刻下降，切换武器又把冷却保持期重置，导致过热判定在实战中失效。武器需要按型号累积热量、在到达上限时进入过热锁定、停火后先经过保持期再逐帧冷却，并且同帧的多次射击必须按编号定序。范围是模块 `gsb/batch62-go-game-dev-13` 的文件 `weapon_heat_governor.go`，包名 `task`，核心类型 `WeaponHeatGovernor`，负责武器登记、装备归属、射击结算、过热锁定、逐帧冷却与快照恢复。

公开接口：NewWeaponHeatGovernor(cfg HeatConfig) *WeaponHeatGovernor；Config() HeatConfig；SetFrame(frame int64) error；RegisterWeapon(weaponID, model string) error；Equip(playerID, weaponID string) error；Fire(playerID string, shotNo int64) (HeatState, error)；AdvanceTo(frame int64) error；Heat(weaponID string) (HeatState, bool)；PlayerHeat(playerID string) (HeatState, bool)；Stats() HeatStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 武器标识非空，型号必须存在于 HeatPerShot 且每发热量为正，否则返回 ErrUnknownModel；重复登记返回 ErrWeaponExists。
2. 每把武器只能被一名玩家装备，被占用时另一名玩家装备返回 ErrWeaponInUse；同一玩家重复装备同一把武器视为成功，换装后原武器的热量状态保留。
3. Fire 只作用于玩家当前装备的武器，未装备返回 ErrNotEquipped；射击编号必须为正，小于该武器最近结算编号返回 ErrOutOfOrder，相同编号重复提交按幂等处理且不增加热量。
4. 每发按型号增加热量，热量到达 HeatLimit 时进入过热锁定，锁定后 Fire 返回 ErrOverheated 且不增加热量。
5. 停火后从最后一次射击帧起算，先经过 HoldFrames 帧保持期，保持期内热量不下降；保持期结束后每帧按 CoolPerFrame 冷却，冷却不改变最近射击帧号。
6. 过热锁定期间热量继续按帧冷却，降到 UnlockHeat 以下后还要再过一帧才允许射击，锁定解除不等于立即可以开火。
7. 同一帧的多次射击按射击编号从小到大结算，单帧成功结算的射击数受 MaxShotsPerFrame 限制，超限返回 ErrFrameBudget 且不消耗热量。
8. 帧号只能前进，AdvanceTo 收到更小帧号返回 ErrFrameBackwards 且状态不变；帧推进后单帧射击计数清零。
9. 换武器期间热量按帧继续冷却，保持期不因换武器而重置；切回原武器时沿用原最近射击帧号与剩余热量。
10. 热量最低为 0，冷却不会出现负值；未登记的武器与未装备武器的玩家查询分别返回 false。
11. 快照必须保留当前帧、已用射击编号、每把武器的热量、锁定标记、最近射击帧与解锁帧；恢复后冷却从原最近射击帧继续，不得重新计算；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
12. 统计返回武器数、已装备数、锁定数与已结算射击数；Config 返回构造时的热量与冷却预算。

硬约束：同帧射击按编号定序，帧推进只由帧号决定，任何调用顺序都必须得到同一热量结果（帧序/确定性）；热量上限、单帧射击数与保持期都受预算约束，超限失败关闭（上限/预算）；同一射击编号只结算一次，重复提交不得增加热量（幂等）；装备切换与热量更新必须原子完成，不能出现武器已换而热量仍记在旧玩家名下的中间态（原子）。

请交回一次过热锁定前后的热量与锁定状态、停火后若干帧的热量变化，以及切换武器再切回后的热量结论。

## 运行方式

```bash
go test ./...
```

## 包信息

- module: `gsb/batch62-go-game-dev-13`
- package: `task`
- Go: 1.23，仅标准库
