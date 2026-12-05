package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-11"
)

func newUsmAuthorizer(maxUsers int) *impl.SnmpUsmAuthorizer {
	return impl.NewSnmpUsmAuthorizer(impl.UsmConfig{
		ReplayWindow:      4,
		MaxClockSkew:      2,
		MaxUsersPerEngine: maxUsers,
	})
}

func mustUsmDiscover(t *testing.T, a *impl.SnmpUsmAuthorizer, req impl.UsmDiscoveryRequest) impl.UsmEngineSnapshot {
	t.Helper()
	snapshot, err := a.Discover(req)
	if err != nil {
		t.Fatalf("Discover(%+v) failed: %v", req, err)
	}
	return snapshot
}

func mustUsmLocalize(t *testing.T, a *impl.SnmpUsmAuthorizer, engineID, user, credential string) impl.UsmUserInfo {
	t.Helper()
	info, err := a.LocalizeUser(engineID, user, credential)
	if err != nil {
		t.Fatalf("LocalizeUser(%q, %q) failed: %v", engineID, user, err)
	}
	return info
}

func usmDigest(t *testing.T, a *impl.SnmpUsmAuthorizer, engineID, user string) string {
	t.Helper()
	info, ok := a.UserInfo(engineID, user)
	if !ok {
		t.Fatalf("UserInfo(%q, %q) missing", engineID, user)
	}
	return info.Localized
}

func usmMessage(t *testing.T, a *impl.SnmpUsmAuthorizer, engineID, address, user string, boots, engineTime, requestID int) impl.UsmMessage {
	t.Helper()
	return impl.UsmMessage{
		EngineID:      engineID,
		Address:       address,
		UserName:      user,
		Boots:         boots,
		EngineTime:    engineTime,
		RequestID:     requestID,
		Authenticated: true,
		Digest:        usmDigest(t, a, engineID, user),
	}
}

func TestDiscoverRejectsInvalidAndRegistersEngine(t *testing.T) {
	a := impl.NewSnmpUsmAuthorizer(impl.UsmConfig{
		ReplayWindow:      0,
		MaxClockSkew:      -2,
		MaxUsersPerEngine: -1,
	})
	if got := a.Config(); got.ReplayWindow != 0 || got.MaxClockSkew != -2 || got.MaxUsersPerEngine != -1 {
		t.Fatalf("Config = %+v, want the constructed limits", got)
	}
	if got := a.Stats(); got != (impl.UsmStats{}) {
		t.Fatalf("initial Stats = %+v, want zero counts", got)
	}
	bad := []impl.UsmDiscoveryRequest{
		{EngineID: "", Address: "10.0.0.1"},
		{EngineID: "engine-a", Address: ""},
		{EngineID: "engine-a", Address: "10.0.0.1", Boots: -1},
		{EngineID: "engine-a", Address: "10.0.0.1", EngineTime: -3},
	}
	for _, req := range bad {
		if _, err := a.Discover(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Discover(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
	snapshot := mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      3,
		EngineTime: 40,
	})
	if snapshot.EngineID != "engine-a" || snapshot.Address != "10.0.0.1" {
		t.Fatalf("snapshot identity = %+v, want engine-a from 10.0.0.1", snapshot)
	}
	if snapshot.Boots != 3 || snapshot.EngineTime != 40 || snapshot.Resynced || snapshot.Users != 0 {
		t.Fatalf("snapshot = %+v, want boots 3 time 40 without users", snapshot)
	}
	if got := a.Stats().Discoveries; got != 1 {
		t.Fatalf("Discoveries = %d, want 1", got)
	}
	stored, ok := a.EngineSnapshot("engine-a")
	if !ok || stored.Boots != 3 || stored.EngineTime != 40 {
		t.Fatalf("EngineSnapshot = %+v/%v, want the registered snapshot", stored, ok)
	}
	if _, ok := a.EngineSnapshot("engine-missing"); ok {
		t.Fatal("EngineSnapshot reported an engine that was never discovered")
	}
	refreshed := mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      3,
		EngineTime: 41,
	})
	if refreshed.EngineTime != 41 || refreshed.Boots != 3 {
		t.Fatalf("refreshed snapshot = %+v, want boots 3 time 41", refreshed)
	}
	if got := a.Stats().Discoveries; got != 2 {
		t.Fatalf("Discoveries after refresh = %d, want 2", got)
	}
}

