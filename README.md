# batch62-go-safety-auth-06

模块路径：`gsb/batch62-go-safety-auth-06`
包名：`task`
实现文件：`pac_buffer_verifier.go`
用例目录：`tests/`

## 题面

跨域认证服务在接收服务凭据时，多次出现签名校验通过但身份字段被错误采纳的情况：有的凭据携带超出预算的缓冲区仍被映射出组列表，有的凭据缺少日志信息缓冲区却被当作合法身份，还有的凭据把未识别的缓冲区内容混入组集合。这些问题导致同一主体在不同服务上得到不同的身份视图。需要在模块 `gsb/batch62-go-safety-auth-06` 的文件 `pac_buffer_verifier.go` 中实现包名 `task`、核心类型 `PacBufferVerifier` 的缓冲区校验器，负责凭据签名校验、缓冲区预算裁决与身份字段映射。

公开接口：NewPacBufferVerifier(cfg PacConfig) *PacBufferVerifier；Config() PacConfig；SetKeys(kdcKey, serviceKey []byte) error；SignPAC(ticket PacTicket) (PacSignatures, error)；Verify(ticket PacTicket, sig PacSignatures) (PacIdentity, error)；ValidateBuffers(buffers []PacBuffer) error；MapIdentity(ticket PacTicket) (PacIdentity, error)；Stats() PacStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 主体与服务标识必须非空，缓冲区序号不得为负，缓冲区种类不得为空，否则返回 ErrInvalidRequest；SetKeys 收到空密钥返回 ErrInvalidRequest；未设置任一密钥时签名与校验都返回 ErrKeysNotSet。
2. 缓冲区数量不得超过 MaxBuffers，单个缓冲区长度不得超过 MaxBufferBytes，总长度不得超过 MaxTotalBytes；结构与预算检查先于签名校验，超限返回 ErrBufferBudget，且不产生任何身份结果。
3. logon-info 与 upn 缓冲区各至多一个，重复返回 ErrDuplicateBuffer；group 缓冲区可以多个，但序号必须互不相同，序号重复同样返回 ErrDuplicateBuffer。
4. 缓冲区提交顺序不影响结果：签名覆盖按序号排序后的缓冲区集合，身份映射也按序号升序处理。
5. KDC 签名与服务签名必须同时校验通过；任一缺失或任一不匹配返回 ErrSignature，不能因为一个签名有效就放行。
6. 映射身份时必须存在 logon-info 缓冲区，缺失返回 ErrMissingLogonInfo；upn 缓冲区存在时其本地部分必须与主体一致，不一致返回 ErrIdentityMismatch，不存在时身份中的 UPN 取主体本身。
7. group 缓冲区按序号升序收集组名，空组名忽略，重复组名只保留首次出现；返回的身份组列表必须稳定且可比较。
8. 未识别的缓冲区种类不参与身份映射，但仍占用缓冲区数量与长度预算；双签名合法时不能因此拒绝整份凭据，也不能把其内容当作身份字段。
9. 签名有效但缓冲区越界、重复或缺失必需缓冲区时一律拒绝，已接受计数不得增加。
10. Stats 统计接受数、拒绝数以及签名、预算、映射三类拒绝数；Reset 只清空计数，不改变配置与已设置密钥。
11. 快照必须保留配置与全部计数，恢复后继续沿用恢复前已设置的密钥；空载荷或无法识别的载荷返回 ErrBadSnapshot，现有配置与计数保持不变。
12. 同一凭据被多个协程并发校验时，每个协程都必须得到一致的身份结果或一致的拒绝原因，计数必须精确累加。

硬约束：签名校验与预算裁决必须在同一临界区内完成，拒绝路径不得留下部分身份结果（原子）；缓冲区集合的签名与映射都与提交顺序无关，同一输入必须得到同一身份视图（确定性）；缓冲区数量与字节预算按上限失败关闭，未知种类也计入预算（上限/预算）；配置与计数必须随快照往返，恢复后密钥继续生效（快照/恢复）。

请交回双签名都通过但缓冲区超预算时的拒绝结论、缓冲区乱序时的身份组列表，以及并发校验后的接受与拒绝计数。

## 运行方式

```bash
go test ./...
```
