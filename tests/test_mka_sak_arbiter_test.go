package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-06"
)

var (
	mkaPeerA = impl.PeerCredential{PeerID: "peer-a", Priority: 10, CanServe: true, Credential: "secret-a"}
	mkaPeerB = impl.PeerCredential{PeerID: "peer-b", Priority: 20, CanServe: true, Credential: "secret-b"}
	mkaPeerC = impl.PeerCredential{PeerID: "peer-c", Priority: 30, CanServe: false, Credential: "secret-c"}
)

func newMka(max int) *impl.MkaSakArbiter {
	return impl.NewMkaSakArbiter(impl.MkaConfig{MaxPeers: max})
}

func mustMkaJoin(t *testing.T, a *impl.MkaSakArbiter, peers ...impl.PeerCredential) {
	t.Helper()
	for _, peer := range peers {
		if err := a.Join(peer); err != nil {
			t.Fatalf("Join(%q) failed: %v", peer.PeerID, err)
		}
	}
}

func mustMkaAuth(t *testing.T, a *impl.MkaSakArbiter, peers ...impl.PeerCredential) {
	t.Helper()
	for _, peer := range peers {
		if err := a.Authenticate(peer.PeerID, peer.Credential); err != nil {
			t.Fatalf("Authenticate(%q) failed: %v", peer.PeerID, err)
		}
	}
}

func mustMkaElect(t *testing.T, a *impl.MkaSakArbiter) impl.ElectionResult {
	t.Helper()
	result, err := a.Elect()
	if err != nil {
		t.Fatalf("Elect failed: %v", err)
	}
	return result
}

func mustMkaDistribute(t *testing.T, a *impl.MkaSakArbiter, distributor string, recipients []string) []impl.SAKGrant {
	t.Helper()
	grants, err := a.DistributeSAK(distributor, recipients)
	if err != nil {
		t.Fatalf("DistributeSAK(%q, %v) failed: %v", distributor, recipients, err)
	}
	return grants
}

func TestJoinValidatesAndRejectsDuplicates(t *testing.T) {
	a := newMka(4)
	if err := a.Join(impl.PeerCredential{PeerID: " ", Priority: 1, CanServe: true, Credential: "secret"}); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer id error = %v, want ErrInvalidPeer", err)
	}
	if err := a.Join(impl.PeerCredential{PeerID: "peer-a", Priority: 1, CanServe: true, Credential: " "}); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank credential error = %v, want ErrInvalidPeer", err)
	}
	mustMkaJoin(t, a, mkaPeerA)
	if err := a.Join(mkaPeerA); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate join error = %v, want ErrPeerExists", err)
	}
	if err := a.Leave("peer-ghost"); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("leave unknown peer error = %v, want ErrPeerUnknown", err)
	}
	if stats := a.Stats(); stats.Peers != 1 {
		t.Fatalf("stats = %+v, want one participant", stats)
	}
}

func TestJoinEnforcesPeerBudget(t *testing.T) {
	a := newMka(2)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	if err := a.Join(mkaPeerC); !errors.Is(err, impl.ErrPeerBudget) {
		t.Fatalf("over-budget join error = %v, want ErrPeerBudget", err)
	}
	if stats := a.Stats(); stats.Peers != 2 {
		t.Fatalf("stats = %+v, want two participants", stats)
	}
	if _, ok := a.PeerStatus(mkaPeerC.PeerID); ok {
		t.Fatal("rejected participant still has state")
	}
}

func TestAuthenticateRequiresRegisteredPeer(t *testing.T) {
	a := newMka(4)
	if err := a.Authenticate("peer-ghost", "secret"); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown peer auth error = %v, want ErrPeerUnknown", err)
	}
	mustMkaJoin(t, a, mkaPeerA)
	if err := a.Authenticate(mkaPeerA.PeerID, "wrong-secret"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("wrong credential error = %v, want ErrBadCredential", err)
	}
	state, ok := a.PeerStatus(mkaPeerA.PeerID)
	if !ok {
		t.Fatal("joined participant is missing from status")
	}
	if state.Authenticated {
		t.Fatal("wrong credential still authenticated the participant")
	}
	mustMkaAuth(t, a, mkaPeerA)
	state, ok = a.PeerStatus(mkaPeerA.PeerID)
	if !ok || !state.Authenticated {
		t.Fatalf("participant state = %+v/%v, want authenticated", state, ok)
	}
	if err := a.Authenticate(mkaPeerA.PeerID, mkaPeerA.Credential); err != nil {
		t.Fatalf("repeated authentication failed: %v", err)
	}
	if stats := a.Stats(); stats.Authenticated != 1 {
		t.Fatalf("authenticated count = %d, want 1", stats.Authenticated)
	}
}

func TestElectRequiresAuthenticatedCandidate(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA)
	if _, err := a.Elect(); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("unauthenticated election error = %v, want ErrNoCandidate", err)
	}
	if stats := a.Stats(); stats.Round != 0 {
		t.Fatalf("round after rejected election = %d, want 0", stats.Round)
	}
	mustMkaAuth(t, a, mkaPeerA)
	result := mustMkaElect(t, a)
	if result.KeyServerID != mkaPeerA.PeerID || result.Round != 1 || result.Candidates != 1 {
		t.Fatalf("election result = %+v, want peer-a in round 1", result)
	}
	server, ok := a.KeyServer()
	if !ok || server != mkaPeerA.PeerID {
		t.Fatalf("KeyServer = %q/%v, want peer-a", server, ok)
	}
}

