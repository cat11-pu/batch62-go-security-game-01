# batch62-go-safety-other-02

模块路径：`gsb/batch62-go-safety-other-02`
包名：`task`
实现文件：`document_canary_issuer.go`
用例目录：`tests/`

## 题面

对外文档在流转后出现截图外泄，但暗记核验给出的归属和实际接收方对不上：同一份文档交给同一个接收方两次后，两个暗记都能核验成功；已经撤销的分发记录被删除，旧暗记再次核验时返回未登记；暗记末尾被截掉几位后，核验仍然模糊匹配到某条记录。还有一次文档内容只改了一个字符，核验方要求重新签发，导致历史归属全部丢失。需要在模块 `gsb/batch62-go-safety-other-02` 的文件 `document_canary_issuer.go` 中实现包名 `task`、核心类型 `DocumentCanaryIssuer` 的文档暗记签发器，负责文档登记、暗记派生、分发凭据、撤销与核验归因。

公开接口：NewDocumentCanaryIssuer(cfg CanaryConfig) *DocumentCanaryIssuer；Config() CanaryConfig；SetSigningKey(key []byte) error；RegisterDocument(digest string) error；Document(digest string) (DocumentRecord, bool)；Issue(digest, recipient string, tick int64) (Distribution, error)；MarkDistributed(canary string) error；Revoke(canary string) error；Verify(canary string) (VerifyResult, error)；Lookup(canary string) (Distribution, bool)；Stats() CanaryStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置必须合法：CanaryBytes 在八到三十二之间，MaxDocuments 与 MaxCanaries 为正，否则登记与签发返回 ErrInvalidConfig。
2. 文档摘要与接收方标识必须非空；未登记摘要签发返回 ErrDocumentUnknown，重复登记返回 ErrDocumentExists，文档数超过 MaxDocuments 返回 ErrDocumentBudget，暗记总数超过 MaxCanaries 返回 ErrCanaryBudget。
3. 未设置签名密钥时签发返回 ErrKeysNotSet；SetSigningKey 收到空密钥返回 ErrInvalidRequest；签发成功后才允许核验新暗记。
4. 暗记由文档摘要、接收方与单调序号共同派生，并附带签名；同一文档摘要下不同接收方的暗记互不相同，派生结果相同时拒绝签发。
5. 同一接收方再次获取同一文档时，旧暗记转为已替代并记录新暗记，旧暗记核验返回已替代；同一文档摘要下只保留最新暗记参与后续分发。
6. 暗记签发后为 issued，MarkDistributed 只能把 issued 转为 distributed；对 distributed 重复调用返回 ErrInvalidState，未知暗记返回 ErrUnknownCanary。
7. 撤销把 issued 或 distributed 转为 revoked，记录与历史保留；重复撤销返回 ErrAlreadyRevoked，撤销后的暗记核验返回 revoked 而不是 miss。
8. 核验先检查暗记结构与签名，再查登记表；签名不匹配、暗记被截断或改写一律返回 miss，不做模糊归因；已撤销与已替代的记录返回对应状态。
9. 文档内容发生小幅修改时，已签发的暗记仍归因到原分发记录；不得因为摘要变化而删除或改写历史。
10. Lookup 返回分发记录副本，不暴露内部映射；Verify 成功时返回状态与完整分发记录，失败时返回 miss。
11. Stats 统计文档数、签发数、分发数、撤销数、替代数、核验数、命中数与未命中数；Reset 清空文档、暗记与统计，但保留配置与签名密钥。
12. 快照必须保留配置、签名密钥、文档、暗记、分发状态与序号；恢复后旧暗记的核验结论不变，新签发不得复用恢复前的暗记；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：派生序号递增、替代旧记录与写入新暗记必须在同一临界区内完成，并发签发不得产生重复暗记（并发/原子）；撤销不可回退，已撤销与已替代记录必须保留（幂等/顺序）；文档数、暗记数与暗记长度都有上限（上限/预算）；暗记只由文档摘要、接收方、密钥与序号决定，同一输入在同一序号下必须得到同一暗记（确定性）。

请交回同一接收方重复获取后的新旧暗记结论、被改写暗记的核验结果，以及撤销记录在快照恢复后的状态。

## 运行方式

```bash
go test ./...
```
