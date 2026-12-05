package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-10"
)

func baseFormulaPolicy() impl.FormulaPolicy {
	return impl.FormulaPolicy{
		LeadChars:    "=+-@",
		EscapePrefix: "'",
		Mode:         impl.ModeEscape,
		Separator:    ',',
		MaxCellBytes: 64,
		MaxCells:     16,
	}
}

func newClassifier() *impl.CsvFormulaClassifier {
	return impl.NewCsvFormulaClassifier(baseFormulaPolicy())
}

func mustLoadCells(t *testing.T, c *impl.CsvFormulaClassifier, cells []impl.CellSpec) {
	t.Helper()
	if err := c.Load(cells); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
}

func TestPolicyValidation(t *testing.T) {
	badMode := baseFormulaPolicy()
	badMode.Mode = "sanitize"
	if err := impl.NewCsvFormulaClassifier(badMode).Load([]impl.CellSpec{{Value: "x"}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("bad mode error = %v, want ErrInvalidPolicy", err)
	}
	badLeads := baseFormulaPolicy()
	badLeads.LeadChars = ""
	if err := impl.NewCsvFormulaClassifier(badLeads).Load([]impl.CellSpec{{Value: "x"}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("empty lead chars error = %v, want ErrInvalidPolicy", err)
	}
	badPrefix := baseFormulaPolicy()
	badPrefix.EscapePrefix = ""
	if err := impl.NewCsvFormulaClassifier(badPrefix).Load([]impl.CellSpec{{Value: "x"}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("empty escape prefix error = %v, want ErrInvalidPolicy", err)
	}
}

func TestClassifyPlainAndLeadValues(t *testing.T) {
	c := newClassifier()
	cases := map[string]bool{
		"":        false,
		"hello":   false,
		"SUM(A1)": false,
		"=1+1":    true,
		"+1":      true,
		"-1":      true,
		"@cmd":    true,
	}
	for value, want := range cases {
		verdict, err := c.Classify(value)
		if err != nil {
			t.Fatalf("Classify(%q) error = %v, want nil", value, err)
		}
		if verdict.Formula != want {
			t.Fatalf("Classify(%q).Formula = %v, want %v", value, verdict.Formula, want)
		}
	}
}

func TestClassifyQuotedFormulaCell(t *testing.T) {
	c := newClassifier()
	verdict, err := c.ClassifyCell(impl.CellSpec{Row: 0, Column: 0, Value: "=1+1", Quoted: true})
	if err != nil {
		t.Fatalf("ClassifyCell error = %v, want nil", err)
	}
	if !verdict.Formula || !verdict.Escaped {
		t.Fatalf("verdict = %+v, want a quoted formula cell to stay a formula cell", verdict)
	}
}

func TestEscapeValueAddsPrefix(t *testing.T) {
	c := newClassifier()
	escaped, err := c.EscapeValue("=1+1")
	if err != nil {
		t.Fatalf("EscapeValue error = %v, want nil", err)
	}
	if escaped != "'=1+1" {
		t.Fatalf("EscapeValue(=1+1) = %q, want %q", escaped, "'=1+1")
	}
	plain, err := c.EscapeValue("hello")
	if err != nil {
		t.Fatalf("EscapeValue error = %v, want nil", err)
	}
	if plain != "hello" {
		t.Fatalf("EscapeValue(hello) = %q, want unchanged", plain)
	}
}

func TestLoadValidatesCoordinates(t *testing.T) {
	c := newClassifier()
	if err := c.Load([]impl.CellSpec{{Row: -1, Column: 0, Value: "x"}}); !errors.Is(err, impl.ErrInvalidCell) {
		t.Fatalf("negative row error = %v, want ErrInvalidCell", err)
	}
	duplicate := []impl.CellSpec{
		{Row: 0, Column: 0, Value: "a"},
		{Row: 0, Column: 0, Value: "b"},
	}
	if err := c.Load(duplicate); !errors.Is(err, impl.ErrInvalidCell) {
		t.Fatalf("duplicate coordinate error = %v, want ErrInvalidCell", err)
	}
}

func TestLoadRejectsOversizeCell(t *testing.T) {
	c := newClassifier()
	value := strings.Repeat("a", 65)
	if err := c.Load([]impl.CellSpec{{Row: 0, Column: 0, Value: value}}); !errors.Is(err, impl.ErrCellTooLarge) {
		t.Fatalf("oversize cell error = %v, want ErrCellTooLarge", err)
	}
}

func TestLoadRejectsTooManyCells(t *testing.T) {
	c := newClassifier()
	cells := make([]impl.CellSpec, 17)
	for i := range cells {
		cells[i] = impl.CellSpec{Row: i, Column: 0, Value: "x"}
	}
	if err := c.Load(cells); !errors.Is(err, impl.ErrTooManyCells) {
		t.Fatalf("too many cells error = %v, want ErrTooManyCells", err)
	}
}

func TestLoadIsAtomic(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{
		{Row: 0, Column: 0, Value: "a"},
		{Row: 1, Column: 0, Value: "b"},
	})
	bad := []impl.CellSpec{
		{Row: 0, Column: 0, Value: "c"},
		{Row: 1, Column: 0, Value: "d"},
		{Row: 2, Column: 0, Value: "e"},
		{Row: 2, Column: 0, Value: "f"},
	}
	if err := c.Load(bad); !errors.Is(err, impl.ErrInvalidCell) {
		t.Fatalf("bad reload error = %v, want ErrInvalidCell", err)
	}
	result, err := c.Export()
	if err != nil {
		t.Fatalf("Export after bad reload error = %v, want nil", err)
	}
	if result.Cells != 2 || len(result.Output) != 2 {
		t.Fatalf("export after bad reload = %+v, want the two previously loaded cells", result)
	}
}

func TestExportEscapeMode(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{
		{Row: 0, Column: 0, Value: "=1+1"},
		{Row: 0, Column: 1, Value: "plain"},
		{Row: 1, Column: 0, Value: "hello"},
	})
	result, err := c.Export()
	if err != nil {
		t.Fatalf("Export error = %v, want nil", err)
	}
	if result.Cells != 3 || result.FormulaCells != 1 || result.EscapedCells != 1 {
		t.Fatalf("result = %+v, want three cells with one formula and one escape", result)
	}
	if len(result.Output) != 2 || result.Output[0][0] != "'=1+1" || result.Output[0][1] != "plain" {
		t.Fatalf("output = %v, want the escaped first cell and the plain second cell", result.Output)
	}
}

func TestExportRejectModeIsAtomic(t *testing.T) {
	policy := baseFormulaPolicy()
	policy.Mode = impl.ModeReject
	c := impl.NewCsvFormulaClassifier(policy)
	mustLoadCells(t, c, []impl.CellSpec{
		{Row: 0, Column: 0, Value: "=1+1"},
		{Row: 0, Column: 1, Value: "plain"},
	})
	result, err := c.Export()
	if !errors.Is(err, impl.ErrFormulaRejected) {
		t.Fatalf("reject export error = %v, want ErrFormulaRejected", err)
	}
	if len(result.Output) != 0 || result.Cells != 0 {
		t.Fatalf("result = %+v, want no partial rows", result)
	}
	if stats := c.Stats(); stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejected export", stats)
	}
}