func TestDiscoverRejectsBootsRegression(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      3,
		EngineTime: 100,
	})
	if _, err := a.Discover(impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	}); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("boots regression error = %v, want ErrEngineClock", err)
	}
	if _, err := a.Discover(impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      3,
		EngineTime: 90,
	}); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("clock regression error = %v, want ErrEngineClock", err)
	}
	stored, ok := a.EngineSnapshot("engine-a")
	if !ok || stored.Boots != 3 || stored.EngineTime != 100 {
		t.Fatalf("snapshot after rejected probes = %+v/%v, want boots 3 time 100", stored, ok)
	}
	if got := a.Stats().Discoveries; got != 1 {
		t.Fatalf("Discoveries = %d, want only the accepted probe", got)
	}
}

func TestLocalizeUserPerEngineAndIdempotent(t *testing.T) {
	a := newUsmAuthorizer(4)
	if _, err := a.LocalizeUser("engine-missing", "alice", "cred-a"); !errors.Is(err, impl.ErrEngineUnknown) {
		t.Fatalf("unknown engine localization error = %v, want ErrEngineUnknown", err)
	}
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      1,
		EngineTime: 10,
	})
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-b",
		Address:    "10.0.0.2",
		Boots:      1,
		EngineTime: 10,
	})
	for _, tc := range []struct {
		engineID, user, credential string
	}{
		{"", "alice", "cred-a"},
		{"engine-a", "", "cred-a"},
		{"engine-a", "alice", ""},
	} {
		if _, err := a.LocalizeUser(tc.engineID, tc.user, tc.credential); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("LocalizeUser(%q, %q, %q) error = %v, want ErrInvalidRequest", tc.engineID, tc.user, tc.credential, err)
		}
	}
	first := mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if first.Localized == "" || first.Watermark != 0 || !first.Active {
		t.Fatalf("first localized user = %+v, want an active user without a watermark", first)
	}
	again := mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if again.Localized != first.Localized {
		t.Fatalf("localized credentials diverge: %q vs %q", again.Localized, first.Localized)
	}
	if got := a.Stats().Localizations; got != 1 {
		t.Fatalf("Localizations = %d, want 1 after an idempotent repeat", got)
	}
	other := mustUsmLocalize(t, a, "engine-b", "alice", "cred-a")
	if other.Localized == first.Localized {
		t.Fatalf("two engines produced the same localized value %q", first.Localized)
	}
	if _, err := a.LocalizeUser("engine-a", "alice", "cred-b"); !errors.Is(err, impl.ErrCredentialClash) {
		t.Fatalf("credential clash error = %v, want ErrCredentialClash", err)
	}
	info, ok := a.UserInfo("engine-a", "alice")
	if !ok || info.Localized != first.Localized || !info.Active {
		t.Fatalf("UserInfo = %+v/%v, want the original localized user", info, ok)
	}
	if _, ok := a.UserInfo("engine-a", "bob"); ok {
		t.Fatal("UserInfo reported a user that was never localized")
	}
}

