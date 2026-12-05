# batch62-go-safety-net-01

模块路径：`gsb/batch62-go-safety-net-01`
包名：`task`
实现文件：`hsts_policy_store.go`
用例目录：`tests/`

## 题面

网关连续下发同一主机的安全策略后，max-age 从一年缩到几分钟，子域包含标志也被悄悄关闭；更严重的是，一台已经在预载名单里的主机，在一次普通应答之后可以被清除，保护范围随即消失。需要在模块 gsb/batch62-go-safety-net-01 的文件 hsts_policy_store.go 中实现包名 task、核心类型 HstsPolicyStore 的主机策略存储：按主机保存 max-age 与子域包含标志，拒绝任何收窄，处理显式清除、预载标记与条目存活期。

公开接口：NewHstsPolicyStore(cfg HstsConfig) *HstsPolicyStore；Config() HstsConfig；SetNow(now time.Time)；Apply(host string, maxAge int64, includeSubDomains bool) (HstsPolicy, error)；Clear(host string) error；MarkPreload(host string) error；Lookup(host string) (HstsPolicy, bool)；Effective(host string) (HstsPolicy, bool)；Sweep() int；List() []HstsPolicy；Stats() HstsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 主机标识必须非空，不能带协议、路径、查询串、片段或空白；max-age 不能为负；任何非法输入返回 ErrInvalidRequest，且不改变现有条目。
2. 首次写入建立条目，代号为 1，记录写入时刻与过期时刻；相同主机、相同 max-age、相同子域标志的重复写入视为成功，代号、写入时刻与过期时刻都不变。
3. 条目已存在时，新的 max-age 小于当前值返回 ErrNarrowing 并保留原条目；max-age 相等且子域标志不变视为幂等成功，不刷新写入时刻。
4. 当前子域包含为真时，把子域包含改为假返回 ErrNarrowing；由假改真允许；只要写入构成放宽并被接受，代号加一并刷新写入时刻与过期时刻。
5. max-age 等于零按清除处理：条目被移除，Lookup 立即返回未命中，主机预算随之释放；同一连接内后续应答只能从空条目重新建立，不得继承清除前的子域标志、代号或过期时刻。
6. 清除不存在的主机返回 ErrHostNotFound；重复清除返回同一错误；清除不改变累计清除数以外的任何状态。
7. 预载标记只能由带有预载权限的构造配置写入；没有权限时 MarkPreload 返回 ErrPreloadForbidden；普通应答写入永远不能把预载标记置为真。
8. 已预载的主机不接受清除，Clear 返回 ErrPreloadProtected 且条目保持；预载条目即使超过 max-age 也继续有效，Lookup 与 Effective 都必须能看到。
9. Lookup 只检查精确主机且只返回未过期条目；Effective 先看精确主机，未命中时沿父域向上查找带子域包含的条目；子域自有条目优先于父域条目，父域条目不得覆盖子域条目。
10. 条目总数受 MaxHosts 限制；新增主机超过预算返回 ErrHostBudget 且不建立条目；Sweep 移除过期且未预载的条目并返回移除数量，随后释放预算；List 按主机名升序返回全部条目。
11. 快照保留条目、代号、写入时刻、过期时刻、预载标记与累计计数；恢复后过期判定继续使用原写入时刻与 max-age；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一主机的写入、清除与预载标记必须原子完成，并发写入后条目的 max-age 必须等于所有成功写入中的最大值，代号单调递增（并发/原子）；条目、代号、写入时刻、预载标记与累计计数必须随快照往返，恢复后过期判定与保护行为不得改变（快照/恢复）；新增主机按预算封顶，达到上限必须失败关闭（上限/预算）；同一输入在任意调用顺序下必须得到相同的有效策略（确定性）。

请交回 max-age 收窄被拒绝前后的条目值、预载主机清除被拒绝的返回、以及快照恢复后过期时刻与子域继承的核对结果。

## 运行方式

```bash
go test ./...
```
