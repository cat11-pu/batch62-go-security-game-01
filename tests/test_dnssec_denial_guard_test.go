package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-13"
)

func nsecRecords() []impl.DenialRecord {
	return []impl.DenialRecord{
		{
			Owner: "a.example",
			Next:  "c.example",
			Types: []string{"A"},
		},
		{
			Owner: "c.example",
			Next:  "a.example",
			Types: []string{"A", "MX"},
		},
	}
}

func nsec3Records() []impl.DenialRecord {
	return []impl.DenialRecord{
		{
			Owner: "h1",
			Next:  "h3",
			Types: []string{"A"},
			NSEC3: true,
			Salt:  "0a1b",
		},
		{
			Owner: "h3",
			Next:  "h1",
			Types: []string{"AAAA"},
			NSEC3: true,
			Salt:  "0a1b",
		},
	}
}

func brokenRecords() []impl.DenialRecord {
	return []impl.DenialRecord{
		{Owner: "a.broken.example", Next: "c.broken.example", Types: []string{"A"}},
		{Owner: "b.broken.example", Next: "d.broken.example", Types: []string{"A"}},
		{Owner: "c.broken.example", Next: "a.broken.example", Types: []string{"A"}},
	}
}

func mustLoadChain(t *testing.T, g *impl.DnssecDenialGuard, zone string, records []impl.DenialRecord) int {
	t.Helper()
	epoch, err := g.LoadChain(zone, records)
	if err != nil {
		t.Fatalf("LoadChain(%q) failed: %v", zone, err)
	}
	return epoch
}

func nsecQuery(name, queryType, wildcard string) impl.DenialQuery {
	return impl.DenialQuery{Zone: "example", Name: name, Type: queryType, Wildcard: wildcard}
}

func TestLoadChainValidatesAndIncrementsEpoch(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{MaxChainRecords: 4})
	if got := g.Config(); got.MaxChainRecords != 4 {
		t.Fatalf("Config = %+v, want four records", got)
	}
	if _, err := g.LoadChain("", nsecRecords()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank zone error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.LoadChain("example", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty chain error = %v, want ErrInvalidRequest", err)
	}
	duplicate := []impl.DenialRecord{
		{Owner: "a.example", Next: "c.example", Types: []string{"A"}},
		{Owner: "a.example", Next: "b.example", Types: []string{"A"}},
	}
	if _, err := g.LoadChain("example", duplicate); !errors.Is(err, impl.ErrDuplicateOwner) {
		t.Fatalf("duplicate owner error = %v, want ErrDuplicateOwner", err)
	}
	epoch := mustLoadChain(t, g, "example", nsecRecords())
	if epoch != 1 {
		t.Fatalf("first epoch = %d, want 1", epoch)
	}
	if current, ok := g.ChainEpoch("example"); !ok || current != 1 {
		t.Fatalf("ChainEpoch = %d/%v, want 1", current, ok)
	}
	if size := g.ChainSize("example"); size != 2 {
		t.Fatalf("ChainSize = %d, want 2", size)
	}
	second := mustLoadChain(t, g, "example", nsecRecords())
	if second != 2 {
		t.Fatalf("second epoch = %d, want 2", second)
	}
	stats := g.Stats()
	if stats.Zones != 1 || stats.Loads != 2 {
		t.Fatalf("stats = %+v, want one zone and two loads", stats)
	}
}

func TestLoadChainRejectsMalformedRecords(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{MaxChainRecords: 2})
	cases := []struct {
		name    string
		records []impl.DenialRecord
	}{
		{
			name:    "blank owner",
			records: []impl.DenialRecord{{Owner: "", Next: "c.example", Types: []string{"A"}}},
		},
		{
			name:    "blank next",
			records: []impl.DenialRecord{{Owner: "a.example", Next: "", Types: []string{"A"}}},
		},
		{
			name:    "blank type",
			records: []impl.DenialRecord{{Owner: "a.example", Next: "a.example", Types: []string{""}}},
		},
		{
			name: "mixed chain",
			records: []impl.DenialRecord{
				{Owner: "a.example", Next: "c.example", Types: []string{"A"}},
				{Owner: "h1", Next: "h3", Types: []string{"A"}, NSEC3: true},
			},
		},
		{
			name: "empty interval",
			records: []impl.DenialRecord{
				{Owner: "a.example", Next: "a.example", Types: []string{"A"}},
				{Owner: "c.example", Next: "a.example", Types: []string{"A"}},
			},
		},
	}
	for _, tc := range cases {
		if _, err := g.LoadChain("example", tc.records); err == nil {
			t.Fatalf("%s: LoadChain accepted malformed records", tc.name)
		}
	}
	if _, err := g.LoadChain("example", brokenRecords()); !errors.Is(err, impl.ErrChainBudget) {
		t.Fatalf("over-budget chain error = %v, want ErrChainBudget", err)
	}
	if _, ok := g.ChainEpoch("example"); ok {
		t.Fatal("a rejected chain was stored")
	}
	if got := g.Stats().Loads; got != 0 {
		t.Fatalf("Loads = %d, want 0", got)
	}
}

