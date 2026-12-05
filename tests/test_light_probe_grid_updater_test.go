package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-08"
)

func newProbeGrid(x, y, z, budget int) *impl.LightProbeGridUpdater {
	return impl.NewLightProbeGridUpdater(impl.ProbeGridConfig{
		SizeX: x, SizeY: y, SizeZ: z,
		BudgetPerFrame: budget,
	})
}

func mustSeedProbe(t *testing.T, u *impl.LightProbeGridUpdater, x, y, z int, value float64) {
	t.Helper()
	if err := u.Seed(x, y, z, value); err != nil {
		t.Fatalf("Seed(%d,%d,%d) failed: %v", x, y, z, err)
	}
}

func mustUpdateProbes(t *testing.T, u *impl.LightProbeGridUpdater) impl.ProbeUpdateResult {
	t.Helper()
	result, err := u.UpdateFrame()
	if err != nil {
		t.Fatalf("UpdateFrame failed: %v", err)
	}
	return result
}

func TestSeedAndCellRoundTrip(t *testing.T) {
	u := newProbeGrid(3, 3, 3, 0)
	mustSeedProbe(t, u, 1, 1, 1, 2.5)
	cell, err := u.CellAt(1, 1, 1)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.Value != 2.5 || cell.State != impl.ProbeClean || cell.Version != 0 {
		t.Fatalf("cell = %+v, want clean value 2.5 version 0", cell)
	}
	if cell.Coord != (impl.GridCoord{X: 1, Y: 1, Z: 1}) {
		t.Fatalf("coord = %+v, want (1,1,1)", cell.Coord)
	}
	if err := u.Seed(-1, 0, 0, 1); !errors.Is(err, impl.ErrProbeOutOfRange) {
		t.Fatalf("negative seed error = %v, want ErrProbeOutOfRange", err)
	}
	if err := u.Seed(3, 0, 0, 1); !errors.Is(err, impl.ErrProbeOutOfRange) {
		t.Fatalf("overflow seed error = %v, want ErrProbeOutOfRange", err)
	}
}

func TestSeedOverwritesValue(t *testing.T) {
	u := newProbeGrid(1, 1, 1, 0)
	mustSeedProbe(t, u, 0, 0, 0, 4)
	mustSeedProbe(t, u, 0, 0, 0, 9)
	cell, err := u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.Value != 9 {
		t.Fatalf("value = %v, want 9", cell.Value)
	}
}

func TestMarkDirtyPropagatesToNeighbors(t *testing.T) {
	u := newProbeGrid(3, 3, 1, 0)
	if err := u.MarkDirty(1, 1, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	if got := u.DirtyCount(); got != 5 {
		t.Fatalf("dirty count = %d, want 5", got)
	}
	for _, coord := range []impl.GridCoord{{X: 1, Y: 1}, {X: 0, Y: 1}, {X: 2, Y: 1}, {X: 1, Y: 0}, {X: 1, Y: 2}} {
		cell, err := u.CellAt(coord.X, coord.Y, 0)
		if err != nil {
			t.Fatalf("CellAt(%+v) failed: %v", coord, err)
		}
		if cell.State != impl.ProbeDirty {
			t.Fatalf("cell %+v state = %q, want dirty", coord, cell.State)
		}
	}
	clean, err := u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt corner failed: %v", err)
	}
	if clean.State != impl.ProbeClean {
		t.Fatalf("corner state = %q, want clean", clean.State)
	}
}

