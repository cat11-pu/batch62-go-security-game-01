# batch62-go-safety-vuln-07

模块路径：`gsb/batch62-go-safety-vuln-07`
包名：`task`
实现文件：`role_closure_analyzer.go`
用例目录：`tests/`

## 题面

角色权限闭包模块 gsb/batch62-go-safety-vuln-07 的 role_closure_analyzer.go 中，核心类型 RoleClosureAnalyzer 负责维护角色、聚合规则与绑定，并把绑定展开成主体的有效权限。已有事故表现为：同一权限经由多条路径重复放大；聚合引用尚不存在的角色时被隐式创建；只具备命名空间权限的提交者创建了集群级绑定；绑定提交失败后关系图已经发生变化。绑定提交必须整条生效或整条不动，越权与环路都必须在写入前拦下。

公开接口：NewRoleClosureAnalyzer(cfg ClosureConfig) *RoleClosureAnalyzer；Config() ClosureConfig；AddRole(role Role) error；RemoveRole(name string) error；Grant(binding Binding, submitter string) error；Revoke(subject, role, scope string) error；EffectivePermissions(subject string) []Permission；PermissionsAt(subject, scope string) []Permission；HasPermission(subject, scope string, permission Permission) bool；Roles() []RoleInfo；BindingsOf(subject string) []Binding；Stats() ClosureStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 角色名、规则中的动词与资源都必须非空；重复角色返回 ErrRoleExists；规则内通配动词与通配资源不得同时出现，通配一方必须由另一方的具体项限定，否则返回 ErrWildcardUnrestricted。
2. 聚合规则可以引用尚未添加的角色，引用保持未解析且不隐式创建角色；解析时跳过未解析引用，统计记录未解析聚合数量。
3. 添加角色时检查聚合环路，自引用或经由已有角色形成环返回 ErrRoleCycle 且不添加该角色；删除角色前若仍有绑定引用或聚合引用则返回 ErrRoleInUse。
4. 绑定字段中的主体、角色与作用域都必须非空，作用域只能是集群级或命名空间级；未知角色返回 ErrRoleNotFound，未知作用域返回 ErrInvalidRequest。
5. 有效权限由绑定对应角色的规则经聚合传递闭包展开，再与绑定的动词、资源限制取交集；通配规则只在被具体限制时产生具体权限；绑定限制中的通配一方也必须由另一方的具体项限定，否则返回 ErrWildcardUnrestricted。
6. 同一主体通过直接绑定、聚合或多条绑定获得同一权限时只计一次，不得重复放大；返回的权限顺序必须稳定，不能依赖插入顺序。
7. PermissionsAt 只返回该作用域的绑定与集群级绑定带来的权限；命名空间绑定不出现在其他命名空间；集群级绑定对所有命名空间可见。
8. 提交者必须在绑定作用域上拥有覆盖新绑定全部有效权限的权限；集群级绑定要求提交者自身具备集群级权限，命名空间权限不能用于创建集群级绑定。内置主体 system 用于初始建立绑定，不受收窄校验。
9. 越权提交返回 ErrEscalationDenied 且关系图、绑定数量与闭包结果都不变；校验、闭包计算与写入必须在同一次提交中完成。
10. 同一主体、角色与作用域完全相同的重复绑定视为幂等成功，不重复计数；同一三元组但限制不同返回 ErrBindingConflict，不得静默覆盖。
11. 单主体可绑定的不同角色数量受配置上限约束，超限返回 ErrRoleBudget；聚合深度同样受配置上限约束，超限时提交失败关闭。
12. 快照必须保存角色、聚合、绑定、统计与配置；恢复后的有效权限、绑定列表与统计与快照一致，后续提交从恢复后的图继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有图不变。

硬约束：绑定提交与闭包重算同一步生效，失败不改变关系图（原子）；新绑定授予的权限必须是提交者在同一作用域有效权限的子集（收窄）；单主体角色数与聚合深度有上限，超限拒绝（上限/预算）；权限集合去重且顺序稳定，同一图在任意插入顺序下得到相同结果（确定）。

请交回越权绑定被拒后的绑定数量、集群级绑定在命名空间下的可见权限，以及同一权限经多路径出现时的计数。

## 运行方式

```bash
go test ./...
```
