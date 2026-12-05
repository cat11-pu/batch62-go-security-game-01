package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-14"
)

func newMkaArbiter(window int) *impl.MkaKeyArbiter {
	return impl.NewMkaKeyArbiter(impl.MkaConfig{
		MaxReplayWindow: window,
		MaxParticipants: 8,
		DrainTicks:      10,
	})
}

func mustMkaJoin(t *testing.T, a *impl.MkaKeyArbiter, id string, priority, portID int) impl.MkaElection {
	t.Helper()
	election, err := a.Join(impl.MkaParticipant{ID: id, Priority: priority, PortID: portID, Active: true})
	if err != nil {
		t.Fatalf("Join(%q, %d, %d) failed: %v", id, priority, portID, err)
	}
	return election
}

func mustMkaKey(t *testing.T, a *impl.MkaKeyArbiter, serverID string, keyNumber, now int) impl.MkaKey {
	t.Helper()
	key, err := a.DistributeKey(serverID, keyNumber, now)
	if err != nil {
		t.Fatalf("DistributeKey(%q, %d, %d) failed: %v", serverID, keyNumber, now, err)
	}
	return key
}

func mustMkaInstall(t *testing.T, a *impl.MkaKeyArbiter, channelID string, keyNumber, now int) {
	t.Helper()
	if err := a.InstallKey(channelID, keyNumber, now); err != nil {
		t.Fatalf("InstallKey(%q, %d, %d) failed: %v", channelID, keyNumber, now, err)
	}
}

func TestJoinAndElectionPickHighestPriority(t *testing.T) {
	a := newMkaArbiter(4)
	empty := a.Election()
	if empty.ServerID != "" || empty.Participants != 0 {
		t.Fatalf("empty election = %+v, want no server", empty)
	}
	first := mustMkaJoin(t, a, "peer-a", 5, 1)
	if first.ServerID != "peer-a" || first.Priority != 5 || first.Participants != 1 {
		t.Fatalf("first election = %+v, want peer-a", first)
	}
	second := mustMkaJoin(t, a, "peer-b", 9, 1)
	if second.ServerID != "peer-b" || second.Priority != 9 || second.Participants != 2 {
		t.Fatalf("second election = %+v, want peer-b", second)
	}
	third := mustMkaJoin(t, a, "peer-c", 9, 2)
	if third.ServerID != "peer-b" || third.Participants != 3 {
		t.Fatalf("third election = %+v, want peer-b as the identifier tie-break", third)
	}
	stats := a.Stats()
	if stats.Participants != 3 || stats.Elections != 3 {
		t.Fatalf("stats = %+v, want three participants and three elections", stats)
	}
}

func TestJoinRejectsInvalidAndParticipantBudget(t *testing.T) {
	a := impl.NewMkaKeyArbiter(impl.MkaConfig{
		MaxReplayWindow: 4,
		MaxParticipants: 2,
		DrainTicks:      5,
	})
	bad := []impl.MkaParticipant{
		{ID: "", Priority: 1, PortID: 1, Active: true},
		{ID: "peer-a", Priority: -1, PortID: 1, Active: true},
		{ID: "peer-a", Priority: 1, PortID: -1, Active: true},
	}
	for _, participant := range bad {
		if _, err := a.Join(participant); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Join(%+v) error = %v, want ErrInvalidRequest", participant, err)
		}
	}
	mustMkaJoin(t, a, "peer-a", 1, 1)
	mustMkaJoin(t, a, "peer-b", 2, 1)
	if _, err := a.Join(impl.MkaParticipant{ID: "peer-c", Priority: 3, PortID: 1, Active: true}); !errors.Is(err, impl.ErrParticipantBudget) {
		t.Fatalf("over-budget join error = %v, want ErrParticipantBudget", err)
	}
	if got := a.Stats().Participants; got != 2 {
		t.Fatalf("Participants = %d, want 2", got)
	}
	updated := mustMkaJoin(t, a, "peer-a", 7, 1)
	if updated.ServerID != "peer-a" || updated.Priority != 7 {
		t.Fatalf("updated election = %+v, want peer-a with priority 7", updated)
	}
	if got := a.Stats().Participants; got != 2 {
		t.Fatalf("Participants after update = %d, want 2", got)
	}
}

