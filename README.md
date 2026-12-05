# batch62-go-safety-net-02

模块路径：`gsb/batch62-go-safety-net-02`
包名：`task`
实现文件：`oscore_context_guard.go`
用例目录：`tests/`

## 题面

接收端在密钥更换后仍接受旧纪元的密文，同一序号在窗口滑出后又能被重放；两个纪元的密文交错到达时，窗口被错误推进，重放防护失效，合法乱序报文反而被丢弃。需要在模块 gsb/batch62-go-safety-net-02 的文件 oscore_context_guard.go 中实现包名 task、核心类型 OscoreContextGuard 的安全会话守卫：为每个上下文维护发送序号、当前接收窗口与只读的上一纪元窗口，并在纪元切换时冻结旧窗口。

公开接口：NewOscoreContextGuard(cfg OscoreConfig) *OscoreContextGuard；Config() OscoreConfig；Establish(contextID string, epoch int) error；SwitchEpoch(contextID string) (int, error)；NextSenderSequence(contextID string) (uint64, error)；Receive(contextID string, epoch int, sequence uint64) (ReceiveResult, error)；Window(contextID string) (ReplayWindow, bool)；Lookup(contextID string) (OscoreContextInfo, bool)；Close(contextID string) error；Stats() OscoreStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 上下文标识必须非空，初始纪元必须为正；重复建立同一标识返回 ErrContextExists；未建立的上下文上的接收与发送返回 ErrNotEstablished；建立成功后上下文处于已建立状态。
2. 每个纪元维护独立的发送序号与接收窗口；NextSenderSequence 在当前纪元从 1 开始逐次加一；SwitchEpoch 返回新纪元号，新纪元发送序号重新从 1 开始，旧纪元只保留只读窗口。
3. Receive 只接受当前纪元或紧邻的上一个纪元的报文；更早的纪元返回 ErrEpochRetired，未知的未来纪元返回 ErrEpochUnknown，序号为零返回 ErrInvalidSequence。
4. 当前纪元中，序号高于窗口最高值且跳跃不超过窗口宽度时推进窗口并接受；序号落在窗口内且未被标记时接受一次；序号等于最高值、已见位为真或已滑出窗口时返回 ErrReplay。
5. 重复、已见或滑出窗口的报文被拒绝时，窗口最高值、窗口位图与该上下文的接受计数都不得改变；接受乱序报文不得回退最高值。
6. 序号向前跳跃超过窗口宽度返回 ErrWindowJump 且窗口不推进；每个被接受的报文都计入报文预算，预算耗尽后该上下文继续接收返回 ErrPacketBudget。
7. 纪元切换把当前窗口冻结为只读：只读窗口的最高值不再推进，窗口范围内未见的序号仍可各接受一次，窗口外或已见的序号返回 ErrEpochRetired；再次切换后更早的只读纪元被丢弃。
8. 两个纪元的报文可以在同一上下文上交错到达：每个纪元只影响自己的窗口与序号空间，旧纪元报文的接受不得改动新纪元窗口，新纪元报文也不得改动只读窗口。
9. 上下文数量受 MaxContexts 限制，超过返回 ErrContextBudget；Close 关闭上下文后接收与发送都返回 ErrContextClosed，重复关闭视为成功。
10. 快照保留纪元、发送序号、当前窗口、只读窗口、已接受与拒绝计数；恢复后窗口最高值与已见位必须原样可用，重复序号仍被拒绝，旧纪元边界仍按原规则。
11. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有上下文不变；Window 返回当前纪元的最高值、窗口内接受数与位图，未知或已关闭上下文返回 false。

硬约束：同一上下文的接收、切换与关闭必须原子完成，并发接收同一序号只能有一个成功推进窗口（并发/原子）；纪元、发送序号、当前窗口、只读窗口与累计计数必须随快照往返，恢复后重复序号仍被拒绝（快照/恢复）；上下文数量、窗口宽度与报文预算都是硬上限，达到后必须失败关闭（上限/预算）；同一上下文在任意调用顺序下，窗口推进结果只由已接受序号集合决定（确定性）。

请交回重复序号前后的窗口最高值与接受数、纪元切换后旧纪元未见过序号与已见序号的结论，以及快照恢复后重复序号仍被拒绝的证据。

## 运行方式

```bash
go test ./...
```
