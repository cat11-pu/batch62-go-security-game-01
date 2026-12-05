# batch62-go-safety-net-14

模块路径：`gsb/batch62-go-safety-net-14`
包名：`task`
实现文件：`mka_key_arbiter.go`
用例目录：`tests/`

## 题面

安全通道完成对等体认证后暴露出三个问题：密钥服务器切换后，旧服务器仍能分发新的会话密钥；接收侧在同一通道上把已经用过的报文编号重复交付；服务器切换时旧密钥被立刻作废，排空截止之前到达的报文全部被丢弃。模块 `gsb/batch62-go-safety-net-14` 的文件 `mka_key_arbiter.go` 需要实现包名 `task`、核心类型 `MkaKeyArbiter` 的密钥服务器选举、会话密钥分发与报文编号重放防护。

公开接口：NewMkaKeyArbiter(cfg MkaConfig) *MkaKeyArbiter；Config() MkaConfig；Join(p MkaParticipant) (MkaElection, error)；Leave(participantID string, portID int) (MkaElection, error)；Election() MkaElection；DistributeKey(serverID string, keyNumber, now int) (MkaKey, error)；InstallKey(channelID string, keyNumber, now int) error；Tick(now int) (int, error)；KeyInfo(keyNumber int) (MkaKey, bool)；ChannelInfo(channelID string) (MkaChannel, bool)；Receive(frame MkaFrame, now int) (MkaDecision, error)；Stats() MkaStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

选举与分发：
1. 参与者标识非空，优先级与端口不得为负，否则返回 ErrInvalidRequest；相同标识与端口组合视为同一参与者，重复加入更新优先级并重新选举；Config 返回构造配置，快照往返一并保留。
2. 参与者数受 MaxParticipants 限制，超限返回 ErrParticipantBudget，非正上限不限制。
3. 选举先比优先级，高者当选；相同再比参与者标识，仍相同比端口标识，得到唯一密钥服务器；没有活跃参与者时服务器标识为空。
4. 离开不存在的参与者返回 ErrParticipantUnknown；每次加入或离开都重新选举并推进代际；Stats 返回参与者数、选举次数、密钥数、已安装、排空中、已退役密钥数以及接收、接受、丢弃、拒绝数。
5. 只有当前当选的密钥服务器才能分发密钥，其他标识返回 ErrNotKeyServer；密钥编号必须为正且严格大于已分发的最大编号，否则返回 ErrKeyRegression；时刻为负返回 ErrInvalidRequest。

密钥安装与排空：
6. 通道标识非空；密钥必须已由当选服务器分发，未知编号返回 ErrKeyUnknown；通道当前密钥编号更高时安装旧编号返回 ErrKeyRegression，相同编号重复安装视为成功。
7. 新密钥安装与旧密钥排空必须同一步完成：旧密钥标记为排空中，排空截止等于安装时刻加 DrainTicks，新密钥标记为已安装；不出现两个已安装的主密钥。
8. 排空期旧密钥仍可接收，但不会延长排空截止；严格超过截止后由 Tick 转为已退役；已退役密钥再安装返回 ErrKeyUnavailable。
9. 密钥编号只增不复用；状态按编号全局记录，会话密钥作为短期凭据只由当选者分发，通道只记录当前编号与窗口。

接收与窗口：
10. 每通道维护固定宽度窗口，宽度取 MaxReplayWindow 且至少为 1；编号高于水位时接受并推进，窗口内新编号接受但不推进，重复编号按 replay 丢弃，低于窗口下沿或高于窗口上沿的编号按 outside-window 丢弃；编号恰好等于窗口上沿时接受并推进。
11. 通道未知返回 ErrChannelUnknown；密钥未安装在通道上且不在排空期返回 ErrKeyNotInstalled；每次合法接收计数，接受、丢弃、拒绝分别累计；丢弃只累计统计且不返回错误。
12. 同一编号并发接收只能一个成功，其余按重复丢弃；窗口判定与水位推进必须一起完成；Restore 拒绝空载荷、不可识别或版本不符的载荷，返回 ErrBadSnapshot 且状态不变。

硬约束：新密钥安装与旧密钥排空标记同一步生效，不出现双主密钥（并发/原子）；窗口判定与水位推进必须原子完成，失败不得推进水位（并发/原子）；密钥编号只增不复用，报文编号窗口不回退（单调/顺序）；参与者、密钥、窗口、代际、配置与统计必须随快照往返，恢复后旧编号仍被拒绝（快照/恢复）。

需要看到的结论包括非当选者分发密钥的裁决、旧密钥排空截止前后的接收结果，以及快照恢复后同一报文编号的窗口结论。

## 运行方式

```bash
go test ./...
```
