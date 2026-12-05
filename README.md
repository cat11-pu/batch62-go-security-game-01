# batch62-go-game-dev-10

模块路径：`gsb/batch62-go-game-dev-10`
包名：`task`
实现文件：`gem_socket_arbiter.go`
用例目录：`tests/`

## 题面

一件装备镶入宝石后又被绑定，玩家尝试取出时界面提示孔位已经锁死；另一件装备的第一个孔镶入某种宝石后，同种的第二颗宝石仍被接受；同一操作编号先镶嵌再取出时，后到的取出把刚镶好的宝石又拿走，装备的取出次数出现负数。范围是 gsb/batch62-go-game-dev-10 的 gem_socket_arbiter.go，包名 task，核心类型 GemSocketArbiter，负责装备孔位、宝石登记、镶嵌、取出、损坏推进与快照恢复。

公开接口：NewGemSocketArbiter(cfg GemConfig) *GemSocketArbiter；Config() GemConfig；AddEquipment(id string, socketKinds []string) error；BindEquipment(id string) error；AddGem(gem Gem) error；SocketGem(opNo, equipmentID string, socketIndex int, gemID string) (OpResult, error)；ExtractGem(opNo, equipmentID string, socketIndex int) (OpResult, error)；Sockets(equipmentID string) ([]SocketView, bool)；Gem(gemID string) (GemView, bool)；Equipment(equipmentID string) (EquipmentInfo, bool)；Stats() GemStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 装备标识非空且不能重复，孔位类型列表不能为空，每个类型非空，孔位数不能超过 MaxSocketsPerEquipment；违反返回 ErrInvalidRequest，重复返回 ErrEquipmentExists，孔位序号从 0 开始。
2. 宝石标识与种类都必须非空且不能重复，重复返回 ErrGemExists；新登记的宝石处于未绑定、未损坏、未镶入状态。
3. BindEquipment 绑定装备，重复绑定按成功处理，未知装备返回 ErrEquipmentNotFound；绑定后的装备拒绝新的镶嵌并返回 ErrEquipmentBound，但允许取出已有宝石。
4. 镶嵌与取出都要求操作编号非空；操作编号全局只生效一次，同一编号重复提交返回首次结果且不改变任何装备、宝石或计数，插入与取出共用同一份操作记录。
5. 镶嵌按装备存在、孔位序号合法、孔位为空、装备未绑定、宝石存在、宝石未绑定、宝石未损坏的顺序校验，分别返回 ErrEquipmentNotFound、ErrSocketNotFound、ErrSocketOccupied、ErrEquipmentBound、ErrGemNotFound、ErrGemBound、ErrGemDamaged。
6. 宝石种类必须与孔位类型一致，不一致返回 ErrKindMismatch；类型校验先于同种唯一校验，即使该装备已经镶有同种宝石，类型不匹配也先报类型错误。
7. 同一装备内同种宝石至多一颗；已有同种宝石时再镶入返回 ErrGemAlreadySocketed，孔位、宝石与计数都不变。
8. 镶嵌成功时孔位记录宝石标识，宝石绑定到该装备，装备占用数与宝石镶入数同步增加；任何失败不得留下半完成的孔位或绑定。
9. 取出要求装备存在、孔位序号合法且孔位非空，分别返回 ErrEquipmentNotFound、ErrSocketNotFound、ErrSocketEmpty；绑定装备的取出仍然允许，从未绑定装备取出的宝石回到未绑定状态，从绑定装备取出的宝石保持绑定到原装备。
10. 每次成功取出都把该装备的取出计数加一；ExtractDamageEvery 为正数且取出计数达到其整数倍时，本次取出的宝石损坏，结果标记为损坏且不返还，宝石仍绑定原装备并移出孔位；其他情况宝石返还。
11. 快照必须保留装备与孔位类型、绑定状态、孔位占用、宝石绑定与损坏标记、取出计数以及操作记录；恢复后重复提交原操作编号仍返回缓存结果，新操作从原状态继续；空载荷或无法识别的载荷返回 ErrBadSnapshot。
12. Sockets 按孔位序号返回，Stats 返回装备数、孔位数、占用数、宝石数、镶入数、取出数、损坏数与操作数，Equipment 返回绑定、孔位数、占用数与取出计数，Config 返回构造时的孔位上限与损坏间隔。

硬约束：镶嵌与取出在单次操作内完成，孔位、宝石绑定与计数同时生效或同时不变（并发/原子）；装备孔位数与同装备同种宝石数都受上限约束，超限失败关闭（上限/预算）；损坏结果只由取出计数与损坏间隔决定，操作编号只生效一次（确定性/幂等）；装备、宝石、孔位与操作记录必须随快照往返（快照/恢复）。

验收时交回类型不匹配时孔位与宝石的状态、同一操作编号重复提交后的孔位占用，以及第二次取出触发损坏后的宝石归属与孔位内容。

## 运行方式

```bash
go test ./...
```
