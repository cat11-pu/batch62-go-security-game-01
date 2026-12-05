package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Errors reported while validating policies, loading cells and exporting rows.
var (
	ErrInvalidPolicy   = errors.New("invalid export policy")
	ErrInvalidCell     = errors.New("invalid cell")
	ErrCellTooLarge    = errors.New("cell exceeds the byte limit")
	ErrTooManyCells    = errors.New("cell budget exhausted")
	ErrFormulaRejected = errors.New("formula cell rejected by policy")
	ErrEmptyExport     = errors.New("no cells loaded")
	ErrBadSnapshot     = errors.New("malformed csv export snapshot")
)

// Export modes understood by the classifier.
const (
	ModeEscape = "escape"
	ModeReject = "reject"
)

const snapshotVersion = 1

// FormulaPolicy carries the recognition and escaping rules for one export.
type FormulaPolicy struct {
	LeadChars    string
	EscapePrefix string
	Mode         string
	Separator    rune
	MaxCellBytes int
	MaxCells     int
}

// CellSpec is one loaded cell and its source coordinates.
type CellSpec struct {
	Row    int
	Column int
	Value  string
	Quoted bool
}

// CellVerdict reports the formula classification of one cell.
type CellVerdict struct {
	Row            int
	Column         int
	Formula        bool
	Escaped        bool
	AlreadyEscaped bool
	Output         string
	Lines          int
}

// ExportResult carries the exported rows and their formula totals.
type ExportResult struct {
	Rows         int
	Cells        int
	FormulaCells int
	EscapedCells int
	Output       [][]string
}

// ExportStats reports load, export and rejection totals.
type ExportStats struct {
	Loads        int
	Exports      int
	Rejected     int
	FormulaCells int
	EscapedCells int
}

// CsvFormulaClassifier owns the loaded cells and the export policy.
type CsvFormulaClassifier struct {
	policy FormulaPolicy
	cells  []CellSpec
	index  map[[2]int]string
	stats  ExportStats
	mu     sync.Mutex
}

type csvFormulaSnapshot struct {
	Version int           `json:"version"`
	Policy  FormulaPolicy `json:"policy"`
	Cells   []CellSpec    `json:"cells"`
	Stats   ExportStats   `json:"stats"`
}

// NewCsvFormulaClassifier builds an empty classifier with the given policy.
func NewCsvFormulaClassifier(policy FormulaPolicy) *CsvFormulaClassifier {
	return &CsvFormulaClassifier{
		policy: policy,
		index:  map[[2]int]string{},
	}
}

// Policy returns the policy the classifier was built with.
func (c *CsvFormulaClassifier) Policy() FormulaPolicy {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.policy
}

// ValidatePolicy reports whether one policy is usable for loading and export.
func (c *CsvFormulaClassifier) ValidatePolicy(policy FormulaPolicy) error {
	return validatePolicy(policy)
}

func validatePolicy(policy FormulaPolicy) error {
	if policy.Mode != ModeEscape && policy.Mode != ModeReject {
		return ErrInvalidPolicy
	}
	if policy.LeadChars == "" {
		return ErrInvalidPolicy
	}
	for _, r := range policy.LeadChars {
		if unicode.IsSpace(r) {
			return ErrInvalidPolicy
		}
	}
	if policy.EscapePrefix == "" {
		return ErrInvalidPolicy
	}
	if strings.ContainsAny(policy.EscapePrefix, "\n\r") {
		return ErrInvalidPolicy
	}
	if strings.ContainsRune(policy.EscapePrefix, policy.Separator) {
		return ErrInvalidPolicy
	}
	if policy.MaxCellBytes <= 0 || policy.MaxCells <= 0 {
		return ErrInvalidPolicy
	}
	return nil
}

// Classify reports whether one raw value would be treated as a formula cell.
func (c *CsvFormulaClassifier) Classify(value string) (CellVerdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validatePolicy(c.policy); err != nil {
		return CellVerdict{}, err
	}
	return c.classifyValue(value), nil
}

