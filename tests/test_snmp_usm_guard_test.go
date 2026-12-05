package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-net-04"
)

var usmNow = time.Date(2026, 11, 2, 7, 45, 0, 0, time.UTC)

func newUsmGuard(window int64, maxUsers, maxFailures int) *impl.SnmpUsmGuard {
	g := impl.NewSnmpUsmGuard(impl.UsmConfig{
		TimeWindow:      window,
		MaxUsers:        maxUsers,
		MaxAuthFailures: maxFailures,
	})
	g.SetNow(usmNow)
	return g
}

func mustDiscoverEngine(t *testing.T, g *impl.SnmpUsmGuard, engineID string, boots int, engineTime int64) impl.EngineState {
	t.Helper()
	state, err := g.Discover(engineID, boots, engineTime)
	if err != nil {
		t.Fatalf("Discover(%q, %d, %d) failed: %v", engineID, boots, engineTime, err)
	}
	return state
}

func mustAddUsmUser(t *testing.T, g *impl.SnmpUsmGuard, userName, credential string) impl.UsmUser {
	t.Helper()
	user, err := g.AddUser(userName, credential)
	if err != nil {
		t.Fatalf("AddUser(%q) failed: %v", userName, err)
	}
	return user
}

func usmRequest(engineID, userName, key string, boots int, engineTime int64) impl.UsmRequest {
	return impl.UsmRequest{
		EngineID:   engineID,
		UserName:   userName,
		Boots:      boots,
		EngineTime: engineTime,
		Key:        key,
	}
}

func TestDiscoverValidatesInput(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	if _, err := g.Discover("", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank engine error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Discover("engine-a", -1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative boots error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Discover("engine-a", 1, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative engine time error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := g.LookupEngine(); ok {
		t.Fatal("invalid discovery installed an engine")
	}
}

func TestDiscoverRecordsEngine(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	state := mustDiscoverEngine(t, g, "engine-a", 1, 100)
	if !state.Discovered || state.Stale || state.EngineID != "engine-a" || state.Boots != 1 || state.EngineTime != 100 {
		t.Fatalf("engine state = %+v, want discovered engine at boots 1 time 100", state)
	}
	if !state.UpdatedAt.Equal(usmNow) {
		t.Fatalf("updated at = %v, want %v", state.UpdatedAt, usmNow)
	}
	snapshot := mustDiscoverEngine(t, g, "engine-a", 1, 120)
	if snapshot.EngineTime != 120 {
		t.Fatalf("engine time = %d, want 120", snapshot.EngineTime)
	}
	if stats := g.Stats(); stats.Discoveries != 2 {
		t.Fatalf("stats = %+v, want two discoveries", stats)
	}
}

func TestAddUserRequiresDiscoveredEngine(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	if _, err := g.AddUser("alice", "secret"); !errors.Is(err, impl.ErrEngineUnknown) {
		t.Fatalf("user before discovery error = %v, want ErrEngineUnknown", err)
	}
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if user.UserName != "alice" || user.EngineID != "engine-a" || user.LocalizedKey == "" || user.Locked {
		t.Fatalf("user = %+v, want a localized unlocked user", user)
	}
	key, err := g.LocalizeKey("alice")
	if err != nil || key != user.LocalizedKey {
		t.Fatalf("LocalizeKey = %q/%v, want %q", key, err, user.LocalizedKey)
	}
	if _, ok := g.LookupUser("alice"); !ok {
		t.Fatal("LookupUser missed the registered user")
	}
}

func TestAddUserValidatesAndCapsUsers(t *testing.T) {
	g := newUsmGuard(30, 2, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	if _, err := g.AddUser("", "secret"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.AddUser("alice", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.AddUser("alice", "other"); !errors.Is(err, impl.ErrUserExists) {
		t.Fatalf("duplicate user error = %v, want ErrUserExists", err)
	}
	mustAddUsmUser(t, g, "bob", "secret")
	if _, err := g.AddUser("carol", "secret"); !errors.Is(err, impl.ErrUserBudget) {
		t.Fatalf("third user error = %v, want ErrUserBudget", err)
	}
	if err := g.RemoveUser("bob"); err != nil {
		t.Fatalf("RemoveUser failed: %v", err)
	}
	if err := g.RemoveUser("bob"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("second RemoveUser error = %v, want ErrUserNotFound", err)
	}
	mustAddUsmUser(t, g, "carol", "secret")
	if stats := g.Stats(); stats.Users != 2 {
		t.Fatalf("stats = %+v, want two users", stats)
	}
}

func TestLocalizedKeyDependsOnEngineID(t *testing.T) {
	first := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, first, "engine-a", 1, 100)
	userA := mustAddUsmUser(t, first, "alice", "secret")
	second := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, second, "engine-b", 1, 100)
	userB := mustAddUsmUser(t, second, "alice", "secret")
	if userA.LocalizedKey == userB.LocalizedKey {
		t.Fatalf("localized key %q was reused across two engine identifiers", userA.LocalizedKey)
	}
	if userA.EngineID != "engine-a" || userB.EngineID != "engine-b" {
		t.Fatalf("user engines = %q/%q, want engine-a/engine-b", userA.EngineID, userB.EngineID)
	}
}

func TestAuthenticateSucceedsWithinWindow(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	result, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 1, 120))
	if err != nil || !result.Authenticated {
		t.Fatalf("Authenticate = %+v/%v, want success", result, err)
	}
	if result.EngineID != "engine-a" || result.Boots != 1 || result.EngineTime != 120 || result.UserName != "alice" {
		t.Fatalf("result = %+v, want engine-a boots 1 time 120 user alice", result)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.AuthFailures != 0 {
		t.Fatalf("stats = %+v, want one accepted request", stats)
	}
}

func TestAuthenticateRejectsOutsideWindow(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 1, 140)); !errors.Is(err, impl.ErrOutsideWindow) {
		t.Fatalf("outside window error = %v, want ErrOutsideWindow", err)
	}
	looked, ok := g.LookupUser("alice")
	if !ok || looked.AuthFailures != 1 {
		t.Fatalf("user after outside window = %+v/%v, want one failure", looked, ok)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.AuthFailures != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejected request", stats)
	}
}

func TestAuthenticateRejectsUnknownUser(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	if _, err := g.Authenticate(usmRequest("engine-a", "ghost", "key", 1, 100)); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown user error = %v, want ErrUserNotFound", err)
	}
	if stats := g.Stats(); stats.AuthFailures != 0 {
		t.Fatalf("stats = %+v, want no failure counted for an unknown user", stats)
	}
}

