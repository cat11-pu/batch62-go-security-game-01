package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-08"
)

const (
	pinCurrent = "spki-primary"
	pinBackup  = "spki-backup"
	pinNext    = "spki-next"
	pinOther   = "spki-other"
)

func newPins(maxPins, coverRounds int) *impl.SpkiPinSetGuard {
	return impl.NewSpkiPinSetGuard(impl.PinConfig{MaxPins: maxPins, CoverRounds: coverRounds})
}

func mustPinLoad(t *testing.T, g *impl.SpkiPinSetGuard, chainPin, backupPin string) {
	t.Helper()
	if err := g.Load(chainPin, backupPin); err != nil {
		t.Fatalf("Load(%q, %q) failed: %v", chainPin, backupPin, err)
	}
}

func mustPinRotate(t *testing.T, g *impl.SpkiPinSetGuard, newPin string) impl.Rotation {
	t.Helper()
	rotation, err := g.Rotate(newPin)
	if err != nil {
		t.Fatalf("Rotate(%q) failed: %v", newPin, err)
	}
	return rotation
}

func hasPin(pins []string, target string) bool {
	for _, pin := range pins {
		if pin == target {
			return true
		}
	}
	return false
}

func samePins(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLoadRequiresTwoDistinctPins(t *testing.T) {
	g := newPins(4, 3)
	if err := g.Load(" ", pinBackup); !errors.Is(err, impl.ErrPinSetTooSmall) {
		t.Fatalf("blank chain pin error = %v, want ErrPinSetTooSmall", err)
	}
	if err := g.Load(pinCurrent, " "); !errors.Is(err, impl.ErrPinSetTooSmall) {
		t.Fatalf("blank backup pin error = %v, want ErrPinSetTooSmall", err)
	}
	if err := g.Load("spki-same", "spki-same"); !errors.Is(err, impl.ErrPinSetTooSmall) {
		t.Fatalf("duplicate pin load error = %v, want ErrPinSetTooSmall", err)
	}
	mustPinLoad(t, g, pinCurrent, pinBackup)
	pins := g.Pins()
	if len(pins) != 2 || !hasPin(pins, pinCurrent) || !hasPin(pins, pinBackup) {
		t.Fatalf("pins = %v, want the current and backup pins", pins)
	}
	active, ok := g.ActivePin()
	if !ok || active != pinCurrent {
		t.Fatalf("active pin = %q/%v, want %q", active, ok, pinCurrent)
	}
	backup, ok := g.BackupPin()
	if !ok || backup != pinBackup {
		t.Fatalf("backup pin = %q/%v, want %q", backup, ok, pinBackup)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state = %q, want %q", state, impl.PinConfigured)
	}
	if stats := g.Stats(); stats.Pins != 2 || stats.Round != 0 {
		t.Fatalf("stats = %+v, want two pins in round 0", stats)
	}
}

func TestLoadRejectsBudgetBelowTwo(t *testing.T) {
	g := newPins(1, 3)
	if err := g.Load(pinCurrent, pinBackup); !errors.Is(err, impl.ErrPinSetTooSmall) {
		t.Fatalf("small budget load error = %v, want ErrPinSetTooSmall", err)
	}
	if state := g.State(); state != impl.PinEmpty {
		t.Fatalf("state = %q, want %q", state, impl.PinEmpty)
	}
	if stats := g.Stats(); stats.Pins != 0 {
		t.Fatalf("pins = %d, want 0", stats.Pins)
	}
	if cfg := g.Config(); cfg.MaxPins != 1 {
		t.Fatalf("config = %+v, want MaxPins 1", cfg)
	}
}

func TestVerifyChainMatchesConfiguredPin(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	verdict, err := g.VerifyChain([]string{pinCurrent})
	if err != nil {
		t.Fatalf("VerifyChain failed: %v", err)
	}
	if !verdict.Matched || verdict.MatchedPin != pinCurrent || verdict.Round != 0 {
		t.Fatalf("verdict = %+v, want a match on %q in round 0", verdict, pinCurrent)
	}
	stats := g.Stats()
	if stats.Matches != 1 || stats.Mismatches != 0 || stats.FailedClosed {
		t.Fatalf("stats = %+v, want one match and no failure", stats)
	}
}

func TestVerifyChainMismatchFailsClosed(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	verdict, err := g.VerifyChain([]string{pinOther})
	if !errors.Is(err, impl.ErrChainMismatch) {
		t.Fatalf("mismatch error = %v, want ErrChainMismatch", err)
	}
	if verdict.Matched {
		t.Fatalf("verdict = %+v, want no match", verdict)
	}
	if state := g.State(); state != impl.PinFailedClosed {
		t.Fatalf("state = %q, want %q", state, impl.PinFailedClosed)
	}
	stats := g.Stats()
	if stats.Mismatches != 1 || !stats.FailedClosed {
		t.Fatalf("stats = %+v, want one mismatch and failed closed", stats)
	}
	if _, err := g.VerifyChain([]string{pinCurrent}); !errors.Is(err, impl.ErrPinFailedClosed) {
		t.Fatalf("check after failure error = %v, want ErrPinFailedClosed", err)
	}
	if stats := g.Stats(); stats.Matches != 0 {
		t.Fatalf("matches after failed closed = %d, want 0", stats.Matches)
	}
}

func TestLoadRecoversFromFailedClosed(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	if _, err := g.VerifyChain([]string{pinOther}); !errors.Is(err, impl.ErrChainMismatch) {
		t.Fatalf("mismatch error = %v, want ErrChainMismatch", err)
	}
	nextBackup := "spki-next-backup"
	mustPinLoad(t, g, pinNext, nextBackup)
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state = %q, want %q", state, impl.PinConfigured)
	}
	if stats := g.Stats(); stats.Pins != 2 || stats.Round != 0 || stats.Matches != 0 || stats.Mismatches != 0 || stats.FailedClosed {
		t.Fatalf("stats after reload = %+v, want a fresh configured set", stats)
	}
	verdict, err := g.VerifyChain([]string{pinNext})
	if err != nil || !verdict.Matched || verdict.MatchedPin != pinNext {
		t.Fatalf("verify after reload = %+v/%v, want a match on %q", verdict, err, pinNext)
	}
}

