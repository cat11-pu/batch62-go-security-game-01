# batch62-go-game-dev-01

模块路径：`gsb/batch62-go-game-dev-01`
包名：`task`
实现文件：`snapshot_interpolation_arbiter.go`
用例目录：`tests/`

## 题面

对局回放与观战端在渲染时把最新快照直接铺到屏幕，导致远处玩家的位置总比服务器晚一截，移动路径在两次快照之间出现跳动；网络抖动时缓冲见底，画面直接停住而不是按最后速度继续；一次传送门跳跃被平滑插值拉成一条横穿地图的长线；同一个 tick 的两份快照先后到达时，后到的一份覆盖了先到的一份，历史帧被改写成互相矛盾的位置。范围是 gsb/batch62-go-game-dev-01 的 snapshot_interpolation_arbiter.go，包名 task，核心类型 SnapshotInterpolationArbiter，负责快照入缓冲、固定延迟采样、饥饿外推、冻结与传送吸附。

公开接口：NewSnapshotInterpolationArbiter(cfg InterpolationConfig) *SnapshotInterpolationArbiter；Config() InterpolationConfig；SubmitSnapshot(tick int, x, y float64) error；Latest() (PeerSnapshot, bool)；Buffered() int；SampleAt(renderTick int) (RenderSample, error)；AdvanceRender() (RenderSample, error)；Reset() error；Stats() InterpolationStats；Export() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 快照 tick 必须为正，坐标必须为有限值，否则返回 ErrInvalidSnapshot 且不改动缓冲；配置中延迟帧数为负、缓冲上限非正或单帧位移上限非正时返回 ErrInvalidConfig。
2. 快照必须按 tick 严格递增进入缓冲；tick 等于最新快照时只保留首份并返回 ErrTickExists，后到快照的位置不得覆盖首份；tick 小于最新快照返回 ErrTickRegression。
3. 缓冲条数达到上限后新快照整条拒绝并返回 ErrBufferBudget，不驱逐旧帧；重复提交计数与被拒绝计数分别累计。
4. 采样时刻由渲染 tick 减去固定延迟得到，延迟后小于零的采样时刻按零处理；缓冲为空时返回 ErrNoSnapshot，不产生采样计数。
5. 采样时刻早于最早快照时取最早快照的位置并标记为 clamped，SourceTick 为最早快照的 tick；恰好落在某个快照 tick 时取该快照位置并标记为 exact。
6. 采样时刻位于两个相邻快照之间时，只在这两帧之间按 tick 比例插值，结果标记为 interpolated；不得跨帧取更远的历史。
7. 采样时刻晚于最新快照时，按最后两帧的每 tick 位移外推，单帧位移超过配置上限时按上限截断；外推不超过配置的外推帧数时标记为 extrapolated。
8. 外推超过帧数上限后位置停在上限处并标记为 frozen，继续推进渲染 tick 不再改变位置，直到有更新的快照到达。
9. 相邻快照的位置差超过单帧位移上限乘以 tick 间隔时判定为传送，此时清空插值历史、以新快照为锚点并累计传送次数，不得做平滑过渡。
10. 外推耗尽进入冻结后，新快照只让采样从冻结帧继续，不回补中间缺失帧；渲染暂停期间不推进渲染 tick，也不消耗外推预算。
11. AdvanceRender 每次只把渲染时钟推进一帧并返回该帧采样；Reset 清空缓冲、渲染时钟与统计；Stats 返回提交、接收、拒绝、丢弃、外推、冻结、传送与采样计数。
12. Export 必须保留快照序列、渲染时钟、冻结状态与统计，恢复后采样结果与导出前一致；Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot，且现有状态完全不变。

硬约束：快照按 tick 单调入缓冲，采样只取相邻两帧，不允许跨帧混序（帧序/确定性）；外推帧数与缓冲条数各有硬上限，超限必须失败关闭（上限/预算）；同一 tick 重复快照只保留首个，丢弃与拒绝计数不得重复累加（幂等/顺序）。

请交回抖动到达时的采样模式、传送前后的位置差，以及冻结状态下继续渲染的采样位置。

## 运行方式

```bash
go test ./...
```
