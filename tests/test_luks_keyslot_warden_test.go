package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-04"
)

func newWarden(maxFailures int) *impl.LuksKeyslotWarden {
	return impl.NewLuksKeyslotWarden(impl.LuksConfig{
		Slots:       8,
		MaxFailures: maxFailures,
		MaxTokens:   8,
	})
}

func mustActivate(t *testing.T, w *impl.LuksKeyslotWarden, slot int, passphrase string) {
	t.Helper()
	if err := w.ActivateSlot(slot, passphrase); err != nil {
		t.Fatalf("ActivateSlot(%d) failed: %v", slot, err)
	}
}

func mustUnlock(t *testing.T, w *impl.LuksKeyslotWarden, deviceID, passphrase string) impl.UnlockSession {
	t.Helper()
	session, err := w.Unlock(deviceID, passphrase)
	if err != nil {
		t.Fatalf("Unlock(%q) failed: %v", deviceID, err)
	}
	return session
}

func mustClose(t *testing.T, w *impl.LuksKeyslotWarden, sessionID string) {
	t.Helper()
	if err := w.CloseSession(sessionID); err != nil {
		t.Fatalf("CloseSession(%q) failed: %v", sessionID, err)
	}
}

func mustBindToken(t *testing.T, w *impl.LuksKeyslotWarden, tokenID string, slot int, credential string) {
	t.Helper()
	if err := w.BindToken(tokenID, slot, credential); err != nil {
		t.Fatalf("BindToken(%q, %d) failed: %v", tokenID, slot, err)
	}
}

func TestActivateSlotAndHeaderView(t *testing.T) {
	w := newWarden(3)
	if w.HeaderView().Generation != 1 {
		t.Fatalf("initial generation = %d, want 1", w.HeaderView().Generation)
	}
	mustActivate(t, w, 1, "alpha")
	slot, ok := w.SlotState(1)
	if !ok || slot.State != "active" || len(slot.Salt) == 0 {
		t.Fatalf("slot state = %+v/%v, want an active slot with salt", slot, ok)
	}
	if w.HeaderView().Generation != 2 {
		t.Fatalf("generation after activation = %d, want 2", w.HeaderView().Generation)
	}
	if err := w.ActivateSlot(8, "out"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("out-of-range activation error = %v, want ErrSlotNotFound", err)
	}
	if w.HeaderView().Generation != 2 {
		t.Fatalf("failed activation changed generation to %d", w.HeaderView().Generation)
	}
}

func TestEraseSlotTransitions(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	if err := w.EraseSlot(1); err != nil {
		t.Fatalf("EraseSlot failed: %v", err)
	}
	slot, ok := w.SlotState(1)
	if !ok || slot.State != "erased" || len(slot.Salt) != 0 {
		t.Fatalf("slot after erase = %+v/%v, want an erased slot", slot, ok)
	}
	generation := w.HeaderView().Generation
	if err := w.ActivateSlot(1, "again"); !errors.Is(err, impl.ErrSlotErased) {
		t.Fatalf("activation of erased slot error = %v, want ErrSlotErased", err)
	}
	if err := w.EraseSlot(1); err != nil {
		t.Fatalf("second erase failed: %v", err)
	}
	if w.HeaderView().Generation != generation {
		t.Fatalf("idempotent erase changed generation from %d", generation)
	}
	if stats := w.Stats(); stats.ErasedSlots != 1 || stats.ActiveSlots != 0 {
		t.Fatalf("stats = %+v, want one erased slot", stats)
	}
}

func TestWrongCredentialIncrementsFailureCount(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 0, "alpha")
	if _, err := w.Unlock("dev-1", "wrong"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("Unlock error = %v, want ErrBadCredential", err)
	}
	if got := w.FailureCount("dev-1"); got != 1 {
		t.Fatalf("failure count = %d, want 1", got)
	}
	if stats := w.Stats(); stats.Sessions != 0 {
		t.Fatalf("stats = %+v, want no sessions", stats)
	}
}

