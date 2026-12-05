# batch62-go-safety-net-05

模块路径：`gsb/batch62-go-safety-net-05`
包名：`task`
实现文件：`tacacs_session_binder.go`
用例目录：`tests/`

## 题面

单连接模式下，授权会话的序号跳跃没有终止连接，计费报文仍被继续处理；同一会话标识被另一类会话复用后，连接也没有关闭，共享密钥混淆形同虚设。需要在模块 gsb/batch62-go-safety-net-05 的文件 tacacs_session_binder.go 中实现包名 task、核心类型 TacacsSessionBinder 的单连接绑定器：按会话类别维护独立序号，校验报文体混淆，并在任何序号或标识冲突时终止整条连接。

公开接口：NewTacacsSessionBinder(cfg TacacsConfig) *TacacsSessionBinder；Config() TacacsConfig；OpenConnection(connectionID string) error；CloseConnection(connectionID string) error；OpenSession(connectionID string, sessionID uint32, kind SessionKind) (SessionInfo, error)；CloseSession(connectionID string, sessionID uint32) error；Seal(connectionID string, sessionID uint32, kind SessionKind, sequence uint8, body []byte) ([]byte, error)；NextOutbound(connectionID string, sessionID uint32, body []byte) (TacacsPacket, error)；AcceptInbound(connectionID string, packet TacacsPacket) ([]byte, error)；LookupSession(connectionID string, sessionID uint32) (SessionInfo, bool)；Connection(connectionID string) (ConnectionInfo, bool)；Stats() TacacsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识必须非空；重复打开返回 ErrConnectionExists；关闭不存在的连接返回 ErrConnectionNotFound；关闭同一连接两次返回成功，关闭后不再给出序号。
2. 会话标识不能为零，会话类别只能是认证、授权、计费三者之一；非法输入返回 ErrInvalidRequest；同一连接内同一类别的会话标识重复返回 ErrSessionExists。
3. 每类会话维护独立的序号计数，NextOutbound 为该类别给出下一个序号并从 1 开始连续加一，同时用共享密钥按会话标识、类别与序号混淆报文体。
4. AcceptInbound 只接受当前连接中已登记且未关闭的会话；会话标识未知返回 ErrSessionNotFound，会话已关闭返回 ErrSessionClosed；报文类别必须与登记时一致，不一致返回 ErrSessionKindConflict 并终止连接。
5. 序号必须等于该类别的下一个期望值；跳跃、重复或倒退都返回 ErrSequenceGap 并使整条连接终止，之后所有操作返回 ErrConnectionTerminated。
6. 报文体必须带混淆标志，并按共享密钥与报文头字段还原；标志缺失或混淆结果不匹配返回 ErrBadObfuscation，同样终止整条连接。
7. 每类会话的序号计数独立推进；两个会话在同一连接上交错发送时，各自的报文仍按所属类别的连续序号校验，互不借号。
8. 会话标识不允许跨类别复用；已登记为认证的标识再登记为授权或计费时，返回 ErrSessionKindConflict 并终止整条连接。
9. 每连接活动会话数受 MaxSessions 限制，超过返回 ErrSessionBudget；每连接报文总数受 MaxPackets 限制，达到上限后终止连接并返回 ErrPacketBudget。
10. 关闭会话保留其标识与序号墓碑，后续同标识登记返回 ErrSessionExists；关闭会话不终止连接，其他会话仍可继续收发。
11. 快照保留连接、每类序号期望值、会话登记与墓碑、报文计数和终止标记；恢复后序号期望值、终止状态与共享密钥混淆保持一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一连接的序号推进、会话登记与终止必须原子完成，并发取号不得重复或跳号（并发/原子）；序号必须严格按类别连续，任何跳跃、重复或倒退都一次性终止整条连接（幂等/顺序）；活动会话数与报文总数都有硬上限，达到后必须失败关闭（上限/预算）；连接、序号期望值、会话墓碑与终止标记必须随快照往返，恢复后混淆密钥与终止状态不变（快照/恢复）。

请交回序号跳跃后的连接状态、跨类别复用被拒绝时的返回，以及快照恢复后每类序号期望值与报文计数的核对结果。

## 运行方式

```bash
go test ./...
```
