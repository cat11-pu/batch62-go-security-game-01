package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-03"
)

const mqttMethod = "SCRAM-SHA-256"

func newMqttArbiter(maxSessions, maxReauths int) *impl.MqttReauthArbiter {
	return impl.NewMqttReauthArbiter(impl.MqttConfig{MaxSessions: maxSessions, MaxReauths: maxReauths})
}

func mustMqttChallenge(t *testing.T, a *impl.MqttReauthArbiter, clientID, method string) impl.AuthChallenge {
	t.Helper()
	challenge, err := a.BeginConnect(clientID, method)
	if err != nil {
		t.Fatalf("BeginConnect(%q, %q) failed: %v", clientID, method, err)
	}
	return challenge
}

func mustMqttReady(t *testing.T, a *impl.MqttReauthArbiter, clientID, method string) impl.SessionInfo {
	t.Helper()
	challenge := mustMqttChallenge(t, a, clientID, method)
	info, err := a.ContinueAuth(clientID, method, challenge.ReasonCode, challenge.Payload)
	if err != nil {
		t.Fatalf("ContinueAuth(%q) failed: %v", clientID, err)
	}
	return info
}

func TestBeginConnectValidatesAndRejectsDuplicates(t *testing.T) {
	a := newMqttArbiter(4, 2)
	if _, err := a.BeginConnect("", mqttMethod); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.BeginConnect("client-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank method error = %v, want ErrInvalidRequest", err)
	}
	challenge := mustMqttChallenge(t, a, "client-1", mqttMethod)
	if challenge.Method != mqttMethod || challenge.ReasonCode == "" || len(challenge.Payload) == 0 {
		t.Fatalf("challenge = %+v, want method, reason code and payload", challenge)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateAuthenticating || info.Pending != true {
		t.Fatalf("Lookup = %+v/%v, want a pending authentication", info, ok)
	}
	if _, err := a.BeginConnect("client-1", mqttMethod); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate connect error = %v, want ErrSessionExists", err)
	}
}

func TestContinueAuthCompletesSession(t *testing.T) {
	a := newMqttArbiter(4, 2)
	info := mustMqttReady(t, a, "client-1", mqttMethod)
	if info.State != impl.StateReady || info.Method != mqttMethod || info.Reauths != 0 || info.Pending {
		t.Fatalf("ready session = %+v, want ready session with fixed method", info)
	}
	stats := a.Stats()
	if stats.Sessions != 1 || stats.Ready != 1 || stats.Disconnected != 0 {
		t.Fatalf("stats = %+v, want one ready session", stats)
	}
}

