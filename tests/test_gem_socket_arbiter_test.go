package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-10"
)

func newGemArbiter(cfg impl.GemConfig) *impl.GemSocketArbiter {
	return impl.NewGemSocketArbiter(cfg)
}

func gemLimits() impl.GemConfig {
	return impl.GemConfig{MaxSocketsPerEquipment: 3, ExtractDamageEvery: 0}
}

func mustAddEquipment(t *testing.T, a *impl.GemSocketArbiter, id string, kinds ...string) {
	t.Helper()
	if err := a.AddEquipment(id, kinds); err != nil {
		t.Fatalf("AddEquipment(%q) failed: %v", id, err)
	}
}

func mustAddGem(t *testing.T, a *impl.GemSocketArbiter, id, kind string) {
	t.Helper()
	if err := a.AddGem(impl.Gem{GemID: id, Kind: kind}); err != nil {
		t.Fatalf("AddGem(%q) failed: %v", id, err)
	}
}

func mustSocketGem(t *testing.T, a *impl.GemSocketArbiter, opNo, equipmentID string, socketIndex int, gemID string) impl.OpResult {
	t.Helper()
	result, err := a.SocketGem(opNo, equipmentID, socketIndex, gemID)
	if err != nil {
		t.Fatalf("SocketGem(%q, %q, %d, %q) failed: %v", opNo, equipmentID, socketIndex, gemID, err)
	}
	return result
}

func mustExtractGem(t *testing.T, a *impl.GemSocketArbiter, opNo, equipmentID string, socketIndex int) impl.OpResult {
	t.Helper()
	result, err := a.ExtractGem(opNo, equipmentID, socketIndex)
	if err != nil {
		t.Fatalf("ExtractGem(%q, %q, %d) failed: %v", opNo, equipmentID, socketIndex, err)
	}
	return result
}

func socketViews(t *testing.T, a *impl.GemSocketArbiter, equipmentID string) []impl.SocketView {
	t.Helper()
	views, ok := a.Sockets(equipmentID)
	if !ok {
		t.Fatalf("Sockets(%q) reported a missing equipment", equipmentID)
	}
	return views
}

func mustGemView(t *testing.T, a *impl.GemSocketArbiter, gemID string) impl.GemView {
	t.Helper()
	view, ok := a.Gem(gemID)
	if !ok {
		t.Fatalf("Gem(%q) reported a missing gem", gemID)
	}
	return view
}

