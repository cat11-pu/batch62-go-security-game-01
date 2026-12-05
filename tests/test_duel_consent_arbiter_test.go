package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-12"
)

func newDuelArbiter(window, countdown, grace int64) *impl.DuelConsentArbiter {
	return impl.NewDuelConsentArbiter(impl.DuelConfig{
		InviteWindowFrames: window,
		CountdownFrames:    countdown,
		GraceFrames:        grace,
		MaxActivePerPlayer: 1,
	})
}

func mustDuelFrame(t *testing.T, a *impl.DuelConsentArbiter, frame int64) {
	t.Helper()
	if err := a.SetFrame(frame); err != nil {
		t.Fatalf("SetFrame(%d) failed: %v", frame, err)
	}
}

func mustInvite(t *testing.T, a *impl.DuelConsentArbiter, inviteNo int64, challengerID, opponentID string) impl.DuelContract {
	t.Helper()
	contract, err := a.Invite(inviteNo, challengerID, opponentID)
	if err != nil {
		t.Fatalf("Invite(%d, %q, %q) failed: %v", inviteNo, challengerID, opponentID, err)
	}
	return contract
}

func mustConfirm(t *testing.T, a *impl.DuelConsentArbiter, contractID, playerID string, requestNo int64) impl.DuelContract {
	t.Helper()
	contract, err := a.Confirm(contractID, playerID, requestNo)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %d) failed: %v", contractID, playerID, requestNo, err)
	}
	return contract
}

func TestInviteValidatesIdentifiersAndNumbers(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 0)
	if _, err := a.Invite(0, "player-1", "player-2"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero invite number error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Invite(1, " ", "player-2"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank challenger error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Invite(1, "player-1", "player-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self invite error = %v, want ErrInvalidRequest", err)
	}
	mustInvite(t, a, 1, "player-1", "player-2")
	if _, err := a.Invite(1, "player-3", "player-4"); !errors.Is(err, impl.ErrDuplicateInvite) {
		t.Fatalf("duplicate invite number error = %v, want ErrDuplicateInvite", err)
	}
}

