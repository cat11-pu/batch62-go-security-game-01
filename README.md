# batch62-go-game-av-04

模块路径：`gsb/batch62-go-game-av-04`
包名：`task`
实现文件：`field_weave_planner.go`
用例目录：`tests/`

## 题面

隔行素材在运动段落出现梳齿，慢速段落却被拆成单场；单场与编织的原因字段混用，无法区分预算耗尽与运动超限；场序在部分帧被反转，奇偶场对调后画面上下抖动；运动突变处把前后两帧的场错配在一起；逐帧编织数量没有上限，长序列后段全部退化为单场且没有原因记录。范围是 gsb/batch62-go-game-av-04 的 field_weave_planner.go，包名 task，核心类型 FieldWeavePlanner，负责场提交、场序校验、运动判定、编织规划、逐帧预算与快照。

公开接口：NewFieldWeavePlanner(cfg WeaveConfig) (*FieldWeavePlanner, error)；Config() WeaveConfig；SubmitField(field Field) error；PlanFrame(frame int) (FramePlan, error)；PlanRange(from, to int) ([]FramePlan, error)；Pending() int；Stats() PlannerStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. Order 只能是 TopFirst 或 BottomFirst，MotionThreshold 与 CutDelta 非负，WindowFrames 为正，MaxWeavesPerWindow 非正表示不限，否则构造返回 ErrInvalidRequest。
2. SubmitField 要求 Frame 非负、Parity 为 Top 或 Bottom、Motion 在 0 到 100 之间，否则返回 ErrInvalidRequest。
3. 同一帧先提交的场必须等于配置的首场极性，后提交的场为另一极性，反序返回 ErrFieldOrder；帧号只能从 0 起连续推进，跳帧或回退返回 ErrFrameOutOfOrder。
4. 每帧必须收到两个场才能规划，缺少任一场返回 ErrFrameMissing；重复提交同一帧同一极性返回 ErrFieldExists，不改变已记录内容。
5. 场的极性不得反转：编织结果同时包含首场与次场，单场输出只取首场极性的场，不得把奇偶场对调。
6. 帧运动强度取两个场运动值的较大者；超过 MotionThreshold 时输出单场，等于阈值时仍可编织。
7. 两个场运动值之差超过 CutDelta 时视为运动突变，输出单场并记录原因，不得把前后帧的场交叉匹配。
8. 运动未超阈值且未突变时优先编织；编织数量受 WindowFrames 与 MaxWeavesPerWindow 的滚动窗口限制，窗口内达到上限后该帧退化为单场并计入 BudgetDrops。
9. 单场输出只消耗一个场，编织输出消耗两个场；每帧最多产生一个规划，重复 PlanFrame 返回首次规划且不重复消耗预算。
10. PlanFrame 只能按帧号递增顺序调用，跳帧或回退返回 ErrFrameOutOfOrder；PlanRange 要求区间内所有帧都已提交且未规划，任一不满足时整体失败且不产生任何规划。
11. 原因字段必须区分运动超限、运动突变、预算耗尽与缺场降级；同一字段序列与配置产生相同的模式序列与原因序列；Pending 返回已提交但未规划的完整帧数，Stats 返回已规划帧数、编织帧数、单场帧数、预算退化数与拒绝数。
12. 快照保留场、规划、窗口内编织记录、帧游标与统计；恢复后下一帧号与预算窗口继续有效，已规划帧不得重新消耗预算；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且状态不变；Reset 清空场、规划与统计但保留配置。

硬约束：同一字段序列与配置产生相同的模式与原因序列（顺序/确定性）；场序与帧号不得反转或跳号（顺序/确定性）；滚动窗口内的编织数量按上限失败关闭（预算/上限）；PlanRange 失败时不得留下部分规划（原子性）；场、规划与预算窗口必须随快照往返（快照/恢复）。

请交回慢速与运动段落的模式序列、预算耗尽后的退化帧清单，以及快照恢复后的下一帧编号。

## 运行方式

```bash
go test ./...
```