func TestAuthenticateRejectsWrongKeyAndCountsFailure(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", "wrong-key", 1, 100)); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("wrong key error = %v, want ErrAuthMismatch", err)
	}
	looked, ok := g.LookupUser("alice")
	if !ok || looked.AuthFailures != 1 || looked.Locked {
		t.Fatalf("user after wrong key = %+v/%v, want one failure and no lock", looked, ok)
	}
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 1, 100)); err != nil {
		t.Fatalf("correct key after failure error = %v, want success", err)
	}
	looked, _ = g.LookupUser("alice")
	if looked.AuthFailures != 0 || looked.Locked {
		t.Fatalf("user after recovery = %+v, want cleared failures", looked)
	}
}

func TestAuthFailureBudgetLocksUser(t *testing.T) {
	g := newUsmGuard(30, 4, 2)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", "wrong", 1, 100)); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("first wrong key error = %v, want ErrAuthMismatch", err)
	}
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", "wrong", 1, 100)); !errors.Is(err, impl.ErrUserLocked) {
		t.Fatalf("second wrong key error = %v, want ErrUserLocked", err)
	}
	looked, ok := g.LookupUser("alice")
	if !ok || !looked.Locked || looked.AuthFailures != 2 {
		t.Fatalf("user after lock = %+v/%v, want locked with two failures", looked, ok)
	}
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 1, 100)); !errors.Is(err, impl.ErrUserLocked) {
		t.Fatalf("correct key on locked user error = %v, want ErrUserLocked", err)
	}
	if stats := g.Stats(); stats.LockedUsers != 1 || stats.AuthFailures != 2 {
		t.Fatalf("stats = %+v, want one locked user and two failures", stats)
	}
}

func TestHigherBootsResetsEngineTimeBase(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 2, 1000)); err != nil {
		t.Fatalf("higher boots authenticate error = %v, want success", err)
	}
	state, ok := g.LookupEngine()
	if !ok || state.Boots != 2 || state.EngineTime != 1000 {
		t.Fatalf("engine after higher boots = %+v/%v, want boots 2 time 1000", state, ok)
	}
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 2, 1010)); err != nil {
		t.Fatalf("request near new time base error = %v, want success", err)
	}
}

func TestAuthenticateRequiresDiscovery(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", "key", 1, 100)); !errors.Is(err, impl.ErrEngineUnknown) {
		t.Fatalf("authenticate before discovery error = %v, want ErrEngineUnknown", err)
	}
}

func TestConcurrentAuthenticateCountsFailuresAtomically(t *testing.T) {
	g := newUsmGuard(30, 4, 0)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	mustAddUsmUser(t, g, "alice", "secret")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Authenticate(usmRequest("engine-a", "alice", "wrong-key", 1, 100))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, impl.ErrAuthMismatch) {
			t.Fatalf("concurrent authenticate error = %v, want ErrAuthMismatch", err)
		}
	}
	looked, ok := g.LookupUser("alice")
	if !ok || looked.AuthFailures != workers {
		t.Fatalf("user after concurrent failures = %+v/%v, want %d failures", looked, ok, workers)
	}
	if stats := g.Stats(); stats.AuthFailures != workers || stats.Rejected != workers {
		t.Fatalf("stats = %+v, want %d failures", stats, workers)
	}
}

func TestSnapshotRestorePreservesEngineAndUsers(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	user := mustAddUsmUser(t, g, "alice", "secret")
	if _, err := g.Authenticate(usmRequest("engine-a", "alice", user.LocalizedKey, 1, 100)); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUsmGuard(30, 4, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	state, ok := restored.LookupEngine()
	if !ok || state.EngineID != "engine-a" || state.Boots != 1 || state.EngineTime != 100 || !state.Discovered {
		t.Fatalf("restored engine = %+v/%v, want engine-a boots 1 time 100", state, ok)
	}
	key, err := restored.LocalizeKey("alice")
	if err != nil || key != user.LocalizedKey {
		t.Fatalf("restored LocalizeKey = %q/%v, want %q", key, err, user.LocalizedKey)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if _, err := restored.Authenticate(usmRequest("engine-a", "alice", key, 1, 110)); err != nil {
		t.Fatalf("authenticate after restore error = %v, want success", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	g := newUsmGuard(30, 4, 3)
	mustDiscoverEngine(t, g, "engine-a", 1, 100)
	mustAddUsmUser(t, g, "alice", "secret")
	before := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := g.LookupEngine()
	if !ok || state.EngineID != "engine-a" {
		t.Fatalf("engine after bad restore = %+v/%v, want unchanged", state, ok)
	}
	if _, ok := g.LookupUser("alice"); !ok {
		t.Fatal("user disappeared after bad restore")
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}