func TestLeaveRecomputesElection(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaJoin(t, a, "peer-b", 3, 1)
	if _, err := a.Leave("peer-missing", 1); !errors.Is(err, impl.ErrParticipantUnknown) {
		t.Fatalf("unknown leave error = %v, want ErrParticipantUnknown", err)
	}
	election, err := a.Leave("peer-a", 1)
	if err != nil {
		t.Fatalf("Leave(peer-a) failed: %v", err)
	}
	if election.ServerID != "peer-b" || election.Participants != 1 {
		t.Fatalf("election after leaving the server = %+v, want peer-b", election)
	}
	last, err := a.Leave("peer-b", 1)
	if err != nil {
		t.Fatalf("Leave(peer-b) failed: %v", err)
	}
	if last.ServerID != "" || last.Participants != 0 {
		t.Fatalf("election after the last leave = %+v, want no server", last)
	}
	if got := a.Stats().Elections; got != 4 {
		t.Fatalf("Elections = %d, want 4", got)
	}
}

func TestDistributeKeyRequiresElectedServer(t *testing.T) {
	a := newMkaArbiter(4)
	if _, err := a.DistributeKey("peer-a", 1, 0); !errors.Is(err, impl.ErrNotKeyServer) {
		t.Fatalf("distribution without a server error = %v, want ErrNotKeyServer", err)
	}
	mustMkaJoin(t, a, "peer-a", 5, 1)
	if _, err := a.DistributeKey("peer-b", 1, 0); !errors.Is(err, impl.ErrNotKeyServer) {
		t.Fatalf("distribution by a peer error = %v, want ErrNotKeyServer", err)
	}
	if _, err := a.DistributeKey("peer-a", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero key number error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.DistributeKey("peer-a", 1, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative time error = %v, want ErrInvalidRequest", err)
	}
	key := mustMkaKey(t, a, "peer-a", 1, 5)
	if key.KeyNumber != 1 || key.ServerID != "peer-a" || key.DistributedAt != 5 || key.State != "distributed" {
		t.Fatalf("distributed key = %+v, want key 1 from peer-a at 5", key)
	}
	stored, ok := a.KeyInfo(1)
	if !ok || stored != key {
		t.Fatalf("KeyInfo = %+v/%v, want %+v", stored, ok, key)
	}
	if _, ok := a.KeyInfo(2); ok {
		t.Fatal("KeyInfo reported a key that was never distributed")
	}
	if _, err := a.DistributeKey("peer-a", 1, 6); !errors.Is(err, impl.ErrKeyRegression) {
		t.Fatalf("key regression error = %v, want ErrKeyRegression", err)
	}
	second := mustMkaKey(t, a, "peer-a", 2, 6)
	if second.KeyNumber != 2 {
		t.Fatalf("second key = %+v, want key 2", second)
	}
}

func TestInstallKeyRequiresDistributedKeyAndMonotonic(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	if err := a.InstallKey("", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank channel error = %v, want ErrInvalidRequest", err)
	}
	if err := a.InstallKey("ch-1", 1, 0); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	channel, ok := a.ChannelInfo("ch-1")
	if !ok || channel.KeyNumber != 1 || channel.Watermark != 0 || channel.Window != 4 {
		t.Fatalf("ChannelInfo = %+v/%v, want key 1 with an empty window", channel, ok)
	}
	mustMkaKey(t, a, "peer-a", 2, 1)
	mustMkaInstall(t, a, "ch-1", 2, 1)
	if err := a.InstallKey("ch-1", 1, 2); !errors.Is(err, impl.ErrKeyRegression) {
		t.Fatalf("channel key regression error = %v, want ErrKeyRegression", err)
	}
	if err := a.InstallKey("ch-1", 2, 2); err != nil {
		t.Fatalf("idempotent install failed: %v", err)
	}
}

func TestInstallKeyMarksOldDraining(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	mustMkaKey(t, a, "peer-a", 2, 5)
	mustMkaInstall(t, a, "ch-1", 2, 5)
	old, ok := a.KeyInfo(1)
	if !ok || old.State != "draining" || old.DrainUntil != 15 {
		t.Fatalf("old key = %+v/%v, want draining until 15", old, ok)
	}
	current, ok := a.KeyInfo(2)
	if !ok || current.State != "installed" {
		t.Fatalf("new key = %+v/%v, want installed", current, ok)
	}
	channel, ok := a.ChannelInfo("ch-1")
	if !ok || channel.KeyNumber != 2 {
		t.Fatalf("channel = %+v/%v, want key 2", channel, ok)
	}
	stats := a.Stats()
	if stats.Keys != 2 || stats.Installed != 1 || stats.Draining != 1 {
		t.Fatalf("stats = %+v, want one installed and one draining key", stats)
	}
}

func TestTickRetiresDrainedKeys(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	mustMkaKey(t, a, "peer-a", 2, 5)
	mustMkaInstall(t, a, "ch-1", 2, 5)
	retired, err := a.Tick(15)
	if err != nil || retired != 0 {
		t.Fatalf("Tick(15) = %d/%v, want no retirement", retired, err)
	}
	retired, err = a.Tick(16)
	if err != nil || retired != 1 {
		t.Fatalf("Tick(16) = %d/%v, want one retirement", retired, err)
	}
	old, ok := a.KeyInfo(1)
	if !ok || old.State != "retired" {
		t.Fatalf("old key after tick = %+v/%v, want retired", old, ok)
	}
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 1}, 16); !errors.Is(err, impl.ErrKeyNotInstalled) {
		t.Fatalf("retired key receive error = %v, want ErrKeyNotInstalled", err)
	}
	if retired, err := a.Tick(30); err != nil || retired != 0 {
		t.Fatalf("second Tick = %d/%v, want no further retirement", retired, err)
	}
}