func TestLoadChainCanonicalizesAndReplacesAtomically(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	records := []impl.DenialRecord{
		{Owner: "A.Example.", Next: "C.Example.", Types: []string{"a"}},
		{Owner: "C.EXAMPLE.", Next: "A.example.", Types: []string{"A", "mx"}},
	}
	if epoch := mustLoadChain(t, g, "Example.", records); epoch != 1 {
		t.Fatalf("epoch = %d, want 1", epoch)
	}
	if size := g.ChainSize("Example."); size != 2 {
		t.Fatalf("ChainSize = %d, want 2", size)
	}
	if _, err := g.Verify(impl.DenialQuery{
		Zone:     "EXAMPLE",
		Name:     "A.EXAMPLE",
		Type:     "a",
		Wildcard: "*.example",
	}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("mixed case query error = %v, want ErrNameExists", err)
	}
	verdict, err := g.Verify(impl.DenialQuery{
		Zone:     "example.",
		Name:     "B.Example.",
		Type:     "TXT",
		Wildcard: "*.EXAMPLE.",
	})
	if err != nil {
		t.Fatalf("canonical query failed: %v", err)
	}
	if !verdict.Denied || verdict.Reason != "nxdomain" || verdict.Epoch != 1 {
		t.Fatalf("verdict = %+v, want an nxdomain denial at epoch 1", verdict)
	}
	bad := []impl.DenialRecord{{Owner: "", Next: "a.example", Types: []string{"A"}}}
	if _, err := g.LoadChain("example", bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad replacement error = %v, want ErrInvalidRequest", err)
	}
	if epoch, ok := g.ChainEpoch("example"); !ok || epoch != 1 {
		t.Fatalf("epoch after rejected replacement = %d/%v, want 1", epoch, ok)
	}
	if size := g.ChainSize("example"); size != 2 {
		t.Fatalf("size after rejected replacement = %d, want 2", size)
	}
}

