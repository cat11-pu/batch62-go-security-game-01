# batch62-go-game-av-03

模块路径：`gsb/batch62-go-game-av-03`
包名：`task`
实现文件：`audio_object_metadata_binder.go`
用例目录：`tests/`

## 题面

把对象音频接入声床后，同一对象重复提交会占用多个绑定位置，释放后再提交得到两个不同序号；同一对象更新后序号发生跳动，快照恢复后下一序号回到旧值；同一优先级的对象在不同到达顺序下绑定顺序不同，声像定位随之漂移；超出位置范围的对象被直接拒绝而不是钳制到边界；设备切换后声床通道上的对象顺序与释放标记无法还原。范围是 gsb/batch62-go-game-av-03 的 audio_object_metadata_binder.go，包名 task，核心类型 AudioObjectMetadataBinder，负责对象元数据登记、位置钳制、声道绑定、同优先级定序、释放与快照。

公开接口：NewAudioObjectMetadataBinder(cfg BedConfig) (*AudioObjectMetadataBinder, error)；Config() BedConfig；Bind(meta ObjectMetadata) (Binding, error)；Update(meta ObjectMetadata) (Binding, error)；Release(objectID string) error；Binding(objectID string) (Binding, bool)；Channel(channel int) ([]Binding, error)；Bindings() []Binding；Stats() BinderStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. Channels 为正、MaxObjects 非正表示不限、MinPosition 小于 MaxPosition，否则构造返回 ErrInvalidRequest。
2. Bind 要求 ObjectID 非空、Gain 在 0 到 1000 之间，否则返回 ErrInvalidRequest；Priority 可为任意整数。
3. 位置超出范围时 X 与 Y 分别钳制到最近边界，绑定保存钳制后的值并计入钳制次数；钳制不导致拒绝。
4. 声道按钳制后的 X 线性分段：先算（X 减最小位置）乘声道数除以位置跨度取整，再限制在声道下标范围内；Y 只参与钳制与记录。
5. 同一 ObjectID 重复 Bind 幂等：返回首次绑定与首次序号，不改变位置、优先级或增益；修改元数据必须走 Update。
6. Update 只作用于已绑定对象，未绑定返回 ErrObjectUnknown；更新后重新计算声道并保留原序号，Gain 非法返回 ErrInvalidRequest 且原绑定不变。
7. Release 移除绑定并记入已释放集合；从未绑定返回 ErrObjectUnknown，重复释放返回 ErrObjectReleased；已释放对象再次 Bind 视为新绑定并分配新序号。
8. 同一通道上的绑定按 Priority 降序排列，Priority 相同时按 ObjectID 升序，再按序号升序；排列与到达顺序无关。
9. Bindings 按声道升序、声道内按上述规则返回全部绑定；Channel 校验声道下标，越界返回 ErrChannelUnknown；Binding 查询单个对象。
10. 绑定对象总数受 MaxObjects 限制，达到上限时新对象返回 ErrBindingBudget 且不产生绑定；非正上限表示不限。
11. 并发 Bind 同一 ObjectID 只能创建一个绑定，所有调用返回同一序号；并发 Update 与 Release 后统计与绑定集合保持一致；拒绝计数只在失败时增加。
12. 快照保留配置、绑定及其序号与钳制后位置、已释放集合、序号计数器与统计；恢复后顺序、释放标记与下一序号继续有效；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且状态不变；Stats 返回当前绑定数、当前已释放对象数、钳制次数与拒绝次数。

硬约束：同一对象并发绑定只能创建一个绑定且返回同一序号（顺序/原子）；重复绑定与重复释放必须返回确定结果（幂等/顺序）；绑定总数按上限失败关闭（上限/预算）；绑定、序号、已释放标记与统计必须随快照往返（快照/恢复）。

请交回重复提交与释放再提交的序号对照、同通道不同优先级的排列结果，以及快照恢复后的声道归属与下一位可用序号。

## 运行方式

```bash
go test ./...
```
