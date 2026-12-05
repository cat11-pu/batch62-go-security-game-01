package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-18"
)

func newRotation(window, min int) *impl.MapRotationArbiter {
	return impl.NewMapRotationArbiter(impl.RotationConfig{NoRepeatWindow: window, MinCandidates: min})
}

func mustMap(t *testing.T, a *impl.MapRotationArbiter, mapID string, weight int) {
	t.Helper()
	if err := a.RegisterMap(impl.MapSpec{MapID: mapID, Weight: weight}); err != nil {
		t.Fatalf("RegisterMap(%q) failed: %v", mapID, err)
	}
}

func mustBegin(t *testing.T, a *impl.MapRotationArbiter, frame int64) impl.RoundView {
	t.Helper()
	view, err := a.BeginRound(frame)
	if err != nil {
		t.Fatalf("BeginRound(%d) failed: %v", frame, err)
	}
	return view
}

func mustVote(t *testing.T, a *impl.MapRotationArbiter, playerID, mapID string, frame int64) {
	t.Helper()
	if err := a.Vote(playerID, mapID, frame); err != nil {
		t.Fatalf("Vote(%q, %q) failed: %v", playerID, mapID, err)
	}
}

func mustSelect(t *testing.T, a *impl.MapRotationArbiter, frame int64) impl.RoundView {
	t.Helper()
	view, err := a.Select(frame)
	if err != nil {
		t.Fatalf("Select(%d) failed: %v", frame, err)
	}
	return view
}

func mustAdvance(t *testing.T, a *impl.MapRotationArbiter, frame int64) impl.RoundView {
	t.Helper()
	view, err := a.Advance(frame)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", frame, err)
	}
	return view
}

func containsMap(candidates []string, mapID string) bool {
	for _, candidate := range candidates {
		if candidate == mapID {
			return true
		}
	}
	return false
}

func TestRegisterMapValidatesAndRejectsDuplicates(t *testing.T) {
	a := newRotation(2, 1)
	if err := a.RegisterMap(impl.MapSpec{MapID: " ", Weight: 1}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("blank map error = %v, want ErrInvalidMap", err)
	}
	if err := a.RegisterMap(impl.MapSpec{MapID: "map-a", Weight: 0}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("zero weight error = %v, want ErrInvalidMap", err)
	}
	mustMap(t, a, "map-a", 1)
	if err := a.RegisterMap(impl.MapSpec{MapID: "map-a", Weight: 2}); !errors.Is(err, impl.ErrMapExists) {
		t.Fatalf("duplicate map error = %v, want ErrMapExists", err)
	}
	view := mustBegin(t, a, 10)
	if len(view.Candidates) != 1 || view.Candidates[0] != "map-a" {
		t.Fatalf("candidates = %v, want [map-a]", view.Candidates)
	}
}

func TestBeginRoundExcludesRecentWindow(t *testing.T) {
	a := newRotation(2, 1)
	for _, mapID := range []string{"map-a", "map-b", "map-c", "map-d"} {
		mustMap(t, a, mapID, 1)
	}
	first := mustBegin(t, a, 10)
	if len(first.Candidates) != 4 {
		t.Fatalf("first candidates = %v, want all four maps", first.Candidates)
	}
	mustVote(t, a, "player-1", "map-a", 10)
	if view := mustSelect(t, a, 11); view.Selected != "map-a" {
		t.Fatalf("first selection = %q, want map-a", view.Selected)
	}
	mustAdvance(t, a, 12)
	second := mustBegin(t, a, 13)
	if len(second.Candidates) != 3 || containsMap(second.Candidates, "map-a") {
		t.Fatalf("second candidates = %v, want three maps without map-a", second.Candidates)
	}
	mustVote(t, a, "player-2", "map-b", 13)
	if view := mustSelect(t, a, 14); view.Selected != "map-b" {
		t.Fatalf("second selection = %q, want map-b", view.Selected)
	}
	mustAdvance(t, a, 15)
	third := mustBegin(t, a, 16)
	if len(third.Candidates) != 2 || third.Candidates[0] != "map-c" || third.Candidates[1] != "map-d" {
		t.Fatalf("third candidates = %v, want [map-c map-d]", third.Candidates)
	}
}