func TestElectPrefersPriorityOverJoinOrder(t *testing.T) {
	a := newMka(4)
	lowPriority := impl.PeerCredential{PeerID: "peer-low", Priority: 20, CanServe: true, Credential: "secret-low"}
	highPriority := impl.PeerCredential{PeerID: "peer-high", Priority: 5, CanServe: true, Credential: "secret-high"}
	mustMkaJoin(t, a, lowPriority, highPriority)
	mustMkaAuth(t, a, lowPriority, highPriority)
	result := mustMkaElect(t, a)
	if result.KeyServerID != highPriority.PeerID {
		t.Fatalf("elected %q, want %q regardless of join order", result.KeyServerID, highPriority.PeerID)
	}
	if result.Candidates != 2 {
		t.Fatalf("candidate count = %d, want 2", result.Candidates)
	}
}

func TestReelectAdvancesRoundAndResetsChannels(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	first := mustMkaElect(t, a)
	if first.Round != 1 {
		t.Fatalf("first round = %d, want 1", first.Round)
	}
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK failed: %v", err)
	}
	state, ok := a.PeerStatus(mkaPeerB.PeerID)
	if !ok || !state.ChannelReady {
		t.Fatalf("channel state = %+v/%v, want ready", state, ok)
	}
	peerC := impl.PeerCredential{PeerID: "peer-c", Priority: 5, CanServe: true, Credential: "secret-c"}
	mustMkaJoin(t, a, peerC)
	mustMkaAuth(t, a, peerC)
	second := mustMkaElect(t, a)
	if second.Round != 2 || second.KeyServerID != peerC.PeerID {
		t.Fatalf("second election = %+v, want peer-c in round 2", second)
	}
	state, ok = a.PeerStatus(mkaPeerB.PeerID)
	if !ok || state.ChannelReady {
		t.Fatalf("channel state after re-election = %+v/%v, want not ready", state, ok)
	}
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{mkaPeerB.PeerID}); !errors.Is(err, impl.ErrNotKeyServer) {
		t.Fatalf("former key server distribution error = %v, want ErrNotKeyServer", err)
	}
}

func TestDistributeRequiresElectedKeyServer(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{mkaPeerB.PeerID}); !errors.Is(err, impl.ErrNoElection) {
		t.Fatalf("distribution before election error = %v, want ErrNoElection", err)
	}
	mustMkaElect(t, a)
	if _, err := a.DistributeSAK(mkaPeerB.PeerID, []string{mkaPeerB.PeerID}); !errors.Is(err, impl.ErrNotKeyServer) {
		t.Fatalf("non-key-server distribution error = %v, want ErrNotKeyServer", err)
	}
}

func TestDistributeValidatesRecipients(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB, mkaPeerC)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, nil); !errors.Is(err, impl.ErrInvalidRecipient) {
		t.Fatalf("empty recipient error = %v, want ErrInvalidRecipient", err)
	}
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{mkaPeerB.PeerID, mkaPeerB.PeerID}); !errors.Is(err, impl.ErrInvalidRecipient) {
		t.Fatalf("duplicate recipient error = %v, want ErrInvalidRecipient", err)
	}
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{"peer-ghost"}); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown recipient error = %v, want ErrPeerUnknown", err)
	}
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{mkaPeerC.PeerID}); !errors.Is(err, impl.ErrPeerUnauthenticated) {
		t.Fatalf("unauthenticated recipient error = %v, want ErrPeerUnauthenticated", err)
	}
	if stats := a.Stats(); stats.DistributedGrants != 0 {
		t.Fatalf("distributed grants after rejected calls = %d, want 0", stats.DistributedGrants)
	}
}

func TestDistributeOncePerRound(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB, mkaPeerC)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB, mkaPeerC)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerC.PeerID, mkaPeerB.PeerID})
	if len(grants) != 2 {
		t.Fatalf("grant count = %d, want 2", len(grants))
	}
	if grants[0].Recipients[0] != mkaPeerB.PeerID || grants[0].Recipients[1] != mkaPeerC.PeerID {
		t.Fatalf("grant recipients = %v, want sorted peer-b and peer-c", grants[0].Recipients)
	}
	for _, grant := range grants {
		if grant.KeyNumber != 1 || grant.SAKID == "" || grant.DistributorID != mkaPeerA.PeerID {
			t.Fatalf("grant = %+v, want round 1 key from peer-a", grant)
		}
	}
	if _, err := a.DistributeSAK(mkaPeerA.PeerID, []string{mkaPeerB.PeerID}); !errors.Is(err, impl.ErrSAKAlreadyDistributed) {
		t.Fatalf("second distribution in round error = %v, want ErrSAKAlreadyDistributed", err)
	}
	second := mustMkaElect(t, a)
	if second.Round != 2 {
		t.Fatalf("second round = %d, want 2", second.Round)
	}
	next := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if next[0].KeyNumber != 2 || next[0].SAKID == grants[0].SAKID {
		t.Fatalf("second round grant = %+v, want key number 2 with a fresh key id", next[0])
	}
}

