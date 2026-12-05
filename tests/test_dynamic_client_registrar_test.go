package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-05"
)

var (
	registrarNow = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	registrarKey = []byte("trust-key-01")
)

func newRegistrar(maxRedirects int) *impl.DynamicClientRegistrar {
	r := impl.NewDynamicClientRegistrar(impl.RegistrarConfig{MaxRedirectURIs: maxRedirects})
	r.SetNow(registrarNow)
	return r
}

func baseStatement() impl.SoftwareStatement {
	return impl.SoftwareStatement{
		SoftwareID:   "software-1",
		RedirectURIs: []string{"https://app.example.com/callback"},
		KeyID:        "trust-1",
		IssuedAt:     registrarNow.Add(-time.Hour),
		ExpiresAt:    registrarNow.Add(time.Hour),
	}
}

func signStatement(statement impl.SoftwareStatement, key []byte) []byte {
	payload := strings.Join([]string{
		statement.SoftwareID,
		strings.Join(statement.RedirectURIs, "\n"),
		statement.KeyID,
		strconv.FormatInt(statement.IssuedAt.Unix(), 10),
		strconv.FormatInt(statement.ExpiresAt.Unix(), 10),
	}, "\n")
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func signedStatement() impl.SoftwareStatement {
	statement := baseStatement()
	statement.Signature = signStatement(statement, registrarKey)
	return statement
}

func statementFor(softwareID string) impl.SoftwareStatement {
	statement := baseStatement()
	statement.SoftwareID = softwareID
	statement.Signature = signStatement(statement, registrarKey)
	return statement
}

func mustRegistrarKey(t *testing.T, r *impl.DynamicClientRegistrar) {
	t.Helper()
	if err := r.SetTrustKey("trust-1", registrarKey); err != nil {
		t.Fatalf("SetTrustKey failed: %v", err)
	}
}

func mustClient(t *testing.T, r *impl.DynamicClientRegistrar, statement impl.SoftwareStatement) impl.ClientMetadata {
	t.Helper()
	client, err := r.Register(statement)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", statement.SoftwareID, err)
	}
	return client
}

func TestSetTrustKeyValidates(t *testing.T) {
	r := newRegistrar(4)
	if err := r.SetTrustKey("", registrarKey); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key id error = %v, want ErrInvalidRequest", err)
	}
	if err := r.SetTrustKey("trust-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty key error = %v, want ErrInvalidRequest", err)
	}
	mustRegistrarKey(t, r)
	statement := signedStatement()
	if err := r.VerifyStatement(statement); err != nil {
		t.Fatalf("VerifyStatement failed: %v", err)
	}
	statement.Signature = nil
	if err := r.VerifyStatement(statement); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("unsigned statement error = %v, want ErrBadSignature", err)
	}
}

func TestRegisterRequiresTrustKey(t *testing.T) {
	r := newRegistrar(4)
	statement := signedStatement()
	if _, err := r.Register(statement); !errors.Is(err, impl.ErrNoTrustKey) {
		t.Fatalf("no trust key error = %v, want ErrNoTrustKey", err)
	}
	if err := r.SetTrustKey("other", registrarKey); err != nil {
		t.Fatalf("SetTrustKey failed: %v", err)
	}
	if _, err := r.Register(statement); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown key error = %v, want ErrUnknownKey", err)
	}
	if stats := r.Stats(); stats.Clients != 0 {
		t.Fatalf("clients = %d, want 0", stats.Clients)
	}
}

func TestRegisterRejectsBadSignature(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	statement := signedStatement()
	statement.Signature[0] ^= 0xff
	if _, err := r.Register(statement); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("tampered signature error = %v, want ErrBadSignature", err)
	}
	if stats := r.Stats(); stats.Clients != 0 {
		t.Fatalf("clients after bad signature = %d, want 0", stats.Clients)
	}
}

func TestRegisterRejectsInvalidTimes(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	future := signedStatement()
	future.IssuedAt = registrarNow.Add(time.Hour)
	future.ExpiresAt = registrarNow.Add(2 * time.Hour)
	future.Signature = signStatement(future, registrarKey)
	if _, err := r.Register(future); !errors.Is(err, impl.ErrStatementNotYetValid) {
		t.Fatalf("future statement error = %v, want ErrStatementNotYetValid", err)
	}
	expired := signedStatement()
	expired.IssuedAt = registrarNow.Add(-2 * time.Hour)
	expired.ExpiresAt = registrarNow.Add(-time.Hour)
	expired.Signature = signStatement(expired, registrarKey)
	if _, err := r.Register(expired); !errors.Is(err, impl.ErrStatementExpired) {
		t.Fatalf("expired statement error = %v, want ErrStatementExpired", err)
	}
}

