package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-11"
)

var sshNow = time.Date(2026, 10, 6, 9, 0, 0, 0, time.UTC)

func newSequencer(cfg impl.UserauthConfig) *impl.SshdUserauthSequencer {
	s := impl.NewSshdUserauthSequencer(cfg)
	s.SetNow(sshNow)
	return s
}

func sshSignature(secret, sessionID, keyID string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sessionID + "\n" + keyID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func mustBegin(t *testing.T, s *impl.SshdUserauthSequencer, id string, offered []string) {
	t.Helper()
	if _, err := s.Begin(id, offered); err != nil {
		t.Fatalf("Begin(%q) failed: %v", id, err)
	}
}

func TestBeginValidatesAndNegotiatesMethods(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    1,
		MaxFailures: 3,
		MaxSessions: 4,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	if _, err := s.Begin(" ", []string{"password"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	mustBegin(t, s, "sess-1", []string{"password", "publickey", "gssapi"})
	methods, err := s.Methods("sess-1")
	if err != nil {
		t.Fatalf("Methods failed: %v", err)
	}
	if len(methods) != 2 || methods[0] != "publickey" || methods[1] != "password" {
		t.Fatalf("Methods = %v, want [publickey password]", methods)
	}
	next, err := s.NextMethod("sess-1")
	if err != nil || next != "publickey" {
		t.Fatalf("NextMethod = %q/%v, want publickey", next, err)
	}
	if _, err := s.Begin("sess-1", []string{"password"}); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate Begin error = %v, want ErrSessionExists", err)
	}
	if _, err := s.NextMethod("sess-ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
}

func TestBeginRejectsRequirementAboveNegotiatedMethods(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    2,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	if _, err := s.Begin("sess-1", []string{"password"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Begin error = %v, want ErrInvalidRequest", err)
	}
	if stats := s.Stats(); stats.Sessions != 0 {
		t.Fatalf("Sessions = %d, want 0 after rejected Begin", stats.Sessions)
	}
	if _, ok := s.Info("sess-1"); ok {
		t.Fatal("rejected Begin left a session behind")
	}
}

func TestWrongPasswordConsumesFailureBudgetAndDisconnects(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password"},
		Required:    1,
		MaxFailures: 2,
		Password:    "correct-horse",
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	first, err := s.SubmitPassword("sess-1", "wrong")
	if !errors.Is(err, impl.ErrBadPassword) {
		t.Fatalf("first wrong password error = %v, want ErrBadPassword", err)
	}
	if first.FailuresLeft != 1 || first.State != impl.StateUnauthenticated {
		t.Fatalf("first outcome = %+v, want 1 failure left and unauthenticated", first)
	}
	second, err := s.SubmitPassword("sess-1", "wrong")
	if !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("second wrong password error = %v, want ErrBudgetExhausted", err)
	}
	if second.State != impl.StateDisconnected || second.FailuresLeft != 0 {
		t.Fatalf("second outcome = %+v, want disconnected with no budget", second)
	}
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("submit after disconnect error = %v, want ErrSessionClosed", err)
	}
	if _, err := s.Methods("sess-1"); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("Methods after disconnect error = %v, want ErrSessionClosed", err)
	}
	stats := s.Stats()
	if stats.Sessions != 0 || stats.Disconnected != 1 || stats.Failures != 2 {
		t.Fatalf("stats = %+v, want zero live, one disconnected and two failures", stats)
	}
}

func TestPasswordSuccessAuthenticatesSession(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	out, err := s.SubmitPassword("sess-1", "correct-horse")
	if err != nil || !out.Authenticated || out.State != impl.StateAuthenticated {
		t.Fatalf("SubmitPassword = %+v/%v, want authenticated", out, err)
	}
	if out.FailuresLeft != 3 || len(out.RemainingMethods) != 0 {
		t.Fatalf("outcome = %+v, want full budget and no remaining methods", out)
	}
	info, ok := s.Info("sess-1")
	if !ok || !info.AuthenticatedAt.Equal(sshNow) {
		t.Fatalf("Info = %+v/%v, want authentication timestamp %v", info, ok, sshNow)
	}
	if methods, err := s.Methods("sess-1"); err != nil || len(methods) != 0 {
		t.Fatalf("Methods = %v/%v, want empty", methods, err)
	}
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); !errors.Is(err, impl.ErrAlreadyAuthenticated) {
		t.Fatalf("repeat password error = %v, want ErrAlreadyAuthenticated", err)
	}
	if stats := s.Stats(); stats.Authenticated != 1 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one authenticated live session", stats)
	}
}