func TestVerifyChainRequiresConfiguredStateAndChain(t *testing.T) {
	g := newPins(4, 3)
	if _, err := g.VerifyChain([]string{pinCurrent}); !errors.Is(err, impl.ErrPinSetEmpty) {
		t.Fatalf("empty guard check error = %v, want ErrPinSetEmpty", err)
	}
	mustPinLoad(t, g, pinCurrent, pinBackup)
	if _, err := g.VerifyChain(nil); !errors.Is(err, impl.ErrInvalidChain) {
		t.Fatalf("nil chain error = %v, want ErrInvalidChain", err)
	}
	if _, err := g.VerifyChain([]string{}); !errors.Is(err, impl.ErrInvalidChain) {
		t.Fatalf("empty chain error = %v, want ErrInvalidChain", err)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state = %q, want %q", state, impl.PinConfigured)
	}
	if stats := g.Stats(); stats.Mismatches != 0 || stats.FailedClosed {
		t.Fatalf("stats = %+v, want no mismatch for invalid chains", stats)
	}
	verdict, err := g.VerifyChain([]string{pinCurrent})
	if err != nil || !verdict.Matched {
		t.Fatalf("valid chain after invalid inputs = %+v/%v, want a match", verdict, err)
	}
}

func TestRotateAddsNewPinAndMarksRetiring(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	rotation := mustPinRotate(t, g, pinNext)
	if rotation.ActivePin != pinNext || rotation.RetiringPin != pinCurrent || rotation.RemoveAtRound != 3 {
		t.Fatalf("rotation = %+v, want %q active and %q retired at round 3", rotation, pinNext, pinCurrent)
	}
	if len(rotation.Pins) != 3 || !hasPin(rotation.Pins, pinNext) || !hasPin(rotation.Pins, pinCurrent) {
		t.Fatalf("rotation pins = %v, want the new, retiring and backup pins", rotation.Pins)
	}
	pins := g.Pins()
	if len(pins) != 3 || !hasPin(pins, pinNext) || !hasPin(pins, pinCurrent) || !hasPin(pins, pinBackup) {
		t.Fatalf("pins = %v, want three pins after rotation", pins)
	}
	active, ok := g.ActivePin()
	if !ok || active != pinNext {
		t.Fatalf("active pin = %q/%v, want %q", active, ok, pinNext)
	}
	backup, ok := g.BackupPin()
	if !ok || backup != pinBackup {
		t.Fatalf("backup pin = %q/%v, want %q", backup, ok, pinBackup)
	}
	if state := g.State(); state != impl.PinRotating {
		t.Fatalf("state = %q, want %q", state, impl.PinRotating)
	}
	if stats := g.Stats(); stats.Rotations != 1 || stats.Round != 0 {
		t.Fatalf("stats = %+v, want one rotation in round 0", stats)
	}
}

