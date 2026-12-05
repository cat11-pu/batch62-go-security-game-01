# batch62-go-game-dev-06

模块路径：`gsb/batch62-go-game-dev-06`
包名：`task`
实现文件：`crowd_avoidance_arbiter.go`
用例目录：`tests/`

## 题面

帧同步的多人追逐场里，单位在狭窄通道正面相遇后同时停住，连续数帧不再移动；另一处两名单位直接穿过对方占用的格子；同一帧同一单位提交的两次位移被叠加，单帧位移超出上限。逐帧推演因此出现位置偏移，回放也无法复现。范围是 gsb/batch62-go-game-dev-06 的 crowd_avoidance_arbiter.go，包名 task，核心类型 CrowdAvoidanceArbiter，负责单位登记、逐帧位移请求、邻域避让、死锁分离与快照恢复。

公开接口：NewCrowdAvoidanceArbiter(cfg CrowdConfig) *CrowdAvoidanceArbiter；Config() CrowdConfig；Register(entity CrowdEntity) error；Remove(id string) error；Submit(req CrowdRequest) error；Resolve(frame int) (FrameOutcome, error)；Commit(frame int) error；Position(id string) (CrowdPoint, bool)；Entity(id string) (CrowdEntity, bool)；Pending(frame int) int；Stats() CrowdStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单位标识非空且不能重复；空标识返回 ErrInvalidRequest，重复返回 ErrEntityExists；移除不存在的单位返回 ErrEntityNotFound，移除时同时丢弃该单位所有未处理请求。
2. Submit 要求单位已登记、帧号为正；未知单位返回 ErrEntityNotFound，帧号非正返回 ErrInvalidRequest；同一单位同一帧的重复请求只保留首次提交的位移，后续提交不再叠加。
3. Resolve 只接受紧接已提交帧的下一帧，否则返回 ErrFrameOrder；同一帧重复解析返回同一结果，不重复累计；Commit 只接受已解析且未提交的帧，未解析返回 ErrNotResolved，重复提交或回退帧返回 ErrFrameOrder。
4. 每轴期望位移按 MaxStep 截断；提交的位移超过上限时只截断不拒绝，负方向同样按绝对值截断。
5. 目标位置与某个单位在 ContactRange 的切比雪夫距离内即视为受阻；邻域对按请求单位标识升序、再按阻挡单位标识升序检查，检查对数达到 MaxPairsPerFrame 后不再检查剩余对，未被检查的阻挡不生效。
6. 受阻时比较战力：对方战力更高则本方停步，本方战力更高则照常通过；战力相同则标识较小的一方通过、标识较大的一方停步；停步单位的本帧期望位移为零。
7. 因让位停步的单位连续无位移达到 DeadlockFrames 时，在计数到顶的那一帧朝最近单位反方向强制拉开 SeparationGap；这次强制分离只在到顶帧发生一次，随后停步计数清零重新累计。
8. 同一帧处理的请求数超过 MaxRequestsPerFrame 时，按单位标识升序处理前面的请求，其余请求顺延到下一帧，不丢弃；顺延的请求在结果中标记为延后。
9. 避让结果只决定本帧的期望位移，不写回持久位置；只有 Commit 成功后才用期望位移更新持久位置并推进停步计数。
10. 期望位移列表按单位标识升序返回，Halted、Forced、Deferred 标记与计数必须与逐帧结果一致；PairsExamined 报告本帧实际检查的邻域对数。
11. 快照必须保留单位、持久位置、未处理请求、已解析未提交的结果、帧游标与各单位的停步计数，恢复后下一次解析从原帧继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
12. Stats 返回单位数、解析帧数、提交帧数、总位移数、停步数、强制分离数与待处理请求数；Config 返回构造时的预算。

硬约束：同一帧的解析与提交在同一临界区内完成，失败不留下半提交状态（并发/原子）；单位处理、邻域对与结果列表均按标识全序，帧号只能前进（确定性/帧序）；每帧邻域对、请求数与单步位移都受上限约束（上限/预算）；帧游标、停步计数与未提交结果必须随快照往返（快照/恢复）。

验收时交回两名单位正面相遇时的让位结论、连续停步触发强制分离的帧号与位移，以及同一请求重复提交后的实际应用次数。

## 运行方式

```bash
go test ./...
```
