package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-20"
)

func newGraceArbiter(grace, maxDisconnects, maxSeats int) *impl.ReconnectGraceArbiter {
	return impl.NewReconnectGraceArbiter(impl.GraceConfig{
		GraceFrames:    grace,
		MaxDisconnects: maxDisconnects,
		MaxSeats:       maxSeats,
	})
}

func mustJoin(t *testing.T, c *impl.ReconnectGraceArbiter, seat int, playerID string, frame int64, power int, backpack map[string]int) impl.SeatView {
	t.Helper()
	view, err := c.Join(seat, playerID, frame, power, backpack)
	if err != nil {
		t.Fatalf("Join(%q) failed: %v", playerID, err)
	}
	return view
}

func mustDisconnect(t *testing.T, c *impl.ReconnectGraceArbiter, playerID string, frame int64) impl.SeatView {
	t.Helper()
	view, err := c.Disconnect(playerID, frame)
	if err != nil {
		t.Fatalf("Disconnect(%q) failed: %v", playerID, err)
	}
	return view
}

func mustReconnect(t *testing.T, c *impl.ReconnectGraceArbiter, playerID, requestID string, frame int64) impl.ReconnectResult {
	t.Helper()
	result, err := c.Reconnect(playerID, requestID, frame)
	if err != nil {
		t.Fatalf("Reconnect(%q, %q) failed: %v", playerID, requestID, err)
	}
	return result
}

func TestJoinValidatesSeatAndPlayer(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	if _, err := c.Join(-1, "player-1", 10, 100, nil); !errors.Is(err, impl.ErrInvalidSeat) {
		t.Fatalf("negative seat error = %v, want ErrInvalidSeat", err)
	}
	if _, err := c.Join(0, " ", 10, 100, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	view := mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 4})
	if view.Seat != 0 || view.PlayerID != "player-1" || view.State != "online" || view.GraceRemaining != 10 {
		t.Fatalf("seat view = %+v, want an online seat 0", view)
	}
	if _, err := c.Join(0, "player-2", 11, 100, nil); !errors.Is(err, impl.ErrSeatTaken) {
		t.Fatalf("taken seat error = %v, want ErrSeatTaken", err)
	}
	if _, err := c.Join(1, "player-1", 11, 100, nil); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate player error = %v, want ErrPlayerExists", err)
	}
	if _, err := c.Join(4, "player-3", 11, 100, nil); !errors.Is(err, impl.ErrInvalidSeat) {
		t.Fatalf("out of range seat error = %v, want ErrInvalidSeat", err)
	}
}

func TestJoinRespectsSeatCap(t *testing.T) {
	c := newGraceArbiter(10, 3, 1)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	if _, err := c.Join(1, "player-2", 11, 100, nil); !errors.Is(err, impl.ErrInvalidSeat) {
		t.Fatalf("seat beyond cap error = %v, want ErrInvalidSeat", err)
	}
}

func TestUpdateStateAndBackpackCopy(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 5})
	if err := c.UpdateState("player-1", 120, map[string]int{"ammo": 7, "med": 1}, 11); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	backpack, err := c.Backpack("player-1")
	if err != nil {
		t.Fatalf("Backpack failed: %v", err)
	}
	if backpack["ammo"] != 7 || backpack["med"] != 1 {
		t.Fatalf("backpack = %v, want seven ammo and one med", backpack)
	}
	backpack["ammo"] = 99
	again, err := c.Backpack("player-1")
	if err != nil || again["ammo"] != 7 {
		t.Fatalf("backpack after mutation = %v/%v, want an isolated copy", again, err)
	}
	if _, err := c.Backpack("player-ghost"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown backpack error = %v, want ErrPlayerNotFound", err)
	}
}

func TestDisconnectCapturesFrameSnapshot(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 5})
	if err := c.UpdateState("player-1", 130, map[string]int{"ammo": 6}, 11); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	view := mustDisconnect(t, c, "player-1", 12)
	if view.State != "grace" || view.GraceRemaining != 10 || view.Disconnects != 1 || view.Seat != 0 {
		t.Fatalf("disconnect view = %+v, want grace with ten frames left", view)
	}
	player, ok := c.PlayerState("player-1")
	if !ok || player.State != "grace" || player.Seat != 0 {
		t.Fatalf("player state = %+v/%v, want grace on seat 0", player, ok)
	}
	seat, ok := c.Seat(0)
	if !ok || seat.PlayerID != "player-1" || seat.State != "grace" {
		t.Fatalf("seat view = %+v/%v, want the disconnected player", seat, ok)
	}
}

