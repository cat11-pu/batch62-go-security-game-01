# batch62-go-safety-auth-08

模块路径：`gsb/batch62-go-safety-auth-08`
包名：`task`
实现文件：`status_bitstring_indexer.go`
用例目录：`tests/`

## 题面

凭据状态查询服务在撤销高峰期出现位图版本错乱：同一凭据被重复撤销后版本号继续增长，两个新凭据拿到同一个位号，已发布分块的旧版本又被写回并覆盖新位图。更麻烦的是，同一分块在不同节点上出现两种位串，下游把旧版本当成新版本使用。下游因此无法判断某份凭据的撤销结论究竟来自哪个版本。需要在模块 `gsb/batch62-go-safety-auth-08` 的文件 `status_bitstring_indexer.go` 中实现包名 `task`、核心类型 `StatusBitstringIndexer` 的位串索引器，负责位索引分配、撤销置位、分块发布、签名视图与版本推进。

公开接口：NewStatusBitstringIndexer(cfg BitstringConfig) *StatusBitstringIndexer；Config() BitstringConfig；SetSigningKey(key []byte) error；Allocate(credential string) (IndexRecord, error)；Revoke(credential string) error；IsRevoked(credential string) (bool, error)；Lookup(credential string) (IndexRecord, bool)；Publish(chunk int) (BitstringView, error)；View(chunk int) (BitstringView, error)；VerifyView(view BitstringView) error；Stats() BitstringStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 凭据标识必须非空，否则 Allocate 返回 ErrInvalidRequest；ChunkBits 必须为正，否则分配与发布返回 ErrInvalidConfig；同一凭据重复分配返回首次分配的位号与分块，不新增记录。
2. 分块位数由 ChunkBits 决定，位号在分块内从零开始顺序分配；当前分块用满后必须开启下一分块，不得复用已用位号。
3. 位串按最高位在前的顺序存放：位号零对应首字节的最高位，未使用的尾部位必须保持为零。
4. Revoke 只把对应位置一，不移动、不重排已有位号；未知凭据返回 ErrUnknownCredential；已撤销凭据再次撤销不得改变位图，也不得推进任何版本。
5. IsRevoked 对未知凭据返回 ErrUnknownCredential；Lookup 返回记录副本，不暴露内部存储。
6. Publish 必须在已设置签名密钥后调用，未设置返回 ErrKeysNotSet；SetSigningKey 收到空密钥返回 ErrInvalidRequest；分块不存在返回 ErrChunkNotFound；每次发布让全局版本单调加一，并为该分块生成签名视图，撤销本身不推进全局版本。
7. View 只返回该分块最近一次发布的视图；从未发布返回 ErrNotPublished；返回的位串与签名必须是副本。
8. VerifyView 重新计算签名并比较，签名不匹配或位串被改动返回 ErrBadSignature；分块号、版本或位串长度不适法返回 ErrInvalidView。
9. Stats 返回分块数、已分配数、已撤销数与当前全局版本；Reset 清空分块、记录与版本，但保留配置与签名密钥。
10. 快照必须保留配置、全部分块位图、分配记录、撤销标记、每块已发布版本与签名以及全局版本；恢复后视图签名仍可校验，下一次发布必须从恢复的版本继续递增。
11. 旧版本快照不得回写：若快照中的版本低于当前全局版本，Restore 返回 ErrStaleVersion 且现有状态不变。
12. 空载荷或无法识别的载荷返回 ErrBadSnapshot；并发分配与并发撤销不得产生重复位号或丢失置位，统计必须精确。

硬约束：分配、撤销与版本推进必须在同一临界区内完成（原子）；版本只增不减，旧快照不能覆盖新状态（快照/恢复）；每块位数、位号上界与位图长度都有硬上限（上限/预算）；同一凭据的位号与同一分块视图的内容必须确定（确定性）。

请交回重复撤销前后的版本与位图结论、跨分块分配的位号列表，以及旧快照恢复被拒时的错误。

## 运行方式

```bash
go test ./...
```
