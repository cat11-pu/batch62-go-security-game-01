# batch62-go-game-av-06

模块路径：`gsb/batch62-go-game-av-06`
包名：`task`
实现文件：`access_unit_packetizer.go`
用例目录：`tests/`

## 题面

访问单元封装后出现三类互相矛盾的结果：有的单元被切成多片后第一片没有起始标记，有的单元长度正好是块上限的整数倍时末尾多出一个空片，还有的单元因为分片数超过上限被拒绝，但分片序号已经向前走了。下游按标记重组时因此丢帧或拿到空数据。范围是模块 gsb/batch62-go-game-av-06 的文件 access_unit_packetizer.go，包名 task，核心类型 AccessUnitPacketizer，负责访问单元登记、按块上限切片、首末标记、序号分配与整单元提交。接收端按起始标记判断一个单元的起点，按结束标记判断终点；任一标记缺失都会让整段数据错位到相邻单元。分片序号是全局水位，被拒绝的单元不能留下任何痕迹，否则后续单元的首片序号会与发送端记录不一致，重放与丢包统计也会跟着偏移。

公开接口：NewAccessUnitPacketizer(cfg PacketizerConfig) *AccessUnitPacketizer；Config() PacketizerConfig；SubmitUnit(unitID string, timestamp int64, data []byte) ([]Packet, error)；UnitPackets(unitID string) []Packet；PacketAt(index int) (Packet, bool)；NextSequence() int；PacketCount() int；UnitCount() int；CommittedBytes() int；Stats() PacketizerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单元标识不能为空，时间戳必须非负，否则返回 ErrInvalidRequest 且不登记单元。
2. 同一单元标识只能提交一次；再次提交返回 ErrUnitExists，已有分片与序号保持不变。
3. 按 MaxBlockBytes 从数据头部顺序切片，每片长度只由数据长度与该上限决定，分片序号从 1 开始连续分配。
4. 第一片带起始标记，最后一片带结束标记，中间片两个标记都为假；同一单元的全部分片共享提交时的时间戳。
5. 数据长度恰为块上限整数倍时，最后一片为满片并带结束标记，不得补出空片。
6. 块上限大于数据长度时，唯一一片同时带起始与结束标记。
7. 空数据不产生任何分片，但该单元仍被登记并使单元计数加一。
8. 需要的分片数超过 MaxFragmentsPerUnit 时，整单元拒绝并返回 ErrFragmentBudget，不写任何分片、不占用序号、不改变任何计数。
9. 拒绝发生后紧接着提交一个合法单元，其首片序号必须与拒绝前预期的下一个序号一致。
10. PacketAt 越界返回 false；UnitPackets 对未登记单元返回空序列；Stats 返回单元数、分片数、提交字节数与下一个序号。
11. 快照保存序号水位、全部单元与分片；恢复后下一个序号从快照值继续，不得回退或重发已用序号；空载荷或不可识别载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：提交必须是整单元原子的，任何一片失败都不能留下半截分片或空序号（并发/原子）；同一单元并发提交只能有一个成功、其余返回 ErrUnitExists（并发/原子）；分片长度与顺序只由数据长度和块上限决定，重复提交同一长度数据得到完全一致的切片（确定性/顺序）；单单元分片数与块上限都必须按配置执行，超限失败关闭（上限/预算）。

交回一份长度为 10、块上限为 4 的切片对照（片长、起始标记、结束标记、序号），以及一次超限拒绝前后序号水位的差异；只做本地实现，所有接口只用标准库。

## 运行方式

```bash
go test ./...
```