func TestReceiveAcceptsInWindow(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	first, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 1}, 0)
	if err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if !first.Accepted || first.Watermark != 1 || first.KeyNumber != 1 {
		t.Fatalf("first decision = %+v, want accepted at watermark 1", first)
	}
	second, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 3}, 0)
	if err != nil || !second.Accepted || second.Watermark != 3 {
		t.Fatalf("second decision = %+v/%v, want accepted at watermark 3", second, err)
	}
	third, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 2}, 0)
	if err != nil || !third.Accepted || third.Watermark != 3 {
		t.Fatalf("out-of-order decision = %+v/%v, want accepted without advancing the watermark", third, err)
	}
	stats := a.Stats()
	if stats.Received != 3 || stats.Accepted != 3 || stats.Dropped != 0 {
		t.Fatalf("stats = %+v, want three accepted frames", stats)
	}
}

func TestReceiveDropsReplay(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	frame := impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 2}
	first, err := a.Receive(frame, 0)
	if err != nil || !first.Accepted || first.Watermark != 2 {
		t.Fatalf("first frame = %+v/%v, want accepted at watermark 2", first, err)
	}
	second, err := a.Receive(frame, 0)
	if err != nil {
		t.Fatalf("replay returned error %v, want a silent drop", err)
	}
	if second.Accepted || second.Reason != "replay" || second.Watermark != 2 {
		t.Fatalf("replay decision = %+v, want a replay drop", second)
	}
	stats := a.Stats()
	if stats.Accepted != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one accepted and one dropped", stats)
	}
}

func TestReceiveRejectsOutsideWindow(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	high, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 5}, 0)
	if err != nil {
		t.Fatalf("far frame returned error %v, want a silent drop", err)
	}
	if high.Accepted || high.Reason != "outside-window" || high.Watermark != 0 {
		t.Fatalf("far frame decision = %+v, want an outside-window drop", high)
	}
	for _, number := range []int{3, 6, 8} {
		decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: number}, 0)
		if err != nil || !decision.Accepted {
			t.Fatalf("frame %d = %+v/%v, want accepted", number, decision, err)
		}
	}
	low, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 4}, 0)
	if err != nil {
		t.Fatalf("lower frame returned error %v, want a silent drop", err)
	}
	if low.Accepted || low.Reason != "outside-window" || low.Watermark != 8 {
		t.Fatalf("lower frame decision = %+v, want an outside-window drop at watermark 8", low)
	}
	stats := a.Stats()
	if stats.Accepted != 3 || stats.Dropped != 2 {
		t.Fatalf("stats = %+v, want three accepted and two dropped", stats)
	}
}

func TestReceiveRejectsUnknownChannelOrKey(t *testing.T) {
	a := newMkaArbiter(4)
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-missing", KeyNumber: 1, MessageNumber: 1}, 0); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("unknown channel error = %v, want ErrChannelUnknown", err)
	}
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	mustMkaKey(t, a, "peer-a", 2, 1)
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 2, MessageNumber: 1}, 1); !errors.Is(err, impl.ErrKeyNotInstalled) {
		t.Fatalf("uninstalled key error = %v, want ErrKeyNotInstalled", err)
	}
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 9, MessageNumber: 1}, 1); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	stats := a.Stats()
	if stats.Received != 3 || stats.Rejected != 3 {
		t.Fatalf("stats = %+v, want three rejected frames", stats)
	}
}