func TestMarkDirtyBoundaryDoesNotWrap(t *testing.T) {
	u := newProbeGrid(3, 3, 1, 0)
	if err := u.MarkDirty(0, 0, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	if got := u.DirtyCount(); got != 3 {
		t.Fatalf("dirty count = %d, want 3", got)
	}
	for _, coord := range []impl.GridCoord{{X: 2, Y: 0}, {X: 0, Y: 2}} {
		cell, err := u.CellAt(coord.X, coord.Y, 0)
		if err != nil {
			t.Fatalf("CellAt(%+v) failed: %v", coord, err)
		}
		if cell.State != impl.ProbeClean {
			t.Fatalf("wrap neighbor %+v state = %q, want clean", coord, cell.State)
		}
	}
}

func TestMarkRegionCoversClosedBox(t *testing.T) {
	u := newProbeGrid(4, 1, 1, 0)
	if err := u.MarkRegion(impl.GridCoord{X: 0}, impl.GridCoord{X: 2}); err != nil {
		t.Fatalf("MarkRegion failed: %v", err)
	}
	if got := u.DirtyCount(); got != 4 {
		t.Fatalf("dirty count = %d, want 4", got)
	}
	edge, err := u.CellAt(3, 0, 0)
	if err != nil {
		t.Fatalf("CellAt edge failed: %v", err)
	}
	if edge.State != impl.ProbeDirty {
		t.Fatalf("edge state = %q, want dirty through propagation", edge.State)
	}
}

func TestMarkRegionRejectsReversedBounds(t *testing.T) {
	u := newProbeGrid(4, 1, 1, 0)
	if err := u.MarkRegion(impl.GridCoord{X: 2}, impl.GridCoord{X: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("reversed region error = %v, want ErrInvalidRequest", err)
	}
	if err := u.MarkRegion(impl.GridCoord{X: 0}, impl.GridCoord{X: 4}); !errors.Is(err, impl.ErrProbeOutOfRange) {
		t.Fatalf("overflow region error = %v, want ErrProbeOutOfRange", err)
	}
	if got := u.DirtyCount(); got != 0 {
		t.Fatalf("dirty count = %d, want zero after rejected regions", got)
	}
}

func TestUpdateFrameRespectsBudget(t *testing.T) {
	u := newProbeGrid(3, 1, 1, 2)
	mustSeedProbe(t, u, 0, 0, 0, 1)
	mustSeedProbe(t, u, 1, 0, 0, 2)
	mustSeedProbe(t, u, 2, 0, 0, 3)
	for x := 0; x < 3; x++ {
		if err := u.MarkDirty(x, 0, 0); err != nil {
			t.Fatalf("MarkDirty(%d) failed: %v", x, err)
		}
	}
	result := mustUpdateProbes(t, u)
	if result.Updated != 2 || result.RemainingDirty != 1 || result.Complete {
		t.Fatalf("result = %+v, want two updated, one remaining and incomplete", result)
	}
	if result.FirstUpdated != (impl.GridCoord{}) || result.LastUpdated != (impl.GridCoord{X: 1}) {
		t.Fatalf("first/last = %+v/%+v, want origin and (1,0,0)", result.FirstUpdated, result.LastUpdated)
	}
	first, err := u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt first failed: %v", err)
	}
	if first.State != impl.ProbeUpdated {
		t.Fatalf("first state = %q, want updated", first.State)
	}
	last, err := u.CellAt(2, 0, 0)
	if err != nil {
		t.Fatalf("CellAt last failed: %v", err)
	}
	if last.State != impl.ProbeDirty {
		t.Fatalf("last state = %q, want dirty after budget stop", last.State)
	}
}

func TestUpdateFrameOrderZYX(t *testing.T) {
	u := newProbeGrid(2, 2, 2, 3)
	if err := u.MarkRegion(impl.GridCoord{}, impl.GridCoord{X: 1, Y: 1, Z: 1}); err != nil {
		t.Fatalf("MarkRegion failed: %v", err)
	}
	result := mustUpdateProbes(t, u)
	if result.Updated != 3 || result.FirstUpdated != (impl.GridCoord{}) || result.LastUpdated != (impl.GridCoord{Y: 1}) {
		t.Fatalf("result = %+v, want three updates ending at (0,1,0)", result)
	}
}

func TestUpdateFrameUnlimitedWhenBudgetZero(t *testing.T) {
	u := newProbeGrid(2, 1, 1, 0)
	if err := u.MarkRegion(impl.GridCoord{}, impl.GridCoord{X: 1}); err != nil {
		t.Fatalf("MarkRegion failed: %v", err)
	}
	result := mustUpdateProbes(t, u)
	if result.Updated != 2 || result.RemainingDirty != 0 || !result.Complete {
		t.Fatalf("result = %+v, want all cells updated and complete", result)
	}
	negative := newProbeGrid(2, 1, 1, -1)
	if _, err := negative.UpdateFrame(); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative budget error = %v, want ErrInvalidRequest", err)
	}
}

