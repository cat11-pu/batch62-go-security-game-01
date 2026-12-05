# batch62-go-safety-net-10

模块路径：`gsb/batch62-go-safety-net-10`
包名：`task`
实现文件：`http_sig_components.go`
用例目录：`tests/`

## 题面

带实体的请求在转发后被改写，签名仍然通过：内容摘要虽然列入了覆盖组件，但校验时只比对签名基串，没有再核对摘要与实体是否一致；同名头字段出现两次时，重建基串只取了第一个值，第二个值被篡改也不影响结论；缺少内容摘要覆盖的实体请求也被放行。范围是 gsb/batch62-go-safety-net-10 的 http_sig_components.go，包名 task，核心类型 HttpSigComponents，负责密钥登记、签名基串重建、内容摘要绑定与覆盖项校验。

公开接口：NewHttpSigComponents(cfg SigConfig) *HttpSigComponents；Config() SigConfig；AddKey(keyID, secret string) error；RemoveKey(keyID string) error；Digest(body []byte) string；BaseString(req SignedRequest, covered []string) (string, error)；Coverage(req SignedRequest, covered []string) error；Sign(keyID string, req SignedRequest, covered []string) (Signature, error)；Verify(req SignedRequest, sig Signature) (SigVerdict, error)；Stats() SigStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. AddKey 要求密钥标识与密钥都不能为空白，重复标识返回 ErrKeyExists；RemoveKey 对未知标识返回 ErrKeyUnknown；移除密钥后使用该标识的签名一律无效。
2. 覆盖组件列表不能为空，长度不得超过 MaxCovered，任一项为空返回 ErrInvalidComponent；派生组件只允许 @method 与 @target-uri，其他以 @ 开头的项返回 ErrInvalidComponent。
3. 头字段名按小写归一后再比较；归一后出现重复覆盖项返回 ErrCoveredDuplicate；覆盖列表保持调用方给出的顺序，签名与校验都不得自行排序。同一覆盖项只能出现一次，大小写差异也视为重复。
4. BaseString 按覆盖列表顺序逐项重建，每项一行；派生组件取方法或目标地址，头字段取该名字下全部值并按到达顺序用逗号加空格连接；缺少任一项返回 ErrComponentMissing。行与行之间的顺序必须与覆盖列表一致，重复调用结果逐字相同。
5. Digest 对实体计算摘要并返回 sha-256=:base64: 形式的文本；同一实体多次计算结果一致，实体不同结果必须不同。
6. Sign 要求密钥存在、覆盖列表合法；带实体的请求必须覆盖 content-digest，否则返回 ErrCoverageMissingDigest；摘要头与当前实体不一致时返回 ErrDigestMismatch。
7. Sign 用登记密钥对基串计算消息认证码，签名结果携带密钥标识、覆盖列表和认证码；空实体请求不要求 content-digest。
8. Verify 重算基串并用同一密钥验证认证码；密钥未知返回 ErrKeyUnknown，覆盖项缺失返回 ErrComponentMissing，认证码不一致返回 ErrSignatureMismatch。验签失败不得修改请求、签名或密钥状态。
9. 覆盖了内容摘要的请求在实体被改写后必须失败关闭，摘要头与实体不一致返回 ErrCoverageViolation；未覆盖的组件发生变化不影响验签结论。
10. 同名头字段在重建基串时必须合并全部值；签名只覆盖其中一个值而另一个值被改写时仍须判为无效，不得只取首个值。取值顺序按请求中出现的先后保留，不得排序或去重。
11. 快照保留密钥、配置与计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有密钥与计数保持不变；并发验签只增加各自计数，不影响结论。恢复后的密钥标识与密钥必须立即可用于验签。

硬约束：基串重建只由覆盖列表和请求内容决定，同一输入在任何调用顺序下结果一致（确定性）；实体与内容摘要必须在放行前绑定校验，摘要覆盖缺失或实体改写都失败关闭（幂等/顺序）；覆盖组件数量受上限约束，超限拒绝签名（上限/预算）。

请交回实体改写后的验签结论、同名头字段第二个值被改写时的判定，以及快照恢复后的密钥与计数。

## 运行方式

```bash
go test ./...
```
