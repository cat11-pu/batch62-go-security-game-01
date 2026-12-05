# batch62-go-game-dev-02

模块路径：`gsb/batch62-go-game-dev-02`
包名：`task`
实现文件：`homing_projectile_arbiter.go`
用例目录：`tests/`

## 题面

追踪弹上线后暴露出几处偏差：目标横向位移很大时，弹体在一帧内直接转到目标方向，弹道折成直角；目标被击倒后，弹体仍继续追踪原坐标并原地打转；同一发弹体穿过一串目标时，穿透次数按命中总数而不是额外穿透数扣除，最后一次命中被吞掉；同一帧内两发弹体击中同一个目标，二者都记录了击杀，伤害结算出现重复。范围是 gsb/batch62-go-game-dev-02 的 homing_projectile_arbiter.go，包名 task，核心类型 HomingProjectileArbiter，负责目标登记、弹体发射、逐帧转向、线段扫掠命中、穿透与存活期回收。

公开接口：NewHomingProjectileArbiter(cfg ProjectileConfig) *HomingProjectileArbiter；Config() ProjectileConfig；RegisterTarget(id string, x, y float64) error；SetTargetPosition(id string, x, y float64) error；SetTargetAlive(id string, alive bool) error；RemoveTarget(id string) error；Launch(spec ProjectileSpec) (HomingProjectile, error)；Step() (ProjectileTickReport, error)；Tick() int；Projectile(id string) (HomingProjectile, bool)；Target(id string) (TargetState, bool)；Stats() ProjectileStats；Export() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 目标标识非空、坐标有限；重复登记返回 ErrTargetExists 并保留首次坐标；移动或切换存活状态要求目标已登记，否则返回 ErrTargetUnknown；移除未知目标返回 ErrTargetUnknown。
2. 发射要求弹体标识与目标标识非空、坐标与初始角有限，否则返回 ErrInvalidRequest；同一标识重复提交只保留首次发射并返回 ErrProjectileExists；目标未登记返回 ErrTargetUnknown；在场弹体数达到上限返回 ErrProjectileBudget。
3. 每 tick 的转向角以目标在本 tick 起始时刻的位置计算，单帧转角不超过配置上限；目标横向位移再大也只能转到上限角，不得瞬移朝向。
4. 转向后沿本帧速度推进固定距离，并对本帧位移线段做扫掠命中；命中判定使用目标到线段的最短距离与配置半径比较，不做点采样。
5. 目标在本 tick 起始时刻已失效或未登记时，弹体保持上一帧朝向直飞并标记为惯性；之后即使目标恢复也不重新锁定。
6. 命中按目标到线段起点的距离由近到远结算，距离相同时按目标标识排序；同一目标在一帧内只被同一发弹体命中一次。
7. 穿透次数表示首次命中之后还能继续穿过的目标数；穿透计数用尽的那次命中即为最后一次命中，弹体随即终止并累计回收。
8. 单发弹体命中并击杀目标后，目标在同一 tick 内对后续弹体视为已失效，后续弹体不得再记录该目标的击杀。
9. 弹体存活期以发射 tick 起算，达到配置帧数后在该 tick 结算末尾回收；弹体标识一经发射不得复用。
10. 同一 tick 内先结算发射顺序靠前的弹体，再结算靠后的弹体；每帧的命中列表与回收列表按结算顺序返回，重复推进同一 tick 不得产生两套结果。
11. 弹体在发射帧即参与本帧扫掠，不额外延后一帧；Step 每次只推进一个 tick，返回本 tick 的命中与回收清单。
12. Stats 返回发射、在场、回收、命中、击杀与拒绝计数；Export 保留目标、弹体与 tick，恢复后 Step 的结算结果与导出前一致；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot，且现有状态不变。

硬约束：转向与命中按 tick 顺序推进，不允许跨 tick 重排（帧序/确定性）；单帧最大转角、穿透次数、在场弹体数与存活帧数都是硬上限，超限失败关闭（上限/预算）；同一弹体标识重复提交只保留首次发射，命中结算不得重复（幂等/顺序）。

请交回弹体在极限转角下的逐帧位置、穿透终止时的剩余计数，以及目标失效后的惯性位移。

## 运行方式

```bash
go test ./...
```
