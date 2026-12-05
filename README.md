# batch62-go-safety-sys-04

模块路径：`gsb/batch62-go-safety-sys-04`
包名：`task`
实现文件：`luks_keyslot_warden.go`
用例目录：`tests/`

## 题面

一台加密磁盘在口令输错若干次后仍能继续尝试，设备锁定后提交正确口令还能打开；擦除过的密钥槽仍被令牌解开；两个请求同时命中同一个槽时都拿到了会话。需要在模块 `gsb/batch62-go-safety-sys-04` 的文件 `luks_keyslot_warden.go` 中实现包名 `task`、核心类型 `LuksKeyslotWarden` 的加密头部守卫，负责密钥槽状态迁移、令牌绑定、设备失败锁定与头部代际提交。

公开接口：NewLuksKeyslotWarden(cfg LuksConfig) *LuksKeyslotWarden；Config() LuksConfig；ActivateSlot(slot int, passphrase string) error；EraseSlot(slot int) error；BindToken(tokenID string, slot int, credential string) error；Unlock(deviceID, passphrase string) (UnlockSession, error)；UnlockWithToken(deviceID, tokenID, credential string) (UnlockSession, error)；CloseSession(sessionID string) error；SlotState(slot int) (Keyslot, bool)；TokenState(tokenID string) (Token, bool)；HeaderView() Header；Stats() LuksStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 密钥槽编号必须在 0 到配置槽数减一之间，越界返回槽不存在且头部代际不变，头部初始代际为 1。
2. 未激活槽首次激活时按槽号确定性地派生盐并保存凭据校验值；重复激活只更换凭据，盐保持不变。
3. 已擦除槽不能再激活；擦除已擦除槽视为成功且不增加代际；擦除活动槽后绑定其上的令牌立即失效。
4. 解锁按槽号从小到大逐个尝试活动槽，命中后返回会话并重置该设备自己的连续失败计数；失败计数只属于当前设备，不影响其他设备。
5. 口令不匹配时按设备累计失败次数，达到上限后设备进入锁定；锁定后即使提交正确口令也返回锁定，计数不回退。
6. 同一槽已有未关闭会话时再次解锁返回槽占用，不增加失败计数；会话关闭后该槽可以再次解锁。
7. 令牌只能绑定活动槽，令牌标识重复返回已存在，绑定到未激活或已擦除槽被拒且不生成令牌。
8. 令牌解锁只比对令牌自己的凭据并打开绑定的槽，不遍历其他槽；令牌指向的槽失效时返回令牌无效。
9. 头部每次成功变更生成新代际，失败的操作不留下半个头部；密钥槽数组、令牌与代际必须整体生效，头部代际只增不减。备份代际落后于当前代际时，直接写回被拒绝，只允许恢复流程读取。
10. 同一口令匹配多个活动槽时取编号最小的槽；解锁成功不清零其他设备的失败计数。
11. 快照保存代际、槽状态与盐、令牌与各设备失败计数，恢复后锁定与擦除状态保持；快照不保存未关闭会话，恢复后相关槽位重新可解锁；损坏的载荷返回快照错误且现有状态不变。

硬约束：头部提交要么完整写入新代际要么保留旧头部，不出现混合头（原子）；每设备连续失败有上限，达到后即使口令正确也拒绝（上限/失败关闭）；同一密钥槽并发解锁只允许一个成功，其余返回占用（唯一/并发）；同一设备在锁定前后只能有一种计数口径；代际、盐与锁定状态必须随快照往返（快照/恢复）。

请交回连续失败达到上限后的解锁结论、令牌指向已擦除槽时的处理结果，以及同一槽并发解锁的成功计数。

## 运行方式

```bash
go test ./...
```