func TestRegisterValidatesSoftwareAndRedirects(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	cases := []struct {
		name   string
		want   error
		mutate func(*impl.SoftwareStatement)
	}{
		{
			name: "blank software id",
			want: impl.ErrInvalidRequest,
			mutate: func(s *impl.SoftwareStatement) {
				s.SoftwareID = " "
			},
		},
		{
			name: "no redirect",
			want: impl.ErrInvalidRedirect,
			mutate: func(s *impl.SoftwareStatement) {
				s.RedirectURIs = nil
			},
		},
		{
			name: "unparsable",
			want: impl.ErrInvalidRedirect,
			mutate: func(s *impl.SoftwareStatement) {
				s.RedirectURIs = []string{"://bad"}
			},
		},
		{
			name: "http scheme",
			want: impl.ErrInvalidRedirect,
			mutate: func(s *impl.SoftwareStatement) {
				s.RedirectURIs = []string{"http://app.example.com/cb"}
			},
		},
		{
			name: "no host",
			want: impl.ErrInvalidRedirect,
			mutate: func(s *impl.SoftwareStatement) {
				s.RedirectURIs = []string{"https:///cb"}
			},
		},
		{
			name: "fragment",
			want: impl.ErrInvalidRedirect,
			mutate: func(s *impl.SoftwareStatement) {
				s.RedirectURIs = []string{"https://app.example.com/cb#frag"}
			},
		},
	}
	for _, tc := range cases {
		statement := signedStatement()
		tc.mutate(&statement)
		statement.Signature = signStatement(statement, registrarKey)
		if _, err := r.Register(statement); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}
	if stats := r.Stats(); stats.Clients != 0 {
		t.Fatalf("clients after invalid redirects = %d, want 0", stats.Clients)
	}
}

func TestRegisterEnforcesRedirectBudget(t *testing.T) {
	r := newRegistrar(2)
	mustRegistrarKey(t, r)
	statement := signedStatement()
	statement.RedirectURIs = []string{
		"https://a.example.com/cb",
		"https://b.example.com/cb",
		"https://c.example.com/cb",
	}
	statement.Signature = signStatement(statement, registrarKey)
	if _, err := r.Register(statement); !errors.Is(err, impl.ErrRedirectBudget) {
		t.Fatalf("over budget error = %v, want ErrRedirectBudget", err)
	}
	if stats := r.Stats(); stats.Clients != 0 {
		t.Fatalf("clients after over budget = %d, want 0", stats.Clients)
	}
}

func TestRegisterCreatesClient(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	statement := signedStatement()
	client := mustClient(t, r, statement)
	if client.ClientID == "" || client.SoftwareID != "software-1" || client.Status != "registered" || client.Revision != 1 {
		t.Fatalf("client = %+v, want a registered software-1 record", client)
	}
	if client.KeyID != "trust-1" || len(client.RedirectURIs) != 1 || client.RedirectURIs[0] != "https://app.example.com/callback" {
		t.Fatalf("client = %+v, want the statement metadata", client)
	}
	looked, ok := r.Lookup(client.ClientID)
	if !ok || looked.ClientID != client.ClientID || looked.Status != "registered" {
		t.Fatalf("Lookup = %+v/%v, want %+v", looked, ok, client)
	}
	bySoftware, ok := r.LookupBySoftware("software-1")
	if !ok || bySoftware.ClientID != client.ClientID {
		t.Fatalf("LookupBySoftware = %+v/%v, want %q", bySoftware, ok, client.ClientID)
	}
	if stats := r.Stats(); stats.Clients != 1 || stats.Registered != 1 {
		t.Fatalf("stats = %+v, want one registered client", stats)
	}
}

func TestRegisterIsIdempotentBySoftware(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	statement := signedStatement()
	first := mustClient(t, r, statement)
	second := mustClient(t, r, statement)
	if second.ClientID != first.ClientID || second.Revision != first.Revision {
		t.Fatalf("second registration = %+v, want %+v", second, first)
	}
	if stats := r.Stats(); stats.Clients != 1 || stats.Registered != 1 {
		t.Fatalf("stats = %+v, want one client", stats)
	}
}

func TestRegisterSameSoftwareKeepsOriginalMetadata(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	first := mustClient(t, r, signedStatement())
	changed := signedStatement()
	changed.RedirectURIs = []string{"https://other.example.com/cb"}
	changed.Signature = signStatement(changed, registrarKey)
	second := mustClient(t, r, changed)
	if second.ClientID != first.ClientID {
		t.Fatalf("client id = %q, want %q", second.ClientID, first.ClientID)
	}
	if len(second.RedirectURIs) != 1 || second.RedirectURIs[0] != "https://app.example.com/callback" || second.Revision != first.Revision {
		t.Fatalf("second registration = %+v, want the original metadata", second)
	}
	if stats := r.Stats(); stats.Clients != 1 {
		t.Fatalf("clients = %d, want 1", stats.Clients)
	}
}