func TestLocalizeUserBudgetAndRevokeErrors(t *testing.T) {
	a := impl.NewSnmpUsmAuthorizer(impl.UsmConfig{ReplayWindow: 4, MaxClockSkew: 2, MaxUsersPerEngine: 1})
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      1,
		EngineTime: 10,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if _, err := a.LocalizeUser("engine-a", "bob", "cred-b"); !errors.Is(err, impl.ErrUserBudget) {
		t.Fatalf("second user error = %v, want ErrUserBudget", err)
	}
	if got := a.Stats().Localizations; got != 1 {
		t.Fatalf("Localizations = %d, want 1 after budget rejection", got)
	}
	if err := a.RevokeUser("engine-a", "alice"); err != nil {
		t.Fatalf("RevokeUser failed: %v", err)
	}
	if err := a.RevokeUser("engine-a", "alice"); !errors.Is(err, impl.ErrUserRevoked) {
		t.Fatalf("second revocation error = %v, want ErrUserRevoked", err)
	}
	if err := a.RevokeUser("engine-a", "nobody"); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("unknown user revocation error = %v, want ErrUserUnknown", err)
	}
	if err := a.RevokeUser("engine-missing", "alice"); !errors.Is(err, impl.ErrEngineUnknown) {
		t.Fatalf("unknown engine revocation error = %v, want ErrEngineUnknown", err)
	}
	bob := mustUsmLocalize(t, a, "engine-a", "bob", "cred-b")
	if !bob.Active {
		t.Fatalf("bob after the budget was freed = %+v, want an active user", bob)
	}
	stats := a.Stats()
	if stats.Localizations != 2 || stats.Revocations != 1 {
		t.Fatalf("stats = %+v, want two localizations and one revocation", stats)
	}
}

func TestRevokeUserBlocksAuthorization(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 50,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	first, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 50, 1))
	if err != nil || !first.Accepted {
		t.Fatalf("authorize before revocation = %+v/%v, want accepted", first, err)
	}
	if err := a.RevokeUser("engine-a", "alice"); err != nil {
		t.Fatalf("RevokeUser failed: %v", err)
	}
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 50, 2)); !errors.Is(err, impl.ErrUserRevoked) {
		t.Fatalf("authorize after revocation error = %v, want ErrUserRevoked", err)
	}
	if info, ok := a.UserInfo("engine-a", "alice"); !ok || info.Active {
		t.Fatalf("revoked user info = %+v/%v, want an inactive record", info, ok)
	}
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	second, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 50, 3))
	if err != nil || !second.Accepted {
		t.Fatalf("authorize after relocalization = %+v/%v, want accepted", second, err)
	}
	if got := a.Stats().Accepted; got != 2 {
		t.Fatalf("Accepted = %d, want 2", got)
	}
}

func TestAuthorizeAcceptsFreshRequest(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 4))
	if err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	if !outcome.Accepted || outcome.ReadOnly || outcome.Watermark != 4 {
		t.Fatalf("outcome = %+v, want an accepted request at watermark 4", outcome)
	}
	info, ok := a.UserInfo("engine-a", "alice")
	if !ok || info.Watermark != 4 || !info.Active {
		t.Fatalf("user after acceptance = %+v/%v, want watermark 4", info, ok)
	}
	if stats := a.Stats(); stats.Accepted != 1 || stats.Dropped != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted request", stats)
	}
}

func TestAuthorizeRejectsWrongDigest(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	msg := usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 5)
	msg.Digest = "digest-from-elsewhere"
	if _, err := a.Authorize(msg); !errors.Is(err, impl.ErrAuthFailed) {
		t.Fatalf("bad digest error = %v, want ErrAuthFailed", err)
	}
	info, ok := a.UserInfo("engine-a", "alice")
	if !ok || info.Watermark != 0 {
		t.Fatalf("user after bad digest = %+v/%v, want an untouched watermark", info, ok)
	}
	stats := a.Stats()
	if stats.Rejected != 1 || stats.Accepted != 0 || stats.Dropped != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAuthorizeDropsReplay(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	msg := usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 3)
	first, err := a.Authorize(msg)
	if err != nil || !first.Accepted || first.Watermark != 3 {
		t.Fatalf("first request = %+v/%v, want accepted at watermark 3", first, err)
	}
	second, err := a.Authorize(msg)
	if err != nil {
		t.Fatalf("replay returned error %v, want a silent drop", err)
	}
	if second.Accepted || second.Reason != "replay" || second.Watermark != 3 {
		t.Fatalf("replay outcome = %+v, want a replay drop at watermark 3", second)
	}
	stats := a.Stats()
	if stats.Accepted != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one accepted and one dropped", stats)
	}
}

