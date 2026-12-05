# batch62-go-safety-other-03

模块路径：`gsb/batch62-go-safety-other-03`
包名：`task`
实现文件：`anonymity_release_guard.go`
用例目录：`tests/`

## 题面

匿名发布的数据集两次发布之间出现匿名度倒退：同一等价类在上一次发布中已经上卷到较粗层级，下一次发布又从原始值重新开始；敏感值种类不足的等价类没有被整类抑制，仍以明细形式出现在视图里；抑制行数超过预算后，导出流程按预算截断，只抑制部分小类。更严重的是，有人请求把已发布视图层级调回上一级，系统直接接受，导致重新识别风险。需要在模块 `gsb/batch62-go-safety-other-03` 的文件 `anonymity_release_guard.go` 中实现包名 `task`、核心类型 `AnonymityReleaseGuard` 的发布守卫，负责等价类划分、按列顺序泛化、敏感值抑制、预算裁决与视图冻结。

公开接口：NewAnonymityReleaseGuard(cfg ReleaseConfig) *AnonymityReleaseGuard；Config() ReleaseConfig；AddHierarchy(edge HierarchyEdge) error；LoadRows(rows []ReleaseRow) error；CurrentLevels() []int；SetLevels(levels []int) error；Plan() (ReleasePlan, error)；Publish() (ReleaseView, error)；View(generation int) (ReleaseView, bool)；Latest() (ReleaseView, bool)；Stats() ReleaseStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置必须合法：准标识列非空且互不相同，敏感列不得与准标识列重名，MinClassSize 与 MinSensitiveDistinct 至少为一，抑制预算与剩余下限不得为负，MaxLevels、MaxRows 与 MaxGenerations 为正；否则装载与发布返回 ErrInvalidConfig。
2. 分层关系只能登记到准标识列；未知列返回 ErrUnknownColumn；同一列同一取值重复登记父级返回 ErrHierarchyConflict；父子关系形成环同样返回 ErrHierarchyConflict。
3. 行标识必须非空且互不相同，每行的准标识取值个数必须与列数一致；空数据集返回 ErrNoRows，行数超过 MaxRows 返回 ErrTooManyRows，单行不合法返回 ErrInvalidRow；整批校验通过前不得替换已装载内容。
4. 按当前泛化层级把行划分为等价类；类内计数低于 MinClassSize 时，按列声明顺序找到第一个可上调且能改变该类分组的准标识列，只上调这一列一级，再重新划分，不得同时上调多列。
5. 类内敏感值种类低于 MinSensitiveDistinct 的等价类整类抑制，种类恰好等于门槛的等价类按达标处理，不抑制；抑制行数计入预算并隔离；抑制后的剩余行数低于 MinRemainingRows 时整次发布拒绝。
6. 泛化层级受 MaxLevels 与分层关系深度共同限制；所有可上调的列都到顶后仍有类计数不足，返回 ErrCannotGeneralize，不得输出部分视图。
7. 抑制行数超过 SuppressionBudget 返回 ErrSuppressionBudget，整次发布拒绝，不得按预算截断抑制或保留部分小类。
8. SetLevels 只允许上调：任一列低于当前层级返回 ErrLevelRegression 并保持原层级；层级超出列深度或数组长度不符返回 ErrInvalidRequest；CurrentLevels 返回当前层级的副本。
9. Publish 成功后生成新代际并冻结视图；已发布视图的层级、行与抑制计数不得被后续装载或上调修改；代际超过 MaxGenerations 返回 ErrGenerationBudget。
10. 新代际只能从冻结视图的层级继续上调，不得回退；View 按代际返回冻结视图副本，未知代际返回 false，Latest 返回最近一次冻结视图。
11. Stats 统计当前行数、发布代际数、累计抑制行数、累计上调次数与拒绝次数；Reset 清空行、层级、视图与统计，但保留配置与分层关系。
12. 快照必须保留发布策略、分层关系、行、当前层级、全部冻结视图与统计；恢复不接受代际低于当前最新代际的快照，返回 ErrStaleGeneration 且现有状态不变；空载荷或无法识别载荷返回 ErrBadSnapshot。

硬约束：等价类划分、列选择与层级推进必须按声明顺序确定执行，同一输入多次计算必须得到同一层级与同一视图（确定性）；已发布视图冻结不可变，代际与层级只能前进（幂等/顺序，快照/恢复）；泛化层级、抑制行数与发布代际都有上限，超限整次拒绝（上限/预算）。

请交回两个准标识列同时可泛化时的选择结果、敏感值种类恰好等于门槛的类别结论，以及抑制后剩余行数不足时的拒绝记录。

## 运行方式

```bash
go test ./...
```