func TestConfigAndAddEquipment(t *testing.T) {
	cfg := impl.GemConfig{MaxSocketsPerEquipment: 2, ExtractDamageEvery: 2}
	a := newGemArbiter(cfg)
	if got := a.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if err := a.AddEquipment("", []string{"blade"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank equipment error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddEquipment("eq-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty sockets error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddEquipment("eq-1", []string{"blade", "guard", "rune"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over limit error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddEquipment("eq-1", []string{""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank socket kind error = %v, want ErrInvalidRequest", err)
	}
	mustAddEquipment(t, a, "eq-1", "blade", "guard")
	if err := a.AddEquipment("eq-1", []string{"blade"}); !errors.Is(err, impl.ErrEquipmentExists) {
		t.Fatalf("duplicate equipment error = %v, want ErrEquipmentExists", err)
	}
	info, ok := a.Equipment("eq-1")
	if !ok || info.SocketCount != 2 || info.Occupied != 0 || info.Bound {
		t.Fatalf("equipment info = %+v/%v, want two empty unbound sockets", info, ok)
	}
	views := socketViews(t, a, "eq-1")
	if len(views) != 2 || views[0].Kind != "blade" || views[1].Kind != "guard" {
		t.Fatalf("socket views = %+v, want blade then guard", views)
	}
	if _, ok := a.Sockets("eq-ghost"); ok {
		t.Fatal("Sockets reported a missing equipment")
	}
}

func TestAddGemValidatesAndRejectsDuplicates(t *testing.T) {
	a := newGemArbiter(gemLimits())
	if err := a.AddGem(impl.Gem{Kind: "blade"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank gem error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddGem(impl.Gem{GemID: "gem-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank kind error = %v, want ErrInvalidRequest", err)
	}
	mustAddGem(t, a, "gem-1", "blade")
	if err := a.AddGem(impl.Gem{GemID: "gem-1", Kind: "guard"}); !errors.Is(err, impl.ErrGemExists) {
		t.Fatalf("duplicate gem error = %v, want ErrGemExists", err)
	}
	view := mustGemView(t, a, "gem-1")
	if view.Kind != "blade" || view.BoundTo != "" || view.Socketed || view.Damaged {
		t.Fatalf("gem view = %+v, want a free undamaged gem", view)
	}
	if _, ok := a.Gem("gem-ghost"); ok {
		t.Fatal("Gem reported a missing gem")
	}
}

func TestSocketKindMismatchRejected(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "guard")
	mustAddGem(t, a, "gem-1", "rune")
	if _, err := a.SocketGem("op-1", "eq-1", 0, "gem-1"); !errors.Is(err, impl.ErrKindMismatch) {
		t.Fatalf("kind mismatch error = %v, want ErrKindMismatch", err)
	}
	views := socketViews(t, a, "eq-1")
	if views[0].GemID != "" {
		t.Fatalf("socket after mismatch = %+v, want empty", views[0])
	}
	if view := mustGemView(t, a, "gem-1"); view.BoundTo != "" || view.Socketed {
		t.Fatalf("gem after mismatch = %+v, want unbound", view)
	}
	if stats := a.Stats(); stats.Operations != 0 || stats.Occupied != 0 {
		t.Fatalf("stats = %+v, want no operations and no occupancy", stats)
	}
}

func TestSameGemKindAtMostOnce(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustAddGem(t, a, "gem-2", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	if _, err := a.SocketGem("op-2", "eq-1", 1, "gem-2"); !errors.Is(err, impl.ErrGemAlreadySocketed) {
		t.Fatalf("duplicate kind error = %v, want ErrGemAlreadySocketed", err)
	}
	views := socketViews(t, a, "eq-1")
	if views[1].GemID != "" {
		t.Fatalf("second socket = %+v, want empty", views[1])
	}
	if stats := a.Stats(); stats.Occupied != 1 || stats.Gems != 2 {
		t.Fatalf("stats = %+v, want one occupied socket and two gems", stats)
	}
}

func TestSocketOccupiedAndInvalidIndex(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "guard")
	mustAddGem(t, a, "gem-1", "blade")
	mustAddGem(t, a, "gem-2", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	if _, err := a.SocketGem("op-2", "eq-1", 0, "gem-2"); !errors.Is(err, impl.ErrSocketOccupied) {
		t.Fatalf("occupied error = %v, want ErrSocketOccupied", err)
	}
	if _, err := a.SocketGem("op-3", "eq-1", 5, "gem-2"); !errors.Is(err, impl.ErrSocketNotFound) {
		t.Fatalf("out of range error = %v, want ErrSocketNotFound", err)
	}
	if _, err := a.SocketGem("op-4", "eq-1", -1, "gem-2"); !errors.Is(err, impl.ErrSocketNotFound) {
		t.Fatalf("negative index error = %v, want ErrSocketNotFound", err)
	}
	if view := mustGemView(t, a, "gem-2"); view.BoundTo != "" {
		t.Fatalf("rejected gem = %+v, want unbound", view)
	}
}

func TestSocketUnknownAndBoundErrors(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "blade")
	mustAddEquipment(t, a, "eq-2", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustAddGem(t, a, "gem-2", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	if _, err := a.SocketGem("op-2", "eq-2", 0, "gem-1"); !errors.Is(err, impl.ErrGemBound) {
		t.Fatalf("bound gem error = %v, want ErrGemBound", err)
	}
	if _, err := a.SocketGem("op-3", "eq-1", 1, "gem-ghost"); !errors.Is(err, impl.ErrGemNotFound) {
		t.Fatalf("unknown gem error = %v, want ErrGemNotFound", err)
	}
	if _, err := a.SocketGem("op-4", "eq-ghost", 0, "gem-2"); !errors.Is(err, impl.ErrEquipmentNotFound) {
		t.Fatalf("unknown equipment error = %v, want ErrEquipmentNotFound", err)
	}
	if err := a.BindEquipment("eq-2"); err != nil {
		t.Fatalf("BindEquipment(eq-2) failed: %v", err)
	}
	if _, err := a.SocketGem("op-5", "eq-2", 0, "gem-2"); !errors.Is(err, impl.ErrEquipmentBound) {
		t.Fatalf("bound equipment error = %v, want ErrEquipmentBound", err)
	}
	if err := a.BindEquipment("eq-ghost"); !errors.Is(err, impl.ErrEquipmentNotFound) {
		t.Fatalf("unknown bind error = %v, want ErrEquipmentNotFound", err)
	}
}

func TestSocketGemSuccess(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "guard")
	mustAddGem(t, a, "gem-1", "blade")
	result := mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	if !result.Inserted || result.Extracted || result.GemID != "gem-1" || result.GemKind != "blade" {
		t.Fatalf("socket result = %+v, want an inserted blade", result)
	}
	views := socketViews(t, a, "eq-1")
	if views[0].GemID != "gem-1" || views[0].GemKind != "blade" {
		t.Fatalf("first socket = %+v, want gem-1", views[0])
	}
	if views[1].GemID != "" {
		t.Fatalf("second socket = %+v, want empty", views[1])
	}
	view := mustGemView(t, a, "gem-1")
	if view.BoundTo != "eq-1" || !view.Socketed {
		t.Fatalf("gem view = %+v, want the gem socketed in eq-1", view)
	}
	stats := a.Stats()
	if stats.Occupied != 1 || stats.Socketed != 1 || stats.Operations != 1 {
		t.Fatalf("stats = %+v, want one occupied socket and one operation", stats)
	}
}

func TestSocketGemIsIdempotentByOperation(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	first := mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	again := mustSocketGem(t, a, "op-1", "eq-1", 1, "gem-1")
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("repeated operation = %+v, want %+v", again, first)
	}
	if views := socketViews(t, a, "eq-1"); views[1].GemID != "" {
		t.Fatalf("second socket = %+v, want empty after the cached operation", views[1])
	}
	if stats := a.Stats(); stats.Operations != 1 || stats.Occupied != 1 {
		t.Fatalf("stats = %+v, want a single operation and one occupied socket", stats)
	}
	if _, err := a.SocketGem("op-2", "eq-1", 1, "gem-1"); !errors.Is(err, impl.ErrGemBound) {
		t.Fatalf("second insert error = %v, want ErrGemBound", err)
	}
}

func TestExtractGemSuccessAndErrors(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	result := mustExtractGem(t, a, "op-2", "eq-1", 0)
	if !result.Extracted || !result.Returned || result.Broken {
		t.Fatalf("extract result = %+v, want a returned intact gem", result)
	}
	views := socketViews(t, a, "eq-1")
	if views[0].GemID != "" {
		t.Fatalf("socket after extraction = %+v, want empty", views[0])
	}
	view := mustGemView(t, a, "gem-1")
	if view.BoundTo != "" || view.Socketed || view.Damaged {
		t.Fatalf("gem after extraction = %+v, want a free intact gem", view)
	}
	if _, err := a.ExtractGem("op-3", "eq-1", 0); !errors.Is(err, impl.ErrSocketEmpty) {
		t.Fatalf("empty socket error = %v, want ErrSocketEmpty", err)
	}
	if _, err := a.ExtractGem("op-4", "eq-ghost", 0); !errors.Is(err, impl.ErrEquipmentNotFound) {
		t.Fatalf("unknown equipment error = %v, want ErrEquipmentNotFound", err)
	}
	if _, err := a.ExtractGem("op-5", "eq-1", 7); !errors.Is(err, impl.ErrSocketNotFound) {
		t.Fatalf("unknown socket error = %v, want ErrSocketNotFound", err)
	}
	if stats := a.Stats(); stats.Extracted != 1 || stats.Occupied != 0 {
		t.Fatalf("stats = %+v, want one extraction and no occupancy", stats)
	}
}

func TestExtractionDamageCadence(t *testing.T) {
	cfg := gemLimits()
	cfg.ExtractDamageEvery = 2
	a := newGemArbiter(cfg)
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	first := mustExtractGem(t, a, "op-2", "eq-1", 0)
	if first.Broken || !first.Returned {
		t.Fatalf("first extraction = %+v, want the gem returned intact", first)
	}
	mustSocketGem(t, a, "op-3", "eq-1", 0, "gem-1")
	second := mustExtractGem(t, a, "op-4", "eq-1", 0)
	if !second.Broken || second.Returned {
		t.Fatalf("second extraction = %+v, want the gem broken", second)
	}
	view := mustGemView(t, a, "gem-1")
	if !view.Damaged || view.BoundTo != "eq-1" || view.Socketed {
		t.Fatalf("gem after break = %+v, want a damaged bound gem outside the socket", view)
	}
	info, ok := a.Equipment("eq-1")
	if !ok || info.Extractions != 2 || info.Occupied != 0 {
		t.Fatalf("equipment = %+v/%v, want two extractions and no occupancy", info, ok)
	}
	if stats := a.Stats(); stats.Broken != 1 || stats.Extracted != 2 {
		t.Fatalf("stats = %+v, want one broken gem from two extractions", stats)
	}
}

func TestExtractGemIsIdempotentByOperation(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	first := mustExtractGem(t, a, "op-2", "eq-1", 0)
	again := mustExtractGem(t, a, "op-2", "eq-1", 0)
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("repeated extraction = %+v, want %+v", again, first)
	}
	info, ok := a.Equipment("eq-1")
	if !ok || info.Extractions != 1 {
		t.Fatalf("equipment = %+v/%v, want one extraction", info, ok)
	}
	if stats := a.Stats(); stats.Extracted != 1 || stats.Operations != 2 {
		t.Fatalf("stats = %+v, want one extraction from two operations", stats)
	}
}

func TestBindEquipmentLocksInsertion(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	if err := a.BindEquipment("eq-1"); err != nil {
		t.Fatalf("BindEquipment failed: %v", err)
	}
	if err := a.BindEquipment("eq-1"); err != nil {
		t.Fatalf("second BindEquipment failed: %v", err)
	}
	info, ok := a.Equipment("eq-1")
	if !ok || !info.Bound {
		t.Fatalf("equipment = %+v/%v, want bound", info, ok)
	}
	if _, err := a.SocketGem("op-1", "eq-1", 0, "gem-1"); !errors.Is(err, impl.ErrEquipmentBound) {
		t.Fatalf("bound insertion error = %v, want ErrEquipmentBound", err)
	}
	if views := socketViews(t, a, "eq-1"); views[0].GemID != "" {
		t.Fatalf("socket after rejected insertion = %+v, want empty", views[0])
	}
	if view := mustGemView(t, a, "gem-1"); view.BoundTo != "" {
		t.Fatalf("gem after rejected insertion = %+v, want unbound", view)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade", "guard")
	mustAddGem(t, a, "gem-1", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	mustExtractGem(t, a, "op-2", "eq-1", 0)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGemArbiter(impl.GemConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if views := socketViews(t, restored, "eq-1"); views[0].GemID != "" {
		t.Fatalf("restored socket = %+v, want empty", views[0])
	}
	if view := mustGemView(t, restored, "gem-1"); view.BoundTo != "" || view.Socketed {
		t.Fatalf("restored gem = %+v, want free", view)
	}
	cached := mustExtractGem(t, restored, "op-2", "eq-1", 0)
	if !cached.Extracted {
		t.Fatalf("cached extraction = %+v, want the original result", cached)
	}
	if stats := restored.Stats(); stats.Extracted != 1 {
		t.Fatalf("stats after cached extraction = %+v, want one extraction", stats)
	}
	mustSocketGem(t, restored, "op-3", "eq-1", 0, "gem-1")
	if views := socketViews(t, restored, "eq-1"); views[0].GemID != "gem-1" {
		t.Fatalf("restored socket after new insertion = %+v, want gem-1", views[0])
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")
	mustSocketGem(t, a, "op-1", "eq-1", 0, "gem-1")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty restore error = %v, want ErrBadSnapshot", err)
	}
	if views := socketViews(t, a, "eq-1"); views[0].GemID != "gem-1" {
		t.Fatalf("socket after bad restore = %+v, want gem-1", views[0])
	}
	if view := mustGemView(t, a, "gem-1"); view.BoundTo != "eq-1" {
		t.Fatalf("gem after bad restore = %+v, want bound", view)
	}
	if stats := a.Stats(); stats.Operations != 1 || stats.Occupied != 1 {
		t.Fatalf("stats after bad restore = %+v, want the original state", stats)
	}
}

func TestConcurrentSocketOperationRunsOnce(t *testing.T) {
	a := newGemArbiter(gemLimits())
	mustAddEquipment(t, a, "eq-1", "blade")
	mustAddGem(t, a, "gem-1", "blade")

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.OpResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.SocketGem("op-1", "eq-1", 0, "gem-1")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent socket error = %v, want nil", err)
		}
	}
	for result := range results {
		if !result.Inserted || result.GemID != "gem-1" {
			t.Fatalf("concurrent result = %+v, want the first insert", result)
		}
	}
	if views := socketViews(t, a, "eq-1"); views[0].GemID != "gem-1" {
		t.Fatalf("socket = %+v, want gem-1", views[0])
	}
	if stats := a.Stats(); stats.Operations != 1 || stats.Occupied != 1 {
		t.Fatalf("stats = %+v, want one operation", stats)
	}
}