func TestAuthorizeDropsOutsideWindow(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	for id := 1; id <= 6; id++ {
		outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, id))
		if err != nil || !outcome.Accepted {
			t.Fatalf("request %d = %+v/%v, want accepted", id, outcome, err)
		}
	}
	outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 3))
	if err != nil {
		t.Fatalf("out-of-window request returned error %v, want a silent drop", err)
	}
	if outcome.Accepted || outcome.Reason != "outside-window" || outcome.Watermark != 6 {
		t.Fatalf("outside window outcome = %+v, want a drop at watermark 6", outcome)
	}
	if stats := a.Stats(); stats.Accepted != 6 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want six accepted and one dropped", stats)
	}
}

func TestAuthorizeRejectsStaleEngineTime(t *testing.T) {
	a := impl.NewSnmpUsmAuthorizer(impl.UsmConfig{ReplayWindow: 4, MaxClockSkew: 2, MaxUsersPerEngine: 4})
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 95, 1)); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("stale engine time error = %v, want ErrEngineClock", err)
	}
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 103, 2)); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("ahead engine time error = %v, want ErrEngineClock", err)
	}
	if info, ok := a.UserInfo("engine-a", "alice"); !ok || info.Watermark != 0 {
		t.Fatalf("user after clock rejections = %+v/%v, want watermark 0", info, ok)
	}
	outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 98, 3))
	if err != nil || !outcome.Accepted {
		t.Fatalf("request at the skew edge = %+v/%v, want accepted", outcome, err)
	}
	if stats := a.Stats(); stats.Rejected != 2 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want two rejections and one acceptance", stats)
	}
}

func TestAuthorizeRejectsUnknownUserAndEngine(t *testing.T) {
	a := newUsmAuthorizer(4)
	if _, err := a.Authorize(impl.UsmMessage{
		EngineID:      "engine-missing",
		Address:       "10.0.0.1",
		UserName:      "alice",
		Boots:         1,
		EngineTime:    10,
		RequestID:     1,
		Authenticated: true,
		Digest:        "anything",
	}); !errors.Is(err, impl.ErrEngineUnknown) {
		t.Fatalf("unknown engine error = %v, want ErrEngineUnknown", err)
	}
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      1,
		EngineTime: 10,
	})
	if _, err := a.Authorize(impl.UsmMessage{
		EngineID:      "engine-a",
		Address:       "10.0.0.1",
		UserName:      "alice",
		Boots:         1,
		EngineTime:    10,
		RequestID:     1,
		Authenticated: true,
		Digest:        "anything",
	}); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("unknown user error = %v, want ErrUserUnknown", err)
	}
	if stats := a.Stats(); stats.Rejected != 2 {
		t.Fatalf("Rejected = %d, want 2", stats.Rejected)
	}
}

func TestAuthorizeRejectsBootsMismatch(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      3,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 1)); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("lower boots error = %v, want ErrEngineClock", err)
	}
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 4, 100, 2)); !errors.Is(err, impl.ErrEngineClock) {
		t.Fatalf("higher boots error = %v, want ErrEngineClock", err)
	}
	if info, ok := a.UserInfo("engine-a", "alice"); !ok || info.Watermark != 0 {
		t.Fatalf("user after boots rejections = %+v/%v, want watermark 0", info, ok)
	}
	outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 3, 100, 3))
	if err != nil || !outcome.Accepted {
		t.Fatalf("request with matching boots = %+v/%v, want accepted", outcome, err)
	}
}