func TestInviteCreatesPendingContract(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	if contract.State != impl.DuelPending || contract.CreatedFrame != 10 {
		t.Fatalf("contract = %+v, want pending created at frame 10", contract)
	}
	if contract.ChallengerConfirmed || contract.OpponentConfirmed || contract.StartFrame != 0 || contract.EndFrame != 0 {
		t.Fatalf("fresh contract = %+v, want no confirmations and no countdown", contract)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.ContractID != contract.ContractID || stored.InviteNo != 1 {
		t.Fatalf("Contract = %+v/%v, want the invited contract", stored, ok)
	}
	for _, playerID := range []string{"player-1", "player-2"} {
		active, ok := a.ActiveFor(playerID)
		if !ok || active.ContractID != contract.ContractID {
			t.Fatalf("ActiveFor(%q) = %+v/%v, want %q", playerID, active, ok, contract.ContractID)
		}
	}
	if _, ok := a.ActiveFor("player-3"); ok {
		t.Fatal("unrelated player reported an active contract")
	}
	if stats := a.Stats(); stats.Pending != 1 || stats.Countdown != 0 || stats.Fighting != 0 {
		t.Fatalf("stats = %+v, want one pending contract", stats)
	}
}

func TestSecondInviteRejectedWhileActive(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	first := mustInvite(t, a, 1, "player-1", "player-2")
	if _, err := a.Invite(2, "player-1", "player-3"); !errors.Is(err, impl.ErrPlayerBusy) {
		t.Fatalf("busy challenger error = %v, want ErrPlayerBusy", err)
	}
	if _, err := a.Invite(3, "player-3", "player-2"); !errors.Is(err, impl.ErrPlayerBusy) {
		t.Fatalf("busy opponent error = %v, want ErrPlayerBusy", err)
	}
	if _, err := a.Cancel(first.ContractID, "player-1", 11); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := a.Invite(4, "player-1", "player-3"); err != nil {
		t.Fatalf("invite after cancel failed: %v", err)
	}
}

func TestConfirmByOneSideKeepsPending(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	partial := mustConfirm(t, a, contract.ContractID, "player-1", 21)
	if partial.State != impl.DuelPending || !partial.ChallengerConfirmed || partial.OpponentConfirmed {
		t.Fatalf("partial confirm = %+v, want pending with challenger confirmed", partial)
	}
	repeated := mustConfirm(t, a, contract.ContractID, "player-1", 21)
	if !repeated.ChallengerConfirmed || repeated.ConfirmFrame != 0 {
		t.Fatalf("repeated confirm = %+v, want the same pending state", repeated)
	}
	if _, err := a.Confirm(contract.ContractID, "player-1", 22); !errors.Is(err, impl.ErrAlreadyConfirmed) {
		t.Fatalf("second request error = %v, want ErrAlreadyConfirmed", err)
	}
	both := mustConfirm(t, a, contract.ContractID, "player-2", 23)
	if both.State != impl.DuelCountdown || !both.OpponentConfirmed || both.EndFrame != 30 {
		t.Fatalf("both confirmed = %+v, want countdown ending at frame 30", both)
	}
}

func TestConfirmAndCancelRequireParticipant(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	if _, err := a.Confirm(contract.ContractID, "player-3", 31); !errors.Is(err, impl.ErrNotParticipant) {
		t.Fatalf("stranger confirm error = %v, want ErrNotParticipant", err)
	}
	if _, err := a.Cancel(contract.ContractID, "player-3", 32); !errors.Is(err, impl.ErrNotParticipant) {
		t.Fatalf("stranger cancel error = %v, want ErrNotParticipant", err)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelPending {
		t.Fatalf("contract after stranger attempts = %+v/%v, want pending", stored, ok)
	}
}

func TestBothConfirmsEnterCountdown(t *testing.T) {
	a := newDuelArbiter(10, 15, 5)
	mustDuelFrame(t, a, 20)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustConfirm(t, a, contract.ContractID, "player-2", 21)
	both := mustConfirm(t, a, contract.ContractID, "player-1", 22)
	if both.State != impl.DuelCountdown {
		t.Fatalf("state = %q, want countdown", both.State)
	}
	if both.ConfirmFrame != 20 || both.StartFrame != 20 || both.EndFrame != 35 {
		t.Fatalf("countdown = %+v, want frames 20..35", both)
	}
	if stats := a.Stats(); stats.Countdown != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one countdown contract", stats)
	}
}

func TestConfirmAfterInviteWindowExpires(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 0)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustDuelFrame(t, a, 11)
	if _, err := a.Confirm(contract.ContractID, "player-1", 21); !errors.Is(err, impl.ErrInviteExpired) {
		t.Fatalf("late confirm error = %v, want ErrInviteExpired", err)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelExpired {
		t.Fatalf("contract after late confirm = %+v/%v, want expired", stored, ok)
	}
	if _, ok := a.ActiveFor("player-1"); ok {
		t.Fatal("expired contract still counts as active")
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one expired contract", stats)
	}
	if _, err := a.Invite(2, "player-1", "player-3"); err != nil {
		t.Fatalf("invite after expiry failed: %v", err)
	}
}

func TestCountdownTransitionsToFighting(t *testing.T) {
	a := newDuelArbiter(10, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustConfirm(t, a, contract.ContractID, "player-1", 21)
	mustConfirm(t, a, contract.ContractID, "player-2", 22)
	if _, err := a.AdvanceTo(29); err != nil {
		t.Fatalf("AdvanceTo(29) failed: %v", err)
	}
	stored, _ := a.Contract(contract.ContractID)
	if stored.State != impl.DuelCountdown {
		t.Fatalf("state before countdown end = %q, want countdown", stored.State)
	}
	if _, err := a.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo(30) failed: %v", err)
	}
	stored, _ = a.Contract(contract.ContractID)
	if stored.State != impl.DuelFighting {
		t.Fatalf("state at countdown end = %q, want fighting", stored.State)
	}
	if stats := a.Stats(); stats.Fighting != 1 || stats.Countdown != 0 {
		t.Fatalf("stats = %+v, want one fighting contract", stats)
	}
}

func TestCancelDuringCountdownVoidsContract(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustConfirm(t, a, contract.ContractID, "player-1", 21)
	mustConfirm(t, a, contract.ContractID, "player-2", 22)
	if _, err := a.AdvanceTo(15); err != nil {
		t.Fatalf("AdvanceTo(15) failed: %v", err)
	}
	canceled, err := a.Cancel(contract.ContractID, "player-1", 31)
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if canceled.State != impl.DuelCanceled || canceled.CancelRequestNo != 31 {
		t.Fatalf("canceled contract = %+v, want canceled by request 31", canceled)
	}
	if _, err := a.Cancel(contract.ContractID, "player-1", 31); err != nil {
		t.Fatalf("idempotent cancel failed: %v", err)
	}
	if _, err := a.Cancel(contract.ContractID, "player-1", 32); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("second cancel request error = %v, want ErrNotActive", err)
	}
	if _, ok := a.ActiveFor("player-1"); ok {
		t.Fatal("canceled contract still counts as active")
	}
	if _, err := a.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo after cancel failed: %v", err)
	}
	stored, _ := a.Contract(contract.ContractID)
	if stored.State != impl.DuelCanceled {
		t.Fatalf("state after countdown end = %q, want canceled", stored.State)
	}
	if _, err := a.Invite(2, "player-1", "player-3"); err != nil {
		t.Fatalf("invite after cancel failed: %v", err)
	}
}

