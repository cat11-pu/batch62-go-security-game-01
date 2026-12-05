package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-09"
)

const (
	tunnelCredential = "cred-1"
	tunnelSecret     = "secret-1"
	tunnelTargetA    = "tunnel-a.example:443"
	tunnelTargetB    = "tunnel-b.example:443"
	tunnelTargetC    = "tunnel-c.example:443"
)

func newTunnel(max int) *impl.ConnectTunnelAuth {
	return impl.NewConnectTunnelAuth(impl.TunnelConfig{MaxParallelTunnels: max})
}

func mustAddCredential(t *testing.T, a *impl.ConnectTunnelAuth) {
	t.Helper()
	if err := a.AddCredential(tunnelCredential, tunnelSecret); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
}

func mustAddTargets(t *testing.T, a *impl.ConnectTunnelAuth, targets ...string) {
	t.Helper()
	for _, target := range targets {
		if err := a.AddTarget(target); err != nil {
			t.Fatalf("AddTarget(%q) failed: %v", target, err)
		}
	}
}

func mustAuthenticateTunnel(t *testing.T, a *impl.ConnectTunnelAuth) {
	t.Helper()
	challenge, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if err := a.Authenticate(tunnelCredential, challenge.ChallengeID, tunnelSecret); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
}

func mustOpenTunnel(t *testing.T, a *impl.ConnectTunnelAuth, target string) impl.Tunnel {
	t.Helper()
	tunnel, err := a.OpenTunnel(tunnelCredential, target)
	if err != nil {
		t.Fatalf("OpenTunnel(%q) failed: %v", target, err)
	}
	return tunnel
}

func TestAddCredentialValidatesAndRejectsDuplicates(t *testing.T) {
	a := newTunnel(2)
	if err := a.AddCredential(" ", tunnelSecret); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential id error = %v, want ErrInvalidCredential", err)
	}
	if err := a.AddCredential(tunnelCredential, " "); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank secret error = %v, want ErrInvalidCredential", err)
	}
	mustAddCredential(t, a)
	if err := a.AddCredential(tunnelCredential, "other-secret"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if stats := a.Stats(); stats.Credentials != 1 || stats.Authenticated != 0 {
		t.Fatalf("stats = %+v, want one unauthenticated credential", stats)
	}
}

func TestAddTargetValidatesAndIsIdempotent(t *testing.T) {
	a := newTunnel(2)
	if err := a.AddTarget(" "); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	mustAddTargets(t, a, tunnelTargetA, tunnelTargetB)
	if err := a.AddTarget(tunnelTargetA); err != nil {
		t.Fatalf("repeated AddTarget failed: %v", err)
	}
	if stats := a.Stats(); stats.Targets != 2 {
		t.Fatalf("targets = %d, want 2", stats.Targets)
	}
	if err := a.RemoveTarget("target-ghost"); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("unknown target removal error = %v, want ErrTargetUnknown", err)
	}
	if err := a.RemoveTarget(tunnelTargetB); err != nil {
		t.Fatalf("RemoveTarget failed: %v", err)
	}
	if stats := a.Stats(); stats.Targets != 1 {
		t.Fatalf("targets after removal = %d, want 1", stats.Targets)
	}
}

func TestChallengeRequiresKnownCredential(t *testing.T) {
	a := newTunnel(2)
	if _, err := a.Challenge("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential challenge error = %v, want ErrCredentialUnknown", err)
	}
	mustAddCredential(t, a)
	challenge, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if challenge.ChallengeID == "" || challenge.Nonce == "" || challenge.CredentialID != tunnelCredential {
		t.Fatalf("challenge = %+v, want a non-empty challenge for %q", challenge, tunnelCredential)
	}
}

func TestAuthenticateRejectsWrongSecret(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	challenge, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if err := a.Authenticate(tunnelCredential, challenge.ChallengeID, "wrong-secret"); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("wrong proof error = %v, want ErrBadProof", err)
	}
	state, ok := a.CredentialState(tunnelCredential)
	if !ok || state.Authenticated {
		t.Fatalf("credential state = %+v/%v, want unauthenticated", state, ok)
	}
	if err := a.Authenticate(tunnelCredential, challenge.ChallengeID, tunnelSecret); err != nil {
		t.Fatalf("valid proof failed: %v", err)
	}
	state, ok = a.CredentialState(tunnelCredential)
	if !ok || !state.Authenticated {
		t.Fatalf("credential state = %+v/%v, want authenticated", state, ok)
	}
}

func TestAuthenticateRequiresCurrentChallenge(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	first, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("first Challenge failed: %v", err)
	}
	second, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("second Challenge failed: %v", err)
	}
	if first.ChallengeID == second.ChallengeID {
		t.Fatal("two challenges reused the same identifier")
	}
	if err := a.Authenticate(tunnelCredential, first.ChallengeID, tunnelSecret); !errors.Is(err, impl.ErrChallengeStale) {
		t.Fatalf("stale challenge error = %v, want ErrChallengeStale", err)
	}
	if err := a.Authenticate(tunnelCredential, second.ChallengeID, tunnelSecret); err != nil {
		t.Fatalf("current challenge failed: %v", err)
	}
	if err := a.Authenticate(tunnelCredential, second.ChallengeID, tunnelSecret); !errors.Is(err, impl.ErrChallengeStale) {
		t.Fatalf("reused challenge error = %v, want ErrChallengeStale", err)
	}
	state, ok := a.CredentialState(tunnelCredential)
	if !ok || !state.Authenticated {
		t.Fatalf("credential state = %+v/%v, want authenticated", state, ok)
	}
}