func TestReceiveSAKInstallsChannel(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK failed: %v", err)
	}
	state, ok := a.PeerStatus(mkaPeerB.PeerID)
	if !ok || state.InstalledKey != 1 || !state.ChannelReady || state.KeyServer {
		t.Fatalf("recipient state = %+v/%v, want key 1 and ready channel", state, ok)
	}
	stats := a.Stats()
	if stats.DistributedGrants != 1 || stats.ActiveChannels != 1 {
		t.Fatalf("stats = %+v, want one grant and one channel", stats)
	}
}

func TestReceiveSAKIsIdempotentAndRejectsConflict(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB, mkaPeerC)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB, mkaPeerC)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("first ReceiveSAK failed: %v", err)
	}
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("repeated ReceiveSAK failed: %v", err)
	}
	forged := grants[0]
	forged.SAKID = "sak-forged"
	if err := a.ReceiveSAK(mkaPeerB.PeerID, forged); !errors.Is(err, impl.ErrSAKConflict) {
		t.Fatalf("conflicting key id error = %v, want ErrSAKConflict", err)
	}
	if err := a.ReceiveSAK(mkaPeerC.PeerID, grants[0]); !errors.Is(err, impl.ErrNotRecipient) {
		t.Fatalf("non-recipient error = %v, want ErrNotRecipient", err)
	}
	if stats := a.Stats(); stats.ActiveChannels != 1 {
		t.Fatalf("active channels = %d, want 1", stats.ActiveChannels)
	}
}

func TestLeaveKeyServerTearsDownChannels(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK failed: %v", err)
	}
	if err := a.Leave(mkaPeerA.PeerID); err != nil {
		t.Fatalf("Leave(key server) failed: %v", err)
	}
	if _, ok := a.KeyServer(); ok {
		t.Fatal("key server still elected after the key server left")
	}
	state, ok := a.PeerStatus(mkaPeerB.PeerID)
	if !ok || state.ChannelReady || state.InstalledKey != 0 {
		t.Fatalf("recipient state after key server left = %+v/%v, want reset channel", state, ok)
	}
	if stats := a.Stats(); stats.ActiveChannels != 0 {
		t.Fatalf("active channels after key server left = %d, want 0", stats.ActiveChannels)
	}
	if _, err := a.DistributeSAK(mkaPeerB.PeerID, []string{mkaPeerB.PeerID}); !errors.Is(err, impl.ErrNoElection) {
		t.Fatalf("distribution after key server left error = %v, want ErrNoElection", err)
	}
	result := mustMkaElect(t, a)
	if result.KeyServerID != mkaPeerB.PeerID || result.Round != 2 {
		t.Fatalf("re-election = %+v, want peer-b in round 2", result)
	}
}

func TestConcurrentReceiveSAKInstallsOnce(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.ReceiveSAK(mkaPeerB.PeerID, grants[0])
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ReceiveSAK error = %v, want nil", err)
		}
	}
	state, ok := a.PeerStatus(mkaPeerB.PeerID)
	if !ok || state.InstalledKey != 1 || !state.ChannelReady {
		t.Fatalf("recipient state = %+v/%v, want key 1 and ready channel", state, ok)
	}
	if stats := a.Stats(); stats.ActiveChannels != 1 || stats.DistributedGrants != 1 {
		t.Fatalf("stats = %+v, want one grant and one channel", stats)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerA.PeerID, mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerA.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK(peer-a) failed: %v", err)
	}
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK(peer-b) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMka(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	server, ok := restored.KeyServer()
	if !ok || server != mkaPeerA.PeerID {
		t.Fatalf("restored key server = %q/%v, want peer-a", server, ok)
	}
	state, ok := restored.PeerStatus(mkaPeerB.PeerID)
	if !ok || state.InstalledKey != 1 || !state.ChannelReady {
		t.Fatalf("restored recipient = %+v/%v, want key 1 and ready channel", state, ok)
	}
	result, err := restored.Elect()
	if err != nil || result.Round != 2 {
		t.Fatalf("election after restore = %+v/%v, want round 2", result, err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newMka(4)
	mustMkaJoin(t, a, mkaPeerA, mkaPeerB)
	mustMkaAuth(t, a, mkaPeerA, mkaPeerB)
	mustMkaElect(t, a)
	grants := mustMkaDistribute(t, a, mkaPeerA.PeerID, []string{mkaPeerB.PeerID})
	if err := a.ReceiveSAK(mkaPeerB.PeerID, grants[0]); err != nil {
		t.Fatalf("ReceiveSAK failed: %v", err)
	}
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	state, ok := a.PeerStatus(mkaPeerB.PeerID)
	if !ok || !state.ChannelReady || state.InstalledKey != 1 {
		t.Fatalf("recipient after bad restore = %+v/%v, want key 1 and ready channel", state, ok)
	}
}
