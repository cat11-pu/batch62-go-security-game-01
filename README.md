# batch62-go-game-av-05

模块路径：`gsb/batch62-go-game-av-05`
包名：`task`
实现文件：`hdr_metadata_mapper.go`
用例目录：`tests/`

## 题面

同一段 HDR 素材在目标显示器上时而直通、时而整体变暗，片段中间调整目标峰值后半个片段已经换了模式；直通片段在目标峰值下调后没有重新判定；缺少元数据的片段沿用了上一段的直通状态，导致亮度突然抬升；目标峰值刚好等于内容亮度上限时被误判为需要色调映射；切换原因没有记录，回放时无法解释模式变化。范围是 gsb/batch62-go-game-av-05 的 hdr_metadata_mapper.go，包名 task，核心类型 HdrMetadataMapper，负责片段登记、元数据校验、目标能力匹配、直通/映射/降级判定、片段边界切换与快照。

公开接口：NewHdrMetadataMapper(cfg HdrConfig) (*HdrMetadataMapper, error)；Config() HdrConfig；RegisterSegment(segment HdrSegment) error；Segment(index int) (HdrSegment, bool)；PlanSegment(index int) (SegmentPlan, error)；PlanRange(from, to int) ([]SegmentPlan, error)；SetTargetPeak(nits int) error；CurrentMode() DisplayMode；Stats() HdrStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. TargetPeakNits 为正、MinGainPermille 在 1 到 1000 之间，否则构造返回 ErrInvalidRequest。
2. RegisterSegment 要求 Index 从 0 起连续、StartFrame 非负、FrameCount 为正、与上一片段首尾相接，否则返回 ErrSegmentOrder。
3. HasMetadata 为真时 MasteringMinNits 为正、MasteringMaxNits 不小于 MasteringMinNits、ContentMaxNits 为正且不超过 MasteringMaxNits，否则返回 ErrInvalidRequest。
4. 片段按登记顺序规划；PlanSegment 只能规划下一未规划片段，跳号或回退返回 ErrSegmentOrder；重复规划返回首次结果且不改变当前模式或统计。
5. 缺少元数据的片段直接降级为标准动态范围，不沿用上一片段模式，也不参考目标峰值。
6. 目标峰值不低于内容亮度上限时直通，二者相等也按直通处理。
7. 目标峰值低于内容亮度上限时进入色调映射，增益按目标峰值与内容上限之比向下取整到千分比，输出亮度不超过目标峰值。
8. 增益低于 MinGainPermille 时视为超出映射预算，降级为标准动态范围并记录预算原因，不做部分映射。
9. 模式切换只在片段边界生效：已规划片段保持原模式，SetTargetPeak 只影响之后规划的片段，片段内不产生第二种模式。
10. PlanRange 要求区间内片段全部存在且按顺序未规划，任一不满足时整体失败，不产生部分规划、不改变当前模式与统计。
11. 每次切换记录原因：直通、色调映射、缺少元数据、增益预算；同一片段序列与目标能力产生相同的模式序列与原因序列，原因与模式一一对应，不得复用其他片段的原因；CurrentMode 返回最后一个已规划片段的模式，Stats 返回已规划片段数、直通数、色调映射数、降级数与切换数。
12. 快照保留片段、规划、当前模式、目标峰值与统计；恢复后下一片段号与模式继续有效，已规划片段不重新判定；Restore 拒绝空载荷或无法识别载荷，返回 ErrBadSnapshot 且状态不变；Reset 清空片段、规划与统计但保留配置。

硬约束：同一片段序列与目标能力产生相同的模式与原因序列（确定性/顺序）；模式切换只在片段边界整段生效，不出现半段模式（原子性）；色调映射增益受下限预算约束，超出即降级（上限/预算）；片段、规划与当前模式必须随快照往返（快照/恢复）。

请交回直通、映射与降级三种片段的模式序列、仅按片段边界切换的规划清单，以及快照恢复后的当前模式。

## 运行方式

```bash
go test ./...
```
