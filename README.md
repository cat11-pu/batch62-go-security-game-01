# batch62-go-safety-net-08

模块路径：`gsb/batch62-go-safety-net-08`
包名：`task`
实现文件：`spki_pin_set_guard.go`
用例目录：`tests/`

## 题面

证书校验在轮转窗口内大面积失败：新的公钥钉在切换前没有进入集合，旧钉又在覆盖期结束前被提前移除；另有一套配置只登记了一个钉，加载时被当成合法集合，链一旦更换就没有任何备份可用。范围是 gsb/batch62-go-safety-net-08 的 spki_pin_set_guard.go，包名 task，核心类型 SpkiPinSetGuard，负责钉集合装载、链匹配、轮转覆盖与失败关闭防护。失败关闭一旦触发，后续所有连接校验都必须沿用同一结论，直到重新装载。

公开接口：NewSpkiPinSetGuard(cfg PinConfig) *SpkiPinSetGuard；Config() PinConfig；Load(chainPin, backupPin string) error；Pins() []string；ActivePin() (string, bool)；BackupPin() (string, bool)；VerifyChain(chainPins []string) (PinVerdict, error)；Rotate(newPin string) (Rotation, error)；Advance(rounds int) (int, error)；VerifyConnection(connPin string) error；State() string；Stats() PinStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Load 必须同时给出当前链上的钉和一个链外备份钉；任一为空白或两者相同都返回 ErrPinSetTooSmall；配置的钉上限小于二时同样拒绝；成功装载后轮次与计数清零。
2. 装载后集合恰好包含两个钉，当前钉为活动钉、另一个为备份钉；Pins 按字典序返回，ActivePin 与 BackupPin 给出对应值。活动钉与备份钉的区分必须一直保留，备份钉不能因为轮转被当作活动钉消耗掉。
3. VerifyChain 在链上至少一个公钥命中集合时判定匹配并记录命中的钉；链上出现集合之外的中间证书公钥不影响匹配结论，不得因此失败关闭。
4. VerifyChain 在链上没有任何钉命中时进入失败关闭并返回 ErrChainMismatch；进入失败关闭后再次校验返回 ErrPinFailedClosed，只有重新 Load 才能恢复。
5. 空链返回 ErrInvalidChain 且不改变状态；尚未装载时校验返回 ErrPinSetEmpty；失败关闭同样拒绝连接校验。
6. Rotate 只在已装载时接受；新钉为空白返回 ErrInvalidPin，已在集合内返回 ErrPinDuplicate，加入后超过钉上限返回 ErrPinBudget，三种失败都不改变集合。空钉和重复钉的检查先于上限检查，错误类型必须稳定。
7. Rotate 必须先把新钉加入集合并设为活动钉，再把原活动钉转为待移除钉，移除轮次为当前轮次加覆盖轮数；覆盖轮数非正时返回 ErrInvalidPinConfig。覆盖轮数按逻辑轮次计算，不依赖真实时间。
8. Advance 只接受非负轮数；推进到待移除轮次后移除旧钉，集合始终至少保留活动钉与备份钉；没有待移除钉时推进只增加轮次。
9. VerifyConnection 只接受当前集合内的钉；集合外的钉返回 ErrPinNotPinned；覆盖期结束后仍持旧钉的连接必须被拒绝，不得沿用旧结论。连接校验只读当前集合，不修改集合与计数。
10. Stats 报告集合大小、轮次、轮转次数、匹配数、不匹配数与失败关闭标记；快照保留集合、活动钉、备份钉、待移除钉、轮次、状态与计数。统计中的匹配与不匹配次数只随链校验变化，装载与轮转不得清零以外的副作用。
11. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有集合保持不变；恢复后的轮次继续递增，已移除的旧钉不得复活。

硬约束：集合装载、轮转与移除必须原子完成，任何失败都不能留下半个集合（原子）；钉数量受上限约束，轮转超限失败关闭（上限/预算）；集合、轮次、待移除钉与失败关闭状态必须随快照往返（快照/恢复）。

请交回链上出现集合外公钥时的匹配结论、覆盖期结束后旧钉的连接校验结果，以及快照恢复后的钉集合与轮次。

## 运行方式

```bash
go test ./...
```
