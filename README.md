# batch62-go-game-other-02

模块路径：`gsb/batch62-go-game-other-02`
包名：`task`
实现文件：`speedrun_split_timer.go`
用例目录：`tests/`

## 题面

速通计时出现三类不一致：暂停的帧被算进了总计，加载画面也被算进当前段；同一个检查点重复触发时后一次的时间覆盖了前一次；重置当前段时把历史最佳一并清掉，下一次跑完比较不出进步。范围是模块 gsb/batch62-go-game-other-02 的文件 speedrun_split_timer.go，包名 task，核心类型 SpeedrunSplitTimer，负责逻辑帧计时、暂停区间剔除、分段增量与历史最佳。计时只认逻辑帧号，不读真实时钟，因此同一段输入在任何机器上都会得到相同的分段表。暂停与加载都表现为区间，区间内的帧不计入当前段；分段之间互相独立，前一段的暂停不会污染后一段。历史最佳用于比较本次与过往成绩，重置只服务于新一次尝试。分段表按检查点顺序排列，重复尝试之间互不影响，逻辑帧号递增才代表时间前进。

公开接口：NewSpeedrunSplitTimer(cfg TimerConfig) *SpeedrunSplitTimer；Config() TimerConfig；Start(frame uint64) error；Pause(frame uint64) error；Resume(frame uint64) error；Checkpoint(index int, frame uint64) (Split, error)；Finish(frame uint64) (RunSummary, error)；Reset() error；Best(index int) (Split, bool)；Segments() []Split；TotalFrames() (uint64, bool)；Stats() TimerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置中 MaxSegments 与 MaxPauses 必须为正，否则 Start 返回 ErrInvalidRequest；计时未开始时调用 Pause、Resume、Checkpoint、Finish 都返回 ErrNotRunning。
2. Start 记录起始帧；重复 Start 返回 ErrAlreadyRunning；所有事件帧必须不小于起始帧且不小于上一个事件帧，违序返回 ErrFrameOrder。
3. 计时值等于当前帧减去起始帧，再减去落在区间内的暂停帧数；暂停区间按帧号合并，重叠或相邻的区间不能重复扣减。
4. Pause 在计时中开始一个暂停区间；重复暂停返回 ErrAlreadyPaused；Resume 结束当前暂停，未暂停时返回 ErrNotPaused，恢复帧早于暂停帧返回 ErrFrameOrder。
5. 暂停区间数达到 MaxPauses 后再 Pause 返回 ErrPauseBudget，且不开启新区间。
6. 检查点编号必须为正，否则返回 ErrInvalidSplit；编号超过 MaxSegments 返回 ErrSplitBudget。
7. 分段增量为本次计时值减去上一段计时值，总计为本次计时值；同段并列时保留先到达的检查点。
8. 暂停区间跨越分段边界时，只剔除落在该段内的帧，区间其余部分留给后续段。
9. 结束后再次 Finish 返回 ErrAlreadyFinished；结束后再上报检查点被忽略，不改变已封存分段。
10. 结束帧与检查点同帧时，先记检查点再结束，最后一段不得丢失。
11. Reset 只清当前分段与暂停状态，历史最佳按检查点编号保留最小增量；Best 返回历史最佳，Stats 返回运行次数、已完成次数、分段数、暂停区间数与最佳条目数；快照保存当前运行、暂停区间与历史最佳，空载荷或不可识别载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：所有区间与分段按逻辑帧号合并，事件帧不得倒退（确定性/帧序）；分段数与暂停区间数受上限约束，超限失败关闭（上限/预算）；同一检查点编号重复到达只记一次，重置不清历史最佳（幂等/顺序）。

交回一份起始帧 100、暂停区间 110 到 150、检查点帧 200 的分段增量与总计对照，重置前后历史最佳的差异，以及同一检查点编号重复上报后分段表的长度；只做本地实现，所有接口只用标准库。

## 运行方式

```bash
go test ./...
```