func TestConcurrentReceiveAdvancesWatermarkOnce(t *testing.T) {
	a := impl.NewMkaKeyArbiter(impl.MkaConfig{MaxReplayWindow: 16, MaxParticipants: 8, DrainTicks: 10})
	mustMkaJoin(t, a, "peer-a", 5, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	frame := impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 7}
	const workers = 32
	var wg sync.WaitGroup
	decisions := make(chan impl.MkaDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := a.Receive(frame, 0)
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent receive error = %v, want nil", err)
		}
	}
	accepted := 0
	dropped := 0
	for decision := range decisions {
		if decision.Accepted {
			accepted++
		} else {
			dropped++
			if decision.Reason != "replay" {
				t.Fatalf("dropped reason = %q, want replay", decision.Reason)
			}
		}
	}
	if accepted != 1 || dropped != workers-1 {
		t.Fatalf("accepted/dropped = %d/%d, want 1/%d", accepted, dropped, workers-1)
	}
	channel, ok := a.ChannelInfo("ch-1")
	if !ok || channel.Watermark != 7 {
		t.Fatalf("channel after concurrent receive = %+v/%v, want watermark 7", channel, ok)
	}
	stats := a.Stats()
	if stats.Accepted != 1 || stats.Dropped != workers-1 {
		t.Fatalf("stats = %+v, want one acceptance and %d drops", stats, workers-1)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 9, 1)
	mustMkaJoin(t, a, "peer-b", 4, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	for _, number := range []int{1, 2} {
		decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: number}, 0)
		if err != nil || !decision.Accepted {
			t.Fatalf("setup frame %d = %+v/%v, want accepted", number, decision, err)
		}
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMkaKeyArbiter(impl.MkaConfig{MaxReplayWindow: 1, MaxParticipants: 1, DrainTicks: 0})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Election() != a.Election() {
		t.Fatalf("restored election = %+v, want %+v", restored.Election(), a.Election())
	}
	channel, ok := restored.ChannelInfo("ch-1")
	if !ok || channel.Watermark != 2 || channel.KeyNumber != 1 || channel.Window != 4 {
		t.Fatalf("restored channel = %+v/%v, want key 1 at watermark 2", channel, ok)
	}
	if key, ok := restored.KeyInfo(1); !ok || key.State != "installed" {
		t.Fatalf("restored key = %+v/%v, want installed key 1", key, ok)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	replay, err := restored.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 2}, 0)
	if err != nil || replay.Accepted || replay.Reason != "replay" {
		t.Fatalf("replay after restore = %+v/%v, want a replay drop", replay, err)
	}
	next, err := restored.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 3}, 0)
	if err != nil || !next.Accepted || next.Watermark != 3 {
		t.Fatalf("frame after restore = %+v/%v, want accepted at watermark 3", next, err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 9, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 2}, 0); err != nil {
		t.Fatalf("setup receive failed: %v", err)
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	channel, ok := a.ChannelInfo("ch-1")
	if !ok || channel.Watermark != 2 {
		t.Fatalf("channel after bad restore = %+v/%v, want watermark 2", channel, ok)
	}
	if decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 3}, 0); err != nil || !decision.Accepted {
		t.Fatalf("receive after bad restore = %+v/%v, want accepted", decision, err)
	}
}

func TestStatsCounters(t *testing.T) {
	a := newMkaArbiter(4)
	mustMkaJoin(t, a, "peer-a", 9, 1)
	mustMkaJoin(t, a, "peer-b", 4, 1)
	mustMkaKey(t, a, "peer-a", 1, 0)
	mustMkaInstall(t, a, "ch-1", 1, 0)
	if decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 3}, 0); err != nil || !decision.Accepted {
		t.Fatalf("accepted frame = %+v/%v", decision, err)
	}
	if decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 3}, 0); err != nil || decision.Accepted {
		t.Fatalf("replay frame = %+v/%v, want dropped", decision, err)
	}
	if decision, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 1, MessageNumber: 8}, 0); err != nil || decision.Accepted {
		t.Fatalf("outside frame = %+v/%v, want dropped", decision, err)
	}
	if _, err := a.Receive(impl.MkaFrame{ChannelID: "ch-1", KeyNumber: 99, MessageNumber: 1}, 0); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	want := impl.MkaStats{
		Participants: 2,
		Elections:    2,
		Keys:         1,
		Installed:    1,
		Draining:     0,
		Retired:      0,
		Received:     4,
		Accepted:     1,
		Dropped:      2,
		Rejected:     1,
	}
	if got := a.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}
