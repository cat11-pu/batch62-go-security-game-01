# batch62-go-safety-sys-12

模块路径：`gsb/batch62-go-safety-sys-12`
包名：`task`
实现文件：`uring_opcode_guard.go`
用例目录：`tests/`

## 题面

异步提交环上线后连续出现越权执行：限制集已经登记，提交仍然带着白名单外的操作码进入执行；文件槽位注册后没有和调用者凭据绑定，另一个身份也能拿同一槽位提交；封印标记只挡住新提交，注册表却还能继续扩容，被拒提交还会生成完成事件，完成数对不上。范围是 gsb/batch62-go-safety-sys-12 的 uring_opcode_guard.go，包名 task，核心类型 UringOpcodeGuard，负责限制集登记与收窄、身份与文件槽位注册、提交裁决、待执行序列、封印与快照恢复。

公开接口：NewUringOpcodeGuard(cfg UringConfig) *UringOpcodeGuard；Config() UringConfig；RegisterRestrictions(opcodes, flags []string) (RestrictionSet, error)；Restrictions() RestrictionSet；RegisterIdentity(credentialID string) error；RevokeIdentity(credentialID string) error；RegisterFile(slot int, label, credentialID string) error；LookupFile(slot int) (FileSlot, bool)；Submit(req OpRequest) (Submission, error)；CompleteNext() (Completion, bool)；Seal() error；Sealed() bool；Stats() UringStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 创建后限制集未登记，提交只校验操作码非空、凭据已登记与槽位归属；首次登记必须以非空操作码列表建立白名单，操作码与标志分别去重并按字典序返回，标志列表可为空表示此后提交不得携带任何标志，空操作码列表返回 ErrInvalidRequest；登记后所有提交都按生效集合校验。
2. 第二次及以后登记只能收窄：新操作码集合与新标志集合都必须是当前集合的子集；出现任何新增项时整次登记拒绝并返回 ErrRestrictionWiden，生效集合不变。
3. 收窄只影响之后到达的提交，已经接受并等待执行的请求不因收窄被清除或改写。
4. 身份标识非空；重复登记同一身份视为成功；身份数量受 MaxIdentities 限制，非正表示不限，超限返回 ErrIdentityBudget 且不改变已有身份。
5. 文件槽位号非负、槽位名与凭据标识非空，凭据必须已登记；槽位号重复返回 ErrSlotExists，槽位数受 MaxRegisteredFiles 限制，超限返回 ErrFileBudget，未登记身份返回 ErrIdentityUnknown。
6. 提交时凭据必须已登记且未被撤销，否则分别返回 ErrIdentityUnknown 或 ErrIdentityRevoked；槽位未注册或为负返回 ErrBadFileDescriptor，槽位归属他人返回 ErrFileOwnership；未注册的文件槽位即使操作码在允许集合内也按无效描述符拒绝。
7. 操作码不在生效集合返回 ErrOpcodeDenied，任一标志不在生效集合返回 ErrFlagDenied；拒绝的提交不分配序号、不进入待执行序列、不产生完成事件，只累加拒绝计数。
8. 接受提交才分配从 1 开始严格递增的序号并进入待执行序列；待执行数量受 MaxPending 限制，非正表示不限，超限返回 ErrPendingBudget。
9. CompleteNext 按接受顺序取出最早一条待执行请求并返回完成事件，空序列返回零值与 false；被拒提交永远不出现在完成事件里，完成计数只随成功取出累加。
10. 身份撤销后不能再提交，其挂起请求按撤销后的凭据重新裁决；撤销未知身份返回 ErrIdentityUnknown，重复撤销返回 ErrIdentityRevoked。
11. Seal 为终态：封印后登记限制集、身份、文件槽位与提交一律返回 ErrSealed，重复 Seal 返回 ErrAlreadySealed；封印前接受的请求仍可继续 CompleteNext，槽位数与身份数不变。
12. Snapshot 与 Restore 保留限制集、身份（含撤销标记）、文件槽位、待执行序列、下一个序号、计数与封印标记，并携带上限配置；Restore 对空载荷、无法识别或自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：提交裁决、序号分配与待执行序列推进必须原子完成，并发提交只能得到互不重复的序号（并发/原子）；限制集只能按交集收窄，封印为不可逆终态（单调/不可逆）；槽位、身份与待执行数量都按上限失败关闭（上限/预算）；限制集、撤销标记、待执行序列与封印状态必须随快照往返（快照/恢复）。

请交回限制集收窄前后的拒绝记录、封印后的注册与提交结论，以及快照恢复后待执行序列的完成顺序。

## 运行方式

```bash
go test ./...
```