func TestSettleOnlyFromFighting(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	if _, err := a.Settle(contract.ContractID); !errors.Is(err, impl.ErrNotFighting) {
		t.Fatalf("settle pending error = %v, want ErrNotFighting", err)
	}
	mustConfirm(t, a, contract.ContractID, "player-1", 21)
	mustConfirm(t, a, contract.ContractID, "player-2", 22)
	if _, err := a.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	settled, err := a.Settle(contract.ContractID)
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if settled.State != impl.DuelSettled || settled.SettledFrame != 30 {
		t.Fatalf("settled contract = %+v, want settled at frame 30", settled)
	}
	if _, err := a.Settle(contract.ContractID); !errors.Is(err, impl.ErrNotFighting) {
		t.Fatalf("second settle error = %v, want ErrNotFighting", err)
	}
	if _, err := a.Invite(2, "player-1", "player-3"); err != nil {
		t.Fatalf("invite after settle failed: %v", err)
	}
}

func TestAdvanceToRejectsBackwards(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustConfirm(t, a, contract.ContractID, "player-1", 21)
	mustConfirm(t, a, contract.ContractID, "player-2", 22)
	if _, err := a.AdvanceTo(15); err != nil {
		t.Fatalf("AdvanceTo(15) failed: %v", err)
	}
	if _, err := a.AdvanceTo(14); !errors.Is(err, impl.ErrFrameBackwards) {
		t.Fatalf("backwards advance error = %v, want ErrFrameBackwards", err)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelCountdown || stored.EndFrame != 30 {
		t.Fatalf("contract after backwards advance = %+v/%v, want countdown ending at 30", stored, ok)
	}
	if _, err := a.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo after rejected move failed: %v", err)
	}
	stored, _ = a.Contract(contract.ContractID)
	if stored.State != impl.DuelFighting {
		t.Fatalf("state = %q, want fighting", stored.State)
	}
}

func TestSnapshotRestorePreservesCountdown(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	mustConfirm(t, a, contract.ContractID, "player-1", 21)
	mustConfirm(t, a, contract.ContractID, "player-2", 22)
	if _, err := a.AdvanceTo(15); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDuelArbiter(100, 20, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	stored, ok := restored.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelCountdown || stored.EndFrame != 30 {
		t.Fatalf("restored contract = %+v/%v, want countdown ending at 30", stored, ok)
	}
	if !stored.ChallengerConfirmed || !stored.OpponentConfirmed {
		t.Fatalf("restored confirmations = %+v, want both confirmed", stored)
	}
	if _, err := restored.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo after restore failed: %v", err)
	}
	stored, _ = restored.Contract(contract.ContractID)
	if stored.State != impl.DuelFighting {
		t.Fatalf("state after restore advance = %q, want fighting", stored.State)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelPending {
		t.Fatalf("contract after bad restore = %+v/%v, want pending", stored, ok)
	}
}

func TestConcurrentConfirmSettlesCountdownOnce(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")

	const workers = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		playerID := "player-1"
		if i%2 == 1 {
			playerID = "player-2"
		}
		requestNo := int64(100 + i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Confirm(contract.ContractID, playerID, requestNo)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil || errors.Is(err, impl.ErrAlreadyConfirmed) || errors.Is(err, impl.ErrNotActive) {
			continue
		}
		t.Fatalf("unexpected concurrent confirm error = %v", err)
	}
	stored, ok := a.Contract(contract.ContractID)
	if !ok || stored.State != impl.DuelCountdown {
		t.Fatalf("contract after concurrent confirms = %+v/%v, want one countdown", stored, ok)
	}
	if stats := a.Stats(); stats.Countdown != 1 || stats.Pending != 0 {
		t.Fatalf("stats after concurrent confirms = %+v, want one countdown", stats)
	}
}

func TestCancelBeforeConfirmVoidsContract(t *testing.T) {
	a := newDuelArbiter(100, 20, 5)
	mustDuelFrame(t, a, 10)
	contract := mustInvite(t, a, 1, "player-1", "player-2")
	canceled, err := a.Cancel(contract.ContractID, "player-2", 41)
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if canceled.State != impl.DuelCanceled || canceled.CancelRequestNo != 41 {
		t.Fatalf("canceled contract = %+v, want canceled by request 41", canceled)
	}
	if _, err := a.Confirm(contract.ContractID, "player-1", 42); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("confirm after cancel error = %v, want ErrNotActive", err)
	}
	if _, ok := a.ActiveFor("player-2"); ok {
		t.Fatal("canceled contract still counts as active")
	}
	if stats := a.Stats(); stats.Canceled != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one canceled contract", stats)
	}
	if _, err := a.Invite(2, "player-2", "player-3"); err != nil {
		t.Fatalf("invite after cancel failed: %v", err)
	}
}
