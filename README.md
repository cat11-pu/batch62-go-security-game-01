# batch62-go-safety-vuln-05

模块路径：`gsb/batch62-go-safety-vuln-05`
包名：`task`
实现文件：`merge_path_classifier.go`
用例目录：`tests/`

## 题面

结构化输入合并模块 gsb/batch62-go-safety-vuln-05 的 merge_path_classifier.go 中，核心类型 MergePathClassifier 负责把请求里的路径、来源对象与合并方式展开成一次写回操作。有三起异常：路径里带原型链相关键时只有最外层被过滤，嵌套位置仍被写入；数组下标超出当前长度后文档被自动扩容；路径深度超限时前半段结构已经落到文档里。合并必须整条成功或整条不写，危险键不能有任何写入机会。

公开接口：NewMergePathClassifier(cfg MergeConfig) *MergePathClassifier；Config() MergeConfig；ParsePath(raw string) ([]string, error)；NormalizeSegment(seg string) string；IsDangerousKey(seg string) bool；ClassifyPath(path []string) ([]string, error)；Merge(req MergeRequest) (MergeResult, error)；Get(path []string) (any, bool)；Delete(path []string) error；Document() map[string]any；Stats() MergeStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. ParsePath 支持点号分段与方括号数字下标，反斜杠转义下一个字符；空串、连续点、首尾点、未闭合方括号、非数字或空下标都返回 ErrInvalidPath。
2. NormalizeSegment 去掉首尾空白、统一小写并解码反斜杠转义与 Unicode 转义，使不同写法落到同一比较形式；归一化后为空的段按非法路径拒绝。
3. IsDangerousKey 至少识别原型链键与构造器键；ClassifyPath 逐段归一化后检查危险键、空段与路径深度，分别返回 ErrDangerousKey、ErrInvalidPath 与 ErrDepthExceeded。
4. 路径段只有在当前节点确实是数组时才按位置解释，下标必须落在现有长度内，越界返回 ErrIndexOutOfRange；当前节点是对象时数字形式的段按对象键处理，非数字段一律按对象键处理，并且都要经过危险键检查。
5. 路径深度上限来自配置，非正值按默认值处理；来源对象里的每个键与嵌套对象同样要归一化并检查危险键，嵌套位置的危险键必须拒绝整条合并而不是跳过该键。
6. 对象合并与数组合并分开裁决：对象模式下来源与目标都是数组时用来源替换，数组模式下来源数组追加到目标数组末尾；对象与标量、数组与对象不匹配返回 ErrTypeConflict。
7. 路径中间节点不存在时按对象创建，已存在但不是对象时返回 ErrTypeConflict；目标位置已存在且为标量时不得隐式替换为对象，必须整条拒绝。
8. 合并节点总量上限来自配置，来源节点与新建中间节点都计数，超限返回 ErrNodeBudget；深度、危险键、类型冲突或节点超限时文档必须保持原样，不得留下任何中间结构。
9. 同一请求重复提交且内容一致时必须幂等，不重复增加键数或创建重复节点；同一路径但来源不同且会改变已有值时按后一次完整合并处理，不能出现半新半旧。
10. Get 与 Delete 使用同一套路径归一化与危险键规则；Get 在路径不存在时返回 false，Delete 删除不存在的键返回 ErrKeyNotFound，数组下标删除必须落在现有范围内。
11. 并发合并不同路径必须全部生效且统计准确，同一路径的并发合并按整条请求的原子性依次写入；统计至少记录合并次数、拒绝次数、写入键数与新建节点总量。
12. 快照必须保存配置、文档与统计；恢复后的文档、配置与统计与快照一致，后续合并从恢复后的内容继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有文档不变。

硬约束：一条合并路径要么完整写回要么完全不写，校验失败时中间节点也不得落地（原子）；危险键识别在大小写与转义写法下必须一致（确定）；路径深度与合并节点总量都有上限，超限失败关闭（上限/预算）；快照往返不得改变文档或统计（快照/恢复）。

请交回嵌套危险键被拒后的文档内容、数组下标越界前后的长度，以及路径深度超限时是否产生中间结构。

## 运行方式

```bash
go test ./...
```
