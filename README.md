# batch62-go-game-av-01

模块路径：`gsb/batch62-go-game-av-01`
包名：`task`
实现文件：`tempo_map_scheduler.go`
用例目录：`tests/`

## 题面

音乐播放器开启循环后，事件在循环末尾消失，下一轮开头又迟到；同一逻辑 tick 上的音符、控制与提示按不同到达顺序投递，听感每次不同；速度表切换点附近的样本位置忽前忽后，跨循环边界的事件只响一次，尾段被截掉。范围是 gsb/batch62-go-game-av-01 的 tempo_map_scheduler.go，包名 task，核心类型 TempoMapScheduler，负责速度段登记、tick 到样本换算、事件定序、块投递、循环回绕拆分与快照。

公开接口：NewTempoMapScheduler(cfg TempoConfig) (*TempoMapScheduler, error)；Config() TempoConfig；AddSegment(startTick, samplesPerTick int64) error；SegmentAt(tick int64) (TempoSegment, error)；SamplePosition(tick int64) (int64, error)；ScheduleEvent(ev TempoEvent) error；Pending() int；NextBlock() (BlockDelivery, error)；DeliverBlock(block int) (BlockDelivery, error)；Stats() TempoStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. BlockSamples 必须为正；MaxEventsPerBlock 非正表示不限；启用循环时 LoopStartTick 小于 LoopEndTick 且都非负，否则构造返回 ErrInvalidRequest。
2. AddSegment 要求 startTick 非负、samplesPerTick 为正，同一起点重复登记返回 ErrSegmentExists；tick 未落在任何速度段时返回 ErrSegmentMissing。
3. 段起点属于新段：SegmentAt 取起点不大于 tick 的最后一段；tick 恰为段起点时按新段速度解释，不沿用前一段。
4. SamplePosition 从 tick 0 起分段累加，只由 tick 与速度表决定；tick 0 的位置为 0 且随 tick 单调不减；缺少 tick 0 所在段返回 ErrSegmentMissing。
5. ScheduleEvent 要求 Label 非空、Tick 非负、启用循环时 Tick 落在循环区间内、DurationTicks 非负、Kind 为 Note/Control/Cue 之一、Sequence 非负，否则返回 ErrInvalidRequest。
6. 同一 tick、同一类型、同一序号视为同一事件：重复登记返回成功并保留首次内容，只投递一次。
7. 同一块内按 Tick 升序、类型优先级 Note 小于 Control 小于 Cue、Sequence 升序投递；顺序与登记先后无关，并发登记后仍按该规则定序。
8. 每块覆盖 BlockSamples 个样本，块号从 0 起严格连续；NextBlock 推进一块，DeliverBlock 一次只能推进一块，请求已投递块返回首次结果且不推进块号，跳过未投递的块或给出负块号返回 ErrBlockOutOfOrder。
9. 单块投递条数超过 MaxEventsPerBlock 时按定序保留前若干条，其余丢弃并计入 Overflow；非正上限表示不限。
10. 启用循环时循环长度由 LoopStartTick 到 LoopEndTick 的速度表累计得到；每轮块数向上取整，循环长度不是块整数倍时最后一轮块为短块，短块只含剩余样本且不补静音。
11. 事件时长跨过循环终点时拆成尾段与首段：尾段投在事件起点所在块，首段投在回绕后的下一轮首块，两段本地位置连续且总长等于原时长；时长不得达到或超过一轮循环长度，否则返回 ErrInvalidRequest。
12. 快照保留速度段、事件、块游标、已投递缓存与计数；恢复后下一块号接着快照值，未投递事件仍按原位置投递；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且状态不变；Reset 清空事件、游标与计数但保留速度段和配置；Pending 返回已登记事件数，Stats 返回速度段数、事件数、已投递块数、已投递片段数与溢出数。

硬约束：同一输入在任何登记顺序下产生相同的块号、投递顺序与样本位置（确定性/帧序）；重复登记与重复请求同一块返回首次结果，块号不得回退（幂等/顺序）；单块条数按上限失败关闭并记录溢出（上限/预算）；速度段、事件与块游标必须随快照往返（快照/恢复）；并发登记与并发推进块只能有一个推进成功（并发/原子）。

请交回段切换附近的样本换算表、循环回绕事件的两段投递记录，以及快照恢复后的块游标与溢出计数。

## 运行方式

```bash
go test ./...
```