func TestReconnectRestoresDisconnectSnapshot(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 5})
	if err := c.UpdateState("player-1", 150, map[string]int{"ammo": 3, "med": 2}, 11); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	mustDisconnect(t, c, "player-1", 12)
	result := mustReconnect(t, c, "player-1", "request-1", 14)
	if !result.Restored || result.RequestID != "request-1" || result.Seat != 0 || result.Frame != 14 {
		t.Fatalf("reconnect result = %+v, want a restored seat 0", result)
	}
	if result.Snapshot.Frame != 12 || result.Snapshot.Power != 150 || result.Snapshot.Backpack["ammo"] != 3 || result.Snapshot.Backpack["med"] != 2 {
		t.Fatalf("restored snapshot = %+v, want the disconnect-frame state", result.Snapshot)
	}
	player, ok := c.PlayerState("player-1")
	if !ok || player.State != "online" {
		t.Fatalf("player after reconnect = %+v/%v, want online", player, ok)
	}
	backpack, err := c.Backpack("player-1")
	if err != nil || backpack["ammo"] != 3 || backpack["med"] != 2 {
		t.Fatalf("backpack after reconnect = %v/%v, want the snapshot", backpack, err)
	}
	if stats := c.Stats(); stats.Restores != 1 {
		t.Fatalf("restores = %d, want 1", stats.Restores)
	}
}

func TestReconnectRequestIsIdempotent(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	mustDisconnect(t, c, "player-1", 12)
	first := mustReconnect(t, c, "player-1", "request-1", 13)
	second := mustReconnect(t, c, "player-1", "request-1", 20)
	if !second.Restored || second.RequestID != first.RequestID || second.Frame != first.Frame || second.Seat != first.Seat {
		t.Fatalf("second reconnect = %+v, want the first result %+v", second, first)
	}
	if second.Snapshot.Frame != first.Snapshot.Frame || second.Snapshot.Power != first.Snapshot.Power {
		t.Fatalf("second snapshot = %+v, want the first snapshot %+v", second.Snapshot, first.Snapshot)
	}
	if stats := c.Stats(); stats.Restores != 1 {
		t.Fatalf("restores = %d, want 1 after a duplicate request", stats.Restores)
	}
}