func TestConcurrentAuthorizeAdvancesWatermarkOnce(t *testing.T) {
	a := impl.NewSnmpUsmAuthorizer(impl.UsmConfig{ReplayWindow: 16, MaxClockSkew: 2, MaxUsersPerEngine: 4})
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	msg := usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 7)
	const workers = 32
	var wg sync.WaitGroup
	outcomes := make(chan impl.UsmOutcome, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := a.Authorize(msg)
			outcomes <- outcome
			errs <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent authorize error = %v, want nil", err)
		}
	}
	accepted := 0
	dropped := 0
	for outcome := range outcomes {
		if outcome.Accepted {
			accepted++
			if outcome.Watermark != 7 {
				t.Fatalf("accepted watermark = %d, want 7", outcome.Watermark)
			}
		} else {
			dropped++
			if outcome.Reason != "replay" {
				t.Fatalf("dropped reason = %q, want replay", outcome.Reason)
			}
		}
	}
	if accepted != 1 || dropped != workers-1 {
		t.Fatalf("accepted/dropped = %d/%d, want 1/%d", accepted, dropped, workers-1)
	}
	stats := a.Stats()
	if stats.Accepted != 1 || stats.Dropped != workers-1 {
		t.Fatalf("stats = %+v, want one acceptance and %d drops", stats, workers-1)
	}
	if info, ok := a.UserInfo("engine-a", "alice"); !ok || info.Watermark != 7 {
		t.Fatalf("user after concurrent authorize = %+v/%v, want watermark 7", info, ok)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	mustUsmLocalize(t, a, "engine-a", "bob", "cred-b")
	for _, msg := range []impl.UsmMessage{
		usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 1),
		usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 2),
		usmMessage(t, a, "engine-a", "10.0.0.1", "bob", 2, 100, 5),
	} {
		outcome, err := a.Authorize(msg)
		if err != nil || !outcome.Accepted {
			t.Fatalf("setup authorize = %+v/%v, want accepted", outcome, err)
		}
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSnmpUsmAuthorizer(impl.UsmConfig{ReplayWindow: 1, MaxClockSkew: 0, MaxUsersPerEngine: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	before, beforeOK := a.EngineSnapshot("engine-a")
	after, afterOK := restored.EngineSnapshot("engine-a")
	if !beforeOK || !afterOK || before != after {
		t.Fatalf("restored engine snapshot = %+v/%v, want %+v/%v", after, afterOK, before, beforeOK)
	}
	alice, ok := restored.UserInfo("engine-a", "alice")
	if !ok || alice.Watermark != 2 || !alice.Active {
		t.Fatalf("restored alice = %+v/%v, want watermark 2", alice, ok)
	}
	replay, err := restored.Authorize(usmMessage(t, restored, "engine-a", "10.0.0.1", "alice", 2, 100, 2))
	if err != nil || replay.Accepted || replay.Reason != "replay" {
		t.Fatalf("replay after restore = %+v/%v, want a replay drop", replay, err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	outcome, err := restored.Authorize(usmMessage(t, restored, "engine-a", "10.0.0.1", "alice", 2, 100, 3))
	if err != nil || !outcome.Accepted {
		t.Fatalf("authorize after restore = %+v/%v, want accepted", outcome, err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newUsmAuthorizer(4)
	mustUsmDiscover(t, a, impl.UsmDiscoveryRequest{
		EngineID:   "engine-a",
		Address:    "10.0.0.1",
		Boots:      2,
		EngineTime: 100,
	})
	mustUsmLocalize(t, a, "engine-a", "alice", "cred-a")
	if _, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 1)); err != nil {
		t.Fatalf("setup authorize failed: %v", err)
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if snapshot, ok := a.EngineSnapshot("engine-a"); !ok || snapshot.Boots != 2 {
		t.Fatalf("snapshot after bad restore = %+v/%v, want boots 2", snapshot, ok)
	}
	info, ok := a.UserInfo("engine-a", "alice")
	if !ok || info.Watermark != 1 {
		t.Fatalf("user after bad restore = %+v/%v, want watermark 1", info, ok)
	}
	outcome, err := a.Authorize(usmMessage(t, a, "engine-a", "10.0.0.1", "alice", 2, 100, 2))
	if err != nil || !outcome.Accepted {
		t.Fatalf("authorize after bad restore = %+v/%v, want accepted", outcome, err)
	}
}