// ClassifyCell reports the verdict for one cell with coordinates.
func (c *CsvFormulaClassifier) ClassifyCell(cell CellSpec) (CellVerdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validatePolicy(c.policy); err != nil {
		return CellVerdict{}, err
	}
	verdict := c.classifyValue(cell.Value)
	verdict.Row = cell.Row
	verdict.Column = cell.Column
	return verdict, nil
}

func (c *CsvFormulaClassifier) classifyValue(value string) CellVerdict {
	lines := strings.Split(value, "\n")
	verdict := CellVerdict{Lines: len(lines)}
	view := make([]string, len(lines))
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		formula := false
		alreadyEscaped := false
		if trimmed != "" {
			first, _ := utf8.DecodeRuneInString(trimmed)
			if strings.ContainsRune(c.policy.LeadChars, first) {
				formula = true
			}
			if strings.HasPrefix(trimmed, c.policy.EscapePrefix) {
				rest := trimmed[len(c.policy.EscapePrefix):]
				if rest != "" {
					next, _ := utf8.DecodeRuneInString(rest)
					if strings.ContainsRune(c.policy.LeadChars, next) {
						alreadyEscaped = true
					}
				}
			}
		}
		if formula {
			verdict.Formula = true
		}
		if alreadyEscaped {
			verdict.AlreadyEscaped = true
		}
		out := line
		if c.policy.Mode == ModeEscape && formula && !alreadyEscaped {
			out = c.policy.EscapePrefix + line
			verdict.Escaped = true
		}
		view[i] = out
	}
	verdict.Output = strings.Join(view, "\n")
	return verdict
}

// EscapeValue returns the export view of one value under the current policy.
func (c *CsvFormulaClassifier) EscapeValue(value string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validatePolicy(c.policy); err != nil {
		return "", err
	}
	return c.classifyValue(value).Output, nil
}

// Load validates and stores one whole set of cells.
func (c *CsvFormulaClassifier) Load(cells []CellSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validatePolicy(c.policy); err != nil {
		return err
	}
	if len(cells) > c.policy.MaxCells {
		return ErrTooManyCells
	}
	seen := make(map[[2]int]struct{}, len(cells))
	for _, cell := range cells {
		if cell.Row < 0 || cell.Column < 0 {
			return ErrInvalidCell
		}
		if len(cell.Value) > c.policy.MaxCellBytes {
			return ErrCellTooLarge
		}
		key := [2]int{cell.Row, cell.Column}
		if _, ok := seen[key]; ok {
			return ErrInvalidCell
		}
		seen[key] = struct{}{}
	}

	loaded := make([]CellSpec, len(cells))
	copy(loaded, cells)
	index := make(map[[2]int]string, len(loaded))
	for _, cell := range loaded {
		index[[2]int{cell.Row, cell.Column}] = cell.Value
	}
	c.cells = loaded
	c.index = index
	c.stats.Loads++
	return nil
}

type preparedCell struct {
	cell    CellSpec
	verdict CellVerdict
}

