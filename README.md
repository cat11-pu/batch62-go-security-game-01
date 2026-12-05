# batch62-go-game-dev-04

模块路径：`gsb/batch62-go-game-dev-04`
包名：`task`
实现文件：`formation_slot_arbiter.go`
用例目录：`tests/`

## 题面

小队阵型在换图后出现错位：第二槽位被地形阻挡时，后加入的成员被硬塞进同一个槽位，两个模型重叠；有成员离队后，待命成员没有按加入顺序补位，反而让后加入的人插到前面；换用槽位更少的阵型时，一部分成员已经迁到新位置，另一部分还留在旧槽位，整队被撕成两半；队长离队后队伍仍保持原阵型，空出来的槽位无人接手。范围是 gsb/batch62-go-game-dev-04 的 formation_slot_arbiter.go，包名 task，核心类型 FormationSlotArbiter，负责阵型模板登记、成员加入、槽位分配、阻挡顺延、待命补位与整队换阵。

公开接口：NewFormationSlotArbiter(cfg FormationConfig) *FormationSlotArbiter；Config() FormationConfig；RegisterTemplate(name string, offsets []SlotOffset) error；Template(name string) ([]SlotOffset, bool)；SetLeader(memberID string) error；Join(memberID string) (MemberPlacement, error)；Leave(memberID string) error；BlockSlot(templateName string, index int, blocked bool) error；ChangeFormation(templateName string, anchorX, anchorY float64) (FormationView, error)；Formation() FormationView；Member(memberID string) (MemberPlacement, bool)；Stats() FormationStats；Export() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 模板名非空、槽位数在一到 MaxSlots 之间、每个偏移量有限，否则返回 ErrInvalidTemplate；重复模板名返回 ErrTemplateExists 并保留首次定义；配置中成员上限或槽位上限非正时返回 ErrInvalidConfig。
2. 成员标识非空；重复加入返回原放置记录，不增加加入序号也不改变槽位；成员数达到 MaxMembers 时返回 ErrMemberBudget 且不建立成员。
3. 加入序号按首次加入顺序递增；首个成员在尚无队长时自动成为队长；成员在自由站位下只登记为待命，不占槽位。
4. 已成型阵型中，新成员从模板顺序的最小空闲且未阻挡槽位开始填充，遇到阻挡槽位继续向后顺延；没有可用槽位时留在待命位，不插入已占用槽位。
5. 被占用的槽位不允许直接标记阻挡，返回 ErrSlotOccupied；对空闲槽位设置阻挡不改变任何成员位置；重复设置同一阻挡值视为成功且不重复计数。
6. 非队长成员离队只释放自己的槽位，其余成员槽位保持不变；待命成员按加入序号依次补入释放出的槽位，不插队。
7. 队长离队后阵型恢复为自由站位，所有剩余成员回到待命位，原槽位不自动迁移；模板与成员加入序号保留。
8. 移除不存在的成员返回 ErrMemberUnknown；移除待命成员只减少成员数；成员全部离队后阵型回到自由站位。
9. ChangeFormation 在单帧内整体重排，要求目标模板存在且每名成员都能落到未阻挡槽位；任一成员无槽可落时整次换阵失败并返回 ErrFormationFull，原模板、锚点与所有槽位完全不变。
10. 换阵成功后按加入序号从模板最小槽位依次落位，锚点参与绝对坐标计算；同一成员在换阵前后的相对槽位只由模板与阻挡决定，不受遍历顺序影响。
11. SetLeader 只允许把已加入成员设为队长，未知成员返回 ErrMemberUnknown；队长标记只影响离队时的阵型处置，不改变槽位分配。
12. Stats 返回成员数、已落位、待命、模板数、换阵成功与拒绝计数；Export 保留模板、阻挡、成员、队长、锚点与加入序号，恢复后 Formation 与 Member 结果一致；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot，且现有状态不变。

硬约束：换阵型必须全成或全不成，失败时原阵型与槽位完全不变（原子性）；成员数与槽位数各有硬上限，超限失败关闭（上限/预算）；补位按加入序号与成员标识全序，待命成员不得插队（确定性）。

请交回阻挡槽位下的顺延结果、待命成员的补位顺序，以及换阵失败前后的槽位对照。

## 运行方式

```bash
go test ./...
```