func TestRotateRejectsDuplicatePin(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	if _, err := g.Rotate(pinCurrent); !errors.Is(err, impl.ErrPinDuplicate) {
		t.Fatalf("duplicate current pin error = %v, want ErrPinDuplicate", err)
	}
	if _, err := g.Rotate(pinBackup); !errors.Is(err, impl.ErrPinDuplicate) {
		t.Fatalf("duplicate backup pin error = %v, want ErrPinDuplicate", err)
	}
	if _, err := g.Rotate(" "); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("blank new pin error = %v, want ErrInvalidPin", err)
	}
	if pins := g.Pins(); len(pins) != 2 {
		t.Fatalf("pins after rejected rotations = %v, want two", pins)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state = %q, want %q", state, impl.PinConfigured)
	}
	mustPinRotate(t, g, pinNext)
	if _, err := g.Rotate(pinNext); !errors.Is(err, impl.ErrPinDuplicate) {
		t.Fatalf("duplicate after rotation error = %v, want ErrPinDuplicate", err)
	}
}

func TestRotateEnforcesPinBudget(t *testing.T) {
	g := newPins(3, 5)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	mustPinRotate(t, g, pinNext)
	if pins := g.Pins(); len(pins) != 3 {
		t.Fatalf("pins after first rotation = %v, want three", pins)
	}
	if _, err := g.Rotate("spki-second"); !errors.Is(err, impl.ErrPinBudget) {
		t.Fatalf("over-budget rotation error = %v, want ErrPinBudget", err)
	}
	if pins := g.Pins(); len(pins) != 3 || hasPin(pins, "spki-second") {
		t.Fatalf("pins after rejected rotation = %v, want the previous three", pins)
	}
	round, err := g.Advance(5)
	if err != nil || round != 5 {
		t.Fatalf("Advance(5) = %d/%v, want round 5", round, err)
	}
	pins := g.Pins()
	if len(pins) != 2 || hasPin(pins, pinCurrent) || !hasPin(pins, pinBackup) || !hasPin(pins, pinNext) {
		t.Fatalf("pins after coverage = %v, want backup and next only", pins)
	}
	if _, err := g.Rotate("spki-second"); err != nil {
		t.Fatalf("rotation after coverage failed: %v", err)
	}
	if pins := g.Pins(); len(pins) != 3 {
		t.Fatalf("pins after second rotation = %v, want three", pins)
	}
}

func TestAdvanceExpiresRetiringPins(t *testing.T) {
	g := newPins(4, 2)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	mustPinRotate(t, g, pinNext)
	if _, err := g.Advance(-1); !errors.Is(err, impl.ErrInvalidAdvance) {
		t.Fatalf("negative advance error = %v, want ErrInvalidAdvance", err)
	}
	if stats := g.Stats(); stats.Round != 0 {
		t.Fatalf("round after rejected advance = %d, want 0", stats.Round)
	}
	round, err := g.Advance(1)
	if err != nil || round != 1 {
		t.Fatalf("Advance(1) = %d/%v, want round 1", round, err)
	}
	if pins := g.Pins(); len(pins) != 3 || !hasPin(pins, pinCurrent) {
		t.Fatalf("pins before coverage expiry = %v, want the retiring pin present", pins)
	}
	if state := g.State(); state != impl.PinRotating {
		t.Fatalf("state before expiry = %q, want %q", state, impl.PinRotating)
	}
	round, err = g.Advance(1)
	if err != nil || round != 2 {
		t.Fatalf("Advance(1) = %d/%v, want round 2", round, err)
	}
	pins := g.Pins()
	if len(pins) != 2 || hasPin(pins, pinCurrent) || !hasPin(pins, pinBackup) || !hasPin(pins, pinNext) {
		t.Fatalf("pins after coverage expiry = %v, want backup and next only", pins)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state after expiry = %q, want %q", state, impl.PinConfigured)
	}
	if stats := g.Stats(); stats.Round != 2 {
		t.Fatalf("round = %d, want 2", stats.Round)
	}
}

func TestVerifyConnectionUsesCurrentPins(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	if err := g.VerifyConnection(pinCurrent); err != nil {
		t.Fatalf("active connection pin rejected: %v", err)
	}
	if err := g.VerifyConnection(pinBackup); err != nil {
		t.Fatalf("backup connection pin rejected: %v", err)
	}
	if err := g.VerifyConnection(pinOther); !errors.Is(err, impl.ErrPinNotPinned) {
		t.Fatalf("unknown connection pin error = %v, want ErrPinNotPinned", err)
	}
	mustPinRotate(t, g, pinNext)
	if err := g.VerifyConnection(pinCurrent); err != nil {
		t.Fatalf("retiring connection pin rejected inside coverage: %v", err)
	}
	if err := g.VerifyConnection(pinNext); err != nil {
		t.Fatalf("new active connection pin rejected: %v", err)
	}
}