func TestTickForfeitsAfterGracePoolRunsOut(t *testing.T) {
	c := newGraceArbiter(5, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	mustDisconnect(t, c, "player-1", 10)
	forfeits, err := c.Tick(16)
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if len(forfeits) != 1 || forfeits[0].PlayerID != "player-1" || forfeits[0].Seat != 0 || forfeits[0].Frame != 16 {
		t.Fatalf("forfeits = %+v, want player-1 on seat 0 at frame 16", forfeits)
	}
	if _, ok := c.Seat(0); ok {
		t.Fatal("forfeited seat is still present")
	}
	if _, ok := c.PlayerState("player-1"); ok {
		t.Fatal("forfeited player still has a state")
	}
	if _, err := c.Reconnect("player-1", "request-1", 16); !errors.Is(err, impl.ErrForfeited) {
		t.Fatalf("reconnect after forfeit error = %v, want ErrForfeited", err)
	}
	if stats := c.Stats(); stats.Forfeited != 1 || stats.InGrace != 0 {
		t.Fatalf("stats = %+v, want one forfeit and no grace seat", stats)
	}
}

func TestTickKeepsSeatWhileGraceRemains(t *testing.T) {
	c := newGraceArbiter(5, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	mustDisconnect(t, c, "player-1", 10)
	forfeits, err := c.Tick(14)
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if len(forfeits) != 0 {
		t.Fatalf("forfeits = %+v, want none while grace remains", forfeits)
	}
	view, ok := c.PlayerState("player-1")
	if !ok || view.State != "grace" || view.GraceRemaining != 1 {
		t.Fatalf("player state = %+v/%v, want grace with one frame left", view, ok)
	}
	result := mustReconnect(t, c, "player-1", "request-1", 14)
	if !result.Restored {
		t.Fatalf("reconnect = %+v, want restored", result)
	}
}

func TestDisconnectLimitForfeitsPlayer(t *testing.T) {
	c := newGraceArbiter(100, 2, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	mustDisconnect(t, c, "player-1", 10)
	mustReconnect(t, c, "player-1", "request-1", 11)
	mustDisconnect(t, c, "player-1", 20)
	mustReconnect(t, c, "player-1", "request-2", 21)
	if _, err := c.Disconnect("player-1", 30); !errors.Is(err, impl.ErrDisconnectLimit) {
		t.Fatalf("third disconnect error = %v, want ErrDisconnectLimit", err)
	}
	if _, ok := c.PlayerState("player-1"); ok {
		t.Fatal("player still present after the disconnect limit")
	}
	if _, ok := c.Seat(0); ok {
		t.Fatal("seat still present after the disconnect limit")
	}
	if stats := c.Stats(); stats.Forfeited != 1 {
		t.Fatalf("forfeited = %d, want 1", stats.Forfeited)
	}
}

func TestRunBotFrameOnlyDuringGrace(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	if _, err := c.RunBotFrame("player-1", 10); !errors.Is(err, impl.ErrNotInGrace) {
		t.Fatalf("bot frame while online error = %v, want ErrNotInGrace", err)
	}
	mustDisconnect(t, c, "player-1", 11)
	first, err := c.RunBotFrame("player-1", 12)
	if err != nil {
		t.Fatalf("first bot frame failed: %v", err)
	}
	if first.State != "grace" || first.BotFrames != 1 {
		t.Fatalf("first bot view = %+v, want one bot frame in grace", first)
	}
	second, err := c.RunBotFrame("player-1", 13)
	if err != nil {
		t.Fatalf("second bot frame failed: %v", err)
	}
	if second.BotFrames != 2 {
		t.Fatalf("bot frames = %d, want 2", second.BotFrames)
	}
	if stats := c.Stats(); stats.BotFrames != 2 {
		t.Fatalf("total bot frames = %d, want 2", stats.BotFrames)
	}
}

func TestLeaveReleasesSeat(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	if err := c.Leave("player-1", 11); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if _, ok := c.Seat(0); ok {
		t.Fatal("seat still present after leaving")
	}
	if _, ok := c.PlayerState("player-1"); ok {
		t.Fatal("player still present after leaving")
	}
	if err := c.Leave("player-1", 12); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("second leave error = %v, want ErrPlayerNotFound", err)
	}
	mustJoin(t, c, 0, "player-2", 13, 90, nil)
}

func TestStatsCounters(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	mustJoin(t, c, 1, "player-2", 10, 100, nil)
	mustDisconnect(t, c, "player-1", 11)
	if _, err := c.RunBotFrame("player-1", 12); err != nil {
		t.Fatalf("RunBotFrame failed: %v", err)
	}
	mustReconnect(t, c, "player-1", "request-1", 13)
	mustDisconnect(t, c, "player-2", 14)
	if _, err := c.Tick(30); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	stats := c.Stats()
	if stats.Seats != 1 || stats.Online != 1 || stats.InGrace != 0 || stats.Forfeited != 1 || stats.Restores != 1 || stats.BotFrames != 1 {
		t.Fatalf("stats = %+v, want 1 seat, 1 online, 1 forfeit, 1 restore, 1 bot frame", stats)
	}
}

func TestSnapshotRestorePreservesGraceState(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 5})
	mustJoin(t, c, 1, "player-2", 10, 90, nil)
	if err := c.UpdateState("player-1", 140, map[string]int{"ammo": 6}, 11); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	mustDisconnect(t, c, "player-1", 12)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGraceArbiter(10, 3, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first, ok := restored.PlayerState("player-1")
	if !ok || first.State != "grace" || first.GraceRemaining != 10 {
		t.Fatalf("restored player-1 = %+v/%v, want grace with ten frames", first, ok)
	}
	second, ok := restored.PlayerState("player-2")
	if !ok || second.State != "online" {
		t.Fatalf("restored player-2 = %+v/%v, want online", second, ok)
	}
	result := mustReconnect(t, restored, "player-1", "request-1", 13)
	if !result.Restored || result.Snapshot.Power != 140 || result.Snapshot.Frame != 12 {
		t.Fatalf("reconnect after restore = %+v, want the frozen snapshot", result)
	}
	if stats := restored.Stats(); stats.Restores != 1 || stats.Seats != 2 {
		t.Fatalf("stats after restore = %+v, want two seats and one restore", stats)
	}
}

func TestRestoreRejectsMalformedAndStaleFrame(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, nil)
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	player, ok := c.PlayerState("player-1")
	if !ok || player.State != "online" {
		t.Fatalf("player after bad restore = %+v/%v, want online", player, ok)
	}
	if err := c.UpdateState("player-1", 120, nil, 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale update error = %v, want ErrFrameOrder", err)
	}
	if _, err := c.Join(1, "player-2", 9, 100, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale join error = %v, want ErrFrameOrder", err)
	}
}

func TestConcurrentReconnectRestoresOnce(t *testing.T) {
	c := newGraceArbiter(10, 3, 4)
	mustJoin(t, c, 0, "player-1", 10, 100, map[string]int{"ammo": 5})
	mustDisconnect(t, c, "player-1", 11)

	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.ReconnectResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := c.Reconnect("player-1", "request-1", 12)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent reconnect error = %v", err)
		}
	}
	count := 0
	for result := range results {
		count++
		if !result.Restored || result.RequestID != "request-1" || result.Snapshot.Power != 100 {
			t.Fatalf("result = %+v, want the same restored snapshot", result)
		}
	}
	if count != workers {
		t.Fatalf("results = %d, want %d", count, workers)
	}
	if stats := c.Stats(); stats.Restores != 1 {
		t.Fatalf("restores = %d, want 1 for duplicate requests", stats.Restores)
	}
	if player, ok := c.PlayerState("player-1"); !ok || player.State != "online" {
		t.Fatalf("player after concurrent reconnect = %+v/%v, want online", player, ok)
	}
}
