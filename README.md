# batch62-go-safety-net-13

模块路径：`gsb/batch62-go-safety-net-13`
包名：`task`
实现文件：`dnssec_denial_guard.go`
用例目录：`tests/`

## 题面

权威解析侧在返回否定应答时没有同时校验签名链条，导致判定偏离：同一区域内一个不存在的名字被接受为否定存在，但相邻记录之间的衔接明显断开；NSEC3 区间带有 opt-out 标记时，委派查询也被当成不存在；通配符属主实际存在时，否定应答仍然被放行。模块 `gsb/batch62-go-safety-net-13` 的文件 `dnssec_denial_guard.go` 需要实现包名 `task`、核心类型 `DnssecDenialGuard` 的否定存在证明链校验，按区域装载 NSEC 或 NSEC3 链并裁决否定查询。

公开接口：NewDnssecDenialGuard(cfg DenialConfig) *DnssecDenialGuard；Config() DenialConfig；LoadChain(zone string, records []DenialRecord) (int, error)；ChainEpoch(zone string) (int, bool)；ChainSize(zone string) int；Verify(query DenialQuery) (DenialVerdict, error)；Stats() DenialStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

装载与链结构：
1. 区域名、每个记录的属主名与下一名称都不得为空；属主名和下一名称统一转为小写并去掉末尾点号后比较，查询同样归一化。
2. 同一区域一次只接受一种链：全部是 NSEC 或全部是 NSEC3，混装返回 ErrMixedChain；同一属主重复出现返回 ErrDuplicateOwner。
3. 记录数超过 MaxChainRecords 返回 ErrChainBudget，非正上限表示不限制；多条记录时属主名与下一名称相同视为零长度区间，返回 ErrInvalidInterval。
4. 类型名统一转为大写并去重，空白类型返回 ErrInvalidRequest；装载成功时区域代号加一，返回新代号；Config 返回构造配置，快照往返一并保留。
5. 装载只校验结构，不校验相邻记录是否衔接；校验失败时原有链与代号保持不变；Restore 拒绝空载荷、不可识别或版本不符的载荷，返回 ErrBadSnapshot 且链不变。

否定查询：
6. 未知区域返回 ErrZoneUnknown；名字、类型为空返回 ErrInvalidRequest；每次调用都计入查询数，返回错误计入拒绝数，链断裂单独计入断裂数，装载成功计入装载数；否定按 nodata 与 nxdomain 分别累计；重置统计只清计数不清链。
7. 属主名等于查询名且类型集合包含查询类型时返回 ErrNameExists；属主存在但类型不存在时判为否定，理由为 nodata，此时不要求通配符证明。
8. 查询名落在某个区间内时，该记录的下一名称必须等于排序后下一条记录的属主名（最后一条回绕到第一条），否则返回 ErrChainBroken，失败关闭，整个应答按防护失败处理，不得改用其他区间。
9. 否定存在的判定还必须证明通配符不存在：通配符名称本身是链上的属主时返回 ErrWildcardExists；通配符区间同样要做衔接校验，缺失或断裂返回错误而不是放行；NSEC 否定存在缺少 Wildcard 返回 ErrInvalidRequest。
10. NSEC3 链只按散列值比较：查询必须给出 HashedName，否定存在的路径还必须给出 WildcardHash，缺失返回 ErrInvalidRequest，散列值大小写不敏感；NSEC 链使用 Name 与 Wildcard 字段。
11. NSEC3 区间带 opt-out 标记时，只证明普通名字不存在；查询类型为 DS 的委派查询返回 ErrOptOutAmbiguous，不得判为否定；其他类型可以在结果中标记 OptOut。

硬约束：链装载必须整体替换，校验失败不得留下半套记录（顺序/原子）；区间覆盖、衔接判断与统计更新在同一步完成（并发/原子）；区域代号、链记录、配置与统计必须随快照往返，恢复后下一次装载的代号不得回到一（快照/恢复）；同一批记录无论以何种顺序提交，装载后的比较顺序与查询结论都必须一致（确定性）。

结论需覆盖链断裂查询、通配符存在查询与 NSEC3 opt-out 委派查询三类输入，并说明快照恢复前后同一否定查询的代号是否一致。

## 运行方式

```bash
go test ./...
```
