# batch62-go-game-av-07

模块路径：`gsb/batch62-go-game-av-07`
包名：`task`
实现文件：`reverb_tail_planner.go`
用例目录：`tests/`

## 题面

混响尾音在干声停止后出现两种相反的错误：发送量为零的声源也被挂上尾音，导致总线一直有残留；尾音还没走完时再次发送，会多加一条尾音，音量叠倍。还有一批声源同时停止时，尾音数量超过配置上限，最早期的那条反而不收尾，新的也进不来。范围是模块 gsb/batch62-go-game-av-07 的文件 reverb_tail_planner.go，包名 task，核心类型 ReverbTailPlanner，负责声源发送量、干声状态、尾音剩余块数与按块推进。发送量表示该声源进入混响总线的比例，干声播放期间逐块贡献电平；干声停止后声音不会立刻消失，而是按配置的块数继续衰减。若同一块内多个声源停止，开始块相同，收尾顺序必须有确定规则，否则同一输入在不同运行里会得到不同的存活集合。

公开接口：NewReverbTailPlanner(cfg TailConfig) *ReverbTailPlanner；Config() TailConfig；RegisterSource(sourceID string, send int) error；SetSend(sourceID string, send int) error；StartDry(sourceID string, block uint64) error；StopDry(sourceID string, block uint64) error；AdvanceBlock(block uint64) error；TailRemaining(sourceID string) (int, bool)；DryBusLevel() int；ActiveTails() int；Stats() TailStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 声源标识不能为空，发送量必须在 0 到 SendMax 之间；配置中 SendMax、TailBlocks、MaxTails 任一非正时所有登记都返回 ErrInvalidRequest。
2. RegisterSource 登记新声源；重复登记返回 ErrSourceExists；SetSend、StartDry、StopDry 对未登记声源都返回 ErrSourceNotFound。
3. StartDry 要求声源未处于干声状态，重复开始返回 ErrAlreadyDry；StopDry 要求声源正在干声，否则返回 ErrNotDry。
4. StopDry 时发送量大于零的声源生成一条尾音，剩余块数等于 TailBlocks；开始块记录为停止时的块号。
5. 发送量为零的声源停止后不生成尾音，也不占用尾音名额。
6. 尾音进行中再次发送只重置同一条尾音的剩余块数与发送量，尾音条数不变。
7. 尾音条数达到 MaxTails 时，新尾音开始前先让开始块最早的尾音收尾腾出位置；开始块相同则按声源标识字典序最小者先收尾。
8. AdvanceBlock 只在块号连续递增时推进：首块任意，其后必须等于上一块加一；违序返回 ErrBlockOrder 且状态不变；每推进一块，所有尾音剩余块数减一，减到零即收尾。
9. 尾音进行中把发送量改为零，该尾音立即收尾，不留下剩余块数。
10. DryBusLevel 返回当前干声声源的发送量之和；ActiveTails 与 Stats 返回声源数、干声声源数、存活尾音数、已收尾尾音数与已推进到的块号。
11. 快照保存声源发送量、干声状态、尾音开始块与剩余块数、已推进块号；恢复后块号继续按连续递增校验；空载荷或不可识别载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：尾音只按连续块号推进，乱序块号必须失败关闭（确定性/帧序）；存活尾音条数与单条尾音块数都受配置上限约束（上限/预算）；快照往返必须保留尾音剩余块数与块号水位，恢复后不得重放已过期的尾音（快照/恢复）。

交回一份三个声源先后停止后的尾音剩余块数序列（按块号逐块列出），以及一次发送量清零前后该声源尾音条数的差异；只做本地实现，所有接口只用标准库。

## 运行方式

```bash
go test ./...
```
