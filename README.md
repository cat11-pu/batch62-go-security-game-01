# batch62-go-game-dev-16

模块路径：`gsb/batch62-go-game-dev-16`
包名：`task`
实现文件：`cover_slot_arbiter.go`
用例目录：`tests/`

## 题面

掩体点的占位在多人贴近时反复错乱：两个单位在同一帧挤进只有单个名额的掩体，探身后原名额被释放导致邻近单位被挤走，掩体被摧毁后单位还停在已经消失的位置。战斗推进需要在模块 `gsb/batch62-go-game-dev-16` 的文件 `cover_slot_arbiter.go` 中实现包名 `task`、核心类型 `CoverSlotArbiter` 的掩体名额裁决器，负责掩体登记、按方向与帧序占位、探身切换、离开与摧毁弹出。

公开接口：NewCoverSlotArbiter(cfg CoverConfig) *CoverSlotArbiter；Config() CoverConfig；RegisterCover(spec CoverSpec) error；DestroyCover(coverID string, frame int64) ([]Ejection, error)；RequestSlot(req CoverRequest) (Occupancy, error)；SubmitFrame(frame int64, reqs []CoverRequest) ([]CoverResult, error)；Leave(entityID string, frame int64) error；Lean(entityID string, frame int64, leaning bool) (Occupancy, error)；Occupant(coverID string) (CoverState, bool)；EntityState(entityID string) (Occupancy, bool)；Stats() CoverStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 掩体标识必须非空且唯一，重复登记返回 ErrCoverExists；名额数必须为正且不超过 MaxSlotsPerCover，位置不得为负，允许方向至少一项，否则返回 ErrInvalidCover 或 ErrCoverBudget，失败不改变现有掩体。
2. 占位请求要求单位、掩体与方向标识都非空；掩体不存在返回 ErrCoverNotFound，已摧毁返回 ErrCoverDestroyed，方向不在允许列表返回 ErrInvalidDirection；这些拒绝不改变任何占位。
3. 每个掩体只提供登记的名额，占满后新请求返回 ErrCoverFull；同一单位在同一掩体重复请求视为成功并返回原占位，不重复计数。
4. 同一单位换到另一掩体时先释放原占位再尝试新占位，新掩体没有空位时不保留原占位；换位成功只产生一个占位，不出现双占。
5. 同帧多请求按单位标识升序处理，先到者占用有限名额；请求帧不得小于已处理的最大帧，否则返回 ErrFrameOrder 且不改变占位。
6. 每个单位的请求序号必须大于该单位最近一次成功占用的序号，重复或更小的序号返回 ErrSeqOrder；方向不符、名额已满等被拒绝的请求不推进该序号。
7. 离开要求单位当前持有占位，否则返回 ErrNotOccupying；离开帧不得早于进入帧，成功后名额立即释放并可供同帧后续请求使用。
8. 探身只改变受击暴露标记，不释放名额也不改变进入次序；重复设置同一探身状态视为成功，探身中的单位离开或掩体摧毁时暴露标记清零。
9. 掩体摧毁按进入帧、序号与单位标识的顺序弹出全部占位者，每个占位者在 EjectSearchRange 内选择距离最近且允许该方向的空掩体，同等距离按掩体标识升序。
10. 掩体摧毁后不再接受占位请求；重复摧毁同一掩体视为成功且不重复弹出；没有可用空掩体时弹出者进入无掩体状态，直到下一次成功占位。
11. 统计返回掩体数、当前占位数、探身数、累计弹出数与累计拒绝数；快照保存掩体、占位、请求序号与帧号，恢复后不得复活已摧毁掩体，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一帧对同一掩体的请求只能有一个单位占到位，占位与探身切换不产生双占（并发/原子）；请求按帧号与单位标识全序处理，同一输入在任何到达顺序下结果一致（确定性/帧序）；每个掩体名额与弹出搜索距离都有上限，超出即拒绝或不弹出（上限/预算）；摧毁状态与占位必须随快照往返（快照/恢复）。

请交回两个单位争抢单名额掩体的占位结果、一次探身前后的名额计数，以及掩体摧毁后的弹出落点。

## 运行方式

```bash
go test ./...
```
