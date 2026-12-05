# batch62-go-game-av-02

模块路径：`gsb/batch62-go-game-av-02`
包名：`task`
实现文件：`lookahead_limiter.go`
用例目录：`tests/`

## 题面

限幅器上线后，鼓点瞬态仍会越过输出上限，块与块交界处出现明显回弹；前瞻深度改变后输出延迟时多时少；连续超限的段落里衰减在每个块边界被放回一档；设备重启后延迟中的样本与当前衰减一起丢失，恢复播放时第一块出现爆音；不同渲染实例上同一输入得到的样本序列也不一致。范围是 gsb/batch62-go-game-av-02 的 lookahead_limiter.go，包名 task，核心类型 LookaheadLimiter，负责前瞻延迟、峰值检测、目标衰减、释放步进与快照恢复。

公开接口：NewLookaheadLimiter(cfg LimiterConfig) (*LookaheadLimiter, error)；Config() LimiterConfig；ProcessBlock(input []int) (LimiterBlock, error)；Flush() []LimiterBlock；Gain() int；PendingDelay() int；BlockCount() int；Stats() LimiterStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. BlockSamples 为正、LookaheadBlocks 至少为 1、Ceiling 为正、FloorGain 在 0 到 1000 之间、ReleaseStep 为正且不超过 1000，否则构造返回 ErrInvalidRequest。
2. ProcessBlock 只接受长度等于 BlockSamples 且样本非负的块，否则返回 ErrInvalidRequest 且不推进块号；块号从 0 起严格递增。
3. 输入块先进入前瞻延迟，延迟块数固定为 LookaheadBlocks；延迟未满时返回结果没有输出样本，PendingDelay 返回延迟中的块数。
4. 每个输入块取块内最大样本作为峰值；峰值超过 Ceiling 时目标增益按 Ceiling 与峰值之比向下取整并立即取到目标；峰值不超过 Ceiling 时不触发新的衰减。
5. 增益用千分比表示，1000 为单位增益；衰减不得低于 FloorGain，达到下限后输入继续增大也不再加深，输出样本按 Ceiling 截断。
6. 释放只在峰值不超过 Ceiling 的块上发生，每块最多回升 ReleaseStep 直到 1000；连续超限块之间增益保持，不因块边界回升；释放步进按块累计，不跨块合并。
7. 延迟中的每个块携带进入时的增益，输出按该增益缩放并截断，任意输出样本不超过 Ceiling。
8. 输出按块号先进先出；Flush 把延迟中剩余块按原块号依次输出并清空延迟，Flush 后再次 ProcessBlock 从新块继续；延迟未满时输出保持为空，不提前补偿。
9. 峰值低于上限的块不触发新的衰减，延迟深度仍为固定块数。
10. Stats 返回已处理块数、触发衰减块数、截断样本数、最深增益与释放次数；Gain 返回当前增益；BlockCount 返回已接收块数。
11. 快照保留配置、延迟块样本与各自增益、当前增益、块号与统计；恢复后继续输出延迟块且块号不回退；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且状态不变。
12. Reset 清空延迟、增益与统计但保留配置；同一输入序列在任意两个实例上产生逐样本相同的输出。

硬约束：同一块序列与相同块号产生逐样本相同的输出（确定性/帧序）；延迟深度固定，衰减下限与释放步进不可越过（上限/预算）；延迟块内容、当前增益与块号必须随快照往返（快照/恢复）；并发投递块只能有一个成功推进（并发/原子）。

请交回首个超限块的增益与输出峰值、连续超限块的衰减记录，以及快照恢复后延迟块的对齐结果与连续块之间的增益差。

## 运行方式

```bash
go test ./...
```
