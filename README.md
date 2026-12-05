# batch62-go-safety-vuln-02

模块路径：`gsb/batch62-go-safety-vuln-02`
包名：`task`
实现文件：`aead_nonce_ledger.go`
用例目录：`tests/`

## 题面

对称加密上线后出现随机数重用事故：同一个密钥下两次加密用了相同随机数，密文可被异或还原；密钥达到使用上限后仍继续签发密文，代际计数不前进；登记集合在时间窗后被裁剪，窗口外的旧随机数重新可用，重用防护形同虚设。范围是 gsb/batch62-go-safety-vuln-02 的 aead_nonce_ledger.go，包名 task，核心类型 AeadNonceLedger，负责密钥代际激活与轮换、随机数查重与登记、每代加密上限、代币签发与解密、统计与快照恢复。

公开接口：NewAeadNonceLedger(cfg NonceConfig) *AeadNonceLedger；Config() NonceConfig；ActivateKey(keyID string, cap int) error；RotateKey(keyID string) (int, error)；KeyInfo(keyID string) (KeyInfo, bool)；Keys() []KeyInfo；Encrypt(keyID string, generation int, nonce string, plaintext []byte) (SealResult, error)；Decrypt(keyID, nonce, token string) ([]byte, error)；Stats() NonceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. ActivateKey 要求密钥标识非空、上限为正，重复激活返回 ErrKeyExists；激活后进入第 1 代，加密次数与已登记随机数都为零，KeyInfo 的 State 在未达上限时为 active、达到上限后为 exhausted。
2. RotateKey 对未知密钥返回 ErrKeyUnknown，成功时代际加一并返回新代际，新代际沿用同一上限、加密次数与随机数集合清零；代际只向前推进，旧代际立即变为只能解密。
3. Encrypt 对未知密钥返回 ErrKeyUnknown；传入代际必须等于当前代际，否则返回 ErrKeyRetired；随机数长度必须等于 NonceSize，NonceSize 非正时只要求非空，长度不符返回 ErrInvalidNonce。
4. 当前代际加密次数达到上限后继续加密返回 ErrKeyExhausted，代际与计数都不变化；被拒的加密不登记随机数、不消耗额度、不签发代币。
5. 同一密钥的同一代际下重复随机数返回 ErrNonceReused；查重与登记必须原子完成，并发提交同一随机数只允许一个通过；同一随机数在不同密钥或不同代际下互不冲突。
6. 每代已登记随机数受 MaxNoncesPerKey 限制，非正表示不限；达到上限后新的唯一随机数返回 ErrNonceBudget，已有登记不变；登记集合不按时间窗裁剪，任何曾经用过的随机数在本代际内不得重新可用。
7. 接受加密时登记随机数、累加当前代际加密次数并返回非空 token；token 绑定密钥、代际、随机数与正文，不同随机数或不同代际签发的 token 不能互换。
8. Decrypt 要求密钥存在，token 必须与传入密钥和随机数匹配；密钥未知返回 ErrKeyUnknown，随机数不符、token 被改动或跨密钥使用返回 ErrTokenInvalid。
9. 所有已存在代际都可以解密，包括达到加密上限的代际和已被轮换的旧代际；解密不登记随机数，也不改变加密次数或当前代际状态。
10. Keys 按密钥标识字典序返回每个密钥的当前代际信息；Stats 报告密钥数、累计代际数、成功加密数、成功解密数与已登记随机数总数，被拒操作不改变任何计数。
11. 密钥轮换后旧代币仍可在原密钥与原随机数下解出原文，新代际签发的代币使用新代际编号，旧代际不能用于新的加密。
12. Snapshot 与 Restore 保留密钥、全部代际、各代已登记随机数、上限、加密次数与累计计数，并携带 NonceSize 与 MaxNoncesPerKey；Restore 对空载荷、无法识别或自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：随机数查重与登记必须在同一步完成，并发同一随机数只允许一个通过（原子/并发）；代际只向前推进，旧代际只能解密（单调）；每代加密次数与登记集合大小都按上限失败关闭，超限拒绝加密（上限/预算）；密钥、代际、随机数集合与计数必须随快照往返（快照/恢复）。

请交回重复随机数与额度耗尽的拒绝记录、轮换前后旧代币的解密结论，以及快照恢复后随机数登记集合的裁决。

## 运行方式

```bash
go test ./...
```
