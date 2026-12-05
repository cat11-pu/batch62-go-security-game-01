# batch62-go-safety-vuln-06

模块路径：`gsb/batch62-go-safety-vuln-06`
包名：`task`
实现文件：`csrf_binding_arbiter.go`
用例目录：`tests/`

## 题面

跨站请求伪造防护模块 gsb/batch62-go-safety-vuln-06 的 csrf_binding_arbiter.go 中，核心类型 CsrfBindingArbiter 负责签发与会话、表单实例和操作绑定的令牌，并在状态变更请求到达时完成绑定比对与一次性核销。已有事故表现为：只检查令牌是否存在的实现接受了另一个会话的令牌；同一令牌并发提交两次却两次成功；敏感操作缺少令牌时凭来源合法就被放行。令牌必须不可跨会话复用、只能核销一次，缺少令牌时的来源回退必须有明确边界。

公开接口：NewCsrfBindingArbiter(cfg CsrfConfig) *CsrfBindingArbiter；Config() CsrfConfig；SetNow(now time.Time)；Issue(binding TokenBinding) (string, error)；Redeem(ctx RequestContext) error；Validate(ctx RequestContext) error；Lookup(token string) (TokenRecord, bool)；RevokeSession(sessionID string) int；ActiveTokens(sessionID string) int；Stats() CsrfStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 签发要求会话、表单实例与操作三者都非空，否则返回 ErrInvalidRequest；签发记录包含绑定字段、签发时刻与核销标记，同一实例连续签发得到不同令牌。
2. 每会话未核销令牌数量受配置上限约束，达到上限返回 ErrTokenBudget 且不创建记录；上限非正表示不限制。
3. 请求方法先去空白并统一大写；GET、HEAD、OPTIONS、TRACE 属于安全方法，无令牌也放行，且不改变任何令牌的核销状态。
4. 状态变更请求携带令牌时先按令牌定位记录；未知令牌返回 ErrTokenUnknown，已核销返回 ErrTokenRedeemed，不返回部分成功。
5. 令牌必须同时匹配会话、表单实例与操作三者，任一不符返回 ErrBindingMismatch；绑定不符时不得核销令牌，令牌仍可在正确请求上使用。
6. 绑定比对与核销必须同步完成，同一令牌被多个请求并发提交时只能有一个成功，其余必须得到 ErrTokenRedeemed，不能出现双成功。
7. 状态变更请求缺少令牌时，只有非敏感操作、同站标记为真且来源在允许列表内才可按来源回退放行；回退不创建、不核销任何令牌。
8. 敏感操作缺少令牌一律返回 ErrTokenRequired，即使来源合法、同站标记为真也不得回退；跨站标记存在时来源回退一律不适用。
9. 来源为空的请求按不允许处理；来源比较忽略大小写；允许列表为空时任何来源回退都不成立。
10. Validate 只做与 Redeem 相同的检查但不核销，安全方法与来源回退规则一致；Redeem 成功后才标记核销并增加统计。
11. RevokeSession 删除该会话全部令牌并返回删除数量，之后这些令牌按未知处理；ActiveTokens 只统计未核销记录；统计至少记录签发、核销、拒绝与回退次数。
12. 快照必须保存配置、签发序号、全部令牌记录与统计；恢复后已核销令牌不得复活，新签发令牌的序号必须从快照继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有记录不变。

硬约束：绑定比对与核销在同一个临界区内完成，并发提交同一令牌只能成功一次（并发/原子）；令牌跨会话、跨表单实例、跨操作均不可用，回退只对非敏感操作开放（绑定/失败关闭）；每会话未核销令牌有上限，超限拒绝签发（上限/预算）；快照往返必须保留核销标记与签发序号（快照/恢复）。

请交回跨会话令牌的拒绝结论、同一令牌并发提交的成功次数，以及敏感操作缺少令牌时的回退结果。

## 运行方式

```bash
go test ./...
```
