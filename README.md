# batch62-go-game-dev-05

模块路径：`gsb/batch62-go-game-dev-05`
包名：`task`
实现文件：`morale_rout_arbiter.go`
用例目录：`tests/`

## 题面

大规模会战里，部队士气跌破溃逃线后仍然执行进攻命令，甚至被击中后还能反击；主将阵亡的那一帧，部队没有立即动摇，而是按普通衰减慢慢掉；溃逃部队在集结点回满士气后瞬间恢复指挥，连集结过程都省了；同一 tick 内多支部队同时受创时，部分部队的士气变化量超过了单帧上限。范围是 gsb/batch62-go-game-dev-05 的 morale_rout_arbiter.go，包名 task，核心类型 MoraleRoutArbiter，负责士气结算、指挥状态迁移、溃逃、集结与移除。

公开接口：NewMoraleRoutArbiter(cfg MoraleConfig) *MoraleRoutArbiter；Config() MoraleConfig；RegisterUnit(spec MoraleUnitSpec) error；RemoveUnit(unitID string) error；SetLeaderAlive(unitID string, alive bool) error；ApplyCasualties(unitID string, losses int) error；SetRallyPoint(unitID string, x, y float64) error；IssueCommand(unitID string, command string) error；AdvanceTick() (MoraleTickReport, error)；Unit(unitID string) (MoraleUnit, bool)；Stats() MoraleStats；Export() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 部队标识非空、初始士气在零到上限之间、兵力为正、坐标有限，否则返回 ErrInvalidUnit；重复登记返回 ErrUnitExists 并保留首次状态；配置的溃逃线、动摇线、保持线必须严格递增且在范围内，否则返回 ErrInvalidConfig。
2. 每 tick 的士气变化由本帧累计伤亡、主将状态与集结恢复共同决定，最终变化量被限制在配置的损失上限与恢复上限之间；未处理到的部队保留累计效果到下一个 tick。
3. 士气小于等于溃逃线时进入溃逃，脱离指挥；士气低于动摇线但高于溃逃线时进入动摇；士气不低于动摇线时保持稳定。
4. 主将阵亡的那一 tick，稳定部队直接进入动摇而不是逐级下降；集结中的部队退回溃逃并把集结进度清零；已经溃逃的部队保持溃逃且不能开始集结。
5. 溃逃部队在主将存活且士气回到动摇线以上时进入集结，同一时刻处于集结的部队数受 MaxRallying 限制，超出的部队继续溃逃。
6. 集结每 tick 增加一帧进度，进度达到配置帧数且士气不低于保持线、主将存活时才转为稳定；士气未到保持线时进度可以继续累积但不完成。
7. 集结中的部队士气跌破动摇线时，集结进度清零而不是暂停；士气恢复到动摇线以上后从零重新累积，不得沿用旧进度。
8. 溃逃与集结中的部队不接受任何命令，命令返回 ErrUnitRouting；稳定与动摇部队接受已知命令，未知命令返回 ErrUnknownCommand；被拒绝的命令计入拒绝数。
9. 主将恢复存活不会直接补满士气，也不会跳过集结进度；集结恢复的士气最多到达保持线，超过部分不再增加。
10. 伤亡按帧累计，兵力降到零的部队在该 tick 结算时移除并计入移除数；移除后的标识不得再次登记，查询返回 false。
11. AdvanceTick 按部队标识顺序处理，每次最多处理配置的部队数，未处理的部队保持原状态；返回本帧的状态迁移、移除与处理计数。
12. Stats 返回部队数、稳定、动摇、溃逃、集结、迁移、移除与拒绝计数；Export 保留士气、兵力、状态、集结进度与累计伤亡，恢复后继续结算的结果与导出前一致；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot，且现有状态不变。

硬约束：士气按 tick 结算，单帧变化量有上下限（上限/预算）；集结完成才恢复指挥，迁移必须原子（原子性）；每 tick 处理部队数受预算限制，超出预算的部队不得提前结算（上限/预算）；快照必须保留士气、状态与集结进度，恢复后不得回满或跳过进度（快照/恢复）。

请交回主将阵亡当 tick 的状态迁移、溃逃到集结的进度变化，以及单帧士气变化的上下限结果。

## 运行方式

```bash
go test ./...
```