func TestVerifyRejectsUnknownZoneAndInvalidQuery(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	if _, err := g.Verify(impl.DenialQuery{Zone: "missing.example", Name: "a.example", Type: "A"}); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("unknown zone error = %v, want ErrZoneUnknown", err)
	}
	mustLoadChain(t, g, "example", nsecRecords())
	if _, err := g.Verify(impl.DenialQuery{Zone: "example", Name: "", Type: "A", Wildcard: "*.example"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Verify(impl.DenialQuery{Zone: "example", Name: "b.example", Type: "", Wildcard: "*.example"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank type error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Verify(impl.DenialQuery{Zone: "example", Name: "b.example", Type: "TXT"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing wildcard error = %v, want ErrInvalidRequest", err)
	}
	stats := g.Stats()
	if stats.Queries != 4 || stats.Rejected != 4 || stats.Denied != 0 {
		t.Fatalf("stats = %+v, want four rejected queries", stats)
	}
}

func TestVerifyNodataByOwnerTypes(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	verdict, err := g.Verify(nsecQuery("a.example", "TXT", ""))
	if err != nil {
		t.Fatalf("nodata query failed: %v", err)
	}
	if !verdict.Denied || verdict.Reason != "nodata" || verdict.Epoch != 1 || verdict.OptOut {
		t.Fatalf("verdict = %+v, want a nodata denial at epoch 1", verdict)
	}
	stats := g.Stats()
	if stats.Denied != 1 || stats.Nodata != 1 || stats.Nxdomain != 0 || stats.Broken != 0 {
		t.Fatalf("stats = %+v, want one nodata denial", stats)
	}
}

func TestVerifyRejectsExistingType(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	if _, err := g.Verify(nsecQuery("a.example", "A", "*.example")); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing A error = %v, want ErrNameExists", err)
	}
	if _, err := g.Verify(nsecQuery("c.example", "mx", "*.example")); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing MX error = %v, want ErrNameExists", err)
	}
	verdict, err := g.Verify(nsecQuery("c.example", "TXT", ""))
	if err != nil || !verdict.Denied || verdict.Reason != "nodata" {
		t.Fatalf("absent type verdict = %+v/%v, want nodata", verdict, err)
	}
	if got := g.Stats().Rejected; got != 2 {
		t.Fatalf("Rejected = %d, want 2", got)
	}
}

func TestVerifyNxdomainCoversName(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	verdict, err := g.Verify(nsecQuery("b.example", "TXT", "*.example"))
	if err != nil {
		t.Fatalf("nxdomain query failed: %v", err)
	}
	if !verdict.Denied || verdict.Reason != "nxdomain" || verdict.Epoch != 1 {
		t.Fatalf("verdict = %+v, want an nxdomain denial at epoch 1", verdict)
	}
	stats := g.Stats()
	if stats.Denied != 1 || stats.Nxdomain != 1 || stats.Nodata != 0 {
		t.Fatalf("stats = %+v, want one nxdomain denial", stats)
	}
}

func TestVerifyDetectsBrokenChainAndStaysClosed(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	if epoch := mustLoadChain(t, g, "broken.example", brokenRecords()); epoch != 1 {
		t.Fatalf("broken chain epoch = %d, want 1", epoch)
	}
	query := impl.DenialQuery{
		Zone:     "broken.example",
		Name:     "a0.broken.example",
		Type:     "A",
		Wildcard: "*.broken.example",
	}
	for i := 0; i < 2; i++ {
		if _, err := g.Verify(query); !errors.Is(err, impl.ErrChainBroken) {
			t.Fatalf("broken chain query %d error = %v, want ErrChainBroken", i, err)
		}
	}
	if epoch, ok := g.ChainEpoch("broken.example"); !ok || epoch != 1 {
		t.Fatalf("epoch after broken queries = %d/%v, want 1", epoch, ok)
	}
	stats := g.Stats()
	if stats.Broken != 2 || stats.Rejected != 0 || stats.Denied != 0 {
		t.Fatalf("stats = %+v, want two broken queries", stats)
	}
}

func TestVerifyNsec3CoversHashedIntervals(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	if epoch := mustLoadChain(t, g, "nsec3.example", nsec3Records()); epoch != 1 {
		t.Fatalf("nsec3 epoch = %d, want 1", epoch)
	}
	verdict, err := g.Verify(impl.DenialQuery{
		Zone:         "nsec3.example",
		Type:         "TXT",
		HashedName:   "H2",
		WildcardHash: "h9",
	})
	if err != nil {
		t.Fatalf("nsec3 nxdomain query failed: %v", err)
	}
	if !verdict.Denied || verdict.Reason != "nxdomain" || verdict.Epoch != 1 {
		t.Fatalf("nsec3 verdict = %+v, want an nxdomain denial", verdict)
	}
	if _, err := g.Verify(impl.DenialQuery{
		Zone:         "nsec3.example",
		Type:         "A",
		HashedName:   "h1",
		WildcardHash: "h9",
	}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("nsec3 existing type error = %v, want ErrNameExists", err)
	}
	nodata, err := g.Verify(impl.DenialQuery{
		Zone:       "nsec3.example",
		Type:       "TXT",
		HashedName: "h1",
	})
	if err != nil || !nodata.Denied || nodata.Reason != "nodata" {
		t.Fatalf("nsec3 nodata verdict = %+v/%v, want nodata", nodata, err)
	}
}

func TestVerifyNsec3RequiresHashedName(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "nsec3.example", nsec3Records())
	if _, err := g.Verify(impl.DenialQuery{Zone: "nsec3.example", Name: "b.example", Type: "TXT", Wildcard: "*.example"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing hashed name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Verify(impl.DenialQuery{Zone: "nsec3.example", Type: "TXT", HashedName: "h2"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing wildcard hash error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyNormalizesCaseAndType(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	if size := g.ChainSize("EXAMPLE."); size != 2 {
		t.Fatalf("ChainSize = %d, want 2", size)
	}
	if _, err := g.Verify(impl.DenialQuery{Zone: "EXAMPLE", Name: "A.EXAMPLE.", Type: "a", Wildcard: "*.example"}); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("uppercase existing type error = %v, want ErrNameExists", err)
	}
	verdict, err := g.Verify(impl.DenialQuery{Zone: "example.", Name: "b.example.", Type: "txt", Wildcard: "*.EXAMPLE."})
	if err != nil || !verdict.Denied || verdict.Reason != "nxdomain" {
		t.Fatalf("lowercase nxdomain verdict = %+v/%v, want nxdomain", verdict, err)
	}
}

func TestConcurrentVerifyWithChainReplacement(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	replacement := []impl.DenialRecord{
		{Owner: "a.example", Next: "b.example", Types: []string{"A"}},
		{Owner: "b.example", Next: "c.example", Types: []string{"A"}},
		{Owner: "c.example", Next: "a.example", Types: []string{"A", "MX"}},
	}
	const workers = 32
	var wg sync.WaitGroup
	verdicts := make(chan impl.DenialVerdict, workers)
	errs := make(chan error, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := g.LoadChain("example", replacement); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := g.Verify(nsecQuery("b.example", "TXT", "*.example"))
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent verify error = %v, want nil", err)
		}
	}
	for verdict := range verdicts {
		if !verdict.Denied {
			t.Fatalf("verdict = %+v, want a denial under both chains", verdict)
		}
		if verdict.Epoch != 1 && verdict.Epoch != 2 {
			t.Fatalf("epoch = %d, want 1 or 2", verdict.Epoch)
		}
	}
	if epoch, ok := g.ChainEpoch("example"); !ok || epoch != 2 {
		t.Fatalf("final epoch = %d/%v, want 2", epoch, ok)
	}
	if size := g.ChainSize("example"); size != 3 {
		t.Fatalf("final size = %d, want 3", size)
	}
	if got := g.Stats().Queries; got != workers {
		t.Fatalf("Queries = %d, want %d", got, workers)
	}
}

func TestStatsCountersAndReset(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	mustLoadChain(t, g, "broken.example", brokenRecords())
	mixed := []impl.DenialRecord{
		{Owner: "a.example", Next: "c.example", Types: []string{"A"}},
		{Owner: "h1", Next: "h3", Types: []string{"A"}, NSEC3: true},
	}
	if _, err := g.LoadChain("example", mixed); !errors.Is(err, impl.ErrMixedChain) {
		t.Fatalf("mixed load error = %v, want ErrMixedChain", err)
	}
	if verdict, err := g.Verify(nsecQuery("a.example", "TXT", "")); err != nil || !verdict.Denied {
		t.Fatalf("nodata verification = %+v/%v", verdict, err)
	}
	if verdict, err := g.Verify(nsecQuery("b.example", "TXT", "*.example")); err != nil || !verdict.Denied {
		t.Fatalf("nxdomain verification = %+v/%v", verdict, err)
	}
	if _, err := g.Verify(nsecQuery("a.example", "A", "*.example")); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing type error = %v, want ErrNameExists", err)
	}
	if _, err := g.Verify(impl.DenialQuery{
		Zone:     "broken.example",
		Name:     "a0.broken.example",
		Type:     "A",
		Wildcard: "*.broken.example",
	}); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("broken chain error = %v, want ErrChainBroken", err)
	}
	if _, err := g.Verify(impl.DenialQuery{Zone: "missing.example", Name: "a.example", Type: "A", Wildcard: "*.example"}); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("unknown zone error = %v, want ErrZoneUnknown", err)
	}
	want := impl.DenialStats{
		Zones:    2,
		Loads:    2,
		Queries:  5,
		Denied:   2,
		Nodata:   1,
		Nxdomain: 1,
		Broken:   1,
		Rejected: 2,
	}
	if got := g.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
	g.ResetStats()
	if got := g.Stats(); got != (impl.DenialStats{Zones: 2}) {
		t.Fatalf("Stats after reset = %+v, want only two zones", got)
	}
	if _, ok := g.ChainEpoch("example"); !ok {
		t.Fatal("ResetStats dropped the loaded chains")
	}
}

func TestSnapshotRestorePreservesChains(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{MaxChainRecords: 8})
	mustLoadChain(t, g, "example", nsecRecords())
	if _, err := g.Verify(nsecQuery("a.example", "TXT", "")); err != nil {
		t.Fatalf("setup verification failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDnssecDenialGuard(impl.DenialConfig{MaxChainRecords: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if epoch, ok := restored.ChainEpoch("example"); !ok || epoch != 1 {
		t.Fatalf("restored epoch = %d/%v, want 1", epoch, ok)
	}
	if size := restored.ChainSize("example"); size != 2 {
		t.Fatalf("restored size = %d, want 2", size)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	verdict, err := restored.Verify(nsecQuery("b.example", "TXT", "*.example"))
	if err != nil || !verdict.Denied || verdict.Epoch != 1 {
		t.Fatalf("verification after restore = %+v/%v, want a denial at epoch 1", verdict, err)
	}
	replacement := []impl.DenialRecord{
		{Owner: "a.example", Next: "b.example", Types: []string{"A"}},
		{Owner: "b.example", Next: "c.example", Types: []string{"A"}},
		{Owner: "c.example", Next: "a.example", Types: []string{"A"}},
	}
	if epoch := mustLoadChain(t, restored, "example", replacement); epoch != 2 {
		t.Fatalf("epoch after restore = %d, want 2", epoch)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := impl.NewDnssecDenialGuard(impl.DenialConfig{})
	mustLoadChain(t, g, "example", nsecRecords())
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if epoch, ok := g.ChainEpoch("example"); !ok || epoch != 1 {
		t.Fatalf("epoch after bad restore = %d/%v, want 1", epoch, ok)
	}
	verdict, err := g.Verify(nsecQuery("a.example", "TXT", ""))
	if err != nil || !verdict.Denied || verdict.Reason != "nodata" {
		t.Fatalf("verification after bad restore = %+v/%v, want nodata", verdict, err)
	}
}
