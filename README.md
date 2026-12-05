# batch62-go-safety-vuln-10

模块路径：`gsb/batch62-go-safety-vuln-10`
包名：`task`
实现文件：`csv_formula_classifier.go`
用例目录：`tests/`

## 题面

表格导出服务在生成对外文件时连续出现公式注入漏洞：以等号、加号、减号或艾特符号开头的单元格被原样写出，接收方打开文件后直接执行了单元格里的公式；另一些值前面虽然带空格，打开后仍被当成公式；多行文本只有第一行被检查，后面的行照样触发。更麻烦的是，导出中途发现公式单元格后，已经写出的前半张表仍然留在文件里。需要在模块 `gsb/batch62-go-safety-vuln-10` 的文件 `csv_formula_classifier.go` 中实现包名 `task`、核心类型 `CsvFormulaClassifier` 的单元格分类器，负责公式识别、转义或整体拒绝、原始值保留与导出统计。

公开接口：NewCsvFormulaClassifier(policy FormulaPolicy) *CsvFormulaClassifier；Policy() FormulaPolicy；ValidatePolicy(policy FormulaPolicy) error；Classify(value string) (CellVerdict, error)；ClassifyCell(cell CellSpec) (CellVerdict, error)；EscapeValue(value string) (string, error)；Load(cells []CellSpec) error；Export() (ExportResult, error)；Original(row, column int) (string, bool)；Stats() ExportStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 策略校验：Mode 只能是 escape 或 reject；LeadChars 非空且不含空白；EscapePrefix 非空且不含换行与分隔符；MaxCellBytes 与 MaxCells 必须为正；策略不合法时装载、分类与导出都返回 ErrInvalidPolicy。
2. 单元格坐标不得为负，同一坐标不得重复；单格字节数超过 MaxCellBytes 返回 ErrCellTooLarge；单元格总数超过 MaxCells 返回 ErrTooManyCells；整批校验通过前不得改动已装载内容。
3. 公式判定只看每一行的首个有效字符：行首空格与制表符跳过，第一个非空白字符属于 LeadChars 即判为公式；显式引用状态不豁免公式判定。
4. 多行字段以换行拆行，每一行的行首分别判定；任意一行判为公式，整个单元格按公式单元格计数。
5. escape 模式下，对每个判为公式的行在该行行首插入 EscapePrefix；已经带有 EscapePrefix 且其后紧跟公式字符的行不再重复插入；插入只改变导出视图。
6. reject 模式下，只要存在一个公式单元格就返回 ErrFormulaRejected，整次导出不产生任何行；不得先写出部分内容再报错。
7. 导出结果按行号升序、同一行按列号升序组织；每行只包含该行已装载的单元格，Output 与 FormulaCells、EscapedCells 必须一致。
8. 需要时对输出加引号包裹：取值包含分隔符、双引号或换行，或显式引用，或首尾有空白时必须整体加引号，内部双引号成对转义。
9. Original 始终返回装载时的原始值，转义与引号只存在于导出结果；未知坐标返回 false。
10. Stats 统计装载次数、导出次数、被拒绝导出数、公式单元格数与转义单元格数；Reset 清空已装载单元格与统计，但保留策略。
11. 快照必须保留策略、全部原始单元格与统计；恢复后再次导出必须得到与恢复前一致的输出；空载荷或无法识别的载荷返回 ErrBadSnapshot，现有内容保持不变。
12. 同一分类器被并发调用时，装载与导出必须看到一致的状态；单次导出要么全部成功，要么不改变任何结果。

硬约束：整表导出按全有或全无处理，拒绝时不得留下部分行（原子）；公式判定只由每行首个有效字符、引用状态与策略决定，同一输入必须得到同一结论（确定性）；单元格字节数、单元格总数与公式转义都有明确上限（上限/预算）；策略、原始单元格与统计必须随快照往返，转义不得回写原始值（快照/恢复）。

请交回前导空白单元格的判定、多行字段各行的转义位置，以及 reject 模式下整表未写出的证据。

## 运行方式

```bash
go test ./...
```