func TestPartialSuccessExposesRemainingMethodsOnly(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    2,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	out, err := s.SubmitPassword("sess-1", "correct-horse")
	if err != nil || out.Authenticated || out.State != impl.StatePartial {
		t.Fatalf("SubmitPassword = %+v/%v, want partial success", out, err)
	}
	if len(out.RemainingMethods) != 1 || out.RemainingMethods[0] != "publickey" {
		t.Fatalf("remaining methods = %v, want [publickey]", out.RemainingMethods)
	}
	methods, err := s.Methods("sess-1")
	if err != nil || len(methods) != 1 || methods[0] != "publickey" {
		t.Fatalf("Methods = %v/%v, want [publickey]", methods, err)
	}
	next, err := s.NextMethod("sess-1")
	if err != nil || next != "publickey" {
		t.Fatalf("NextMethod = %q/%v, want publickey", next, err)
	}
	info, ok := s.Info("sess-1")
	if !ok || len(info.Completed) != 1 || info.Completed[0] != "password" {
		t.Fatalf("Info completed = %+v/%v, want [password]", info, ok)
	}
	if stats := s.Stats(); stats.Partial != 1 || stats.Authenticated != 0 {
		t.Fatalf("stats = %+v, want one partial session", stats)
	}
}

func TestSignatureRequiresProbeFirst(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	if _, err := s.SubmitSignature("sess-1", "key-1", "before-probe"); !errors.Is(err, impl.ErrProbeRequired) {
		t.Fatalf("signature before probe error = %v, want ErrProbeRequired", err)
	}
	if stats := s.Stats(); stats.Failures != 0 {
		t.Fatalf("Failures = %d, want 0 after missing probe", stats.Failures)
	}
	probe, err := s.ProbePublicKey("sess-1", "key-1")
	if err != nil || !probe.Acceptable {
		t.Fatalf("ProbePublicKey = %+v/%v, want acceptable key", probe, err)
	}
	if stats := s.Stats(); stats.Probes != 1 {
		t.Fatalf("Probes = %d, want 1", stats.Probes)
	}
	signature := sshSignature("shared-secret-01", "sess-1", "key-1")
	out, err := s.SubmitSignature("sess-1", "key-1", signature)
	if err != nil || !out.Authenticated {
		t.Fatalf("SubmitSignature = %+v/%v, want authenticated", out, err)
	}
}

func TestUnknownKeyProbeIsNotAcceptable(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	probe, err := s.ProbePublicKey("sess-1", "key-ghost")
	if err != nil || probe.Acceptable {
		t.Fatalf("ProbePublicKey = %+v/%v, want not acceptable without error", probe, err)
	}
	if stats := s.Stats(); stats.Probes != 1 {
		t.Fatalf("Probes = %d, want 1", stats.Probes)
	}
	if _, err := s.SubmitSignature("sess-1", "key-ghost", sshSignature("whatever", "sess-1", "key-ghost")); !errors.Is(err, impl.ErrProbeRequired) {
		t.Fatalf("signature with unprobed key error = %v, want ErrProbeRequired", err)
	}
}

func TestWrongSignatureConsumesBudgetAndBurnsProbe(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	if _, err := s.ProbePublicKey("sess-1", "key-1"); err != nil {
		t.Fatalf("ProbePublicKey failed: %v", err)
	}
	if _, err := s.SubmitSignature("sess-1", "key-1", "bad-signature"); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature error = %v, want ErrBadSignature", err)
	}
	if stats := s.Stats(); stats.Failures != 1 {
		t.Fatalf("Failures = %d, want 1", stats.Failures)
	}
	if _, err := s.SubmitSignature("sess-1", "key-1", sshSignature("shared-secret-01", "sess-1", "key-1")); !errors.Is(err, impl.ErrProbeRequired) {
		t.Fatalf("signature after failed attempt error = %v, want ErrProbeRequired", err)
	}
	if _, err := s.ProbePublicKey("sess-1", "key-1"); err != nil {
		t.Fatalf("second probe failed: %v", err)
	}
	out, err := s.SubmitSignature("sess-1", "key-1", sshSignature("shared-secret-01", "sess-1", "key-1"))
	if err != nil || !out.Authenticated {
		t.Fatalf("SubmitSignature after reprobe = %+v/%v, want authenticated", out, err)
	}
}

