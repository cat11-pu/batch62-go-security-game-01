# batch62-go-game-render-05

模块路径：`gsb/batch62-go-game-render-05`
包名：`task`
实现文件：`ui_clip_hierarchy.go`
用例目录：`tests/`

## 题面

界面嵌套裁剪在画面放大后出现整块内容消失，两个相邻面板的接缝处还多出半像素的缝隙；同一棵节点树两次提交得到的绘制项次序不同，超过单帧数量的部分也不是按稳定次序截断。父节点裁剪被压成空面积后，子节点仍然被逐个求交，统计里的访问数与实际可见内容对不上；同一节点在两次提交中被排到不同的层号，截断时前后两条绘制项互换位置。范围是 `gsb/batch62-go-game-render-05` 的 `ui_clip_hierarchy.go`，包名 `task`，核心类型 `UiClipHierarchy`，负责节点登记、父子裁剪求交、像素吸附、空裁剪剔除和绘制项提交。

公开接口：NewUiClipHierarchy(grid float64) (*UiClipHierarchy, error)；Grid() float64；AddNode(id, parent string, layer int, bounds, clip Rect) error；RemoveNode(id string) error；SetItemLimit(n int) error；Build() ([]DrawItem, error)；EffectiveClip(id string) (Rect, bool, error)；DrawItems() []DrawItem；Stats() ClipStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

需要落地的行为：
1. 像素网格必须为正，否则构造失败并返回 ErrInvalidRequest；Grid 返回构造时的网格。
2. 节点标识非空且不得重复，重复返回 ErrNodeExists；父节点必须已登记，未知父节点返回 ErrNodeNotFound。
3. 节点边界宽高不得为负，裁剪宽高也不得为负；负值返回 ErrInvalidRequest，宽松或严格按同一口径处理；零宽或零高的边界允许登记，但按第 8 条处理。
4. 有效裁剪等于节点自身裁剪与全部祖先有效裁剪的交集，再按像素网格向内吸附，向外取整不得扩大裁剪。
5. 相邻裁剪只在边界点相接时交集为空，不因吸附把边界扩成重叠，也不生成绘制项。
6. 有效裁剪为空时整棵子树不再参与求交，子节点一次也不被访问；统计中记为剔除。
7. 节点绘制矩形等于自身边界与有效裁剪的交集再向内吸附；交集为空时该节点不生成绘制项，但子节点仍参与遍历。
8. 宽度或高度为零的节点不生成绘制项但仍参与树遍历，其子节点照常求交。
9. 绘制项先按层号升序，再按节点登记序号升序稳定排序；层号与登记序号都相同的次序不得交换。
10. 单帧绘制项数量有上限，上限为零表示不限制；超出时按稳定次序保留前若干条，并统计丢弃数量。
11. 移除节点同时移除其全部后代；未知节点返回 ErrNodeNotFound；移除后其标识可以被重新登记，Build 与 EffectiveClip 对未知节点返回 ErrNodeNotFound。
12. 快照保留节点树、单帧上限与最近一次绘制项；恢复后重新提交得到相同结果，未知载荷或网格不一致的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一节点树与同一像素网格产生逐项相同的绘制项次序（确定性/顺序）；单帧绘制项数量有上限，超出按稳定次序只保留前若干条（上限/预算）；节点树、裁剪栈与已提交绘制项必须随快照往返（快照/恢复）；并发提交不得读到半棵节点树（并发/原子）。

请交回两次提交的绘制项序列、上限截断后的保留清单，以及快照恢复后重新提交的结果。

## 运行方式

```bash
go test ./...
```
