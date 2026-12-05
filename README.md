# batch62-go-game-dev-17

模块路径：`gsb/batch62-go-game-dev-17`
包名：`task`
实现文件：`zone_shard_balancer.go`
用例目录：`tests/`

## 题面

大世界分线在玩家集中进入时出现归属错乱：两个玩家被分到同一条已经满员的分线，跨线迁移只改了一半归属，合线时源分线还有玩家却被直接下线。分线调度需要在模块 `gsb/batch62-go-game-dev-17` 的文件 `zone_shard_balancer.go` 中实现包名 `task`、核心类型 `ZoneShardBalancer` 的分线负载平衡器，负责分线登记、玩家分配、两阶段迁移与合线迁移。

公开接口：NewZoneShardBalancer(cfg ShardConfig) *ZoneShardBalancer；Config() ShardConfig；AddShard(shardID string) error；SetShardOpen(shardID string, open bool) error；Join(playerID string, frame int64) (Assignment, error)；BeginMigration(playerID, targetShardID string, frame int64) (MigrationView, error)；CommitMigration(reservationID string, frame int64) (Assignment, error)；CancelMigration(reservationID string, frame int64) error；Migrate(playerID, targetShardID string, frame int64) (Assignment, error)；Merge(sourceShardID, targetShardID string, frame int64) (MergeProgress, error)；Player(playerID string) (Assignment, bool)；Shard(shardID string) (ShardView, bool)；Stats() ZoneStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 分线标识必须非空且唯一，重复登记返回 ErrShardExists；新分线初始开放且没有玩家，未知分线查询返回 false。
2. 玩家进入时在开放且未下线、仍有空位的分线中选择负载最低者；负载按已归属玩家与已预留名额之和计算，全部已满返回 ErrNoCapacity；玩家标识为空返回 ErrInvalidRequest，重复进入返回 ErrPlayerExists。
3. 每条分线的玩家数加预留名额不得超过 MaxPlayersPerShard；非正上限表示不限制；关闭或已下线的分线不再接收新玩家，未知分线返回 ErrShardNotFound。
4. BeginMigration 要求玩家未在迁移中、源分线开放、目标分线开放且仍有空位；目标已满返回 ErrShardFull，玩家已在迁移返回 ErrMigrating，源与目标相同返回 ErrInvalidRequest。
5. BeginMigration 成功时在目标分线预留一个名额并把玩家标记为迁移中，此时归属仍是源分线；同一玩家同一时间只能有一份预留。
6. CommitMigration 只在预留存在时成功，成功的一步内从源分线移除玩家、在目标分线落位、释放预留并清空迁移标记；未知预留返回 ErrReservationNotFound。
7. CancelMigration 释放预留并让玩家回到源分线的已归属状态，不改变归属；取消后同一玩家可以再次发起迁移。
8. Migrate 是 BeginMigration 与 CommitMigration 的一次性组合，任一步失败都保留原归属；目标分线已满时返回 ErrShardFull，源分线与目标分线的玩家数都不出现中间态。
9. Merge 首次调用关闭源分线接收并记录合线关系，之后每个帧按 MaxMigrationsPerFrame 的上限把源分线中未在迁移的玩家迁往目标分线；目标分线关闭或已下线时合线被拒，目标满员时停止并保留剩余玩家；源分线关闭后，已经发起迁移的玩家仍可提交预留，不因关闭回滚。
10. Merge 在源分线玩家全部迁出且没有该分线的预留后标记源分线已下线并返回完成；同一帧重复调用返回 ErrFrameOrder，换目标分线返回 ErrMergeActive；已下线分线返回 ErrShardOffline。
11. 统计返回分线数、玩家数、迁移中人数与合线次数；快照保存分线、归属、迁移预留、合线关系与帧号，恢复后迁移中的玩家仍可提交预留，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：迁移只有在提交成功时才改变归属，预留与归属不会同时落在两条分线（原子）；同一分线的玩家数加预留数始终不超过上限，合线每帧迁移数不超过预算（上限/预算）；候选分线按负载升序、负载相同时按分线编号升序选择，同一输入在任何调用顺序下结果一致（确定性）；分线开关、预留与合线状态必须随快照往返（快照/恢复）。

请交回目标分线满员时的迁移结果、一次合线在连续两帧内的迁移计数，以及快照恢复后预留的提交结果。

## 运行方式

```bash
go test ./...
```
