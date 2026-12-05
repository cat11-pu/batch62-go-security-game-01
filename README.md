# batch62-go-safety-sys-11

模块路径：`gsb/batch62-go-safety-sys-11`
包名：`task`
实现文件：`tty_inject_guard.go`
用例目录：`tests/`

## 题面

终端输入注入上线后，后台进程组仍能把字节写进前台终端；无控制终端的进程按用户相同就放行；一个逻辑窗口内预算耗尽后仍写入了部分输入；终端已经关闭，输入缓冲却还能被继续追加。范围是 gsb/batch62-go-safety-sys-11 的 tty_inject_guard.go，包名 task，核心类型 TtyInjectGuard，负责终端登记、归属与会话校验、前台进程组核对、逻辑窗口预算与输入缓冲。

公开接口：NewTtyInjectGuard(cfg TtyConfig) *TtyInjectGuard；Config() TtyConfig；SetTick(tick int64)；RegisterTerminal(info TerminalInfo) error；ChangeOwner(terminalID, newOwner, newSession string) error；SetForeground(terminalID, pgrp string) error；CloseTerminal(terminalID string) error；Inject(req InjectRequest) (InjectReceipt, error)；Input(terminalID string) ([]byte, error)；Stats() TtyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 终端标识、归属用户、会话标识与前台进程组都不得为空，否则返回参数错误；重复登记返回终端已存在。
2. 只有未关闭终端可以修改前台进程组或归属；未知终端返回终端不存在，已关闭终端返回终端已关闭，拒绝不改变终端状态。
3. 关闭终端后终态不可逆，后续注入一律拒绝；重复关闭返回终端已关闭。
4. 注入要求终端标识与来源进程的进程标识、用户、会话、进程组都非空，否则返回参数错误；未知终端返回终端不存在。
5. 来源进程必须持有控制终端，无控制终端的进程一律拒绝，不能按用户一致放行。
6. 来源进程的会话必须与终端会话一致；不一致按会话不符拒绝，且不写入输入缓冲。
7. 来源进程的用户必须与终端归属一致；不一致按归属不符拒绝；终端归属变更后旧会话的请求按新归属裁决。
8. 来源进程组必须等于终端前台进程组；后台进程组只能读取，不能注入，核对失败不扣预算；前台进程组变更与注入请求同时到达时，按变更完成后的状态裁决。
9. 每终端按逻辑窗口统计注入字节与请求数，任一上限达到后继续注入都拒绝，且不部分写入、不扣减预算；拒绝原因保留在统计中。
10. 零字节注入按成功处理，但不扣预算、不增加请求计数、不写入输入缓冲。
11. 逻辑窗口只由 SetTick 推进，窗口号等于逻辑时刻整除窗口跨度，负时刻按零处理；跨入新窗口后两个预算同时归零。
12. 快照保留终端、关闭标记、输入缓冲、窗口预算、逻辑时钟与计数；恢复后预算按原窗口继续计算，关闭终端不得复活，输入缓冲逐字节一致。恢复拒绝空载荷或无法识别的载荷并保持现有状态。

硬约束：归属、会话、前台进程组核对与预算扣减在同一临界区完成，并发注入不得超发（并发/原子）；字节与请求数按窗口上限失败关闭，拒绝不部分写入（上限/预算）；同一终端同一窗口的预算状态只由成功注入推进，重复拒绝不改变缓冲（幂等/顺序）；终端、缓冲、窗口与计数必须随快照往返（快照/恢复）。

请交回后台进程组与无控制终端的拒绝分类、预算耗尽前后的缓冲差异，以及跨窗口后的剩余额度。

## 运行方式

```bash
go test ./...
```
