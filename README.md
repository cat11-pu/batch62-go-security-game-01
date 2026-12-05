# batch62-go-safety-sys-05

模块路径：`gsb/batch62-go-safety-sys-05`
包名：`task`
实现文件：`usb_port_authorizer.go`
用例目录：`tests/`

## 题面

复合 USB 设备接入后，一个接口被策略拒绝，整台设备连同键盘接口一起被判死；同一设备编号换到另一个端口仍沿用旧端口的授权；端口策略收紧后，已经接入的设备保持原有接口不放。需要在模块 `gsb/batch62-go-safety-sys-05` 的文件 `usb_port_authorizer.go` 中实现包名 `task`、核心类型 `UsbPortAuthorizer` 的接入裁决，负责端口策略、设备认证、逐接口授权、策略换代重算与拔出墓碑。

公开接口：NewUsbPortAuthorizer(cfg UsbAuthorizerConfig) *UsbPortAuthorizer；Config() UsbAuthorizerConfig；SetPortPolicy(portID string, allowed []string) (int, error)；PortPolicy(portID string) (PortPolicyView, bool)；InsertDevice(desc UsbDescriptor) (DeviceRecord, error)；Reenumerate(deviceID string, desc UsbDescriptor) (DeviceRecord, error)；RemoveDevice(deviceID string) error；DeviceView(deviceID string) (DeviceRecord, bool)；Granted(deviceID string) ([]string, bool)；PolicyGeneration() int；Stats() UsbStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 端口必须先登记策略才能接入设备；未登记端口返回端口未知，空端口标识或空接口类返回策略非法且不增加策略代际；不同端口的策略互不覆盖。
2. 每次成功设置端口策略生成新代际，并在同一步重算该端口全部活动设备；失败的重算不得留下新旧混合的授权。策略代际从 0 开始，每次成功设置增加一；空放行列表表示该端口不放行任何接口。
3. 插入设备要求厂商、产品与端口标识非空，接口类数量在 1 到配置上限之间，超限或为空返回描述符非法。
4. 授权按接口逐个裁决：接口类命中当前端口策略才进入授权集合，顺序保持描述符中的顺序，全部未命中时设备进入受限状态。
5. 同一厂商、产品与编号的设备在另一个端口出现时只保留一个活动授权，旧记录被取代并清空授权集合。
6. 端口策略收紧时只允许授权集合减小；策略放宽不会自动给已接入设备增加接口，重新插入后才按新策略裁决。
7. 拔出设备进入墓碑并清空授权，之后同一标识再插入按新设备编号处理；对已拔出设备再次操作返回设备已移除，墓碑只保留标识与端口，不再参与授权。
8. 无编号设备的身份键由端口与拓扑路径共同决定，活动标识每次插入重新分配，拔出后的标识不得复用。
9. 复合设备中一个接口被拒绝时，其他已授权接口保持可用，不得按整台设备拒绝。
10. 授权过程中设备重置导致描述符变化时，按新描述符重新裁决并生成新的活动记录。
11. 快照保留端口策略与代际、设备记录与墓碑，恢复后策略代际继续递增；损坏的载荷返回快照错误且现有状态不变。

硬约束：端口策略换代与已授权设备重算必须同一步生效（原子）；已授权接口集合只能按当前策略减小，不能借重新插入扩大（收窄）；同一设备编号在多个端口出现时只保留一个活动授权（唯一）；同一设备记录在任一时刻只能有一个状态；插入、策略换代与快照必须互斥（并发）。

请交回策略收紧前后同一设备的授权差异、同一编号跨端口的旧记录状态，以及拔出后的墓碑计数。

## 运行方式

```bash
go test ./...
```
