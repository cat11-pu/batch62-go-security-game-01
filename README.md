# batch62-go-game-render-03

模块路径：`gsb/batch62-go-game-render-03`
包名：`task`
实现文件：`msaa_resolve_planner.go`
用例目录：`tests/`

## 题面

开启多重采样后，同一帧里有的附件被安排解析了两次，有的附件整帧没有被解析；两个通道写同一附件时重复项更多，超出解析预算的附件也没有留下任何记录。下一帧重新开帧时，上一帧没解析的附件又会被自动补进来；同一附件被两个通道写入后，解析项的归属通道也来回变化，下游无法判断哪一次解析是有效的。范围是 `gsb/batch62-go-game-render-03` 的 `msaa_resolve_planner.go`，包名 `task`，核心类型 `MsaaResolvePlanner`，负责附件登记、通道写入、通道结束判定、解析计划提交与预算裁决。

公开接口：NewMsaaResolvePlanner(cfg PlannerConfig) *MsaaResolvePlanner；Config() PlannerConfig；RegisterAttachment(id string, samples, targetSamples int) error；BeginFrame(frame int) error；BeginChannel(channelID string) error；Write(channelID, attachmentID string) error；EndChannel(channelID string) error；EndFrame() (ResolvePlan, error)；Plan() ResolvePlan；SetBudget(n int) error；Stats() PlannerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 附件标识非空、采样数至少为一、目标采样数不得为负；重复标识返回 ErrAttachmentExists，未知附件返回 ErrAttachmentNotFound。
2. 附件只能在帧外登记，帧进行中登记返回 ErrFrameActive；解析预算为非负整数，零表示本帧不解析任何附件。
3. BeginFrame 要求帧号严格递增，重复或回退返回 ErrFrameOrder；已有帧进行中再次开始返回 ErrFrameActive。
4. 通道标识非空，同一帧内不得重名，重名返回 ErrChannelExists；帧外开始通道返回 ErrFrameIdle。
5. Write 要求通道处于进行中且附件已登记；同一通道重复写同一附件只记一次，写入不改变附件描述。
6. 通道结束时，只为本通道写过且尚未安排解析的附件生成解析项；解析项顺序先按通道结束次序，再按附件登记次序。
7. 采样数等于目标采样数的附件即使被写入也不安排解析；采样数低于目标采样数同样不安排解析。
8. 同一附件在同一帧被多个通道写入时只产生一个解析项，归属最先结束的那个通道。
9. EndFrame 要求所有通道都已结束，存在进行中通道返回 ErrChannelOpen 且上一份计划保持不变；成功时整帧计划整体提交，不出现部分附件已解析；被拒绝的提交不影响已结束通道的写入记录。
10. 解析预算按解析项顺序裁决，前若干项进入计划，其余附件记入 Unresolved 且不占用后续预算。
11. 未解析附件不会在下一帧自动补解析，必须由新的通道写入触发；Plan 只返回最近一次成功提交的计划。
12. 快照保留附件表、预算、最近计划与帧号，只在帧外可用；Stats 返回帧数、附件数、通道结束数、已解析数与未解析数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有状态保持不变；恢复后帧号从保存值继续递增。

硬约束：整帧解析计划整体提交或保持上一份，不出现部分附件已解析（并发/原子）；同一帧号与相同附件描述产生相同的解析项顺序与集合（确定性/帧序）；单帧解析次数有上限，超出的附件记录为未解析且不占用后续预算（上限/预算）。

请交回两个通道先后结束时的解析项顺序、预算裁掉后的未解析附件清单，以及整帧计划提交前后的变化。

## 运行方式

```bash
go test ./...
```