func TestFailureBudgetResetsAfterPartialSuccess(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    2,
		MaxFailures: 2,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	if _, err := s.SubmitPassword("sess-1", "wrong"); !errors.Is(err, impl.ErrBadPassword) {
		t.Fatalf("wrong password error = %v, want ErrBadPassword", err)
	}
	out, err := s.SubmitPassword("sess-1", "correct-horse")
	if err != nil || out.State != impl.StatePartial || out.FailuresLeft != 2 {
		t.Fatalf("good password = %+v/%v, want partial with reset budget", out, err)
	}
	info, ok := s.Info("sess-1")
	if !ok || info.Failures != 0 {
		t.Fatalf("Info = %+v/%v, want zero failures", info, ok)
	}
	if _, err := s.ProbePublicKey("sess-1", "key-1"); err != nil {
		t.Fatalf("ProbePublicKey failed: %v", err)
	}
	bad, err := s.SubmitSignature("sess-1", "key-1", "bad-signature")
	if !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature error = %v, want ErrBadSignature", err)
	}
	if bad.FailuresLeft != 1 {
		t.Fatalf("FailuresLeft = %d, want 1", bad.FailuresLeft)
	}
	if stats := s.Stats(); stats.Failures != 2 {
		t.Fatalf("cumulative Failures = %d, want 2", stats.Failures)
	}
}

func TestMaxSessionsBudgetAndTombstones(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password"},
		Required:    1,
		MaxFailures: 3,
		MaxSessions: 1,
		Password:    "correct-horse",
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	if _, err := s.Begin("sess-2", []string{"password"}); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("second session error = %v, want ErrSessionBudget", err)
	}
	if err := s.Disconnect("sess-1"); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	mustBegin(t, s, "sess-2", []string{"password"})
	if _, err := s.Begin("sess-1", []string{"password"}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("restart of tombstoned session error = %v, want ErrSessionClosed", err)
	}
	if err := s.Disconnect("sess-2"); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	if err := s.Disconnect("sess-2"); err != nil {
		t.Fatalf("idempotent Disconnect failed: %v", err)
	}
	stats := s.Stats()
	if stats.Sessions != 0 || stats.Disconnected != 2 {
		t.Fatalf("stats = %+v, want zero live and two tombstones", stats)
	}
}

func TestTwoMethodsAuthenticateAfterPartialSuccess(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password", "publickey"},
		Required:    2,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"password", "publickey"})
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); err != nil {
		t.Fatalf("password method failed: %v", err)
	}
	if _, err := s.ProbePublicKey("sess-1", "key-1"); err != nil {
		t.Fatalf("ProbePublicKey failed: %v", err)
	}
	out, err := s.SubmitSignature("sess-1", "key-1", sshSignature("shared-secret-01", "sess-1", "key-1"))
	if err != nil || !out.Authenticated || out.State != impl.StateAuthenticated {
		t.Fatalf("signature method = %+v/%v, want authenticated", out, err)
	}
	if methods, err := s.Methods("sess-1"); err != nil || len(methods) != 0 {
		t.Fatalf("Methods = %v/%v, want empty", methods, err)
	}
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); !errors.Is(err, impl.ErrAlreadyAuthenticated) {
		t.Fatalf("submit after authentication error = %v, want ErrAlreadyAuthenticated", err)
	}
	if stats := s.Stats(); stats.Authenticated != 1 || stats.Partial != 0 {
		t.Fatalf("stats = %+v, want one authenticated session", stats)
	}
}