func TestRestrictAndDisable(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	client := mustClient(t, r, signedStatement())
	restricted, err := r.Restrict(client.ClientID)
	if err != nil {
		t.Fatalf("Restrict failed: %v", err)
	}
	if restricted.Status != "restricted" || restricted.Revision != 2 {
		t.Fatalf("restricted = %+v, want restricted at revision 2", restricted)
	}
	again, err := r.Restrict(client.ClientID)
	if err != nil || again.Status != "restricted" || again.Revision != 2 {
		t.Fatalf("second Restrict = %+v/%v, want unchanged restricted", again, err)
	}
	disabled, err := r.Disable(client.ClientID)
	if err != nil {
		t.Fatalf("Disable failed: %v", err)
	}
	if disabled.Status != "disabled" || disabled.Revision != 3 {
		t.Fatalf("disabled = %+v, want disabled at revision 3", disabled)
	}
	again, err = r.Disable(client.ClientID)
	if err != nil || again.Status != "disabled" || again.Revision != 3 {
		t.Fatalf("second Disable = %+v/%v, want unchanged disabled", again, err)
	}
	if _, err := r.Restrict(client.ClientID); !errors.Is(err, impl.ErrClientDisabled) {
		t.Fatalf("restrict disabled error = %v, want ErrClientDisabled", err)
	}
}

func TestUnknownClientOperations(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	if _, ok := r.Lookup("client-missing"); ok {
		t.Fatal("Lookup reported an unknown client")
	}
	if _, ok := r.LookupBySoftware("software-missing"); ok {
		t.Fatal("LookupBySoftware reported an unknown software id")
	}
	if _, err := r.Restrict("client-missing"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("restrict unknown error = %v, want ErrClientNotFound", err)
	}
	if _, err := r.Disable("client-missing"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("disable unknown error = %v, want ErrClientNotFound", err)
	}
}

func TestConcurrentRegisterSameSoftware(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	statement := signedStatement()

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.ClientMetadata, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client, err := r.Register(statement)
			results <- client
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Register error = %v, want nil", err)
		}
	}
	var clientID string
	for client := range results {
		if client.ClientID == "" {
			t.Fatal("concurrent registration returned an empty client id")
		}
		if clientID == "" {
			clientID = client.ClientID
		}
		if client.ClientID != clientID {
			t.Fatalf("client ids diverged: %q vs %q", client.ClientID, clientID)
		}
	}
	if stats := r.Stats(); stats.Clients != 1 || stats.Registered != 1 {
		t.Fatalf("stats = %+v, want one client", stats)
	}
}

func TestStatsReflectStatuses(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	first := mustClient(t, r, statementFor("software-1"))
	second := mustClient(t, r, statementFor("software-2"))
	mustClient(t, r, statementFor("software-3"))
	if _, err := r.Restrict(first.ClientID); err != nil {
		t.Fatalf("Restrict failed: %v", err)
	}
	if _, err := r.Disable(second.ClientID); err != nil {
		t.Fatalf("Disable failed: %v", err)
	}
	stats := r.Stats()
	if stats.Clients != 3 || stats.Registered != 1 || stats.Restricted != 1 || stats.Disabled != 1 {
		t.Fatalf("stats = %+v, want one client in each status", stats)
	}
}

func TestSnapshotRestorePreservesRegistrar(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	firstStatement := signedStatement()
	first := mustClient(t, r, firstStatement)
	if _, err := r.Restrict(first.ClientID); err != nil {
		t.Fatalf("Restrict failed: %v", err)
	}
	secondStatement := statementFor("software-2")
	second := mustClient(t, r, secondStatement)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDynamicClientRegistrar(impl.RegistrarConfig{})
	restored.SetNow(registrarNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxRedirectURIs != r.Config().MaxRedirectURIs {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	gotFirst, ok := restored.Lookup(first.ClientID)
	if !ok || gotFirst.Status != "restricted" {
		t.Fatalf("restored first client = %+v/%v, want restricted", gotFirst, ok)
	}
	gotSecond, ok := restored.Lookup(second.ClientID)
	if !ok || gotSecond.Status != "registered" {
		t.Fatalf("restored second client = %+v/%v, want registered", gotSecond, ok)
	}
	again := mustClient(t, restored, firstStatement)
	if again.ClientID != first.ClientID {
		t.Fatalf("idempotent registration after restore = %q, want %q", again.ClientID, first.ClientID)
	}
	added := mustClient(t, restored, statementFor("software-3"))
	if added.ClientID == first.ClientID || added.ClientID == second.ClientID {
		t.Fatalf("new client after restore reused id %q", added.ClientID)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRegistrar(4)
	mustRegistrarKey(t, r)
	client := mustClient(t, r, signedStatement())
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	got, ok := r.Lookup(client.ClientID)
	if !ok || got.ClientID != client.ClientID {
		t.Fatalf("client after bad restore = %+v/%v, want %q", got, ok, client.ClientID)
	}
	if _, err := r.Restrict(client.ClientID); err != nil {
		t.Fatalf("restrict after bad restore failed: %v", err)
	}
}
