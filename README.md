# batch62-go-safety-vuln-01

模块路径：`gsb/batch62-go-safety-vuln-01`
包名：`task`
实现文件：`callback_signature_gate.go`
用例目录：`tests/`

## 题面

回调验签上线后出现三类问题：同一份正文被重新序列化后摘要不变，验签仍然通过，实际执行的却是另一份字节；同一签名被重复投递多次，每次都执行业务动作；密钥换代后旧代际没有退役，攻击者可以拿重叠期的旧密钥继续签名，重放集合又按密钥分开存放，换一个密钥标识就能绕过已消费记录。范围是 gsb/batch62-go-safety-vuln-01 的 callback_signature_gate.go，包名 task，核心类型 CallbackSignatureGate，负责密钥代际登记与退役、时间窗判定、正文摘要重算、签名比对、重放集合登记与快照恢复。

公开接口：NewCallbackSignatureGate(cfg SignatureConfig) *CallbackSignatureGate；Config() SignatureConfig；SetNow(now int64)；RegisterKey(key CallbackKey) error；RetireKey(keyID string) error；KeyInfo(keyID string) (KeyInfo, bool)；Compute(method, path string, body []byte, timestamp int64, keyID string) (string, error)；Verify(req CallbackRequest) (CallbackVerdict, error)；Stats() SignatureStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 密钥标识与共享秘密非空、代际为正，否则返回 ErrInvalidRequest；重复标识返回 ErrKeyExists；不同代际可以并存，KeyInfo 不返回秘密，只报告标识、代际与退役标记。
2. RetireKey 为终态：退役后验签与签名计算都返回 ErrKeyRetired；未知标识返回 ErrKeyUnknown，重复退役返回 ErrKeyRetired。
3. SetNow 设置模块时钟，回调时刻与当前时刻的偏差绝对值超过 Window 返回 ErrStaleTimestamp，正好等于 Window 的两端都接受；Window 为非正时只接受与当前时刻完全相同的回调。
4. Verify 先校验密钥标识、方法、路径与签名值非空，再查密钥是否存在、是否已退役；空字段返回 ErrInvalidRequest，未知密钥返回 ErrKeyUnknown，退役密钥返回 ErrKeyRetired。
5. Compute 与方法、路径、原始正文摘要、回调时刻、密钥标识共同构成被签内容，正文按传入字节计算摘要，不做字段重排或二次编码；相同字段必须得到相同签名。
6. 签名比对不一致返回 ErrSignatureMismatch，正文被重新编码、方法或路径被改写都归入此类；失败的回调不登记重放集合，也不改变已消费记录。
7. 签名值只在时间窗与签名比对都通过后登记到重放集合，登记与比对必须原子完成；同一签名只允许一个调用成功，并发提交时其余调用返回 ErrReplay。
8. 路径区分大小写，同一正文与同一时刻下路径仅大小写不同视为不同的被签内容，各自独立验签与登记。
9. 重放集合跨密钥标识与代际共享：重叠期内新旧密钥签出的签名值进入同一个集合，已消费签名换密钥标识再次提交仍返回 ErrReplay。
10. 正文摘要相同但回调时刻不同时按两条独立签名处理，两条都可以各自通过一次，不能被当作重复签名拒绝。
11. 每次 Verify 先按时间窗裁剪重放集合，早于当前时刻减 Window 的条目被移除；集合条数受 MaxReplayEntries 限制，非正表示不限，达到上限后新的唯一签名返回 ErrReplayBudget，已有条目与验签结论不变。
12. Snapshot 与 Restore 保留密钥（含秘密、代际与退役标记）、模块时钟、重放集合及其时刻、计数与上限配置；Restore 对空载荷、无法识别或自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变；Stats 报告密钥数、活跃密钥数、接受数、拒绝数、重放数与集合条数，未通过的验签都计入拒绝数，命中重放另计重放数。

硬约束：签名比对与重放登记必须在同一步完成，并发同一签名只允许一个接受（原子/并发）；正文按原始字节计算摘要，同一输入必须得到同一签名（确定性）；时间窗宽度固定，重放集合按窗口裁剪且条数按上限失败关闭（上限/预算）；密钥、时钟、重放集合与计数必须随快照往返（快照/恢复）。

请交回时间窗外与正文改写两类拒绝的数量、同一签名重复投递的消费记录，以及密钥退役前后新旧代际的验签结论。

## 运行方式

```bash
go test ./...
```
