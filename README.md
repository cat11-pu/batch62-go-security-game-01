# batch62-go-safety-other-01

模块路径：`gsb/batch62-go-safety-other-01`
包名：`task`
实现文件：`breach_password_screener.go`
用例目录：`tests/`

## 题面

口令凭据筛查接口在高峰期出现两类相反的故障：语料版本回滚后，旧桶仍被继续查询，已经删除的泄露摘要重新命中；查询预算耗尽时，接口返回未命中，调用方据此允许用户继续使用弱口令。另有一次语料装载只写入了前半段，后半段条目丢失，但版本水位已经前进。筛查服务自身不可用时，调用方也没有收到明确的拒绝结论。需要在模块 `gsb/batch62-go-safety-other-01` 的文件 `breach_password_screener.go` 中实现包名 `task`、核心类型 `BreachPasswordScreener` 的泄露口令筛查器，负责语料增量装载、版本水位、前缀分桶查询、查询预算与不可用兜底。

公开接口：NewBreachPasswordScreener(cfg ScreenerConfig) *BreachPasswordScreener；Config() ScreenerConfig；Load(chunk CorpusChunk) error；Watermark() int；Ready() bool；Screen(password string, day int) (ScreenResult, error)；CheckDigest(digest string, day int) (ScreenResult, error)；Probe(prefix string, day int) (ProbeResult, error)；SetUnavailable(reason string) error；ClearUnavailable()；Available() bool；BudgetRemaining(day int) int；Stats() ScreenerStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置必须合法：PrefixBytes 在一到十六之间，DailyQueryBudget 与 MaxResults 为正，Fallback 只能是 deny 或 record；配置不合法时装载与查询都返回 ErrInvalidConfig。
2. 语料条目必须是六十四位十六进制摘要，按小写归一后使用；版本号小于一或条目为空返回 ErrInvalidChunk，条目非法返回 ErrInvalidEntry；整批校验通过前不得改动任何桶。
3. 版本水位只前进：装载版本不高于当前水位返回 ErrStaleVersion，当前语料与水位保持不变；装载成功后水位取新版本。
4. 按 PrefixBytes 把摘要拆成前缀与后缀，前缀作为桶键，后缀存放在桶内；同一后缀出现在两个不同桶时各自独立计数，不合并成全局后缀集合。
5. 未装载任何语料时，Screen、CheckDigest 与 Probe 都返回 ErrNotReady；装载后 Ready 为 true。
6. Screen 用标准库摘要算法处理口令，再按前缀与后缀比对；命中返回 hit 与匹配后缀，未命中返回 miss 与空结果，不得用桶内其他后缀填充结果。
7. 每个逻辑日有独立的查询预算：首次查询某日时从 DailyQueryBudget 起算，Screen、CheckDigest 与 Probe 都消耗一次；预算耗尽返回 ErrQueryBudget，结果状态为 resource-exhausted，命中必须为 false。
8. 服务不可用时不消耗预算：兜底策略为 deny 时返回 ErrScreenerUnavailable，结果状态为 unavailable；兜底为 record 时返回 record-only 状态且不给出命中结论。
9. Probe 只返回指定前缀桶内的后缀，最多 MaxResults 条并按字典序排列；超过上限时 Truncated 为 true，不得返回超出上限的条目。
10. CheckDigest 要求合法的六十四位十六进制摘要，Screen 要求口令非空，Probe 要求前缀长度正好是 PrefixBytes 的两倍十六进制位，否则返回 ErrInvalidQuery。
11. Stats 统计水位、唯一条目数、桶数、查询数、命中数、未命中数、预算拒绝数与不可用拒绝数；Reset 清空语料、预算与统计，但保留配置。
12. 快照必须保留语料桶、版本水位、各逻辑日已用预算、可用状态与统计；恢复不接受低于当前水位的快照，返回 ErrStaleVersion 且现有状态不变；空载荷或无法识别的载荷返回 ErrBadSnapshot。

硬约束：同一逻辑日的预算检查与扣减必须原子完成，并发查询的命中总数不得超过预算（并发/原子）；版本水位只前进，旧快照与旧语料都不能回滚（快照/恢复，幂等/顺序）；每日查询数、单次返回条数与桶内条目都有上限（上限/预算）；查询结论只由语料、摘要、逻辑日与可用状态决定，不受调用顺序影响（确定性）。

请交回版本回滚被拒后的水位、前缀命中但后缀不一致时的结论，以及预算耗尽后仍被拒绝设置的口令筛查记录。

## 运行方式

```bash
go test ./...
```