func TestVoteRequiresCandidateAndVotingPhase(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 10)
	if err := a.Vote(" ", "map-a", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Vote("player-1", "map-z", 10); !errors.Is(err, impl.ErrMapNotCandidate) {
		t.Fatalf("unknown map vote error = %v, want ErrMapNotCandidate", err)
	}
	mustVote(t, a, "player-1", "map-a", 10)
	if view := mustSelect(t, a, 11); view.Selected != "map-a" {
		t.Fatalf("selection = %q, want map-a", view.Selected)
	}
}

func TestDuplicateVoteReplacesPreviousVote(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 1)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-a", 10)
	mustVote(t, a, "player-1", "map-b", 11)
	view := mustSelect(t, a, 12)
	if view.Selected != "map-b" {
		t.Fatalf("selection = %q, want map-b after replacing the vote", view.Selected)
	}
	if view.Scores["map-a"] != 0 || view.Scores["map-b"] != 1 {
		t.Fatalf("scores = %v, want map-a=0 and map-b=1", view.Scores)
	}
}

func TestSelectTieBreaksByMapID(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-b", 1)
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-b", 10)
	mustVote(t, a, "player-2", "map-a", 10)
	view := mustSelect(t, a, 11)
	if view.Scores["map-a"] != 1 || view.Scores["map-b"] != 1 {
		t.Fatalf("scores = %v, want a 1-1 tie", view.Scores)
	}
	if view.Selected != "map-a" {
		t.Fatalf("selection = %q, want map-a by identifier order", view.Selected)
	}
}

func TestSelectUsesWeightedVotes(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 3)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-a", 10)
	mustVote(t, a, "player-2", "map-a", 10)
	mustVote(t, a, "player-3", "map-b", 10)
	view := mustSelect(t, a, 11)
	if view.Scores["map-a"] != 2 || view.Scores["map-b"] != 3 {
		t.Fatalf("scores = %v, want map-a=2 and map-b=3", view.Scores)
	}
	if view.Selected != "map-b" {
		t.Fatalf("selection = %q, want map-b", view.Selected)
	}
}

func TestSelectLocksRoundOnce(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 1)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-a", 10)
	view := mustSelect(t, a, 11)
	if view.Phase != impl.PhaseLocked || view.Selected != "map-a" {
		t.Fatalf("locked view = %+v, want map-a locked", view)
	}
	if _, err := a.Select(12); !errors.Is(err, impl.ErrRoundLocked) {
		t.Fatalf("second selection error = %v, want ErrRoundLocked", err)
	}
	if _, err := a.BeginRound(12); !errors.Is(err, impl.ErrRoundState) {
		t.Fatalf("begin while locked error = %v, want ErrRoundState", err)
	}
	advanced := mustAdvance(t, a, 12)
	if advanced.Round != 2 || advanced.Phase != impl.PhaseReady {
		t.Fatalf("advanced view = %+v, want ready round 2", advanced)
	}
	second := mustBegin(t, a, 13)
	if second.Round != 2 || len(second.Candidates) != 2 {
		t.Fatalf("second round = %+v, want round 2 with both maps", second)
	}
}

func TestAdvanceRequiresLockedRound(t *testing.T) {
	a := newRotation(0, 1)
	if _, err := a.Advance(10); !errors.Is(err, impl.ErrRoundState) {
		t.Fatalf("advance while ready error = %v, want ErrRoundState", err)
	}
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 11)
	if _, err := a.Advance(12); !errors.Is(err, impl.ErrRoundState) {
		t.Fatalf("advance while voting error = %v, want ErrRoundState", err)
	}
}

func TestVoteAndSelectEnforceFrameOrder(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 10)
	if err := a.Vote("player-1", "map-a", 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale vote error = %v, want ErrFrameOrder", err)
	}
	mustVote(t, a, "player-1", "map-a", 10)
	if _, err := a.Select(9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale select error = %v, want ErrFrameOrder", err)
	}
	if view := mustSelect(t, a, 11); view.Selected != "map-a" {
		t.Fatalf("selection = %q, want map-a", view.Selected)
	}
	if _, err := a.Advance(10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale advance error = %v, want ErrFrameOrder", err)
	}
}

