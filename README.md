# batch62-go-game-dev-09

模块路径：`gsb/batch62-go-game-dev-09`
包名：`task`
实现文件：`mail_attachment_warden.go`
用例目录：`tests/`

## 题面

玩家离线期间积压的邮件集中到达后，一封带两个附件的邮件只被领走其中一个，另一个仍挂在邮件上；另一名玩家背包只剩一个空位，整封领取却显示成功，同一物品被记到两处；过期清理执行后，已经领走的附件又按寄件人返还了一遍。范围是 gsb/batch62-go-game-dev-09 的 mail_attachment_warden.go，包名 task，核心类型 MailAttachmentWarden，负责邮件投递、已读标记、整封领取、批量领取、过期返还与快照恢复。

公开接口：NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden；Config() MailConfig；Deliver(mail MailEntry) error；MarkRead(mailID string) error；Claim(mailID, claimNo string) (ClaimResult, error)；ClaimBatch(claimNo string, mailIDs []string) (BatchClaimResult, error)；Expire(nowSeq int) ([]ExpiredMail, error)；Mailbox() []MailEntry；Backpack() []Attachment；Returned(sender string) []Attachment；FreeSlots() int；Find(mailID string) (MailEntry, bool)；Stats() MailStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 邮件标识、寄件人标识、到达序号必须为正，附件条目标识非空且数量为正，过期序号不得为负；违反返回 ErrInvalidRequest，重复邮件标识返回 ErrMailExists。
2. 邮件名额已满时新邮件被拒绝并返回 ErrMailboxFull，不挤掉最旧的未读邮件，也不改变邮箱内容。
3. MarkRead 要求邮件存在，未知邮件返回 ErrMailNotFound；重复标记同一邮件按成功处理，已读状态保持。
4. 未读邮件不能领取，返回 ErrMailNotRead；领取不改变已读状态，已读邮件领取后仍留在邮箱并保持只读可见。
5. 领取前先按整封附件数校验背包空位，任一附件放不下就整封不领取并返回 ErrInsufficientSlots，背包、邮件与统计都不变。
6. 空位足够时整封附件在一次操作内全部转入背包，邮件标记为已领取；背包按物品标识排序，空位按附件条目数扣减。
7. 领取编号在单封领取内幂等：同一编号重复提交返回首次结果且不新增物品；同一编号用于另一封邮件返回 ErrClaimConflict；已领取邮件用新编号再次领取返回 ErrMailAlreadyClaimed。
8. 批量领取按邮件到达序号逐封尝试，每封独立结算；前面成功的邮件不因后面失败而回滚，失败的邮件记入跳过清单并继续处理其余邮件。
9. 过期清理只处理过期序号大于零且不晚于当前序号的邮件；未领取邮件删除并把仍存在的附件按寄件人返还，返还清单按物品标识排序，邮件名额随删除释放。
10. 已领取邮件过期时直接删除，不再返还任何附件，已领取部分不得重复生成；过期序号为零的邮件永不过期。
11. 快照必须保留邮件及其已读与领取状态、背包条目、各寄件人返还清单、领取编号记录与配置；恢复后重复提交原领取编号仍返回缓存结果，下一次正常领取从原状态继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
12. Mailbox 按到达序号升序返回，Backpack 与 Returned 按物品标识排序；Stats 返回邮件数、未读数、已领取邮件数、背包条目数、空闲位、领取次数、返还附件数与过期邮件数，Config 返回构造时的名额与背包大小。

硬约束：整封附件的领取与背包变更在同一临界区内完成，空位不足时不得留下半领取状态（并发/原子）；同一领取编号只生效一次，批量领取按到达序号处理（幂等/顺序）；邮件名额与背包空位都受上限约束，超限必须失败关闭（上限/预算）；邮件状态、背包、返还清单与领取记录必须随快照往返（快照/恢复）。

验收时交回一封多附件邮件在空位不足时的背包与邮件状态、同一领取编号重复提交后的物品数量，以及过期清理后寄件人收到的附件清单。

## 运行方式

```bash
go test ./...
```
