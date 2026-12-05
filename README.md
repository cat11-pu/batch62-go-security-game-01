# batch62-go-safety-vuln-08

模块路径：`gsb/batch62-go-safety-vuln-08`
包名：`task`
实现文件：`field_binding_gate.go`
用例目录：`tests/`

## 题面

请求字段绑定模块 gsb/batch62-go-safety-vuln-08 的 field_binding_gate.go 中，核心类型 FieldBindingGate 负责按调用方权限与操作类型选择字段白名单，把请求里的嵌套字段展开成路径后逐段匹配，并把合法字段整批写入模型。已有事故表现为：白名单允许父对象后子字段被一并写入；未在白名单中的字段被静默忽略而其余字段照常更新；普通操作写入了只能由独立操作修改的特权字段。字段绑定要么整条通过，要么模型完全不变。

公开接口：NewFieldBindingGate(cfg BindingConfig) *FieldBindingGate；Config() BindingConfig；AddPolicy(policy FieldPolicy) error；RemovePolicy(permission, operation string) error；Bind(req BindRequest) (BindResult, error)；Preview(req BindRequest) (BindResult, error)；AllowedFields(permission, operation string) []string；LoadModel(model map[string]any) error；GetField(path string) (any, bool)；Model() map[string]any；Stats() BindingStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 策略要求权限与操作非空，字段模式以点号分段且每段非空，通配段只允许单独一个星号；非法模式返回 ErrInvalidPolicy，同一权限与操作重复注册返回 ErrPolicyExists。
2. 请求字段按嵌套对象展开成叶子路径，数组作为整体叶子；最大深度与最大字段数来自配置，超限分别返回 ErrDepthExceeded 与 ErrFieldBudget。
3. 字段匹配必须以段为边界且段数相同，前缀相同但段数更多或更少都不算匹配；白名单允许父对象不代表允许其子字段。
4. 白名单中允许的父对象与其子字段必须分别列出；只有完整路径命中某个模式才可写入，任一路径未命中返回 ErrFieldDenied 并拒绝整条请求。
5. 特权字段模式独立列出，只有操作等于配置的特权操作时才允许写入；普通操作请求中出现特权字段返回 ErrPrivilegedField，即使该字段同时出现在普通白名单中；特权检查先于白名单匹配。
6. 模型中的只读字段出现在请求中按越权拒绝并返回 ErrReadOnlyField，不得静默忽略；只读检查先于白名单匹配。
7. 别名按配置归一到主字段；同一字段以别名与主名同时提交且值相同时只保留一个，值不同时返回 ErrAliasConflict，不得按最后赋值覆盖。
8. 没有匹配的权限与操作策略时返回 ErrPolicyNotFound；策略在运行期不因请求内容扩大，AllowedFields 返回该策略下按稳定顺序排列的字段模式。
9. 绑定校验全部通过后才写回模型，任何字段被拒时不得产生部分更新；写入路径的中间节点不存在时按对象创建，已存在但不是对象时返回 ErrTypeConflict。
10. Preview 执行与 Bind 相同的校验并返回将要写入的字段与数量，但不得改变模型；Bind 成功后才增加写入统计。
11. 并发绑定不同字段必须全部生效且统计准确，同一字段的并发绑定按整条请求原子写入；统计至少记录绑定次数、拒绝次数与写入字段数。
12. 快照必须保存配置、策略、模型与统计；恢复后的模型、策略与统计与快照一致，后续绑定从恢复后的内容继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有模型不变。

硬约束：所有字段通过才写回，任一字段越权整条拒绝且模型不变（原子）；白名单只收窄不放宽，运行期请求内容不能扩大可写字段（收窄）；路径匹配以段为边界，同一输入在任何顺序下得到相同字段集合（确定）；字段深度与字段数量有上限，超限失败关闭（上限/预算）。

请交回父对象与子字段分别出现的匹配结论、别名与主名冲突时的写入结果，以及只读字段出现后的模型内容。

## 运行方式

```bash
go test ./...
```
