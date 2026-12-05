# batch62-go-safety-auth-04

模块路径：`gsb/batch62-go-safety-auth-04`
包名：`task`
实现文件：`session_cookie_assembler.go`
用例目录：`tests/`

## 题面

超出单个 Cookie 上限的会话凭据被拆成多片后，缺片时系统仍用已收到的分片拼出半截状态并建立会话；重复序号没有让整组作废；旧实现只发送声明总数的一部分也被当作完整；调用端重发时，旧分片与新分片混在一起也能被接受。范围是 gsb/batch62-go-safety-auth-04 的 session_cookie_assembler.go，包名 task，核心类型 SessionCookieAssembler，负责分片封装、完整性校验、按序拼装、存活期与快照。

公开接口：NewSessionCookieAssembler(cfg CookieConfig) *SessionCookieAssembler；Config() CookieConfig；SetNow(now time.Time)；Seal(sessionID string, payload []byte) ([]CookieFragment, error)；AddCookie(sessionID string, index, total int, payload, mac []byte) error；Assemble(sessionID string) (SessionState, error)；Lookup(sessionID string) (SessionState, bool)；Drop(sessionID string) error；Stats() CookieStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 密钥必须非空；Seal 要求会话标识与负载非空，否则返回 ErrInvalidRequest；按 MaxFragmentBytes 切片，片数超过 MaxFragments 返回 ErrFragmentBudget 且不产生任何分片。
2. 每片的完整性标记覆盖会话标识、序号、总片数与负载；分片与会话标识绑定，来自两个不同会话但各自完整性合法的分片不得混拼成同一会话。
3. AddCookie 先检查序号与总片数范围，再校验完整性；会话标识为空返回 ErrInvalidRequest；序号不在 0 到总片数减一之间或总片数非正返回 ErrFragmentIndex，完整性标记按会话逐片计算，不使用全局共享状态。
4. 完整性标记不匹配返回 ErrFragmentIntegrity，且该片不写入；同一会话首次写入时确定总片数。
5. 后续分片总片数不同返回 ErrTotalMismatch，并丢弃该会话已收分片；同一序号重复写入返回 ErrFragmentDuplicate，同样丢弃整组。
6. 分片可以乱序到达，但 Assemble 要求 0 到总片数减一的每一片恰好一片；缺片或序号不连续返回 ErrFragmentsMissing，不返回半截负载，也不建立会话。
7. 全部到齐后 Assemble 按序号拼接负载，返回会话状态并标记生效；重复 Assemble 返回同一状态，负载与创建时刻不变，拼接结果只由分片序号决定，与到达顺序无关。
8. 会话从首个分片写入时刻开始计算存活期；超过 AssemblyTTL 后 Assemble 返回 ErrAssemblyExpired，丢弃分片并计入过期。
9. Drop 丢弃未生效会话的分片；未知会话返回 ErrSessionUnknown；已生效会话不可丢弃，返回 ErrSessionActive；丢弃后同一会话可重新封装。
10. 并发写入同一会话的不同分片、并发 Assemble 同一会话时，只能得到一个生效会话；会话数、未完成数、分片数与拒绝数保持一致，分片数只计算未完成会话的分片。
11. 快照保留未完成分片、生效会话、创建时刻与统计；恢复后未完成会话可继续拼装，已生效会话不得回到未完成。
12. Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且现有内容不变；Lookup 只返回已生效会话，已生效会话不参与过期判定。

硬约束：同一会话的并发写入与并发拼装只能产生一个生效会话（并发/原子）；分片数量按 MaxFragments 失败关闭，超过预算不产生任何分片（上限/预算）；未完成分片、生效会话与创建时刻必须随快照往返（快照/恢复）；同一序号只能写入一次，整组作废后不得残留半截负载（幂等/顺序）。

请交回缺片与重号时的整组作废计数、并发拼装后的生效会话，以及快照恢复后的拼装结论。

## 运行方式

```bash
go test ./...
```