func TestUpdateFrameAveragesProcessedNeighbors(t *testing.T) {
	u := newProbeGrid(3, 3, 3, 0)
	for _, seed := range []struct {
		x, y, z int
		value   float64
	}{
		{0, 1, 1, 1}, {2, 1, 1, 3}, {1, 0, 1, 5},
		{1, 2, 1, 7}, {1, 1, 0, 9}, {1, 1, 2, 11}, {1, 1, 1, 100},
	} {
		mustSeedProbe(t, u, seed.x, seed.y, seed.z, seed.value)
	}
	if err := u.MarkDirty(1, 1, 1); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	mustUpdateProbes(t, u)
	center, err := u.CellAt(1, 1, 1)
	if err != nil {
		t.Fatalf("CellAt center failed: %v", err)
	}
	if center.Value != 13.5 {
		t.Fatalf("center value = %v, want 13.5", center.Value)
	}
	first, err := u.CellAt(1, 1, 0)
	if err != nil {
		t.Fatalf("CellAt first failed: %v", err)
	}
	if first.Value != 20 {
		t.Fatalf("first value = %v, want 20", first.Value)
	}
}

func TestMarkDirtyVersionChanges(t *testing.T) {
	u := newProbeGrid(1, 1, 1, 0)
	if err := u.MarkDirty(0, 0, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	cell, err := u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.State != impl.ProbeDirty || cell.Version != 1 {
		t.Fatalf("cell = %+v, want dirty version 1", cell)
	}
	if err := u.MarkDirty(0, 0, 0); err != nil {
		t.Fatalf("second MarkDirty failed: %v", err)
	}
	cell, err = u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.Version != 1 {
		t.Fatalf("version after repeat mark = %d, want 1", cell.Version)
	}
	mustUpdateProbes(t, u)
	cell, err = u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.State != impl.ProbeUpdated || cell.Version != 1 {
		t.Fatalf("cell after update = %+v, want updated version 1", cell)
	}
	if err := u.MarkDirty(0, 0, 0); err != nil {
		t.Fatalf("third MarkDirty failed: %v", err)
	}
	cell, err = u.CellAt(0, 0, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.State != impl.ProbeDirty || cell.Version != 2 {
		t.Fatalf("cell after re-mark = %+v, want dirty version 2", cell)
	}
}

func TestStatsTrackDirtyAndFrames(t *testing.T) {
	u := newProbeGrid(2, 2, 2, 2)
	if err := u.MarkDirty(0, 0, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	before := u.Stats()
	if before.Cells != 8 || before.Dirty != 4 || before.Updated != 0 || before.Frames != 0 {
		t.Fatalf("stats before = %+v, want 8 cells, 4 dirty and no frames", before)
	}
	mustUpdateProbes(t, u)
	after := u.Stats()
	if after.Dirty != 2 || after.Updated != 2 || after.Frames != 1 {
		t.Fatalf("stats after = %+v, want 2 dirty, 2 updated and one frame", after)
	}
	if u.Frame() != 1 {
		t.Fatalf("frame = %d, want 1", u.Frame())
	}
}

func TestSnapshotRestorePreservesDirtyRegion(t *testing.T) {
	u := newProbeGrid(3, 3, 1, 2)
	mustSeedProbe(t, u, 1, 1, 0, 6)
	if err := u.MarkDirty(1, 1, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProbeGrid(3, 3, 1, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.DirtyCount(); got != 5 {
		t.Fatalf("restored dirty count = %d, want 5", got)
	}
	cell, err := restored.CellAt(1, 1, 0)
	if err != nil {
		t.Fatalf("CellAt failed: %v", err)
	}
	if cell.State != impl.ProbeDirty || cell.Value != 6 {
		t.Fatalf("restored cell = %+v, want dirty value 6", cell)
	}
	result := mustUpdateProbes(t, restored)
	if result.Updated != 2 || result.RemainingDirty != 3 {
		t.Fatalf("restored update = %+v, want two updated and three remaining", result)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	u := newProbeGrid(3, 3, 1, 0)
	if err := u.MarkDirty(1, 1, 0); err != nil {
		t.Fatalf("MarkDirty failed: %v", err)
	}
	if err := u.Restore([]byte("not-a-probe-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := u.DirtyCount(); got != 5 {
		t.Fatalf("dirty count after bad restore = %d, want 5", got)
	}
}

func TestConcurrentMarkDirty(t *testing.T) {
	u := newProbeGrid(1, 1, 8, 0)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(z int) {
			defer wg.Done()
			errs <- u.MarkDirty(0, 0, z)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MarkDirty error = %v, want nil", err)
		}
	}
	if got := u.DirtyCount(); got != workers {
		t.Fatalf("dirty count = %d, want %d", got, workers)
	}
	result := mustUpdateProbes(t, u)
	if result.Updated != workers || !result.Complete {
		t.Fatalf("update result = %+v, want every cell updated", result)
	}
}
