# batch62-go-game-other-03

模块路径：`gsb/batch62-go-game-other-03`
包名：`task`
实现文件：`codex_unlock_journal.go`
用例目录：`tests/`

## 题面

图鉴页面出现几个可复现的错位：隐藏条目在第一次遭遇前就能被查到；隐藏条目第一次遭遇后直接跳到了已解锁，计数却还是 1；章节完成度把只发现未解锁的条目也算了进去；同一遭遇编号重复上报时计数被加了两次。范围是模块 gsb/batch62-go-game-other-03 的文件 codex_unlock_journal.go，包名 task，核心类型 CodexUnlockJournal，负责条目登记、遭遇累计、隐藏遮蔽与章节完成度整代刷新。条目状态只能沿未知、已发现、已解锁、已完成单向推进，任何一次遭遇都不能让状态回退。章节完成度用于页面展示，必须由一次刷新的完整结果替换，不能在遍历条目的过程中被读者看到中间值；同一遭遇编号的重放不能改变任何计数与状态。

公开接口：NewCodexUnlockJournal(cfg JournalConfig) *CodexUnlockJournal；Config() JournalConfig；RegisterEntry(entryID, chapter string, hidden bool, threshold int) error；RecordEncounter(encounterID, entryID string, frame uint64) (EntryState, error)；Entry(entryID string) (EntryView, error)；ChapterProgress(chapter string) (ChapterProgress, error)；RefreshChapter(chapter string) (ChapterProgress, error)；EncounterCount(entryID string) (int, error)；Stats() JournalStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 条目标识与章节标识不能为空，解锁阈值必须为正且不超过 MaxCountPerEntry；配置中 MaxCountPerEntry 与 MaxEncountersPerFrame 必须为正，否则登记返回 ErrInvalidRequest。
2. 同一条目标识只能登记一次，重复登记返回 ErrEntryExists；查询未登记条目返回 ErrEntryNotFound。
3. 隐藏条目在首次有效遭遇前不可查询，返回 ErrEntryHidden；非隐藏条目在遭遇前返回未知状态与零计数。
4. 每次有效遭遇把条目计数加一，计数不超过 MaxCountPerEntry；计数达到阈值时状态从已发现变为已解锁。
5. 隐藏条目首次有效遭遇只置为已发现，不跳过阈值直接解锁；解锁判定从下一次遭遇开始。
6. 同一遭遇编号只生效一次，重复上报返回当前状态且不增加计数；不同遭遇编号可以继续累加。
7. 计数达到 MaxCountPerEntry 时条目进入已完成，之后再遭遇不再增加计数。
8. 同一帧内有效遭遇数达到 MaxEncountersPerFrame 后，新的遭遇返回 ErrFrameBudget，不计数也不去重登记。
9. ChapterProgress 返回上一次刷新得到的完成度快照；从未刷新过的章节返回代次为零、总数与已解锁数都为零的结果；刷新只统计已解锁条目作为完成数，已发现未解锁仍计入总数但不计入完成数。
10. RefreshChapter 整代重算同一章节并让代次加一；刷新期间到达的新遭遇先记账，纳入下一次刷新；未登记任何条目的章节返回 ErrChapterNotFound；Stats 返回条目数、各状态条目数、有效遭遇数与章节数。
11. 快照保存条目状态、计数、已用遭遇编号、章节完成度与代次；恢复后重复遭遇仍被去重，代次继续递增；空载荷或不可识别载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：章节完成度整代替换，查询与刷新不能看到半更新结果（并发/原子）；遭遇编号去重是幂等的，同一编号重复到达只生效一次（幂等/顺序）；条目计数上限与单帧遭遇数都按配置执行，超限失败关闭（上限/预算）。

交回一份两个条目章节在刷新前后的完成度与代次，以及同一遭遇编号重复上报三次后的计数；只做本地实现，所有接口只用标准库。

## 运行方式

```bash
go test ./...
```