func TestContinueAuthWrongReasonDisconnects(t *testing.T) {
	a := newMqttArbiter(4, 2)
	challenge := mustMqttChallenge(t, a, "client-1", mqttMethod)
	if _, err := a.ContinueAuth("client-1", mqttMethod, "wrong-reason", challenge.Payload); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("wrong reason error = %v, want ErrAuthMismatch", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected {
		t.Fatalf("Lookup = %+v/%v, want disconnected session", info, ok)
	}
	if err := a.Publish("client-1", "topic", []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("publish after failed auth error = %v, want ErrSessionClosed", err)
	}
	if stats := a.Stats(); stats.Disconnected != 1 || stats.Ready != 0 {
		t.Fatalf("stats = %+v, want one disconnected session", stats)
	}
}

func TestContinueAuthWrongPayloadDisconnects(t *testing.T) {
	a := newMqttArbiter(4, 2)
	challenge := mustMqttChallenge(t, a, "client-1", mqttMethod)
	if _, err := a.ContinueAuth("client-1", mqttMethod, challenge.ReasonCode, []byte("wrong-payload")); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("wrong payload error = %v, want ErrAuthMismatch", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected {
		t.Fatalf("Lookup = %+v/%v, want disconnected session", info, ok)
	}
}

func TestPublishRequiresReadySession(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttChallenge(t, a, "client-1", mqttMethod)
	if err := a.Publish("client-1", "topic", []byte("payload")); !errors.Is(err, impl.ErrSessionNotReady) {
		t.Fatalf("publish while authenticating error = %v, want ErrSessionNotReady", err)
	}
	if stats := a.Stats(); stats.Publishes != 0 {
		t.Fatalf("stats = %+v, want no publishes", stats)
	}
	challenge := mustMqttChallenge(t, a, "client-2", mqttMethod)
	if _, err := a.ContinueAuth("client-2", mqttMethod, challenge.ReasonCode, challenge.Payload); err != nil {
		t.Fatalf("ContinueAuth failed: %v", err)
	}
	if err := a.Publish("client-2", "topic", []byte("payload")); err != nil {
		t.Fatalf("publish on ready session failed: %v", err)
	}
	info, ok := a.Lookup("client-2")
	if !ok || info.Publishes != 1 {
		t.Fatalf("Lookup = %+v/%v, want one publish", info, ok)
	}
}

func TestPublishAfterDisconnectFails(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	if err := a.Disconnect("client-1", "client requested"); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	if err := a.Publish("client-1", "topic", []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("publish after disconnect error = %v, want ErrSessionClosed", err)
	}
}

func TestBeginReauthRequiresReadySession(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttChallenge(t, a, "client-1", mqttMethod)
	if _, err := a.BeginReauth("client-1", mqttMethod, "reauth"); !errors.Is(err, impl.ErrSessionNotReady) {
		t.Fatalf("reauth while authenticating error = %v, want ErrSessionNotReady", err)
	}
	mustMqttReady(t, a, "client-2", mqttMethod)
	challenge, err := a.BeginReauth("client-2", mqttMethod, "reauth")
	if err != nil || challenge.Method != mqttMethod {
		t.Fatalf("BeginReauth = %+v/%v, want a challenge", challenge, err)
	}
	info, ok := a.Lookup("client-2")
	if !ok || info.State != impl.StateReauthenticating || !info.Pending {
		t.Fatalf("Lookup = %+v/%v, want a pending reauthentication", info, ok)
	}
	if _, err := a.BeginReauth("client-2", mqttMethod, "reauth"); !errors.Is(err, impl.ErrReauthInFlight) {
		t.Fatalf("second reauth error = %v, want ErrReauthInFlight", err)
	}
}

func TestBeginReauthWrongMethodDisconnects(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	if _, err := a.BeginReauth("client-1", "PLAIN", "reauth"); !errors.Is(err, impl.ErrMethodMismatch) {
		t.Fatalf("method change error = %v, want ErrMethodMismatch", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected {
		t.Fatalf("Lookup = %+v/%v, want disconnected session", info, ok)
	}
}

func TestReauthSuccessKeepsMethodAndCounts(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	challenge, err := a.BeginReauth("client-1", mqttMethod, "reauth")
	if err != nil {
		t.Fatalf("BeginReauth failed: %v", err)
	}
	info, err := a.ContinueReauth("client-1", mqttMethod, challenge.ReasonCode, challenge.Payload)
	if err != nil {
		t.Fatalf("ContinueReauth failed: %v", err)
	}
	if info.State != impl.StateReady || info.Reauths != 1 || info.Method != mqttMethod || info.Pending {
		t.Fatalf("session after reauth = %+v, want ready session with one reauth", info)
	}
	if err := a.Publish("client-1", "topic", []byte("payload")); err != nil {
		t.Fatalf("publish after successful reauth failed: %v", err)
	}
	stats := a.Stats()
	if stats.ReauthSuccess != 1 || stats.ReauthFailure != 0 {
		t.Fatalf("stats = %+v, want one successful reauth", stats)
	}
}

func TestReauthFailureDisconnectsAndRevokes(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	challenge, err := a.BeginReauth("client-1", mqttMethod, "reauth")
	if err != nil {
		t.Fatalf("BeginReauth failed: %v", err)
	}
	if _, err := a.ContinueReauth("client-1", mqttMethod, challenge.ReasonCode, []byte("wrong")); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("failed reauth error = %v, want ErrAuthMismatch", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected {
		t.Fatalf("Lookup = %+v/%v, want disconnected session", info, ok)
	}
	if err := a.Publish("client-1", "topic", []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("publish after failed reauth error = %v, want ErrSessionClosed", err)
	}
	if stats := a.Stats(); stats.ReauthFailure != 1 || stats.Ready != 0 {
		t.Fatalf("stats = %+v, want one failed reauth", stats)
	}
}

func TestReauthBudgetDisconnects(t *testing.T) {
	a := newMqttArbiter(4, 1)
	if a.Config().MaxReauths != 1 {
		t.Fatalf("Config = %+v, want reauth budget 1", a.Config())
	}
	mustMqttReady(t, a, "client-1", mqttMethod)
	challenge, err := a.BeginReauth("client-1", mqttMethod, "reauth")
	if err != nil {
		t.Fatalf("BeginReauth failed: %v", err)
	}
	if _, err := a.ContinueReauth("client-1", mqttMethod, challenge.ReasonCode, challenge.Payload); err != nil {
		t.Fatalf("ContinueReauth failed: %v", err)
	}
	if _, err := a.BeginReauth("client-1", mqttMethod, "reauth"); !errors.Is(err, impl.ErrReauthBudget) {
		t.Fatalf("over budget reauth error = %v, want ErrReauthBudget", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected {
		t.Fatalf("Lookup = %+v/%v, want disconnected session", info, ok)
	}
}

func TestDuplicateDisconnectIsIdempotent(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	if err := a.Disconnect("client-1", "first"); err != nil {
		t.Fatalf("first Disconnect failed: %v", err)
	}
	if err := a.Disconnect("client-1", "second"); err != nil {
		t.Fatalf("second Disconnect failed: %v", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateDisconnected || info.Reason != "first" {
		t.Fatalf("Lookup = %+v/%v, want first disconnect reason", info, ok)
	}
	if err := a.Disconnect("missing", "x"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("disconnect unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestConcurrentBeginReauthOnlyOneInFlight(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	const workers = 16
	type outcome struct {
		challenge impl.AuthChallenge
		err       error
	}
	var wg sync.WaitGroup
	results := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			challenge, err := a.BeginReauth("client-1", mqttMethod, "reauth")
			results <- outcome{challenge: challenge, err: err}
		}()
	}
	wg.Wait()
	close(results)
	succeeded := 0
	var challenge impl.AuthChallenge
	for result := range results {
		switch {
		case result.err == nil:
			succeeded++
			challenge = result.challenge
		case errors.Is(result.err, impl.ErrReauthInFlight):
		default:
			t.Fatalf("unexpected reauth error = %v", result.err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("successful reauth starts = %d, want 1", succeeded)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateReauthenticating {
		t.Fatalf("Lookup = %+v/%v, want reauthenticating session", info, ok)
	}
	if _, err := a.ContinueReauth("client-1", mqttMethod, challenge.ReasonCode, challenge.Payload); err != nil {
		t.Fatalf("ContinueReauth failed: %v", err)
	}
}

func TestSnapshotRestorePreservesSessions(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	pending := mustMqttChallenge(t, a, "client-2", "PLAIN")
	challenge, err := a.BeginReauth("client-1", mqttMethod, "reauth")
	if err != nil {
		t.Fatalf("BeginReauth failed: %v", err)
	}
	if _, err := a.ContinueReauth("client-1", mqttMethod, challenge.ReasonCode, challenge.Payload); err != nil {
		t.Fatalf("ContinueReauth failed: %v", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMqttArbiter(4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	ready, ok := restored.Lookup("client-1")
	if !ok || ready.State != impl.StateReady || ready.Reauths != 1 || ready.Method != mqttMethod {
		t.Fatalf("restored ready session = %+v/%v, want one reauth and fixed method", ready, ok)
	}
	waiting, ok := restored.Lookup("client-2")
	if !ok || waiting.State != impl.StateAuthenticating || !waiting.Pending {
		t.Fatalf("restored pending session = %+v/%v, want pending authentication", waiting, ok)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if _, err := restored.ContinueAuth("client-2", "PLAIN", pending.ReasonCode, pending.Payload); err != nil {
		t.Fatalf("ContinueAuth after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	a := newMqttArbiter(4, 2)
	mustMqttReady(t, a, "client-1", mqttMethod)
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := a.Lookup("client-1")
	if !ok || info.State != impl.StateReady || info.Method != mqttMethod {
		t.Fatalf("session after bad restore = %+v/%v, want unchanged", info, ok)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}