func TestLeaveRequiresVote(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 10)
	if err := a.Leave("player-ghost", 10); !errors.Is(err, impl.ErrNoVote) {
		t.Fatalf("leave without vote error = %v, want ErrNoVote", err)
	}
	mustVote(t, a, "player-1", "map-a", 10)
	if err := a.Leave("player-1", 11); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if stats := a.Stats(); stats.PlayersLeft != 1 || stats.Votes != 1 {
		t.Fatalf("stats = %+v, want one voter left and one vote", stats)
	}
}

func TestHistoryAndStats(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 1)
	mustMap(t, a, "map-c", 1)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-a", 10)
	mustSelect(t, a, 11)
	mustAdvance(t, a, 12)
	mustBegin(t, a, 13)
	mustVote(t, a, "player-2", "map-b", 13)
	mustSelect(t, a, 14)
	mustAdvance(t, a, 15)
	history := a.History()
	if len(history) != 2 || history[0].Round != 1 || history[0].MapID != "map-a" || history[1].Round != 2 || history[1].MapID != "map-b" {
		t.Fatalf("history = %+v, want map-a then map-b", history)
	}
	stats := a.Stats()
	if stats.Rounds != 2 || stats.Selections != 2 || stats.Votes != 2 || stats.WidenedRounds != 0 || stats.PlayersLeft != 0 {
		t.Fatalf("stats = %+v, want two rounds and two votes", stats)
	}
	current := a.CurrentRound()
	if current.Round != 3 || current.Phase != impl.PhaseReady {
		t.Fatalf("current round = %+v, want ready round 3", current)
	}
}

func TestSnapshotRestorePreservesVotingRound(t *testing.T) {
	a := newRotation(2, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 1)
	mustMap(t, a, "map-c", 1)
	mustBegin(t, a, 10)
	mustVote(t, a, "player-1", "map-a", 10)
	mustVote(t, a, "player-2", "map-b", 11)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRotation(2, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current := restored.CurrentRound()
	if current.Round != 1 || current.Phase != impl.PhaseVoting || len(current.Candidates) != 3 || current.Scores["map-a"] != 1 || current.Scores["map-b"] != 1 {
		t.Fatalf("restored round = %+v, want voting round 1 with two one-vote maps", current)
	}
	if view := mustSelect(t, restored, 13); view.Selected != "map-a" {
		t.Fatalf("selection after restore = %q, want map-a", view.Selected)
	}
	if history := restored.History(); len(history) != 1 || history[0].MapID != "map-a" {
		t.Fatalf("history after restore select = %+v, want map-a", history)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustBegin(t, a, 10)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	current := a.CurrentRound()
	if current.Phase != impl.PhaseVoting || len(current.Candidates) != 1 || current.Candidates[0] != "map-a" {
		t.Fatalf("round after bad restore = %+v, want the voting round intact", current)
	}
}

func TestConcurrentVotesTallyDeterministically(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 2)
	mustBegin(t, a, 10)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if index%2 == 0 {
				errs <- a.Vote("player-a-"+string(rune('a'+index)), "map-a", 10)
				return
			}
			errs <- a.Vote("player-b-"+string(rune('a'+index)), "map-b", 10)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent vote error = %v", err)
		}
	}
	view := mustSelect(t, a, 11)
	if view.Scores["map-a"] != 10 || view.Scores["map-b"] != 20 {
		t.Fatalf("scores = %v, want map-a=10 and map-b=20", view.Scores)
	}
	if view.Selected != "map-b" {
		t.Fatalf("selection = %q, want map-b", view.Selected)
	}
	if stats := a.Stats(); stats.Votes != workers {
		t.Fatalf("votes = %d, want %d", stats.Votes, workers)
	}
}

func TestCandidateSetStaysFixedDuringRound(t *testing.T) {
	a := newRotation(0, 1)
	mustMap(t, a, "map-a", 1)
	mustMap(t, a, "map-b", 1)
	mustBegin(t, a, 10)
	mustMap(t, a, "map-c", 1)
	if err := a.Vote("player-1", "map-c", 10); !errors.Is(err, impl.ErrMapNotCandidate) {
		t.Fatalf("late map vote error = %v, want ErrMapNotCandidate", err)
	}
	mustVote(t, a, "player-1", "map-a", 10)
	view := mustSelect(t, a, 11)
	if view.Selected != "map-a" || len(view.Candidates) != 2 || containsMap(view.Candidates, "map-c") {
		t.Fatalf("selection = %+v, want map-a from the fixed candidate set", view)
	}
}