func TestOpenTunnelRequiresAuthentication(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	if _, err := a.OpenTunnel(tunnelCredential, tunnelTargetA); !errors.Is(err, impl.ErrNotAuthenticated) {
		t.Fatalf("unauthenticated open error = %v, want ErrNotAuthenticated", err)
	}
	if stats := a.Stats(); stats.OpenTunnels != 0 {
		t.Fatalf("open tunnels = %d, want 0", stats.OpenTunnels)
	}
	mustAuthenticateTunnel(t, a)
	tunnel := mustOpenTunnel(t, a, tunnelTargetA)
	if !tunnel.Open || tunnel.Target != tunnelTargetA || tunnel.CredentialID != tunnelCredential {
		t.Fatalf("tunnel = %+v, want an open tunnel to %q", tunnel, tunnelTargetA)
	}
	state, ok := a.CredentialState(tunnelCredential)
	if !ok || state.OpenTunnels != 1 {
		t.Fatalf("credential state = %+v/%v, want one open tunnel", state, ok)
	}
}

func TestOpenTunnelReturnsRegisteredTarget(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	mustAuthenticateTunnel(t, a)
	tunnel := mustOpenTunnel(t, a, tunnelTargetA)
	found, ok := a.TunnelByID(tunnel.TunnelID)
	if !ok || found.TunnelID != tunnel.TunnelID || found.Target != tunnelTargetA || !found.Open {
		t.Fatalf("TunnelByID = %+v/%v, want the open tunnel to %q", found, ok, tunnelTargetA)
	}
	stats := a.Stats()
	if stats.OpenTunnels != 1 || stats.ClosedTunnels != 0 || stats.Authenticated != 1 {
		t.Fatalf("stats = %+v, want one open tunnel and one authenticated credential", stats)
	}
}

func TestOpenTunnelIsIdempotentPerTarget(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	mustAuthenticateTunnel(t, a)
	first := mustOpenTunnel(t, a, tunnelTargetA)
	second := mustOpenTunnel(t, a, tunnelTargetA)
	if second.TunnelID != first.TunnelID {
		t.Fatalf("second tunnel id = %q, want %q", second.TunnelID, first.TunnelID)
	}
	if stats := a.Stats(); stats.OpenTunnels != 1 {
		t.Fatalf("open tunnels = %d, want 1", stats.OpenTunnels)
	}
	state, ok := a.CredentialState(tunnelCredential)
	if !ok || state.OpenTunnels != 1 {
		t.Fatalf("credential state = %+v/%v, want one open tunnel", state, ok)
	}
}

func TestCloseTunnelIsIdempotent(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	mustAuthenticateTunnel(t, a)
	tunnel := mustOpenTunnel(t, a, tunnelTargetA)
	if err := a.CloseTunnel(tunnel.TunnelID); err != nil {
		t.Fatalf("CloseTunnel failed: %v", err)
	}
	if found, ok := a.TunnelByID(tunnel.TunnelID); !ok || found.Open {
		t.Fatalf("tunnel after close = %+v/%v, want a closed record", found, ok)
	}
	if err := a.CloseTunnel(tunnel.TunnelID); err != nil {
		t.Fatalf("repeated CloseTunnel failed: %v", err)
	}
	stats := a.Stats()
	if stats.OpenTunnels != 0 || stats.ClosedTunnels != 1 {
		t.Fatalf("stats after close = %+v, want no open tunnel and one closed", stats)
	}
	reopened := mustOpenTunnel(t, a, tunnelTargetA)
	if reopened.TunnelID == tunnel.TunnelID || !reopened.Open {
		t.Fatalf("reopened tunnel = %+v, want a fresh open tunnel", reopened)
	}
}

func TestCloseTunnelUnknown(t *testing.T) {
	a := newTunnel(2)
	if err := a.CloseTunnel("tunnel-ghost"); !errors.Is(err, impl.ErrTunnelUnknown) {
		t.Fatalf("unknown tunnel close error = %v, want ErrTunnelUnknown", err)
	}
}

