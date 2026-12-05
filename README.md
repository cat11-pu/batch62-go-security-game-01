# batch62-go-safety-sys-07

模块路径：`gsb/batch62-go-safety-sys-07`
包名：`task`
实现文件：`fuse_mount_arbiter.go`
用例目录：`tests/`

## 题面

非特权用户挂载 FUSE 文件系统时，挂载点明明属于自己却被放行到共享父目录上；同一挂载点被第二次挂载后，前一个挂载被静默替换；卸载后旧句柄仍能读写新挂载的内容。审计记录显示选项裁决只看挂载点属主，没有核对父目录链，也没有把卸载后的挂载点隔离起来。范围是 gsb/batch62-go-safety-sys-07 的 fuse_mount_arbiter.go，包名 task，核心类型 FuseMountArbiter，负责属主链校验、选项裁决、挂载表维护、句柄代际与卸载墓碑。

公开接口：NewFuseMountArbiter(cfg MountConfig) *FuseMountArbiter；Config() MountConfig；Mount(req MountRequest) (Mount, error)；Unmount(mountpoint string) error；Lookup(mountpoint string) (Mount, bool)；NarrowOptions(caller Identity, mountpoint string, options []string) (Mount, error)；OpenHandle(mountpoint string) (MountHandle, error)；ReadHandle(handle MountHandle) (Mount, error)；RenameMountpoint(oldPath, newPath string) error；Stats() MountStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 调用者名称、挂载点路径与每个父目录路径都必须非空，否则返回参数错误；未知选项返回选项未知，重复选项按首次出现去重。
2. 挂载点属主必须与调用者一致，特权调用者除外；不一致时整单拒绝且不写入活动挂载表。
3. 挂载点属于调用者也不能豁免：父目录链中只要有一层属于他人且允许写入，就按共享目录拒绝，拒绝原因与挂载点属主无关。
4. allow_other 与 allow_root 都受全局开关约束；全局开关关闭时两者都拒绝，开启时 allow_other 仍需调用者具备对应权限。
5. allow_other 与 allow_root 同时出现时只保留更严格的 allow_root，再按 allow_root 的权限要求裁决。
6. 同一挂载点同一时刻只允许一个活动挂载；重复挂载返回挂载点占用，且第一份挂载的选项、属主与代际都不变。
7. 活动挂载数受上限约束，达到上限返回挂载预算耗尽，拒绝不改变任何现有挂载。
8. 挂载选项只能收窄不能扩展：收窄请求中出现的每个选项都必须在当前集合内，否则返回选项扩展错误；收窄后选项保持原相对顺序。
9. 卸载只对活动挂载有效，重复卸载返回挂载不存在；卸载后按挂载点保留墓碑与最后代际，活动表立即移除。
10. 句柄携带挂载点与建立时代际；卸载或重挂后旧句柄读写返回句柄失效，不得按路径重新解析到新挂载。
11. 挂载点重命名后活动挂载跟随到新路径，建立时属主冻结不变；旧路径留下墓碑，旧代际句柄失效。
12. 快照保留活动挂载、墓碑、代际序列与拒绝计数；恢复后重挂同一挂载点必须从墓碑代际继续递增，不能回到 1。恢复拒绝空载荷或无法识别的载荷并保持现有状态。

硬约束：挂载、卸载、收窄与重命名在同一把锁内完成，同一挂载点不出现两个活动项（并发/原子）；卸载墓碑与代际必须随快照往返，恢复后旧句柄不得复活（快照/恢复）；选项集合只减不增，拒绝的请求不得留下挂载或墓碑（收窄/幂等）；活动挂载与拒绝计数按上限失败关闭（上限/预算）。

请交回父目录链被拒与重复挂载的裁决记录、卸载后旧句柄的读写结论，以及快照恢复后的代际与墓碑计数。

## 运行方式

```bash
go test ./...
```
