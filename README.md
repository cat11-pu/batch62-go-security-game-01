# batch62-go-game-dev-19

模块路径：`gsb/batch62-go-game-dev-19`
包名：`task`
实现文件：`vehicle_module_damage.go`
用例目录：`tests/`

## 题面

载具在承受穿透射击后出现功能错乱：一个模块失效却让整车无法转向，穿透伤害被平均分给所有乘员，同一命中编号重复提交时损伤又叠加一次。载具结算需要在模块 `gsb/batch62-go-game-dev-19` 的文件 `vehicle_module_damage.go` 中实现包名 `task`、核心类型 `VehicleModuleDamage` 的模块化损伤模型，负责模块登记、按定义序结算伤害、乘员席位伤害与预算内修复。

公开接口：NewVehicleModuleDamage(cfg VehicleConfig) *VehicleModuleDamage；Config() VehicleConfig；AddModule(spec ModuleSpec) error；AddCrew(spec CrewSpec) error；ApplyHit(hit Hit, frame int64) (HitResult, error)；ApplyVolley(hits []Hit, frame int64) (VolleyResult, error)；Repair(moduleID string, amount int, frame int64) (RepairResult, error)；RepairCycle(frame int64) ([]RepairResult, error)；ModuleState(moduleID string) (ModuleState, bool)；CrewState(crewID string) (CrewState, bool)；Vehicle() VehicleState；FunctionActive(function string) bool；Stats() VehicleStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 模块标识必须非空且唯一，最大完整度必须为正，失效阈值不得小于零且必须小于最大完整度，席位编号不得小于负一；重复模块返回 ErrModuleExists，非法模块返回 ErrInvalidModule，超过模块上限返回 ErrModuleBudget。
2. 乘员标识必须非空且唯一，席位不得为负，生命必须为正；重复乘员返回 ErrCrewExists，重复席位返回 ErrSeatOccupied，非法乘员返回 ErrInvalidCrew，超过乘员上限返回 ErrCrewBudget。
3. 命中要求命中编号非空、模块存在、伤害与穿透伤害都不为负且至少一项为正；非法命中返回 ErrInvalidHit，未知模块返回 ErrModuleNotFound。
4. 同一命中编号只结算一次，重复提交返回 Duplicate 标记且不改变模块完整度、乘员生命与统计；该判定在快照恢复后仍然有效。
5. 模块完整度按伤害扣减到零为止，完整度不高于失效阈值即失效；移动模块失效只取消加速，转向仍然可用且不占用修复预算；只有全部模块都失效才把载具置为报废，报废后任何修复返回 ErrWrecked，且报废不可逆。
6. 穿透伤害只结算到该模块席位上的乘员；席位没有乘员或乘员已失去战斗能力时，剩余穿透伤害不再转给其他乘员；乘员生命归零即失去战斗能力并空出席位。
7. ApplyVolley 先按模块定义序、再按命中编号升序结算，与传入切片顺序无关；同一条群发中的重复命中只结算一次；返回值按结算顺序给出。
8. 修复按帧预算与单帧模块数封顶，超出返回 ErrRepairBudget 且不改变完整度；修复量不得超过剩余缺口；完整模块返回 ErrModuleIntact，未知模块返回 ErrModuleNotFound，报废返回 ErrWrecked。
9. 模块完整度高于失效阈值时恢复可用；未恢复到最大完整度的模块记录修复进度；修复中的模块再次受击时修复进度清零，但已经恢复的完整度不回退。
10. RepairCycle 按模块定义序修复受损模块，直到帧预算或单帧模块数用完；同一帧内的多次修复共用预算，进入下一帧后预算重新计算；帧号不得回退，否则返回 ErrFrameOrder。
11. 统计返回模块数、当前失效模块数、乘员数、失去战斗能力人数、结算命中数与修复次数；快照保存模块完整度、修复进度、乘员生命、已处理命中与帧预算，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：伤害与修复按模块定义序结算，群发结果不随切片顺序变化（顺序/确定性）；同一命中编号只结算一次，恢复后也不重复扣减（幂等）；修复预算与单帧修复模块数都有上限，超出即失败关闭（上限/预算）；模块完整度、乘员生命与已处理命中必须随快照往返（快照/恢复）。

请交回两个模块同时受损而修复预算只够一个时的修复顺序、同一命中编号重复提交后的完整度，以及一次穿透伤害的乘员生命变化。

## 运行方式

```bash
go test ./...
```
