# batch62-go-safety-net-06

模块路径：`gsb/batch62-go-safety-net-06`
包名：`task`
实现文件：`mka_sak_arbiter.go`
用例目录：`tests/`

## 题面

密钥协商出现双主：两名参与者同时把自己当作密钥服务器，在同一轮里各自发放互不相同的安全关联密钥，接收方把后到的密钥当成新密钥覆盖掉先到的，已建立的加密通道随即有一半参与者无法解密。另一路现象是上一轮的密钥延迟抵达后仍被接收，接收方把已经就绪的通道回退到旧密钥。范围是 gsb/batch62-go-safety-net-06 的 mka_sak_arbiter.go，包名 task，核心类型 MkaSakArbiter，负责参与者登记与认证、密钥服务器选举、安全关联密钥分发和接收方安装状态。

公开接口：NewMkaSakArbiter(cfg MkaConfig) *MkaSakArbiter；Config() MkaConfig；Join(peer PeerCredential) error；Authenticate(peerID, credential string) error；Leave(peerID string) error；Elect() (ElectionResult, error)；KeyServer() (string, bool)；DistributeSAK(distributorID string, recipients []string) ([]SAKGrant, error)；ReceiveSAK(peerID string, grant SAKGrant) error；PeerStatus(peerID string) (PeerState, bool)；Stats() MkaStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Join 要求参与者标识与凭据都不能为空白，重复标识返回 ErrPeerExists；配置的上限为正时，已登记人数达到上限后新参与者返回 ErrPeerBudget 且不留下状态。
2. Authenticate 只接受已登记参与者；凭据不一致返回 ErrBadCredential，未知参与者返回 ErrPeerUnknown；认证成功可重复调用并保持已认证。
3. Elect 只在已认证且声明可担任密钥服务器的参与者中选择；按优先级数值升序，数值相同时按参与者标识升序产生唯一密钥服务器，不得按登记先后决定；没有候选返回 ErrNoCandidate，成功一次把轮次加一。
4. 重新选举把轮次加一，旧密钥服务器不再被接受为分发者；重新选举后所有接收方通道回到未就绪，必须接收新轮次密钥才恢复。
5. DistributeSAK 只能由当前密钥服务器发起，否则返回 ErrNotKeyServer；尚未选举返回 ErrNoElection；接收方列表为空、重复、包含未认证参与者或未知参与者时整次分发失败。
6. 同一轮次只允许分发一次，重复调用返回 ErrSAKAlreadyDistributed；每份授权携带轮次即密钥序号、确定性的密钥标识和排序后的接收方。
7. ReceiveSAK 只接受发给自己的授权，否则返回 ErrNotRecipient；密钥序号小于已安装序号时拒绝回退并返回 ErrSAKRollback；序号相同且密钥标识相同视为重复投递成功，序号相同而标识不同返回 ErrSAKConflict。
8. Leave 移除参与者；离开者是当前密钥服务器时清空选举与全部通道，下一次分发前必须重新选举；未知参与者返回 ErrPeerUnknown。
9. Stats 报告参与者数、已认证数、当前轮次、密钥服务器、已分发授权数、就绪通道数和被拒绝回退数；PeerStatus 返回认证状态、密钥服务器标记、已安装密钥序号与通道就绪。
10. 快照保留参与者、认证状态、选举结果、轮次、分发记录和接收方安装状态；恢复后轮次继续递增，不得回到旧轮次或重新发放同一轮的授权。
11. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有状态保持不变；并发选举只能产生一个密钥服务器，并发接收同一授权只安装一次。

硬约束：选举结果只由优先级和参与者标识决定（确定性）；同一轮的分发与安装必须原子完成，不能出现半份授权或半就绪通道（原子）；轮次、选举、授权与通道状态必须随快照往返且恢复后不倒退（快照/恢复）。

请交回相同优先级下的唯一密钥服务器结论、迟到旧序号的拒绝结果，以及快照恢复后的轮次与通道状态。

## 运行方式

```bash
go test ./...
```