func TestConcurrentVerifyChainIsAtomic(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := g.VerifyChain([]string{pinCurrent})
			if err == nil && (!verdict.Matched || verdict.MatchedPin != pinCurrent) {
				err = errors.New("unexpected verdict")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent chain check error = %v, want nil", err)
		}
	}
	stats := g.Stats()
	if stats.Matches != workers || stats.FailedClosed {
		t.Fatalf("stats = %+v, want %d matches", stats, workers)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state = %q, want %q", state, impl.PinConfigured)
	}
}

func TestSnapshotRestorePreservesPinSet(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	mustPinRotate(t, g, pinNext)
	if _, err := g.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPins(4, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if !samePins(restored.Pins(), g.Pins()) {
		t.Fatalf("restored pins = %v, want %v", restored.Pins(), g.Pins())
	}
	if state := restored.State(); state != impl.PinRotating {
		t.Fatalf("restored state = %q, want %q", state, impl.PinRotating)
	}
	if stats := restored.Stats(); stats.Round != 1 {
		t.Fatalf("restored round = %d, want 1", stats.Round)
	}
	active, ok := restored.ActivePin()
	if !ok || active != pinNext {
		t.Fatalf("restored active pin = %q/%v, want %q", active, ok, pinNext)
	}
	backup, ok := restored.BackupPin()
	if !ok || backup != pinBackup {
		t.Fatalf("restored backup pin = %q/%v, want %q", backup, ok, pinBackup)
	}
	if verdict, err := restored.VerifyChain([]string{pinCurrent}); err != nil || !verdict.Matched {
		t.Fatalf("retiring pin after restore = %+v/%v, want a match", verdict, err)
	}
	round, err := restored.Advance(2)
	if err != nil || round != 3 {
		t.Fatalf("Advance(2) after restore = %d/%v, want round 3", round, err)
	}
	pins := restored.Pins()
	if len(pins) != 2 || hasPin(pins, pinCurrent) {
		t.Fatalf("pins after restored coverage = %v, want the retiring pin removed", pins)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	mustPinRotate(t, g, pinNext)
	beforeStats := g.Stats()
	beforePins := append([]string(nil), g.Pins()...)
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if g.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", g.Stats(), beforeStats)
	}
	if !samePins(g.Pins(), beforePins) {
		t.Fatalf("pins after bad restore = %v, want %v", g.Pins(), beforePins)
	}
	if state := g.State(); state != impl.PinRotating {
		t.Fatalf("state after bad restore = %q, want %q", state, impl.PinRotating)
	}
	if verdict, err := g.VerifyChain([]string{pinCurrent}); err != nil || !verdict.Matched {
		t.Fatalf("retiring pin after bad restore = %+v/%v, want a match", verdict, err)
	}
}

func TestReloadResetsSetAndRound(t *testing.T) {
	g := newPins(4, 3)
	mustPinLoad(t, g, pinCurrent, pinBackup)
	mustPinRotate(t, g, pinNext)
	if _, err := g.Advance(3); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if stats := g.Stats(); stats.Rotations != 1 || stats.Round != 3 {
		t.Fatalf("stats before reload = %+v, want one rotation in round 3", stats)
	}
	nextBackup := "spki-two-backup"
	mustPinLoad(t, g, "spki-two", nextBackup)
	pins := g.Pins()
	if len(pins) != 2 || !hasPin(pins, "spki-two") || !hasPin(pins, nextBackup) || hasPin(pins, pinCurrent) {
		t.Fatalf("pins after reload = %v, want only the new current and backup pins", pins)
	}
	if state := g.State(); state != impl.PinConfigured {
		t.Fatalf("state after reload = %q, want %q", state, impl.PinConfigured)
	}
	stats := g.Stats()
	if stats.Round != 0 || stats.Rotations != 0 || stats.Matches != 0 || stats.Mismatches != 0 || stats.FailedClosed {
		t.Fatalf("stats after reload = %+v, want a fresh configured set", stats)
	}
	verdict, err := g.VerifyChain([]string{"spki-two"})
	if err != nil || !verdict.Matched {
		t.Fatalf("verify after reload = %+v/%v, want a match", verdict, err)
	}
}
