# batch62-go-safety-net-11

模块路径：`gsb/batch62-go-safety-net-11`
包名：`task`
实现文件：`snmp_usm_authorizer.go`
用例目录：`tests/`

## 题面

采集侧接收多个 SNMPv3 权威引擎上送的认证消息，最近出现三类现象：同一用户的请求在引擎重启后被重复接收；引擎时钟没有变化时，编号已经用过的消息仍被当成新消息；同一个引擎标识先后从两个来源地址出现，旧地址上送的消息仍在推进编号水位。模块 `gsb/batch62-go-safety-net-11` 的文件 `snmp_usm_authorizer.go` 需要实现包名 `task`、核心类型 `SnmpUsmAuthorizer` 的权威引擎发现与用户安全模型裁决，维护权威引擎快照、按引擎本地化的用户凭据和每用户请求编号水位。

公开接口：NewSnmpUsmAuthorizer(cfg UsmConfig) *SnmpUsmAuthorizer；Config() UsmConfig；Discover(req UsmDiscoveryRequest) (UsmEngineSnapshot, error)；EngineSnapshot(engineID string) (UsmEngineSnapshot, bool)；LocalizeUser(engineID, userName, credential string) (UsmUserInfo, error)；RevokeUser(engineID, userName string) error；UserInfo(engineID, userName string) (UsmUserInfo, bool)；Authorize(msg UsmMessage) (UsmOutcome, error)；Stats() UsmStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

发现与定位：
1. 发现请求的引擎标识、来源地址不得为空，启动计数与引擎时钟不得为负，否则返回 ErrInvalidRequest；首次发现只登记引擎快照，不创建用户；Config 返回构造配置，快照往返一并保留。
2. 同一引擎重复发现只刷新快照；启动计数小于当前值或同一启动计数下引擎时钟回退，返回 ErrEngineClock 且快照不变。
3. 同一引擎标识从第二个来源地址出现时，以最后确认的启动计数与地址为准；旧地址的认证请求返回 ErrPeerMismatch，只累计拒绝统计，不推进水位。
4. 用户凭据按引擎标识本地化派生：同引擎同用户以相同凭据重复定位返回同一派生值且不重复计数；空引擎、空用户或空凭据返回 ErrInvalidRequest；凭据不同返回 ErrCredentialClash；未知引擎返回 ErrEngineUnknown。
5. 每引擎活跃用户数受 MaxUsersPerEngine 限制，达到上限返回 ErrUserBudget 且不创建用户，非正上限不限制；撤销未知用户返回 ErrUserUnknown，重复撤销返回 ErrUserRevoked；重新定位可恢复用户，但请求编号水位不重置。

认证与窗口：
6. 认证消息的引擎、用户、启动计数、时钟、请求编号必须有效；启动计数与快照不一致返回 ErrEngineClock，时钟超出 MaxClockSkew 偏差也返回 ErrEngineClock，两种情况都不推进水位。
7. 已登记引擎的未知用户返回 ErrUserUnknown；已撤销用户返回 ErrUserRevoked；摘要与派生凭据不一致返回 ErrAuthFailed。
8. 每用户维护固定宽度重放窗口，宽度取 ReplayWindow 且至少为 1；编号高于水位时接受并推进，窗口内新编号接受但不推进，重复编号按 replay 丢弃，低于窗口下沿的编号按 outside-window 丢弃。
9. 丢弃只累计统计且不返回错误，不改变窗口与水位；接受、丢弃、拒绝分别计数；发现数按成功确认累计，定位数只统计新建或恢复的用户，撤销数只统计新增撤销；Stats 返回这六类计数。
10. 无认证无隐私的消息不参与编号窗口，只允许读；带写操作返回 ErrReadOnly，不改变水位。
11. 引擎重启后启动计数增加而引擎时钟回退时，只允许按发现流程重同步一次并记录标记，第二次返回 ErrResyncExhausted；旧编号永久不可复用；Restore 拒绝空载荷、不可识别或版本不符的载荷，返回 ErrBadSnapshot 且内容不变。

硬约束：摘要校验、窗口判定与水位推进必须同一步完成，失败不推进水位（并发/原子）；引擎快照、重同步标记、用户派生值、水位、配置与统计必须随快照往返，恢复后旧编号仍被拒绝（快照/恢复）；窗口宽度固定，用户数按上限失败关闭（上限/预算）。

请给出同一用户重复编号与越界编号各自的统计差异、启动计数回退前后水位是否变化，以及快照恢复后旧编号的裁决结果。

## 运行方式

```bash
go test ./...
```
