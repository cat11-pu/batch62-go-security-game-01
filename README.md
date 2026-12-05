# batch62-go-game-render-02

模块路径：`gsb/batch62-go-game-render-02`
包名：`task`
实现文件：`occlusion_query_arbiter.go`
用例目录：`tests/`

## 题面

同一处城市场景里，角色贴住石墙时被挡着却被剔除，转身离开墙后又要停顿一两帧才重新出现；把回读结果按物体名字直接套用时，上一轮查询的旧样本被算进新一帧，新旧结果还会互相覆盖。回读比提交晚若干帧才到，列表里混着作废查询，每帧能发出的条数还有上限，超出后整批被静默丢掉，应先查询的物体反而拿不到结果。范围是 `gsb/batch62-go-game-render-02` 的 `occlusion_query_arbiter.go`，包名 `task`，核心类型 `OcclusionQueryArbiter`，负责查询登记、逐帧预算、延迟回读、代际校验与可见性判定。

公开接口：NewOcclusionQueryArbiter(cfg QueryConfig) *OcclusionQueryArbiter；Config() QueryConfig；Register(id string) error；Unregister(id string) error；BeginFrame(frame int) error；Submit(id string) (QueryTicket, error)；Readback(result QueryResult) (ReadbackOutcome, error)；Visibility(id string) (Visibility, bool)；VisibleSet() []string；Pending() []string；Frame() int；Stats() ArbiterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1) 对象登记要求 id 去掉首尾空白后非空，重复登记返回 ErrObjectExists；登记成功后对象按可见处理，代际、样本数与零样本连击都为零；注销未知对象返回 ErrObjectUnknown。
2) Unregister 注销对象并作废其待回读查询，待回读记录存在时丢弃数加一；重复注销视为成功，注销不改变其它对象可见性，也不退还本帧已用预算。
3) BeginFrame 必须传入严格大于当前帧的帧号，否则返回 ErrFrameOrder，当前帧、预算与待回读记录保持不变；当前帧未开启时 Submit 返回 ErrNoFrame。
4) 每帧可提交的查询数受 MaxQueriesPerFrame 限制，非正表示不限制；预算耗尽后 Submit 返回 ErrBudgetExhausted，且不递增代际、不生成待回读记录。
5) Submit 成功后对象代际加一，QueryTicket 返回对象 id、新代际、提交帧与到期帧（提交帧加 LatencyFrames），并占用一次本帧预算。
6) 同一对象可以重复提交；新的提交作废旧代际的待回读记录并计入丢弃数，同一对象在 Pending 里只出现一次且以最新代际为准。
7) Readback 只接收已登记、代际等于当前代际且存在于待回读表的 (id, 代际)；不满足时返回 ErrStaleResult 并计入丢弃数，可见性与连击不变。
8) 结果在到期帧之前到达返回 ErrResultTooEarly，待回读记录与代际保持不变；LatencyFrames 为零表示提交当帧即可回读。
9) 到期结果的样本数大于零时把对象置为可见、样本数记为结果值、零样本连击清零；样本数等于零时连击加一，连击达到隐藏阈值才置为不可见，否则维持原来的可见状态。
10) 隐藏阈值非正按一次零样本即隐藏处理；负样本数返回 ErrBadResult 且状态不变；同一代际的结果只能被接收一次，重复回读按 ErrStaleResult 处理。
11) VisibleSet 只返回当前可见对象的 id，Pending 只返回仍待回读对象的 id，两者都按 id 升序；已不可见对象被重新提交后、结果到期前仍保持不可见，只有正样本结果或重新登记才恢复可见。
12) 快照保存登记表、当前代际、待回读记录（含提交帧与到期帧）、可见性、样本数、连击、当前帧号、本帧已用预算、配置与统计；恢复后从下一帧继续，到期判断沿用快照中的提交帧，帧号仍需严格递增。Restore 拒绝空载荷或不可识别的载荷并返回 ErrBadSnapshot，现有状态保持不变。

硬约束：同一帧的并发 BeginFrame 只能成功一次，其余返回 ErrFrameOrder（并发/原子）；单帧提交数量受预算限制，超出不产生待回读记录、不递增代际（上限/预算）；登记表、代际、待回读记录、可见状态、连击与帧号必须随快照往返（快照/恢复）；重复注销视为成功、同一代际结果只接收一次、可见与待回读清单按 id 升序（幂等/顺序）。

请交回预算耗尽时被拒绝的提交及其代际、一次过期回读前后的可见性，以及快照恢复后待回读查询的到期帧与后续代际。

## 运行方式

```bash
go test ./...
```