func TestMethodNotOfferedAndNoneProbe(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	if _, err := s.SubmitSignature("sess-1", "key-1", "unused"); !errors.Is(err, impl.ErrMethodNotOffered) {
		t.Fatalf("signature for unoffered method error = %v, want ErrMethodNotOffered", err)
	}
	if stats := s.Stats(); stats.Failures != 0 {
		t.Fatalf("Failures = %d, want 0 after rejected method", stats.Failures)
	}
	out, err := s.SubmitNone("sess-1")
	if err != nil || out.Authenticated {
		t.Fatalf("SubmitNone = %+v/%v, want unauthenticated without error", out, err)
	}
	if len(out.RemainingMethods) != 1 || out.RemainingMethods[0] != "password" {
		t.Fatalf("None remaining = %v, want [password]", out.RemainingMethods)
	}
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); err != nil {
		t.Fatalf("password after None failed: %v", err)
	}
}

func TestConcurrentPasswordSubmissionsAuthenticateOnce(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	const workers = 32
	type result struct {
		outcome impl.AuthOutcome
		err     error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := s.SubmitPassword("sess-1", "correct-horse")
			results <- result{outcome: outcome, err: err}
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for item := range results {
		if item.err == nil {
			successes++
			if !item.outcome.Authenticated {
				t.Fatalf("successful submission outcome = %+v, want authenticated", item.outcome)
			}
			continue
		}
		if !errors.Is(item.err, impl.ErrAlreadyAuthenticated) {
			t.Fatalf("losing submission error = %v, want ErrAlreadyAuthenticated", item.err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful submissions = %d, want 1", successes)
	}
	if stats := s.Stats(); stats.Authenticated != 1 || stats.Failures != 0 {
		t.Fatalf("stats = %+v, want one authenticated and no failures", stats)
	}
}

func TestSnapshotRestoreResumesPartialSession(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"publickey", "password"},
		Required:    2,
		MaxFailures: 3,
		Password:    "correct-horse",
		Keys:        map[string]string{"key-1": "shared-secret-01"},
	})
	mustBegin(t, s, "sess-1", []string{"publickey", "password"})
	if _, err := s.SubmitPassword("sess-1", "wrong"); !errors.Is(err, impl.ErrBadPassword) {
		t.Fatalf("wrong password error = %v, want ErrBadPassword", err)
	}
	if _, err := s.SubmitPassword("sess-1", "correct-horse"); err != nil {
		t.Fatalf("partial password failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	later := sshNow.Add(time.Hour)
	restored := impl.NewSshdUserauthSequencer(impl.UserauthConfig{})
	restored.SetNow(later)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), s.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	info, ok := restored.Info("sess-1")
	if !ok || info.State != impl.StatePartial || len(info.Remaining) != 1 || info.Remaining[0] != "publickey" {
		t.Fatalf("restored Info = %+v/%v, want partial with publickey remaining", info, ok)
	}
	if _, err := restored.ProbePublicKey("sess-1", "key-1"); err != nil {
		t.Fatalf("ProbePublicKey after restore failed: %v", err)
	}
	out, err := restored.SubmitSignature("sess-1", "key-1", sshSignature("shared-secret-01", "sess-1", "key-1"))
	if err != nil || !out.Authenticated {
		t.Fatalf("signature after restore = %+v/%v, want authenticated", out, err)
	}
	authed, ok := restored.Info("sess-1")
	if !ok || !authed.AuthenticatedAt.Equal(later) {
		t.Fatalf("restored authentication time = %+v/%v, want %v", authed, ok, later)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newSequencer(impl.UserauthConfig{
		Methods:     []string{"password"},
		Required:    1,
		MaxFailures: 3,
		Password:    "correct-horse",
	})
	mustBegin(t, s, "sess-1", []string{"password"})
	if _, err := s.SubmitPassword("sess-1", "wrong"); !errors.Is(err, impl.ErrBadPassword) {
		t.Fatalf("wrong password error = %v, want ErrBadPassword", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := s.Info("sess-1")
	if !ok || info.State != impl.StateUnauthenticated || info.Failures != 1 {
		t.Fatalf("Info after bad restore = %+v/%v, want unauthenticated with one failure", info, ok)
	}
	out, err := s.SubmitPassword("sess-1", "correct-horse")
	if err != nil || !out.Authenticated {
		t.Fatalf("SubmitPassword after bad restore = %+v/%v, want authenticated", out, err)
	}
}