func TestRevokeCredentialClosesTunnelsAndForcesReauth(t *testing.T) {
	a := newTunnel(3)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA, tunnelTargetB)
	mustAuthenticateTunnel(t, a)
	mustOpenTunnel(t, a, tunnelTargetA)
	mustOpenTunnel(t, a, tunnelTargetB)
	if err := a.RevokeCredential(tunnelCredential); err != nil {
		t.Fatalf("RevokeCredential failed: %v", err)
	}
	state, ok := a.CredentialState(tunnelCredential)
	if !ok || state.Authenticated || state.OpenTunnels != 0 {
		t.Fatalf("credential state after revoke = %+v/%v, want unauthenticated with no tunnels", state, ok)
	}
	if stats := a.Stats(); stats.OpenTunnels != 0 || stats.Authenticated != 0 {
		t.Fatalf("stats after revoke = %+v, want no open tunnel and no authenticated credential", stats)
	}
	if _, err := a.OpenTunnel(tunnelCredential, tunnelTargetA); !errors.Is(err, impl.ErrNotAuthenticated) {
		t.Fatalf("open after revoke error = %v, want ErrNotAuthenticated", err)
	}
	mustAuthenticateTunnel(t, a)
	if _, err := a.OpenTunnel(tunnelCredential, tunnelTargetA); err != nil {
		t.Fatalf("open after reauthentication failed: %v", err)
	}
	if err := a.RevokeCredential("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential revoke error = %v, want ErrCredentialUnknown", err)
	}
}

func TestBudgetCountsDistinctTargets(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA, tunnelTargetB, tunnelTargetC)
	mustAuthenticateTunnel(t, a)
	first := mustOpenTunnel(t, a, tunnelTargetA)
	mustOpenTunnel(t, a, tunnelTargetB)
	if stats := a.Stats(); stats.OpenTunnels != 2 {
		t.Fatalf("open tunnels = %d, want 2", stats.OpenTunnels)
	}
	if err := a.CloseTunnel(first.TunnelID); err != nil {
		t.Fatalf("CloseTunnel failed: %v", err)
	}
	if _, err := a.OpenTunnel(tunnelCredential, tunnelTargetC); err != nil {
		t.Fatalf("open after releasing budget failed: %v", err)
	}
	if stats := a.Stats(); stats.OpenTunnels != 2 {
		t.Fatalf("open tunnels after reuse = %d, want 2", stats.OpenTunnels)
	}
}

func TestConcurrentOpenSameTargetCreatesOneTunnel(t *testing.T) {
	a := newTunnel(3)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	mustAuthenticateTunnel(t, a)
	const workers = 32
	var wg sync.WaitGroup
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tunnel, err := a.OpenTunnel(tunnelCredential, tunnelTargetA)
			if err != nil {
				errs <- err
				return
			}
			ids <- tunnel.TunnelID
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent open error = %v, want nil", err)
	}
	var tunnelID string
	count := 0
	for id := range ids {
		count++
		if tunnelID == "" {
			tunnelID = id
		}
		if id != tunnelID {
			t.Fatalf("tunnel ids diverged: %q vs %q", id, tunnelID)
		}
	}
	if count != workers {
		t.Fatalf("opened tunnels = %d, want %d", count, workers)
	}
	if stats := a.Stats(); stats.OpenTunnels != 1 {
		t.Fatalf("open tunnels = %d, want 1", stats.OpenTunnels)
	}
}

func TestSnapshotRestorePreservesTunnels(t *testing.T) {
	a := newTunnel(3)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA, tunnelTargetB)
	stale, err := a.Challenge(tunnelCredential)
	if err != nil {
		t.Fatalf("Challenge before snapshot failed: %v", err)
	}
	mustAuthenticateTunnel(t, a)
	first := mustOpenTunnel(t, a, tunnelTargetA)
	mustOpenTunnel(t, a, tunnelTargetB)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTunnel(3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	state, ok := restored.CredentialState(tunnelCredential)
	if !ok || !state.Authenticated || state.OpenTunnels != 2 {
		t.Fatalf("restored credential state = %+v/%v, want authenticated with two tunnels", state, ok)
	}
	found, ok := restored.TunnelByID(first.TunnelID)
	if !ok || !found.Open || found.Target != tunnelTargetA {
		t.Fatalf("restored tunnel = %+v/%v, want the open tunnel to %q", found, ok, tunnelTargetA)
	}
	if err := restored.Authenticate(tunnelCredential, stale.ChallengeID, tunnelSecret); !errors.Is(err, impl.ErrChallengeStale) {
		t.Fatalf("stale challenge after restore error = %v, want ErrChallengeStale", err)
	}
	mustAuthenticateTunnel(t, restored)
	again, err := restored.OpenTunnel(tunnelCredential, tunnelTargetA)
	if err != nil || again.TunnelID != first.TunnelID {
		t.Fatalf("idempotent open after restore = %+v/%v, want tunnel %q", again, err, first.TunnelID)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newTunnel(2)
	mustAddCredential(t, a)
	mustAddTargets(t, a, tunnelTargetA)
	mustAuthenticateTunnel(t, a)
	tunnel := mustOpenTunnel(t, a, tunnelTargetA)
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), before)
	}
	found, ok := a.TunnelByID(tunnel.TunnelID)
	if !ok || !found.Open {
		t.Fatalf("tunnel after bad restore = %+v/%v, want the open tunnel", found, ok)
	}
	if err := a.CloseTunnel(tunnel.TunnelID); err != nil {
		t.Fatalf("close after bad restore failed: %v", err)
	}
}
