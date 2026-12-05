# batch62-go-safety-net-12

模块路径：`gsb/batch62-go-safety-net-12`
包名：`task`
实现文件：`ssh_user_cert_arbiter.go`
用例目录：`tests/`

## 题面

用户证书的会话准入连续判错：有效区间的结束时刻与会话建立时刻相同却被判为过期；携带一个不认识的关键选项的证书仍然建立了会话；签发者轮换到新一代后，旧代际已经吊销的证书编号在新一代被重新放行。模块 `gsb/batch62-go-safety-net-12` 的文件 `ssh_user_cert_arbiter.go` 需要实现包名 `task`、核心类型 `SshUserCertArbiter` 的签发者代际、主体名单、吊销集合与关键选项准入，维护签发者信任集与已建立的会话记录。

公开接口：NewSshUserCertArbiter(cfg SshCertConfig) *SshUserCertArbiter；Config() SshCertConfig；RegisterIssuer(issuerID string, generation int, principals []string) (SshIssuer, error)；RetireIssuer(issuerID string) (int, error)；RevokeSerial(issuerID string, generation, serial int) error；IssuerInfo(issuerID string) (SshIssuer, bool)；IsRevoked(issuerID string, generation, serial int) bool；Admit(cert SshCert, req SshSessionRequest, now int64) (SshAdmission, error)；Terminate(sessionID string) error；LookupSession(sessionID string) (SshAdmission, bool)；ActiveSessions(principal string) int；Stats() SshStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

登记与吊销：
1. 签发者标识非空、代际为正、主体名单非空且每项非空，否则返回 ErrInvalidRequest；同一签发者重复登记当前代际返回 ErrIssuerExists，登记更早代际返回 ErrGenerationRegression；Config 返回构造配置，快照往返一并保留。
2. 登记更高代际后，旧代际进入只读：旧代际证书不能再建立会话，但旧代际的吊销集合仍参与判定。
3. 已退役签发者的任何代际都不再接受新会话；退役返回当前代际，且只影响新会话，已建立的会话继续有效，直到被显式终止。
4. 吊销按签发者代际分别记录，单个代际的吊销集合受 MaxRevokedPerIssuer 限制，达到上限返回 ErrRevocationBudget 且不淘汰旧编号；未知代际返回 ErrGenerationMismatch，证书编号非正返回 ErrInvalidRequest；重复吊销同一编号视为成功且不重复计数。
5. 证书判定时检查其所属代际以及更早代际的吊销集合；仅在更晚代际被吊销的编号不回溯到旧代际。

会话准入：
6. 证书必须声明 force-command 与 source-address 两个关键选项且取值非空，缺少任一返回 ErrMissingCriticalOption；出现未识别的关键选项名称时整张证书拒绝并返回 ErrUnknownCriticalOption，不得忽略该选项。
7. 未知签发者返回 ErrIssuerUnknown；已退役签发者返回 ErrIssuerRetired；证书代际与签发者当前代际不一致返回 ErrGenerationMismatch。
8. 主体必须命中该代际登记的主体名单，否则返回 ErrPrincipalNotAllowed。
9. 有效区间判定使用调用方给出的逻辑时刻：早于起始返回 ErrCertNotYetValid，晚于结束返回 ErrCertExpired，恰好等于结束时刻按有效处理；起始晚于结束返回 ErrInvalidRequest。
10. 会话请求的来源地址必须与证书声明的 source-address 一致，否则返回 ErrAddressMismatch 且不占用会话名额；强制命令与主体在会话建立时固化，会话存续期间不随签发者轮换或吊销变化。
11. 每个主体的活动会话数受 MaxSessionsPerPrincipal 限制，达到上限返回 ErrSessionBudget；终止不存在的会话返回 ErrSessionUnknown；终止后名额立即释放；每次失败的准入累计拒绝数；Stats 返回签发者数、退役签发者数、准入数、拒绝数、吊销数、活动会话数与终止数。

硬约束：吊销集合写入与代际推进必须在同一步生效，替换期间不出现半套吊销表（并发/原子）；会话建立时确定的强制命令、来源地址与主体在存活期内不得变化（固化）；吊销集合有上限，超限拒绝新增而不淘汰旧编号（上限/预算）；并发准入受活动会话上限约束，只能有上限数量的会话成功（并发/原子）；签发者代际、吊销集合、会话、编号计数、配置与统计必须随快照往返，恢复后的下一个会话编号不得复用（快照/恢复）。

交付时说明未知关键选项、有效区间端点与跨代际吊销三类输入的裁决结果，以及并发准入时成功会话数与主体活动会话数是否一致。

## 运行方式

```bash
go test ./...
```
