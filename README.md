# batch62-go-game-dev-08

模块路径：`gsb/batch62-go-game-dev-08`
包名：`task`
实现文件：`dialogue_graph_walker.go`
用例目录：`tests/`

## 题面

分支对话在玩家退出后再次进入时，上一轮没来得及播放的一次性台词被整段跳过；某个节点的两条出边条件都不成立，会话却仍被推进到其他节点；环形分支超过设定深度后没有收束，会话在两个节点之间反复来回。范围是 gsb/batch62-go-game-dev-08 的 dialogue_graph_walker.go，包名 task，核心类型 DialogueGraphWalker，负责节点登记、会话开始、出边选择、一次性台词消费、环路收束与快照恢复。

公开接口：NewDialogueGraphWalker(cfg DialogueConfig) *DialogueGraphWalker；Config() DialogueConfig；AddNode(node DialogueNode) error；Node(nodeID string) (DialogueNode, bool)；Start(sessionID, nodeID string) (DialogueStep, error)；Current(sessionID string) (DialogueSession, bool)；Available(sessionID string) []DialogueChoice；Choose(sessionID string, pick DialoguePick) (DialogueStep, error)；Advance(sessionID string) (DialogueStep, error)；End(sessionID string) error；Visited(sessionID string) []string；ConsumedLines() []string；Stats() DialogueStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 节点标识非空且不能重复，重复返回 ErrNodeExists；台词标识全局唯一且非空，出边标识与目标节点标识也必须非空，违反返回 ErrInvalidRequest；每节点至少保留声明顺序，不重排出边。
2. Start 要求会话标识与节点标识非空，节点必须存在；未知节点返回 ErrNodeNotFound，会话标识已被使用返回 ErrSessionExists，会话标识不复用。
3. Start 进入首个节点：播放该节点尚未消费的台词、把节点授予的标记加入会话、把节点记入已访问集合并把节点步数加一；节点没有出边时立即结束会话。
4. Available 只返回条件标记全部满足的出边，按声明顺序排列；Choose 的 Choice 是从 1 开始的声明序号，越界或条件不满足返回 ErrChoiceUnavailable 且不改变会话状态。
5. 每次选择带一个递增的提交编号：编号等于上次生效编号时返回上一次的结果且不重复推进，编号小于或跳过下一次返回 ErrPickOrder。
6. Advance 按声明顺序取第一条条件满足的出边；每检查一条条件不满足的出边扣一点会话节点预算，这类被拒绝的出边不计入环深度，但计入单次会话的节点预算；每次进入节点也扣一点，条件满足的出边本身不额外扣点。
7. 一次性台词在首次播放时进入全局已消费集合，之后任何会话再次进入该节点都不再播放；非一次性台词每次都播放。
8. 环深度按连续重访计算：进入已访问节点时深度加一，进入未访问节点时深度清零；深度超过 MaxCycleDepth 时改走当前节点的 Fallback。
9. Fallback 为空或它本身已经访问过时，会话直接结束且不重复播放该节点；未超过深度上限的重访仍按正常节点进入。
10. 会话节点预算耗尽时返回 ErrNodeBudget 并结束当前会话，节点位置与已消费集合保持在耗尽前；MaxNodesPerSession 或 MaxCycleDepth 非正表示不设上限。
11. End 关闭会话但不会把尚未播放的一次性台词标记为已消费；已结束会话再次选择返回 ErrSessionEnded，重复 End 按成功处理。
12. 快照必须保留节点图、全部会话的节点位置与标记、已访问与已消费集合、提交编号和统计；恢复后下一次选择从原编号继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：一次选择在同一临界区内完成，先校验再进入节点，失败不留下半推进的会话（并发/原子）；出边按声明序、标记与已消费集合按标识输出，选择编号只能递增（确定性/顺序）；每次选择与每个会话的节点进入都受节点预算和环深度上限约束（上限/预算）；节点图、会话状态、已消费台词与提交编号必须随快照往返（快照/恢复）。

验收时交回两条同权出边的实际走向、条件不满足时会话停留的节点与预算消耗，以及重访超限后进入的兜底节点与结束结论。

## 运行方式

```bash
go test ./...
```
