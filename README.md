# batch62-go-safety-auth-09

模块路径：`gsb/batch62-go-safety-auth-09`
包名：`task`
实现文件：`idtoken_decrypt_arbiter.go`
用例目录：`tests/`

## 题面

身份令牌解密入口在新旧密钥并存期间出现三类拒绝错误：已经退役的 kid 仍能解开令牌；alg 或 enc 不在白名单的密文被送到解密流程；两层嵌套令牌被递归解开并返回最内层声明。更严重的是，内容类型缺失的载荷仍被当作嵌套令牌继续解析。下游会话因此拿到了本应被拒绝的声明，必须按失败关闭处理。需要在模块 `gsb/batch62-go-safety-auth-09` 的文件 `idtoken_decrypt_arbiter.go` 中实现包名 `task`、核心类型 `IdTokenDecryptArbiter` 的解密裁决器，负责头部策略、密钥选择、分层解密、声明校验与统计。

公开接口：NewIdTokenDecryptArbiter(policy DecryptPolicy) *IdTokenDecryptArbiter；Policy() DecryptPolicy；SetNow(now int64)；RegisterKey(kid, alg, enc string, secret []byte, status string) error；RetireKey(kid string) error；KeyInfo(kid string) (KeyInfo, bool)；Seal(claims TokenClaims, kid string) (TokenEnvelope, error)；SealNested(inner TokenEnvelope, kid string) (TokenEnvelope, error)；Decrypt(env TokenEnvelope) (DecryptedToken, error)；ValidateClaims(claims TokenClaims) error；Stats() DecryptStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 策略白名单决定 alg、enc 与内容类型是否可接受；头部字段为空、密文为空或长度超过 MaxTokenBytes 返回 ErrInvalidToken。
2. alg 或 enc 不在允许集合返回 ErrPolicy；内容类型不在允许集合返回 ErrContentType；这些拒绝都不得进入密钥解密。
3. 密钥按 kid 查找；未知 kid 返回 ErrUnknownKey；已退役密钥返回 ErrRetiredKey；密钥登记的 alg 或 enc 与头部不一致返回 ErrKeyMismatch；RegisterKey 要求 kid、alg、enc 非空，密钥长度为 16、24 或 32 字节，状态只能是 active、retiring 或 retired，参数不合法返回 ErrInvalidRequest，重复 kid 返回 ErrKeyExists。
4. 处于并存期的密钥仍可解密：主动密钥与即将退役的密钥都参与选择，退役动作之后一律拒绝。
5. 解密使用标准库对称认证加密；认证失败、随机数长度错误或密文被改动返回 ErrDecrypt，不得返回部分声明或空声明。
6. 内容类型为普通声明时解密后解析声明；主体为空、受众与 ExpectedAudience 不一致、签发方为空返回 ErrClaims。
7. 声明过期按 SetNow 设定的逻辑时刻判断，过期返回 ErrExpired；未调用 SetNow 时以零时刻为准。
8. 内容类型为嵌套令牌时只允许一层嵌套；MaxNesting 小于一或外层已处于嵌套层返回 ErrNestedLimit，且不得继续解密内层。
9. 嵌套载荷无法解析为令牌返回 ErrInvalidToken；嵌套内层解密失败时向外返回 ErrDecrypt，不得把外层声明当作结果。
10. 成功结果必须携带声明、实际使用的 kid 与解密层数；普通令牌层数为一，一层嵌套为二，层数必须与内容类型一致。
11. Stats 统计接受数、拒绝数以及策略、密钥、嵌套、声明、解密五类拒绝数；Reset 清空密钥与统计，但保留策略与逻辑时刻。
12. 快照必须保留策略、密钥材料与状态、统计以及封装序号；恢复后已退役密钥仍为退役，快照前封装的令牌仍可解密；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：策略检查、密钥状态检查与统计更新必须原子完成，同一令牌并发解密不得出现一次接受一次拒绝（原子）；嵌套层数与令牌长度都有硬上限，超限失败关闭（上限/预算）；密钥的新旧代际只按登记状态裁决，退役后不得复活（幂等/顺序）；相同策略、密钥与封装序号下封装结果确定，不使用墙钟或外部熵源（确定性）。

请交回退役 kid 的解密结论、两层嵌套的拒绝位置，以及内容类型缺失时的拒绝原因。

## 运行方式

```bash
go test ./...
```
