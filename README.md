# batch62-go-game-dev-11

模块路径：`gsb/batch62-go-game-dev-11`
包名：`task`
实现文件：`item_binding_registry.go`
用例目录：`tests/`

## 题面

同一账号下的物品在装备之后仍能被另一个角色转移走，账号共享领取把最初的绑定来源改写成了空值，物品销毁后新的物品又拿到了同一个实例编号。物品需要一套不可回退的绑定登记：注册时只记录归属，真正绑定由来源事件触发，触发点一旦确定就不能改写，绑定后的跨角色流转只能通过同账号共享领取完成。范围是模块 `gsb/batch62-go-game-dev-11` 的文件 `item_binding_registry.go`，包名 `task`，核心类型 `ItemBindingRegistry`，负责玩家账号归属、物品实例分配、绑定触发、账号共享、活动占用与销毁留档。

公开接口：NewItemBindingRegistry(cfg BindingConfig) *ItemBindingRegistry；Config() BindingConfig；SetFrame(frame int64) error；RegisterPlayer(playerID, accountID string) error；RegisterItem(itemID, holderID string) (ItemState, error)；Bind(itemID, eventID, trigger string) (ItemState, error)；ClaimShared(itemID, playerID string) (ItemState, error)；ClaimAll(accountID, playerID string) ([]ItemState, error)；Transfer(itemID, toPlayerID string) (ItemState, error)；LockForActivity(itemID, activityID string) (ItemState, error)；ReleaseActivity(itemID, activityID string) (ItemState, error)；DestroyItem(itemID string) error；State(itemID string) (ItemState, bool)；Stats() BindingStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 玩家标识与账号标识都必须非空；同一玩家重复登记到同一账号视为成功，登记到另一账号返回 ErrPlayerInAnotherAccount。
2. 物品标识与持有人必须非空，重复注册返回 ErrItemExists，持有人未登记返回 ErrPlayerNotFound；实例号从 1 开始按注册顺序递增，每个账号的活动物品数受 MaxItemsPerAccount 限制，超限返回 ErrItemBudget 且不占用实例号。
3. 未绑定物品的普通转移只改变当前位置归属，不产生绑定；接收方属于另一账号时，物品的账号归属随接收方改变。
4. Bind 只在未绑定状态成立，绑定后状态为已绑定并记录触发点与当前帧号；同一事件编号重复提交必须幂等，触发点、绑定帧与实例号保持首次值；事件编号被用于另一物品或另一触发点时返回 ErrEventConflict。
5. 已绑定物品不能再走普通转移，返回 ErrBoundTransfer；账号共享领取用于同账号不同角色之间改变当前位置，领取后状态为账号共享，跨账号领取返回 ErrCrossAccount，未绑定物品领取返回 ErrNotBound。
6. 账号共享领取不改变绑定触发点，只改变当前位置归属，记录仍必须能指回最初的触发来源。
7. ClaimAll 把一个账号内所有已绑定、尚未共享且未被活动占用的物品按绑定帧号升序领取，同一帧内按实例号升序；锁定物品跳过而不是报错，返回顺序必须与这个全序一致。
8. 活动占用优先于绑定与转移判定：物品被占用时，任何转移与共享领取都返回 ErrItemLocked；解锁必须带上占用它的活动标识，标识不符返回 ErrActivityMismatch。
9. 销毁只能作用于未销毁且未被占用的物品；销毁已绑定物品时保留绑定记录为只读，实例号不释放，销毁数增加而活动物品数减少。
10. 快照必须保留玩家归属、实例号、首次绑定事件、绑定帧、共享状态、占用与销毁标记；恢复后继续注册时实例号从快照中的下一个可用值继续，不得回到 1。
11. Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。
12. 统计返回玩家数、活动物品数、已绑定数、账号共享数、占用数与销毁数；同一物品只能处于未绑定、已绑定或账号共享之一。

硬约束：绑定触发判定、归属写入与事件登记必须在同一步完成，失败不留下半绑定状态（原子）；同一绑定事件只结算一次，重复提交不得改写首次结果（幂等）；共享领取按绑定帧号与实例号形成全序，任何调用顺序都必须得到同一顺序（顺序）；活动物品数受上限约束，超限失败关闭（上限/预算）。

请交回一次装备触发后的绑定记录、一次同账号共享领取前后的归属，以及账号内多件绑定物品的全序领取结果。

## 运行方式

```bash
go test ./...
```

## 包信息

- module: `gsb/batch62-go-game-dev-11`
- package: `task`
- Go: 1.23，仅标准库
