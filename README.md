# batch62-go-game-dev-12

模块路径：`gsb/batch62-go-game-dev-12`
包名：`task`
实现文件：`duel_consent_arbiter.go`
用例目录：`tests/`

## 题面

两名玩家互相发起决斗后，确认界面还停留在倒计时，一方取消却仍然进入战斗；邀请有效窗口已经过去的契约还能被重新确认；同一名玩家同时挂起了两份有效契约，其中一份在另一份作废后仍然占着名额。决斗契约需要把邀请窗口、双方确认、倒计时、战斗、作废与结算做成确定的迁移链，任何一方都不能绕过。范围是模块 `gsb/batch62-go-game-dev-12` 的文件 `duel_consent_arbiter.go`，包名 `task`，核心类型 `DuelConsentArbiter`，负责邀请登记、双方确认、倒计时推进、断线宽限与结算。

公开接口：NewDuelConsentArbiter(cfg DuelConfig) *DuelConsentArbiter；Config() DuelConfig；SetFrame(frame int64) error；Invite(inviteNo int64, challengerID, opponentID string) (DuelContract, error)；Confirm(contractID, playerID string, requestNo int64) (DuelContract, error)；Cancel(contractID, playerID string, requestNo int64) (DuelContract, error)；Disconnect(contractID, playerID string) (DuelContract, error)；Reconnect(contractID, playerID string) (DuelContract, error)；AdvanceTo(frame int64) ([]DuelContract, error)；Settle(contractID string) (DuelContract, error)；Contract(contractID string) (DuelContract, bool)；ActiveFor(playerID string) (DuelContract, bool)；Stats() DuelStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 玩家标识必须非空且互不相同，邀请编号必须为正且不重复，重复使用返回 ErrDuplicateInvite；每名玩家只允许一份有效契约，已有待确认、倒计时或战斗中的契约时返回 ErrPlayerBusy。
2. Invite 创建待确认契约并记录创建帧号；两名参与者都能用 ActiveFor 查到同一份契约，无关玩家查不到。
3. Confirm 只接受契约参与者，其他玩家返回 ErrNotParticipant；仅一方确认时保持待确认，同一请求编号重复确认视为成功，已确认后换请求编号返回 ErrAlreadyConfirmed。
4. 双方确认必须在同一步切换到倒计时，记录确认帧、倒计时起始帧与结束帧；任何一方未确认都不得进入倒计时。
5. 邀请有效窗口按创建帧号计算，超过窗口后再确认返回 ErrInviteExpired，契约转为失效并释放双方的有效契约名额。
6. AdvanceTo 只允许帧号前进，倒退返回 ErrFrameBackwards 且状态不变；倒计时结束帧到达时切换为战斗中，待确认契约超过邀请窗口时转为失效，同一帧的迁移结果必须确定。
7. 待确认与倒计时阶段的契约可由任一参与者取消，取消后转为作废并释放双方名额；请求编号相同的重复取消视为成功，作废后再用另一请求编号取消返回 ErrNotActive。
8. 倒计时的最后一帧取消仍然作废，不得进入战斗；只有帧号真正到达结束帧且契约未被取消时才进入战斗（这一条是边界要求）。
9. 战斗中不能用 Cancel 结束，只能结算或断线；一方断线后契约保留到宽限结束，期间对手不能另开决斗，重连清除断线标记，宽限结束仍断线则契约作废。
10. 双方同时互相邀请时，按邀请编号较小的一份成立，另一份自动失效，不得出现两份同时有效或双方各持一份的结果。
11. Settle 只接受战斗中的契约，结算后转为已结算并释放双方名额；待确认、倒计时、已作废或已失效的契约结算返回 ErrNotFighting。
12. 快照必须保留当前帧、全部契约、已用邀请编号、双方确认请求编号与取消请求编号；恢复后倒计时结束帧与断线宽限帧必须沿用原值，不得重新计算；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：双方确认的两次写入必须一次生效，不能出现只记录一方就进入倒计时的中间态（原子）；每名玩家的有效契约数与倒计时长度都受上限约束，超限失败关闭（上限/预算）；确认与取消按请求编号幂等，重复请求不得改写首次结果（幂等）；倒计时与宽限的迁移只由帧号决定，任何调用顺序都必须得到同一迁移序列（确定性/帧序）。

请交回一次双方确认后的倒计时起止帧、一次倒计时取消的最终状态，以及邀请过期时双方有效契约数的变化。

## 运行方式

```bash
go test ./...
```

## 包信息

- module: `gsb/batch62-go-game-dev-12`
- package: `task`
- Go: 1.23，仅标准库