func TestDeviceLocksAfterFailureLimit(t *testing.T) {
	w := newWarden(2)
	mustActivate(t, w, 0, "alpha")
	if _, err := w.Unlock("dev-1", "bad-1"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("first failure error = %v, want ErrBadCredential", err)
	}
	if _, err := w.Unlock("dev-1", "bad-2"); !errors.Is(err, impl.ErrDeviceLocked) {
		t.Fatalf("second failure error = %v, want ErrDeviceLocked", err)
	}
	if _, err := w.Unlock("dev-1", "alpha"); !errors.Is(err, impl.ErrDeviceLocked) {
		t.Fatalf("correct credential after lock error = %v, want ErrDeviceLocked", err)
	}
	if got := w.FailureCount("dev-1"); got != 2 {
		t.Fatalf("failure count after lock = %d, want 2", got)
	}
	if stats := w.Stats(); stats.LockedDevices != 1 {
		t.Fatalf("stats = %+v, want one locked device", stats)
	}
}

func TestUnlockSuccessResetsDeviceCounter(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	if _, err := w.Unlock("dev-1", "bad-1"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("first failure error = %v", err)
	}
	if _, err := w.Unlock("dev-1", "bad-2"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("second failure error = %v", err)
	}
	session := mustUnlock(t, w, "dev-1", "alpha")
	if got := w.FailureCount("dev-1"); got != 0 {
		t.Fatalf("failure count after success = %d, want 0", got)
	}
	mustClose(t, w, session.SessionID)
	if _, err := w.Unlock("dev-1", "bad-3"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("failure after reset error = %v", err)
	}
	if got := w.FailureCount("dev-1"); got != 1 {
		t.Fatalf("failure count after reset = %d, want 1", got)
	}
}

func TestUnlockMatchesRequestedSlot(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 0, "alpha")
	mustActivate(t, w, 2, "beta")
	session := mustUnlock(t, w, "dev-1", "beta")
	if session.Slot != 2 || session.TokenBound {
		t.Fatalf("session = %+v, want slot 2 without a token", session)
	}
	mustClose(t, w, session.SessionID)
}

func TestOpenSessionMakesSlotBusy(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	session := mustUnlock(t, w, "dev-1", "alpha")
	if _, err := w.Unlock("dev-2", "alpha"); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("second unlock error = %v, want ErrSlotBusy", err)
	}
	if got := w.FailureCount("dev-2"); got != 0 {
		t.Fatalf("busy rejection counted a failure: %d", got)
	}
	mustClose(t, w, session.SessionID)
	again := mustUnlock(t, w, "dev-2", "alpha")
	mustClose(t, w, again.SessionID)
}

func TestEraseSlotInvalidatesBoundToken(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	mustBindToken(t, w, "tok-1", 1, "token-pass")
	mustActivate(t, w, 1, "rotated")
	if err := w.EraseSlot(1); err != nil {
		t.Fatalf("EraseSlot failed: %v", err)
	}
	token, ok := w.TokenState("tok-1")
	if !ok || token.Active {
		t.Fatalf("token after erase = %+v/%v, want an inactive token", token, ok)
	}
	if _, err := w.UnlockWithToken("dev-1", "tok-1", "token-pass"); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("token unlock error = %v, want ErrTokenInvalid", err)
	}
}

func TestBindTokenRequiresActiveSlot(t *testing.T) {
	w := newWarden(3)
	if err := w.BindToken("tok-1", 3, "cred"); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("inactive bind error = %v, want ErrTokenInvalid", err)
	}
	if err := w.BindToken("tok-2", 9, "cred"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("out-of-range bind error = %v, want ErrSlotNotFound", err)
	}
	if w.HeaderView().Generation != 1 {
		t.Fatalf("failed binds changed generation to %d", w.HeaderView().Generation)
	}
	mustActivate(t, w, 1, "alpha")
	mustBindToken(t, w, "tok-1", 1, "cred")
	generation := w.HeaderView().Generation
	if err := w.BindToken("tok-1", 1, "other"); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("duplicate token error = %v, want ErrTokenExists", err)
	}
	if w.HeaderView().Generation != generation {
		t.Fatalf("duplicate token changed generation from %d", generation)
	}
}

func TestTokenUnlockUsesBoundSlotOnly(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 0, "alpha")
	mustActivate(t, w, 2, "beta")
	mustBindToken(t, w, "tok-1", 2, "token-pass")
	session, err := w.UnlockWithToken("dev-1", "tok-1", "token-pass")
	if err != nil {
		t.Fatalf("UnlockWithToken failed: %v", err)
	}
	if session.Slot != 2 || !session.TokenBound {
		t.Fatalf("token session = %+v, want slot 2 bound to a token", session)
	}
	mustClose(t, w, session.SessionID)
	if _, err := w.UnlockWithToken("dev-2", "tok-1", "wrong"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("bad token credential error = %v, want ErrBadCredential", err)
	}
}

