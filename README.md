# batch62-go-safety-vuln-09

模块路径：`gsb/batch62-go-safety-vuln-09`
包名：`task`
实现文件：`pattern_cost_governor.go`
用例目录：`tests/`

## 题面

内容安全网关的模式匹配入口连续出现整机不可用：少数带有嵌套量词的模式在长输入上被反复执行，另一些模式在一个统计窗口内被重复提交，累计字节远超预期。预算判断又发生在匹配之后，输入先被截短再参与匹配，同一份内容因此忽高忽低。需要在模块 `gsb/batch62-go-safety-vuln-09` 的文件 `pattern_cost_governor.go` 中实现包名 `task`、核心类型 `PatternCostGovernor` 的模式成本治理器，负责模式登记、复杂度分级、匹配预算裁决、受限模式管理与攻击防护。

公开接口：NewPatternCostGovernor(cfg PatternConfig) *PatternCostGovernor；Config() PatternConfig；Classify(expression string, flags int) (int, error)；Register(spec PatternSpec) (PatternRecord, error)；Lookup(patternID string) (PatternRecord, bool)；Remove(patternID string) error；Match(req MatchRequest) (MatchDecision, error)；Stats() PatternStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 模式标识与表达式必须非空；表达式无法编译返回 ErrInvalidPattern；同一标识登记不同表达式返回 ErrPatternExists；同一标识、同一表达式但编译选项不同时按同一登记键合并为一条记录，分级取较高者；模式总数超过 MaxPatterns 返回 ErrPatternBudget。
2. 复杂度分四级，只由表达式结构与编译选项决定：无分组无量词为一级；只含普通量词或选择分支为二级；嵌套量词或可选分组与量词同时出现为三级；两者同时出现为四级。扩展编译选项让二级及以上再抬一级，最高四级。
3. 输入长度按上限分级：不超过 ShortInputBytes 为短输入，不超过该复杂度级别的长度上限为常规输入，超过按预算不足处理；任何输入超过 AbsoluteMaxBytes 都直接拒绝，且不得截短后继续匹配。
4. 每个模式在每个时间窗内有执行次数与累计输入字节两个预算；时间窗按 WindowTicks 和逻辑时刻推进，窗切换后两个计数归零；请求时刻早于当前窗口起点返回 ErrStaleTick。
5. 预算判定先于匹配执行；绝对长度超限、级别长度超限、执行次数耗尽、累计字节耗尽分别以 length、level-limit、execution-budget、byte-budget 作为拒绝原因，拒绝不产生匹配结果。
6. 每次预算拒绝让该模式的连续超限计数加一；连续超限达到 RestrictAfter 时模式进入受限集合，受限持续 RestrictTicks 个逻辑时刻。
7. 受限模式只允许短输入执行；短输入执行成功不解除受限，也不清零连续超限计数；到达受限结束时刻后自动恢复，并清除连续超限计数。
8. 允许执行的请求才进入底层匹配，Matched 反映真实匹配结果；被拒绝的请求 Matched 必须为 false，InputBytes 始终回填原始输入长度。
9. 编译选项、复杂度、受限状态与结束时刻、窗口内执行次数与累计字节、连续超限计数必须可查询；Lookup 返回记录副本，不暴露内部存储。
10. Remove 删除模式并释放预算占用，未知模式返回 ErrPatternNotFound，不改变统计。
11. Stats 统计模式数、受限模式数、允许数、拒绝数、预算拒绝数、长度拒绝数与受限进入次数；Reset 清空模式与统计，但保留配置。
12. 快照必须保留配置、全部模式记录、窗口起点与预算计数；恢复后窗口与受限状态从原值继续，不得重新发放已用预算；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：并发提交时预算判定、计数更新与受限迁移必须原子完成，允许数不得超过预算（并发/原子）；预算不足一律拒绝而不是截断输入（失败关闭）；执行次数、累计字节、模式总数与受限时长都有上限（上限/预算）；分级与匹配结论只由表达式、编译选项、输入与逻辑时刻决定（确定性）。

请交回三级与四级模式的分级结果、连续超限进入受限的时刻，以及并发提交下允许与拒绝的精确计数。

## 运行方式

```bash
go test ./...
```
