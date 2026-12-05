# batch62-go-safety-sys-13

模块路径：`gsb/batch62-go-safety-sys-13`
包名：`task`
实现文件：`unix_fd_pass_guard.go`
用例目录：`tests/`

## 题面

本机套接字描述符传递上线后出现三类异常：一条消息里既有允许类型也有禁止类型时，接收方保留了合法的那几个句柄，整条消息只拒绝非法项；对端进程执行新映像后，旧凭据仍然被沿用，新的调用者可以继续传递描述符；单条消息和每进程打开句柄都没有上限，预算耗尽后仍按剩余额度截断接收，造成半条消息落地。范围是 gsb/batch62-go-safety-sys-13 的 unix_fd_pass_guard.go，包名 task，核心类型 UnixFdPassGuard，负责对端凭据固定与刷新、套接字路径准入、消息内描述符逐项裁决、句柄预算、连接关闭与快照恢复。

公开接口：NewUnixFdPassGuard(cfg FdPassConfig) *UnixFdPassGuard；Config() FdPassConfig；Connect(socketPath string, peer PeerCred) (string, error)；Refresh(connID string, peer PeerCred) error；Receive(connID string, descriptors []DescriptorSpec) (PassResult, error)；Received(connID string) ([]ReceivedFd, error)；LookupConnection(connID string) (ConnectionInfo, bool)；CloseDescriptor(fdID int) error；CloseConnection(connID string) error；Stats() FdPassStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 套接字路径必须非空且已列入 AllowedSocketPaths，否则分别返回 ErrInvalidRequest 或 ErrSocketPathDenied；对端用户非空、进程号为正，否则返回 ErrInvalidRequest；连接标识按建立顺序生成且恢复后不复用。
2. 连接建立时固定对端凭据；Refresh 只允许同一进程号更新映像与用户组，进程号不同返回 ErrPeerMismatch，未知连接返回 ErrConnectionUnknown，已关闭连接返回 ErrConnectionClosed；对端执行新映像后，后续消息按刷新后的凭据重新裁决，不能沿用旧身份。
3. 每次 Receive 都累加消息数；描述符列表为空返回 ErrEmptyMessage，拒绝计数加一，不关闭任何描述符。
4. 对端用户不在 AllowedUsers 且所有组都不在 AllowedGroups 时，整条消息返回 ErrPeerDenied，消息内描述符全部关闭，不保留任何句柄。
5. 单条消息的描述符数量超过 MaxDescriptorsPerMessage 时返回 ErrDescriptorBudget，非正表示不限；整条消息拒绝，消息内描述符全部关闭。
6. 每个描述符按类型与打开标志逐项裁决：类型必须在 AllowedTypes，打开标志必须全部在 AllowedOpenFlags，否则整条消息返回 ErrDescriptorDenied，已复制的描述符全部关闭，不能只拒非法项而保留其余。
7. 目录描述符只按打开标志裁决，不读取也不递归检查目录内容，目录内新增文件不会让一条原本允许的消息变成禁止。
8. 接受的消息全部描述符一次性保留并分配递增句柄编号，句柄绑定连接；打开句柄总数受 MaxOpenDescriptors 限制，非正表示不限，超限返回 ErrDescriptorBudget 且已有句柄不变。
9. Received 返回该连接保留的描述符副本；未知连接返回 ErrConnectionUnknown；已关闭连接返回空列表与 nil 错误。
10. CloseDescriptor 释放一个保留句柄并累加关闭数，未知句柄返回 ErrDescriptorUnknown，重复关闭按未知处理。
11. CloseConnection 释放该连接全部句柄并标记关闭，重复关闭返回 ErrConnectionClosed，未知连接返回 ErrConnectionUnknown；活动连接数与打开句柄数同步下降。
12. Snapshot 与 Restore 保留连接（含关闭标记）、对端凭据、保留句柄、下一个连接与句柄编号、策略和计数；Restore 对空载荷、无法识别或自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：一条消息的全部描述符必须同时保留或同时关闭，并发接收只能占用不超过上限的句柄（原子/并发）；单条消息数量与每进程打开句柄数都按上限失败关闭，拒绝不改变已有句柄（上限/预算）；连接期凭据固定，执行新映像后必须重新核验（固定/重验）；连接、凭据、句柄与计数必须随快照往返（快照/恢复）。

请交回非允许对端整条拒收时的关闭数量、句柄耗尽后的裁决，以及快照恢复后连接与句柄的对应关系。

## 运行方式

```bash
go test ./...
```
