# batch62-go-safety-auth-13

模块路径：`gsb/batch62-go-safety-auth-13`
包名：`task`
实现文件：`credential_offer_redeemer.go`
用例目录：`tests/`

## 题面

预授权发放码在交易码错误时被直接消费，合法用户无法再换取；持有者密钥证明的挑战值可以被重复提交；同一发放码能签发的凭据数量没有上限；快照里还能读到明文交易码，恢复后已签发的凭据编号又被重新使用。

范围是 gsb/batch62-go-safety-auth-13 的 credential_offer_redeemer.go，包名 task，核心类型 CredentialOfferRedeemer，负责发放码登记、挑战签发、交易码与持有者证明校验、凭据签发与上限控制。

公开接口：NewCredentialOfferRedeemer(cfg OfferConfig) *CredentialOfferRedeemer；Config() OfferConfig；SetNow(now time.Time)；RegisterHolderKey(keyID, secret string) error；RevokeHolderKey(keyID string) error；IssueOffer(input OfferInput) (CredentialOffer, error)；LookupOffer(offerID string) (CredentialOffer, bool)；BeginProof(offerID string) (ProofChallenge, error)；Redeem(offerID, transactionCode string, proof HolderProof) (Issuance, error)；WithdrawOffer(offerID string) error；Stats() OfferStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 持有者密钥标识必须非空、密钥材料至少十六字节，否则返回 ErrInvalidKey；同一标识重登记时原子替换旧密钥；撤销未登记的标识返回 ErrUnknownHolderKey。
2. IssueOffer 要求发放标识、凭据类型、交易码与持有者密钥都非空，密钥必须已登记；重复发放标识返回 ErrOfferExists；MaxPendingOffers 为正时限制待换取发放码数量，超过返回 ErrOfferBudget。
3. MaxIssuesPerOffer 非正按一处理，即每码最多签发凭据数；发放码从待换取开始，签发数达到上限后转为已耗尽，撤回后转为已撤回；LookupOffer 返回状态、已签发数与剩余数。
4. BeginProof 只对待换取的发放码签发挑战值，其他状态分别返回 ErrOfferExhausted 或 ErrOfferWithdrawn；同一发放码已有未用挑战值时返回 ErrChallengeActive；挑战值按单调序生成并记录签发时刻，不用随机源。
5. 证明材料为发放标识、换行、挑战值依次拼接后的字节，用该发放码绑定的持有者密钥做 HMAC-SHA256 后取无填充 URL 安全 base64；密钥标识不符或签名不匹配都返回 ErrBadProof。
6. Redeem 先确认发放码可换取，不存在、已耗尽或已撤回时返回对应错误；再要求未用挑战值，否则返回 ErrChallengeRequired；交易码按不可逆摘要比对，不匹配返回 ErrBadTransactionCode；失败只消耗挑战值并累计失败数，不消耗发放码、不减少剩余数，发放码保持待换取。
7. 交易码与证明通过时签发一个凭据：已签发数加一、剩余数减一，并发给新凭据编号；签发数达到上限时转为已耗尽；连续签发必须各自重新取得挑战值，不能共用。
8. 挑战值在成功或失败后都立即作废，再次提交同一挑战值返回 ErrChallengeMismatch；失败都保留发放码本身，但已作废挑战值不得恢复。
9. 交易码不得以明文写入快照或内存记录；撤回已耗尽发放码返回 ErrOfferExhausted，撤回待换取发放码成功，重复撤回视为成功，撤回未登记的发放码返回 ErrOfferNotFound。
10. 统计返回发放码总数、待换取、已耗尽、已撤回、已签发凭据与失败证明数；已知发放标识的查询返回副本，修改副本不得影响后续校验。
11. 快照保留发放码状态、交易码摘要、剩余签发数、当前挑战值、凭据序号与统计；持有者密钥不进入快照，恢复后必须重新登记；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有内容保持不变。

硬约束：签发计数、挑战作废与编号分配必须在一次加锁内完成，并发换取不得超发（并发/原子）；快照往返后已耗尽与已撤回的发放码不得重新可用，已签发编号不得复用（快照/恢复）；同一挑战值只允许使用一次，撤回与失败都不得改变已签发计数（幂等/顺序）；单码签发数与待换取发放码数受硬性配额约束，超限即失败（上限/预算）。

请说明发放码在成功与失败路径上的已签发数量、挑战值的单次使用结论，以及恢复快照后继续换取的凭据编号。

## 运行方式

```bash
go test ./...
```
