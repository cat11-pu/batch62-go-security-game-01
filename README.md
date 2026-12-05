# batch62-go-safety-sys-10

模块路径：`gsb/batch62-go-safety-sys-10`
包名：`task`
实现文件：`hibernate_image_gate.go`
用例目录：`tests/`

## 题面

休眠恢复流程中，镜像尾部被追加字节后仍然进入恢复，构建标识相同但内核命令行变化的镜像也通过校验；同一设备连续提交两个镜像时后一个覆盖前一个，失败恢复后同一镜像还能再次尝试。范围是 gsb/batch62-go-safety-sys-10 的 hibernate_image_gate.go，包名 task，核心类型 HibernateImageGate，负责信任密钥代际、镜像提交、签名与摘要校验、设备绑定、失败关闭与墓碑。

公开接口：NewHibernateImageGate(cfg HibernateConfig) *HibernateImageGate；Config() HibernateConfig；RegisterKey(key TrustKey) error；KeyGeneration() int；Submit(header ImageHeader) (PendingImage, error)；Lookup(imageID string) (PendingImage, bool)；Restore(imageID string, payload []byte, device DeviceInfo) (RestoreDecision, error)；Tombstone(imageID string) (TombstoneRecord, bool)；Stats() GateStats；Snapshot() ([]byte, error)；RestoreState(data []byte) error。

行为与边界：
1. 信任密钥按代际登记，首次代际必须为 1，之后每次只能登记当前代际加一；跳号、重号与空材料都拒绝，旧代际密钥只读保留。
2. 镜像标识、构建标识、内核命令行、设备标识、内存摘要与签名都不得为空，长度为非负，否则返回参数错误；没有登记密钥时提交返回密钥缺失。
3. 镜像长度受上限约束，超限返回镜像过大；同一镜像标识或同一设备已有待恢复镜像时返回占用，不替换既有记录。
4. 提交只登记待恢复记录；恢复时才用当前密钥代际校验签名、长度与摘要，任一不符即整镜像丢弃，不进入部分恢复。
5. 签名材料由镜像标识、构建标识、内核命令行、设备标识、十进制长度与内存摘要按此顺序以换行连接，使用当前代际密钥做 HMAC-SHA-256，签名不等返回签名不符。
6. 恢复设备的设备标识、构建标识与内核命令行必须与镜像头逐字一致；任一不一致按不匹配丢弃，不尝试降级匹配。
7. 可移动介质上的设备标识即使与镜像头一致也不得恢复；恢复设备必须是固定介质。
8. 载荷长度必须等于头部记录长度，载荷摘要必须等于头部内存摘要；追加、截断或替换任一字节都使镜像作废。
9. 丢弃的镜像进入不可恢复墓碑，记录镜像标识、设备标识、密钥代际与丢弃原因；墓碑不允许再次提交或再次恢复。
10. 同一设备只保留一个待恢复镜像，恢复成功或丢弃后该设备才可提交新镜像；新镜像使用新的待恢复序号。
11. 密钥换代后，旧代际密钥签名的待恢复镜像按签名不符丢弃；换代不修改已存在的墓碑与成功计数。
12. 快照保留密钥材料与代际、待恢复镜像、墓碑与计数；恢复后待恢复镜像仍可按原密钥代际验证，墓碑与计数不变；恢复拒绝空载荷或无法识别的载荷并保持现有状态。

硬约束：提交、恢复与密钥换代在同一临界区完成，同一镜像只能产生一个恢复结论（并发/原子）；任一校验失败必须失败关闭并进入墓碑，不得部分恢复（失败关闭/幂等）；同一设备只保留一个待恢复镜像，重复提交拒绝（唯一/上限）；密钥代际、待恢复镜像、墓碑与计数必须随快照往返（快照/恢复）。

请交回尾部篡改与旧代际密钥的丢弃结论、设备绑定不一致的分类，以及快照恢复后的墓碑与计数。

## 运行方式

```bash
go test ./...
```
