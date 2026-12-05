# batch62-go-safety-auth-16

模块路径：`gsb/batch62-go-safety-auth-16`
包名：`task`
实现文件：`large_blob_sequence_guard.go`
用例目录：`tests/`

## 题面

认证器在扩展写入时把同一个 largeBlob 序列写重，随后又出现序号倒退和跳号，导致读取方把旧数据当成最新数据；某台设备换机后仍能向尚未迁移的凭据追加内容，同一凭据先后被两台设备登记时，后登记的覆盖了先登记，旧设备继续写入也成功。需要在模块 gsb/batch62-go-safety-auth-16 的文件 large_blob_sequence_guard.go 中实现包名 task、核心类型 LargeBlobSequenceGuard 的写入序列守卫，负责凭据与设备绑定、按序追加、重复与乱序裁决、压缩封存以及快照恢复。

公开接口：NewLargeBlobSequenceGuard(cfg BlobConfig) *LargeBlobSequenceGuard；Config() BlobConfig；RegisterCredential(credentialID, deviceID string) error；WriteBlob(credentialID, deviceID string, sequence uint64, payload []byte) (WriteVerdict, error)；Compact(credentialID, deviceID string, throughSequence uint64) (BlobRecord, error)；Record(credentialID string) (BlobRecord, bool)；DeviceOf(credentialID string) (string, bool)；Replay(credentialID, deviceID string, fromSequence uint64) ([]BlobEntry, error)；Stats() BlobStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 凭据标识与设备标识都必须非空；同一凭据重复登记同一设备视为成功，登记到另一台设备返回 ErrDeviceMismatch。
2. 未登记凭据的写入返回 ErrCredentialUnknown，设备不符返回 ErrDeviceMismatch；被拒绝的写入不得改变序号、字节数与已存内容，设备绑定也必须失败关闭。
3. 首个写入的序号必须为 1；序号为 0 返回 ErrInvalidRequest，首次就跳号返回 ErrSequenceGap。
4. 正常写入只接受当前序号加一；成功后记录进入已写入状态，返回接受结论，并累计接受次数；返回值中的序号、状态与字节数必须与提交后的记录一致。
5. 低于当前序号的写入返回 ErrSequenceStale；高于当前序号加一的写入返回 ErrSequenceGap；两者都不得推进序号。
6. 与当前序号相同且内容完全一致的重复写入按幂等处理：返回重复结论、不报错、不改变序号、字节数和统计；如果同序号但内容不同，返回 ErrSequenceConflict。
7. 每凭据保留的字节数受 MaxBlobBytes 约束，超预算的写入返回 ErrBlobBudget 且不推进序号；非正预算表示不限制。
8. Replay 按序号升序返回大于起始序号的已存内容；设备不符或凭据未知分别返回 ErrDeviceMismatch 与 ErrCredentialUnknown；起始序号大于当前序号时返回空结果而不是错误。
9. Compact 要求压缩序号非零且不超过当前序号，压缩后记录进入已压缩状态并清空对应内容；压缩后重放返回 ErrCompacted，再次压缩或继续写入也返回 ErrCompacted。
10. 已压缩记录的序号与压缩点必须保留在记录中，Record 返回的状态、序号、已存字节数和压缩点必须与压缩前一致。
11. 快照必须保留设备绑定、序号、全部未压缩内容、压缩点、状态以及接受和拒绝计数；恢复后继续写入的序号必须从原序号递增，不能回到 1 或重复接受旧序号。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变，设备绑定与写入计数也不得变化；Config 返回构造时的字节预算。

硬约束：同一凭据的并发写入必须原子裁决，同一序号只能有一个写入推进序列（顺序/原子）；序号与压缩点只能递增，重复与乱序写入不得回退状态（确定性/幂等）；设备绑定、内容、压缩点和计数必须随快照往返（快照/恢复）。

验收：交回同一凭据在不同设备上的写入结论、重复与跳号写入前后的序号对比，以及压缩前后 Record 与 Replay 的差异。

## 运行方式

```bash
go test ./...
```
