# batch62-go-safety-vuln-03

模块路径：`gsb/batch62-go-safety-vuln-03`
包名：`task`
实现文件：`deser_graph_arbiter.go`
用例目录：`tests/`

## 题面

对象反序列化上线后出现三类问题：类型白名单只检查了入口对象的顶层类型，入口字段指向的危险类型没有被拦截；引用编号指向尚未定义的对象时解析器先补空再继续构造，留下半棵对象图；对象数超过上限后按上限截断，尾部对象没有参与检查。范围是 gsb/batch62-go-safety-vuln-03 的 deser_graph_arbiter.go，包名 task，核心类型 DeserGraphArbiter，负责类型描述符准入、引用完整性校验、入口定位、字段可达性检查与快照恢复。

公开接口：NewDeserGraphArbiter(cfg DeserConfig) *DeserGraphArbiter；Config() DeserConfig；AllowedTypes() []string；DangerousTypes() []string；LookupType(name string) (allowed bool, dangerous bool)；CheckReferences(stream DeserStream) (int, error)；Reachable(stream DeserStream) ([]int, error)；Adjudicate(stream DeserStream) (DeserVerdict, error)；Stats() DeserStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. AllowedTypes 与 DangerousTypes 分别去重并按字典序返回；LookupType 同时报告是否在白名单、是否属于危险类型；危险类型可以被列入白名单，但入口可达时仍然拒绝。
2. CheckReferences 先按对象声明顺序建立类型描述符表；同名类型描述符重复出现时只采用首次定义，后续同名描述符按已有类型引用处理，不覆盖字段表。
3. 对象标识必须为正且在流内唯一，重复标识返回 ErrDuplicateObject；对象类型必须已在描述符表中定义，否则返回 ErrUnknownType，未列入白名单返回 ErrTypeNotAllowed。
4. 字段边只能指向声明位置更早的对象，指向未定义对象、自身或后续对象都返回 ErrBadReference；引用完整性校验期间不得构造任何对象。
5. 字段边使用的字段名必须由该对象类型声明，未声明字段返回 ErrUnknownField；类型声明了但流中未出现的字段按空引用处理，不报错。
6. 类型声明的字段类型必须可准入；数组与集合容器按元素类型展开，容器本身不单独计入对象数，元素类型不在白名单时整条流拒绝。
7. 对象总数超过 MaxObjects 返回 ErrObjectBudget，字段边总数超过 MaxReferences 返回 ErrReferenceBudget，非正上限表示不限；超限在裁决阶段直接拒绝，不输出部分图。
8. 入口编号必须是已定义对象，否则返回 ErrEntryMissing；入口为危险类型时直接拒绝，路径只包含入口类型。
9. Reachable 从入口沿字段边遍历，按对象声明顺序返回可达编号；遍历深度超过 MaxDepth 返回 ErrDepthBudget，非正上限表示不限。
10. Adjudicate 在引用校验和可达性检查全部通过后才返回接受；任一阶段失败立即终止，返回对应错误、Accepted 为 false 与当前对象数、边数，不留下部分实例。
11. 从入口可达的任一对象类型属于 DangerousTypes 时返回 ErrDangerousReachable，并在 Path 中给出从入口到该对象的类型序列；白名单包含其父类、入口本身不是危险类型都不能放行。
12. Snapshot 与 Restore 保留白名单、危险类型、上限配置与累计统计（含最近一次的对象数与边数）；Restore 对空载荷、无法识别或自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变；Stats 报告流总数、接受数、拒绝数以及最近一次的对象数与边数。

硬约束：裁决必须在构造任何对象之前完成，拒绝时不得留下部分实例（原子/失败关闭）；类型表按声明顺序建立，重复描述符按首次定义，可达编号按声明顺序返回（确定性）；对象数、字段边数与遍历深度都按上限拒绝，超限不截断（上限/预算）；白名单、危险类型、上限与统计必须随快照往返（快照/恢复）。

请交回未定义引用与超限对象数的拒绝记录、危险类型可达路径，以及快照恢复后的裁决与统计。

## 运行方式

```bash
go test ./...
```
