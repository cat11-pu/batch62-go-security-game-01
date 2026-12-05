# batch62-go-safety-vuln-04

模块路径：`gsb/batch62-go-safety-vuln-04`
包名：`task`
实现文件：`content_type_verdict.go`
用例目录：`tests/`

## 题面

返回内容的类型裁决模块 gsb/batch62-go-safety-vuln-04 的 content_type_verdict.go 中，核心类型 ContentTypeVerdict 负责把声明类型、字节前缀嗅探结果与调用方期望类型三者放在一起裁决，并给出内联、下载或拒绝的处置。线上出现过声明为图片但字节以脚本开头的内容被内联、关闭嗅探且没有声明的内容被内联、以及同一内容在不同调用方期望下类型结论矛盾。处置必须可复现、可解释，无法确定时失败关闭。

公开接口：NewContentTypeVerdict(cfg VerdictConfig) *ContentTypeVerdict；Config() VerdictConfig；Normalize(raw string) (MediaType, error)；Sniff(prefix []byte) string；IsExecutable(mediaType string) bool；Stricter(a, b string) string；Decide(req VerdictRequest) (Verdict, error)；DecideAll(reqs []VerdictRequest) ([]Verdict, error)；Stats() VerdictStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 声明类型解析必须去掉空白并忽略大小写，裸类型保留主类型与子类型，字符集参数单独归一；缺少斜杠、空主类型、空子类型或含非法字符的声明返回 ErrInvalidDeclaration。
2. 同一字符集参数重复且取值冲突时丢弃字符集但保留裸类型；其他未知参数不参与裁决；声明为空表示没有声明。字符集声明与字节前缀的字节序标记不符时按声明失效处理，字符集回落到默认值。
3. Sniff 只检查前缀固定字节数，先识别脚本、HTML、SVG 与可执行文件标记，再识别图片与 PDF；超过配置嗅探长度的字节一律忽略，同一前缀必须得到同一结果。
4. 嗅探长度来自配置，非正值按默认值处理；默认字符集也来自配置，字符集缺失且类型为文本时使用默认字符集。
5. IsExecutable 覆盖 HTML、SVG、脚本与可执行类型；Stricter 返回两个类型中处置更严格的一方，相同时返回归一后的共同类型。
6. 声明与嗅探都存在且不一致时按更严格一方裁决；声明为文本但字节前缀含可执行标记时同样按更严格的嗅探结果处置；声明缺失且允许嗅探时使用嗅探结果；都没有可用结果时按 application/octet-stream 下载。
7. 禁止嗅探时只使用声明类型，不得回退到嗅探结果；声明缺失且禁止嗅探时按下载处理而不是内联，也不得凭前缀猜测类型。
8. 可执行类型一律下载，即使调用方期望也是可执行类型；可安全内联的图片、PDF、纯文本与 JSON 才允许内联。
9. 调用方期望类型只影响处置，不改变最终类型裁决：期望与最终类型一致时保持原处置，不一致时降为下载；同一类型在不同期望下允许处置不同，但类型结论必须一致。
10. 严格模式下声明与嗅探不一致时直接拒绝；非严格模式只降级为下载；拒绝必须不产生类型结论之外的部分写入。
11. 同一实例的并发决定必须原子更新统计，32 个并发决定只能各计一次；批量决定遇到错误时返回已完成的结论和第一个错误。
12. 快照必须保存配置、统计与判定所需的计数状态；恢复后配置与统计与快照一致，新的决定从恢复后的状态继续计数；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：声明、嗅探与期望三者的裁决必须保守且确定，同一前缀在任意并发顺序下不得出现两种类型结论；统计与单条决定在同一临界区内完成（并发/原子）；禁止嗅探与严格模式的失败必须关闭而不是回退（失败关闭）；快照往返不得丢失配置或统计（快照/恢复）。

请交回声明与嗅探冲突时的类型与处置、禁用嗅探且无声明时的处置，以及同一内容在两种期望下的类型结论是否一致。

## 运行方式

```bash
go test ./...
```
