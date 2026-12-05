# batch62-go-game-dev-07

模块路径：`gsb/batch62-go-game-dev-07`
包名：`task`
实现文件：`rigid_body_dormancy_arbiter.go`
用例目录：`tests/`

## 题面

刚体堆叠场景里，贴在一起的几个刚体只因为其中一个被外力推动就整体漂移，另外几个仍标着静止却出现在新位置；另一处整座接触岛已经停稳，单独唤醒一个刚体后其余刚体始终不再醒来；还有休眠刚体被误当成活动刚体参与位置推演，接触边同时被清掉，下一次成岛判定因此少算邻居。范围是 gsb/batch62-go-game-dev-07 的 rigid_body_dormancy_arbiter.go，包名 task，核心类型 RigidBodyDormancyArbiter，负责刚体登记、接触图、整岛休眠、唤醒传播、帧推演与快照恢复。

公开接口：NewRigidBodyDormancyArbiter(cfg DormancyConfig) *RigidBodyDormancyArbiter；Config() DormancyConfig；AddBody(body RigidBody) error；RemoveBody(id string) error；AddContact(first, second string) error；RemoveContact(first, second string) error；Strike(id string) error；Step(frame int, velocities map[string]Velocity) (DormancyFrame, error)；Body(id string) (BodyView, bool)；Island(bodyID string) (IslandInfo, bool)；Islands() []IslandInfo；Stats() DormancyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 刚体标识非空且不能重复；空标识返回 ErrInvalidRequest，重复返回 ErrBodyExists；移除不存在的刚体返回 ErrBodyNotFound，移除时删除所有与它相连的接触边。
2. 接触边无向，重复添加视为成功；两端标识为空或相同返回 ErrInvalidRequest，任一端不存在返回 ErrBodyNotFound；移除不存在的接触边按成功处理，未知刚体仍返回 ErrBodyNotFound。
3. 岛由接触图的连通分量决定，没有接触边的刚体单独成岛；Islands 按岛内最小标识升序返回，岛内成员按标识升序排列。
4. Step 只接受紧接上一帧的帧号，否则返回 ErrFrameOrder；帧号非正返回 ErrInvalidRequest，重复或回退的帧号不推进状态。
5. 活动刚体按本帧速度更新坐标；没有速度条目的活动刚体保持原位，报告中的 Moved 只列出坐标实际变化的刚体。
6. 一个岛的全部成员速度都不超过 SleepSpeed 时，各成员低速帧计数加一；任一成员速度超过阈值，整岛所有成员的低速帧计数清零；全部成员计数达到 SleepFrames 时整岛在同一帧进入休眠，成员状态与计数一起切换。
7. 低速帧计数大于零且尚未休眠的刚体报告为候选状态；休眠刚体的低速帧计数清零，被唤醒后从零重新累计。
8. Strike 或本帧带非零速度的休眠刚体都立即唤醒，并把与它相邻的休眠刚体放入待唤醒集合；后续 Step 按标识升序传播唤醒，每个刚体唤醒后把自身相邻的休眠刚体加入集合；每帧最多唤醒 WakeBudgetPerFrame 个，预算耗尽后剩余待唤醒刚体保留到下一帧。
9. 休眠刚体不参与本帧位置推演，但保留全部接触边，供后续连通分量与唤醒传播使用；唤醒中的刚体在本帧按活动刚体处理。
10. 从休眠岛移除一个刚体时，只重新计算剩余成员的接触分量与成岛结果，不因此唤醒任何剩余刚体；被移除刚体的待唤醒记录同时清除。
11. 快照必须保留刚体坐标、休眠状态、低速帧计数、接触边、待唤醒集合与帧游标，恢复后下一次推演从原帧继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
12. Stats 返回刚体数、接触边数、岛数、休眠刚体数、待唤醒数、休眠次数、唤醒次数与已推演帧数；Config 返回构造时的低速阈值、帧数窗口与唤醒预算。

硬约束：整岛休眠与整岛唤醒在同一帧内切换，同一临界区内完成，失败不留下部分切换的岛（并发/原子）；岛、成员、待唤醒序列与报告列表全部按标识排序，帧号只能前进（确定性/帧序）；每帧唤醒数受 WakeBudgetPerFrame 限制（上限/预算）；刚体状态、低速计数、待唤醒集合与帧游标必须随快照往返（快照/恢复）。

验收时交回整岛休眠发生的帧号与成员、唤醒传播在各帧到达的刚体，以及从休眠岛移除一个刚体后剩余成员所属的岛与状态。

## 运行方式

```bash
go test ./...
```
