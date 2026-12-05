# batch62-go-game-render-01

模块路径：`gsb/batch62-go-game-render-01`
包名：`task`
实现文件：`vertex_cache_reorderer.go`
用例目录：`tests/`

## 题面

同一份三角形索引表连续两次重排后，后变换顶点缓存的命中数从稳定值掉到零，两次得到的发射顺序也不一致；把发射数量限制为两个后，后面的三角形又插到了前面，缓存占用表跟着变化。重排记录里的命中数也与实际驻留情况对不上。这些现象让渲染侧无法用固定输入复现同一帧的提交顺序。范围是 `gsb/batch62-go-game-render-01` 的 `vertex_cache_reorderer.go`，包名 `task`，核心类型 `VertexCacheReorderer`，负责索引表装入、候选评分、贪心发射、缓存推进与重排记录。

公开接口：NewVertexCacheReorderer(cfg ReorderConfig) *VertexCacheReorderer；Config() ReorderConfig；Load(triangles []Triangle) error；Next() (int, bool, error)；Flush() ([]int, error)；Reorder() ([]int, error)；Order() []int；CacheOccupancy() []int；Stats() ReorderStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 缓存槽位数必须为正，非正的发射预算表示贪心发射不受数量限制；Config 原样返回构造参数。
2. Load 拒绝负数索引并返回 ErrInvalidRequest；合法索引表装入后清空发射记录、缓存占用与统计，空索引表也允许装入。
3. 未装入或已重置时调用 Next、Flush、Reorder 返回 ErrNotLoaded；再次 Load 以最后一次为准。
4. 候选评分依次比较缓存驻留命中数、与已发射三角形的共享顶点数、输入序号；三项都相同时取序号小的。评分只看当前缓存占用，被引用但尚未进入缓存的顶点按缺失计分，不以顶点编号大小代替驻留状态；共享顶点数只看已发射集合，不区分顶点当前是否仍在缓存中。
5. Next 每次按评分选出一个尚未发射的三角形并返回输入序号；缓存按先进先出推进，槽位满时淘汰最早进入的顶点，已驻留顶点不重复写入。
6. 发射预算只约束 Next 选中并发射的数量；预算耗尽后 Next 返回 false，已发射记录不回退，Order 保持原次序。
7. Flush 把尚未发射的三角形按输入相对次序追加，随后封存；封存后 Next 与再次 Flush 返回 ErrAlreadySealed。
8. Reorder 等价于连续 Next 直到预算耗尽或集合耗尽，再调用 Flush，返回完整发射序列。
9. 三个索引完全相同的退化三角形被跳过，既不发射也不写入缓存，并且不占用发射预算，统计中单列跳过数量。
10. Stats 返回输入三角形数、贪心发射数、追加数、跳过数与缓存命中次数；缓存命中按三角形内去重后的顶点计。
11. 快照保留配置、输入索引表、已发射序列、缓存占用与所处阶段；恢复后从下一个候选继续，已发射结果不重排，也不重新计算评分。
12. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有状态保持不变。

硬约束：同一索引表、同一槽位数与同一预算必须产生逐项相同的发射序列（确定性/顺序）；单次重排最多发射固定数量，超出即停止且已发射结果不回退（上限/预算）；缓存占用、已发射序列与剩余集合必须随快照往返（快照/恢复）；Next 与 Flush 的并发调用不得重复发射同一三角形（并发/原子）。

请交回同一索引表两次重排的完整发射序列、缓存占用变化、预算耗尽后的追加段，并说明追加段为何不再参与评分。

## 运行方式

```bash
go test ./...
```