func TestSnapshotRestorePreservesHeader(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 0, "alpha")
	mustActivate(t, w, 1, "beta")
	mustBindToken(t, w, "tok-1", 1, "token-pass")
	if _, err := w.Unlock("dev-a", "wrong"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("failure setup error = %v", err)
	}
	before := w.HeaderView()
	saltBefore, _ := w.SlotState(1)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLuksKeyslotWarden(w.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.HeaderView() != before {
		t.Fatalf("restored header = %+v, want %+v", restored.HeaderView(), before)
	}
	saltAfter, ok := restored.SlotState(1)
	if !ok || !bytes.Equal(saltAfter.Salt, saltBefore.Salt) {
		t.Fatalf("restored salt = %x, want %x", saltAfter.Salt, saltBefore.Salt)
	}
	if got := restored.FailureCount("dev-a"); got != 1 {
		t.Fatalf("restored failure count = %d, want 1", got)
	}
	session := mustUnlock(t, restored, "dev-b", "beta")
	mustClose(t, restored, session.SessionID)
	tokenSession, err := restored.UnlockWithToken("dev-c", "tok-1", "token-pass")
	if err != nil {
		t.Fatalf("token unlock after restore failed: %v", err)
	}
	mustClose(t, restored, tokenSession.SessionID)
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	for _, payload := range [][]byte{nil, []byte("broken-header")} {
		if err := w.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	slot, ok := w.SlotState(1)
	if !ok || slot.State != "active" {
		t.Fatalf("slot after bad restore = %+v/%v, want active", slot, ok)
	}
	session := mustUnlock(t, w, "dev-1", "alpha")
	mustClose(t, w, session.SessionID)
}

func TestHeaderGenerationChangesAtomically(t *testing.T) {
	w := newWarden(3)
	if w.HeaderView().Generation != 1 {
		t.Fatalf("initial generation = %d", w.HeaderView().Generation)
	}
	if err := w.EraseSlot(9); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("erase out-of-range error = %v", err)
	}
	if err := w.BindToken("tok-1", 3, "cred"); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("bind inactive error = %v", err)
	}
	if w.HeaderView().Generation != 1 {
		t.Fatalf("failed operations changed generation to %d", w.HeaderView().Generation)
	}
	mustActivate(t, w, 0, "alpha")
	if w.HeaderView().Generation != 2 {
		t.Fatalf("activation generation = %d, want 2", w.HeaderView().Generation)
	}
	if err := w.ActivateSlot(8, "beta"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("activate out-of-range error = %v", err)
	}
	if w.HeaderView().Generation != 2 {
		t.Fatalf("failed activation generation = %d, want 2", w.HeaderView().Generation)
	}
}

func TestSlotStateReturnsDeepCopy(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 1, "alpha")
	first, ok := w.SlotState(1)
	if !ok || len(first.Salt) == 0 {
		t.Fatalf("slot state = %+v/%v", first, ok)
	}
	original := append([]byte(nil), first.Salt...)
	for i := range first.Salt {
		first.Salt[i] ^= 0xff
	}
	second, _ := w.SlotState(1)
	if !bytes.Equal(second.Salt, original) {
		t.Fatalf("mutating returned salt changed stored state: %x vs %x", second.Salt, original)
	}
}

func TestConcurrentUnlockSameSlotHasOneWinner(t *testing.T) {
	w := newWarden(3)
	mustActivate(t, w, 4, "alpha")
	const workers = 16
	var wg sync.WaitGroup
	successes := make(chan impl.UnlockSession, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			session, err := w.Unlock(fmt.Sprintf("dev-%d", n), "alpha")
			if err != nil {
				errs <- err
				return
			}
			successes <- session
		}(i)
	}
	wg.Wait()
	close(successes)
	close(errs)
	var sessions []impl.UnlockSession
	for session := range successes {
		sessions = append(sessions, session)
	}
	if len(sessions) != 1 {
		t.Fatalf("successful unlocks = %d, want exactly 1", len(sessions))
	}
	busy := 0
	for err := range errs {
		if errors.Is(err, impl.ErrSlotBusy) {
			busy++
		}
	}
	if busy != workers-1 {
		t.Fatalf("busy rejections = %d, want %d", busy, workers-1)
	}
	if stats := w.Stats(); stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one session", stats)
	}
	mustClose(t, w, sessions[0].SessionID)
	next := mustUnlock(t, w, "dev-next", "alpha")
	mustClose(t, w, next.SessionID)
}
