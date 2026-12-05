# batch62-go-game-dev-03

模块路径：`gsb/batch62-go-game-dev-03`
包名：`task`
实现文件：`trap_field_warden.go`
用例目录：`tests/`

## 题面

战场陷阱在版本更新后出现几处不一致：陷阱刚放下就能立刻触发，布置者以为还有一段准备时间；同一帧两名敌人同时踩进范围时，系统按遍历顺序选中了后进入的那个；同一个陷阱编号被重复结算，伤害与归属各记了一次；布置者离开战场后，未触发的陷阱被一并清除，存活期还没到就消失了。范围是 gsb/batch62-go-game-dev-03 的 trap_field_warden.go，包名 task，核心类型 TrapFieldWarden，负责陷阱布置、武装倒计时、范围扫描、触发归属、拆除返还与存活期失效。

公开接口：NewTrapFieldWarden(cfg TrapConfig) *TrapFieldWarden；Config() TrapConfig；PlaceTrap(spec TrapSpec) (TrapState, error)；DisarmTrap(trapID string) (bool, error)；SetTargetPosition(targetID string, x, y float64) error；RemoveTarget(targetID string) error；SetOwnerPresence(ownerID string, present bool) error；AdvanceTick() (TrapTickReport, error)；Trap(trapID string) (TrapState, bool)；Traps() []TrapState；Stats() TrapStats；Export() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 陷阱标识、布置者标识非空，坐标与半径有限且半径为正，否则返回 ErrInvalidRequest；同一标识重复布置返回 ErrTrapExists 并保留首次记录；配置中武装帧数为负、陷阱上限非正或存活期非正时返回 ErrInvalidConfig。
2. 同场陷阱总数达到 MaxTraps 时返回 ErrTrapBudget，单名布置者的在场陷阱达到 MaxTrapsPerOwner 时返回 ErrOwnerTrapBudget，两种情况都不得留下半个陷阱。
3. 陷阱放下后先进入布置中状态，经过配置的武装帧数才转为已武装；武装完成帧先结算武装，再参与同帧的范围扫描，不回溯更早的进入事件。
4. 目标位置按标识登记与更新，未知目标移除返回 ErrTargetUnknown；范围扫描只考察已武装陷阱与当前仍在半径内的目标。
5. 同一陷阱在同一帧有多个目标在范围内时，按目标首次进入该陷阱范围的帧先后排序，进入帧相同则按目标标识排序，只取第一个目标结算。
6. 触发时陷阱原子地转为已消耗并立即从在场集合移除，同一陷阱编号的触发只结算一次；已消耗陷阱不再参与扫描与拆除，查询仍可读到已消耗记录。
7. 触发记录包含陷阱、目标、触发帧、布置者与归属；布置者仍在场时归属为布置者，布置者离场后陷阱按存活期继续存在，触发归属改为触发者。
8. 拆除只对尚未武装的陷阱生效并返还名额，返回 true；对已武装陷阱拆除返回 ErrTrapArmed 且不改变状态；对未知或已消耗陷阱返回 ErrTrapUnknown 与 false。
9. 同一帧内先拆除后布置同一标识时，按请求序号定序，拆除先于布置则本次布置失败；先布置后拆除则按正常拆除规则处理。
10. 陷阱从布置帧起计算存活期，达到存活期后在下一帧开始时直接失效并移除，不产生触发，也不返还名额。
11. AdvanceTick 每次只推进一帧，按失效、武装、扫描的顺序结算，返回本帧武装、触发与失效清单；空帧也返回空清单而不是错误。
12. Stats 返回布置、武装、触发、拆除、失效、返还与拒绝计数；Export 保留陷阱、目标进入帧与归属，恢复后继续按原帧序结算；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot，且现有状态不变。

硬约束：同场陷阱数与每人布置名额都是硬上限，超限失败关闭（上限/预算）；同帧多目标按进入帧与标识全序结算，不允许按遍历顺序（帧序/确定性）；同一陷阱编号的触发只结算一次，重复扫描不得重复消耗（幂等/顺序）；触发消耗与名额释放必须原子完成（原子性）。

请交回武装前进入范围的扫描结论、同帧多目标的选中顺序，以及布置者离场前后触发归属的变化。

## 运行方式

```bash
go test ./...
```