// Export writes the loaded cells under the current policy.
func (c *CsvFormulaClassifier) Export() (ExportResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validatePolicy(c.policy); err != nil {
		return ExportResult{}, err
	}
	if len(c.cells) == 0 {
		return ExportResult{}, ErrEmptyExport
	}

	prepared := make([]preparedCell, 0, len(c.cells))
	formulaCells := 0
	for _, cell := range c.cells {
		verdict := c.classifyValue(cell.Value)
		verdict.Row = cell.Row
		verdict.Column = cell.Column
		if verdict.Formula {
			formulaCells++
		}
		prepared = append(prepared, preparedCell{cell: cell, verdict: verdict})
	}

	if c.policy.Mode == ModeReject && formulaCells > 0 {
		c.stats.Rejected++
		return ExportResult{}, ErrFormulaRejected
	}

	sort.SliceStable(prepared, func(i, j int) bool {
		if prepared[i].cell.Row != prepared[j].cell.Row {
			return prepared[i].cell.Row < prepared[j].cell.Row
		}
		return prepared[i].cell.Column < prepared[j].cell.Column
	})

	output := make([][]string, 0)
	escapedCells := 0
	for i, item := range prepared {
		if i == 0 || item.cell.Row != prepared[i-1].cell.Row {
			output = append(output, []string{})
		}
		view := item.verdict.Output
		if item.verdict.Escaped {
			escapedCells++
		}
		if needsQuotes(view, item.cell.Quoted, c.policy.Separator) {
			view = quoteValue(view)
		}
		output[len(output)-1] = append(output[len(output)-1], view)
	}

	result := ExportResult{
		Rows:         len(output),
		Cells:        len(c.cells),
		FormulaCells: formulaCells,
		EscapedCells: escapedCells,
		Output:       output,
	}
	c.stats.Exports++
	c.stats.FormulaCells += formulaCells
	c.stats.EscapedCells += escapedCells
	return result, nil
}

func needsQuotes(value string, forced bool, separator rune) bool {
	if forced {
		return true
	}
	if value == "" {
		return false
	}
	if strings.ContainsRune(value, separator) {
		return true
	}
	if strings.ContainsAny(value, "\"\n\r") {
		return true
	}
	first, _ := utf8.DecodeRuneInString(value)
	if unicode.IsSpace(first) {
		return true
	}
	last, _ := utf8.DecodeLastRuneInString(value)
	if unicode.IsSpace(last) {
		return true
	}
	return false
}

func quoteValue(value string) string {
	return "\"" + strings.ReplaceAll(value, "\"", "\"\"") + "\""
}

// Original returns the stored raw value of one cell.
func (c *CsvFormulaClassifier) Original(row, column int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.index[[2]int{row, column}]
	return value, ok
}

// Stats reports load, export and rejection totals.
func (c *CsvFormulaClassifier) Stats() ExportStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Reset clears loaded cells and counters while keeping the policy.
func (c *CsvFormulaClassifier) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cells = nil
	c.index = map[[2]int]string{}
	c.stats = ExportStats{}
}

// Snapshot exports the policy, loaded cells and counters.
func (c *CsvFormulaClassifier) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cells := make([]CellSpec, len(c.cells))
	copy(cells, c.cells)
	snapshot := csvFormulaSnapshot{
		Version: snapshotVersion,
		Policy:  c.policy,
		Cells:   cells,
		Stats:   c.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the classifier state from a snapshot.
func (c *CsvFormulaClassifier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot csvFormulaSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return err
	}

	cells := make([]CellSpec, len(snapshot.Cells))
	copy(cells, snapshot.Cells)
	index := make(map[[2]int]string, len(cells))
	for _, cell := range cells {
		index[[2]int{cell.Row, cell.Column}] = cell.Value
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.policy = snapshot.Policy
	c.cells = cells
	c.index = index
	c.stats = snapshot.Stats
	return nil
}

func validateSnapshot(snapshot csvFormulaSnapshot) error {
	if err := validatePolicy(snapshot.Policy); err != nil {
		return ErrBadSnapshot
	}
	if len(snapshot.Cells) > snapshot.Policy.MaxCells {
		return ErrBadSnapshot
	}
	seen := make(map[[2]int]struct{}, len(snapshot.Cells))
	for _, cell := range snapshot.Cells {
		if cell.Row < 0 || cell.Column < 0 {
			return ErrBadSnapshot
		}
		if len(cell.Value) > snapshot.Policy.MaxCellBytes {
			return ErrBadSnapshot
		}
		key := [2]int{cell.Row, cell.Column}
		if _, ok := seen[key]; ok {
			return ErrBadSnapshot
		}
		seen[key] = struct{}{}
	}
	return nil
}