func TestOriginalKeepsRawValue(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{{Row: 0, Column: 0, Value: "=1+1"}})
	if _, err := c.Export(); err != nil {
		t.Fatalf("Export error = %v, want nil", err)
	}
	original, ok := c.Original(0, 0)
	if !ok || original != "=1+1" {
		t.Fatalf("Original = %q/%v, want the raw formula text", original, ok)
	}
	if _, ok := c.Original(9, 9); ok {
		t.Fatal("Original found an unloaded coordinate")
	}
}

func TestExportQuotesSpecialValues(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{
		{Row: 0, Column: 0, Value: "a,b"},
		{Row: 0, Column: 1, Value: `he said "hi"`},
	})
	result, err := c.Export()
	if err != nil {
		t.Fatalf("Export error = %v, want nil", err)
	}
	if len(result.Output) != 1 || len(result.Output[0]) != 2 {
		t.Fatalf("output = %v, want one row with two cells", result.Output)
	}
	if result.Output[0][0] != `"a,b"` {
		t.Fatalf("separator cell = %q, want a quoted value", result.Output[0][0])
	}
	if result.Output[0][1] != `"he said ""hi"""` {
		t.Fatalf("quote cell = %q, want doubled inner quotes", result.Output[0][1])
	}
}

func TestStatsAndReset(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{{Row: 0, Column: 0, Value: "=1+1"}})
	if _, err := c.Export(); err != nil {
		t.Fatalf("Export error = %v, want nil", err)
	}
	stats := c.Stats()
	if stats.Loads != 1 || stats.Exports != 1 || stats.FormulaCells != 1 {
		t.Fatalf("stats = %+v, want one load, one export and one formula cell", stats)
	}
	c.Reset()
	if stats := c.Stats(); stats != (impl.ExportStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if c.Policy() != baseFormulaPolicy() {
		t.Fatalf("Policy after Reset = %+v, want the original policy", c.Policy())
	}
	if _, err := c.Export(); !errors.Is(err, impl.ErrEmptyExport) {
		t.Fatalf("export after Reset error = %v, want ErrEmptyExport", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	c := newClassifier()
	mustLoadCells(t, c, []impl.CellSpec{
		{Row: 0, Column: 0, Value: "=1+1"},
		{Row: 1, Column: 0, Value: "plain"},
	})
	before, err := c.Export()
	if err != nil {
		t.Fatalf("Export error = %v, want nil", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newClassifier()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	after, err := restored.Export()
	if err != nil {
		t.Fatalf("Export after restore error = %v, want nil", err)
	}
	if len(after.Output) != len(before.Output) || after.FormulaCells != before.FormulaCells {
		t.Fatalf("export after restore = %+v, want %+v", after, before)
	}
	if original, ok := restored.Original(0, 0); !ok || original != "=1+1" {
		t.Fatalf("original after restore = %q/%v, want the raw formula text", original, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Original(1, 0); !ok {
		t.Fatal("malformed restore discarded the loaded cells")
	}
}

func TestConcurrentClassifyIsDeterministic(t *testing.T) {
	c := newClassifier()
	const workers = 32
	var wg sync.WaitGroup
	verdicts := make(chan impl.CellVerdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := c.Classify("=1+1")
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent classify error = %v, want nil", err)
		}
	}
	for verdict := range verdicts {
		if !verdict.Formula || verdict.Output != "'=1+1" {
			t.Fatalf("verdict = %+v, want the same escaped formula verdict", verdict)
		}
	}
}
