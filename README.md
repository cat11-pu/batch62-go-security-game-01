# batch62-go-safety-sys-03

模块路径：`gsb/batch62-go-safety-sys-03`
包名：`task`
实现文件：`fsverity_root_guard.go`
用例目录：`tests/`

## 题面

一组只读镜像在校验后仍返回了被改写的块：中间块被替换后读取照样成功，用不受信任的密钥签名的根也能启用，启用之后追加写入还把根改掉了。需要在模块 `gsb/batch62-go-safety-sys-03` 的文件 `fsverity_root_guard.go` 中实现包名 `task`、核心类型 `FsVerityRootGuard` 的文件完整性防护，负责一次性固化描述符、按块校验到根、失败隔离与只读约束。

公开接口：NewFsVerityRootGuard(cfg GuardConfig, store BlobStore) *FsVerityRootGuard；Config() GuardConfig；AddTrustedKey(keyID string) error；RemoveTrustedKey(keyID string) error；Enable(fileID, signerKeyID string, blockSize int, salt []byte) (IntegrityDescriptor, error)；Descriptor(fileID string) (IntegrityDescriptor, bool)；ReadFile(fileID string, offset, length int) ([]byte, error)；AppendFile(fileID string, data []byte) error；FileStatus(fileID string) (FileStatus, bool)；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 只有信任集合中的密钥可以签署完整性根；未登记的签署者启用被拒，描述符不落库，已有状态不变；信任集合为空时任何启用都被拒绝。
2. 重复登记同一密钥返回密钥已存在；移除不存在的密钥返回密钥未知；密钥标识为空返回密钥未知；信任集合随快照往返。
3. 启用一次性固化文件大小、块大小、盐、根摘要、签署者与签名，摘要算法固定为 sha256，块大小必须是 2 的幂且不超过配置上限，块数按文件大小与块大小向上取整。
4. 启用不可逆：同一文件第二次启用返回已启用错误，原描述符的根、盐与块大小保持不变。
5. 读取按覆盖范围逐块校验到根，全部通过才返回字节；返回内容必须与底层存储一致，跨块区间按原偏移切出，块边界按文件大小切分，最后一块允许不足一块。
6. 任一块校验失败即把该文件置为隔离，返回完整性错误且不返回任何字节；隔离状态在后续读取中保持，即使底层内容被改回。
7. 未启用的文件读取返回未启用；未知文件返回文件不存在；偏移或长度越界返回区间错误。
8. 空文件与单块文件的根必须区分，空文件使用约定的空摘要，单块文件使用该块摘要，两者不得得到同一个根。
9. 盐长度超过上限时拒绝启用而不是截断；块大小非法与文件超过大小上限同样拒绝，且不留下描述符。
10. 启用后的追加写入返回只读错误且不改变根；启用前追加的内容计入文件大小并参与根计算。
11. 快照必须保留描述符、信任集合与隔离状态，恢复后读取与隔离判定保持一致，恢复后的描述符不得重新计算根，仍以快照中的根为准；损坏的载荷返回快照错误且现有状态不变。

硬约束：根与签名登记必须同一步生效，失败保留未启用状态（原子/失败关闭）；启用只允许一次，参数确定后不得更换（不可逆）；任一块失败使该文件整体不可读，不返回旧内容（隔离/完整）；同一文件在任一时刻只能处于未启用、已启用或已隔离之一，不得同时出现两种状态；读取、启用与快照必须互斥（并发）。

请交回中间块被替换时的读取结论、隔离前后的文件状态，以及一次描述符的快照往返结果。

## 运行方式

```bash
go test ./...
```
