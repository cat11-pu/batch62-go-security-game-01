package task

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-07"
)

func ldapConfig() impl.BindConfig {
	return impl.BindConfig{
		MinPasswordLen:       8,
		MaxPasswordLen:       64,
		MaxBindAttempts:      3,
		AllowedReferralHosts: []string{"dir2.example"},
		LocalHost:            "dir1.example",
	}
}

func newLDAPGate(t *testing.T) *impl.LdapBindGate {
	t.Helper()
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.RegisterAccount("CN=Alice, DC=Example", "correct-horse"); err != nil {
		t.Fatalf("RegisterAccount(alice) failed: %v", err)
	}
	if err := g.RegisterAccount("CN=Bob, DC=Example", "battery-staple"); err != nil {
		t.Fatalf("RegisterAccount(bob) failed: %v", err)
	}
	return g
}

func openProtected(t *testing.T, g *impl.LdapBindGate, connID string) {
	t.Helper()
	if err := g.OpenConnection(connID); err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connID, err)
	}
	if err := g.NegotiateProtection(connID); err != nil {
		t.Fatalf("NegotiateProtection(%q) failed: %v", connID, err)
	}
}

func TestNormalizeDN(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	got, err := g.NormalizeDN("CN=Alice, DC=Example")
	if err != nil || got != "cn=alice,dc=example" {
		t.Fatalf("NormalizeDN = %q/%v, want cn=alice,dc=example", got, err)
	}
	got, err = g.NormalizeDN(" cn = Alice  Smith , dc = Example ")
	if err != nil || got != "cn=alice smith,dc=example" {
		t.Fatalf("NormalizeDN spaced = %q/%v, want cn=alice smith,dc=example", got, err)
	}
	for _, dn := range []string{"", "cn=alice,", "cn=alice,dc", "=alice", "cn="} {
		if _, err := g.NormalizeDN(dn); !errors.Is(err, impl.ErrInvalidDN) {
			t.Fatalf("NormalizeDN(%q) error = %v, want ErrInvalidDN", dn, err)
		}
	}
}

func TestRegisterAccountPolicy(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.RegisterAccount("CN=Alice, DC=Example", "short"); !errors.Is(err, impl.ErrPasswordPolicy) {
		t.Fatalf("short password error = %v, want ErrPasswordPolicy", err)
	}
	long := strings.Repeat("x", 65)
	if err := g.RegisterAccount("CN=Alice, DC=Example", long); !errors.Is(err, impl.ErrPasswordPolicy) {
		t.Fatalf("long password error = %v, want ErrPasswordPolicy", err)
	}
	if err := g.RegisterAccount(" ", "correct-horse"); !errors.Is(err, impl.ErrInvalidDN) {
		t.Fatalf("blank DN error = %v, want ErrInvalidDN", err)
	}
	if err := g.RegisterAccount("CN=Alice, DC=Example", "correct-horse"); err != nil {
		t.Fatalf("register account failed: %v", err)
	}
	if err := g.RegisterAccount("cn=alice,dc=example", "other-password"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if err := g.RegisterReferral("CN=Bob, DC=Example", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank referral target error = %v, want ErrInvalidRequest", err)
	}
}

func TestConnectionLifecycle(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.OpenConnection("conn-1"); err != nil {
		t.Fatalf("OpenConnection failed: %v", err)
	}
	if err := g.OpenConnection("conn-1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate open error = %v, want ErrConnectionExists", err)
	}
	if err := g.OpenConnection(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Bind("conn-2", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("bind unknown connection error = %v, want ErrConnectionNotFound", err)
	}
	if err := g.CloseConnection("conn-2"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("close unknown connection error = %v, want ErrConnectionNotFound", err)
	}
	if err := g.CloseConnection("conn-1"); err != nil {
		t.Fatalf("close connection failed: %v", err)
	}
	if err := g.CloseConnection("conn-1"); err != nil {
		t.Fatalf("second close failed: %v", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("bind closed connection error = %v, want ErrConnectionClosed", err)
	}
	if err := g.NegotiateProtection("conn-1"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("protect closed connection error = %v, want ErrConnectionClosed", err)
	}
}

func TestTransportRequiredClosesConnection(t *testing.T) {
	g := newLDAPGate(t)
	if err := g.OpenConnection("conn-1"); err != nil {
		t.Fatalf("OpenConnection failed: %v", err)
	}
	_, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"})
	if !errors.Is(err, impl.ErrTransportRequired) {
		t.Fatalf("unprotected bind error = %v, want ErrTransportRequired", err)
	}
	if err := g.NegotiateProtection("conn-1"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("protect after failure error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("bind after failure error = %v, want ErrConnectionClosed", err)
	}
	stats := g.Stats()
	if stats.Closed != 1 || stats.Rejected != 1 || stats.Bound != 0 {
		t.Fatalf("stats = %+v, want one close and one rejection", stats)
	}
}

func TestAnonymousBindRejected(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrAnonymousBind) {
		t.Fatalf("empty DN error = %v, want ErrAnonymousBind", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "   ", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrAnonymousBind) {
		t.Fatalf("blank DN error = %v, want ErrAnonymousBind", err)
	}
	if stats := g.Stats(); stats.Bound != 0 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two rejections", stats)
	}
}

func TestBindSuccessNormalizedAndIdempotent(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	result, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"})
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if !result.Bound || result.DN != "cn=alice,dc=example" {
		t.Fatalf("bind result = %+v, want bound cn=alice,dc=example", result)
	}
	again, err := g.Bind("conn-1", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"})
	if err != nil || !again.Bound || again.DN != result.DN {
		t.Fatalf("second bind = %+v/%v, want the same bound DN", again, err)
	}
	if stats := g.Stats(); stats.Bound != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one bound connection", stats)
	}
}

func TestBindDifferentDNRejected(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"}); err != nil {
		t.Fatalf("first bind failed: %v", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("second DN bind error = %v, want ErrAlreadyBound", err)
	}
}

func TestAttemptBudget(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	for i := 0; i < 2; i++ {
		if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "wrong-password", Mechanism: "simple"}); !errors.Is(err, impl.ErrInvalidCredentials) {
			t.Fatalf("wrong password %d error = %v, want ErrInvalidCredentials", i+1, err)
		}
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "wrong-password", Mechanism: "simple"}); !errors.Is(err, impl.ErrAttemptBudget) {
		t.Fatalf("third wrong password error = %v, want ErrAttemptBudget", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("bind after budget error = %v, want ErrConnectionClosed", err)
	}
	stats := g.Stats()
	if stats.Rejected != 3 || stats.Closed != 1 || stats.Bound != 0 {
		t.Fatalf("stats = %+v, want three rejections and one close", stats)
	}
}

func TestReferralIssued(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.RegisterReferral("CN=Bob, DC=Example", "dir2.example"); err != nil {
		t.Fatalf("RegisterReferral failed: %v", err)
	}
	openProtected(t, g, "conn-1")
	result, err := g.Bind("conn-1", impl.BindRequest{DN: "cn=bob,dc=example", Password: "battery-staple", Mechanism: "simple"})
	if err != nil {
		t.Fatalf("referral bind failed: %v", err)
	}
	if result.Bound || result.ReferralHost != "dir2.example" || result.DN != "cn=bob,dc=example" {
		t.Fatalf("referral result = %+v, want unbound referral to dir2.example", result)
	}
	if stats := g.Stats(); stats.Referrals != 1 || stats.Bound != 0 {
		t.Fatalf("stats = %+v, want one referral and no bound connection", stats)
	}
}

func TestFollowReferralSuccessAndLimit(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.RegisterReferral("CN=Bob, DC=Example", "dir2.example"); err != nil {
		t.Fatalf("RegisterReferral failed: %v", err)
	}
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); err != nil {
		t.Fatalf("referral bind failed: %v", err)
	}
	result, err := g.FollowReferral("conn-1", "dir2.example")
	if err != nil {
		t.Fatalf("FollowReferral failed: %v", err)
	}
	if !result.Bound || result.DN != "cn=bob,dc=example" {
		t.Fatalf("follow result = %+v, want bound cn=bob,dc=example", result)
	}
	if _, err := g.FollowReferral("conn-1", "dir2.example"); !errors.Is(err, impl.ErrReferralLimit) {
		t.Fatalf("second follow error = %v, want ErrReferralLimit", err)
	}
	if stats := g.Stats(); stats.Bound != 1 || stats.Referrals != 1 {
		t.Fatalf("stats = %+v, want one bound and one referral", stats)
	}
}

func TestFollowReferralDisallowed(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	if err := g.RegisterReferral("CN=Bob, DC=Example", "evil.example"); err != nil {
		t.Fatalf("RegisterReferral failed: %v", err)
	}
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); err != nil {
		t.Fatalf("referral bind failed: %v", err)
	}
	if _, err := g.FollowReferral("conn-1", "evil.example"); !errors.Is(err, impl.ErrReferralNotAllowed) {
		t.Fatalf("disallowed follow error = %v, want ErrReferralNotAllowed", err)
	}
	if stats := g.Stats(); stats.Bound != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection and no bound connection", stats)
	}
}

func TestFollowReferralRequiresPending(t *testing.T) {
	g := impl.NewLdapBindGate(ldapConfig())
	openProtected(t, g, "conn-1")
	if _, err := g.FollowReferral("conn-1", "dir2.example"); !errors.Is(err, impl.ErrReferralMismatch) {
		t.Fatalf("follow without referral error = %v, want ErrReferralMismatch", err)
	}
	if err := g.RegisterReferral("CN=Bob, DC=Example", "dir2.example"); err != nil {
		t.Fatalf("RegisterReferral failed: %v", err)
	}
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); err != nil {
		t.Fatalf("referral bind failed: %v", err)
	}
	if _, err := g.FollowReferral("conn-1", "other.example"); !errors.Is(err, impl.ErrReferralMismatch) {
		t.Fatalf("wrong referral target error = %v, want ErrReferralMismatch", err)
	}
}

func TestConcurrentBindAcrossConnections(t *testing.T) {
	g := newLDAPGate(t)
	const workers = 16
	connIDs := make([]string, workers)
	for i := 0; i < workers; i++ {
		connIDs[i] = "conn-" + string(rune('a'+i))
		openProtected(t, g, connIDs[i])
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(connID string) {
			defer wg.Done()
			_, err := g.Bind(connID, impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"})
			errs <- err
		}(connIDs[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent bind error = %v, want nil", err)
		}
	}
	if stats := g.Stats(); stats.Bound != workers || stats.Rejected != 0 || stats.Closed != 0 {
		t.Fatalf("stats = %+v, want %d bound connections", stats, workers)
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"}); err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLdapBindGate(ldapConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), g.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	result, err := restored.Bind("conn-1", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"})
	if err != nil || !result.Bound {
		t.Fatalf("bind restored connection = %+v/%v, want an idempotent success", result, err)
	}
	if _, err := restored.Bind("conn-1", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("different DN on restored connection error = %v, want ErrAlreadyBound", err)
	}
	openProtected(t, restored, "conn-2")
	if _, err := restored.Bind("conn-2", impl.BindRequest{DN: "CN=Bob, DC=Example", Password: "battery-staple", Mechanism: "simple"}); err != nil {
		t.Fatalf("bind restored account failed: %v", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	g := newLDAPGate(t)
	openProtected(t, g, "conn-1")
	if _, err := g.Bind("conn-1", impl.BindRequest{DN: "CN=Alice, DC=Example", Password: "correct-horse", Mechanism: "simple"}); err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	before := g.Stats()
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	result, err := g.Bind("conn-1", impl.BindRequest{DN: "cn=alice,dc=example", Password: "correct-horse", Mechanism: "simple"})
	if err != nil || !result.Bound {
		t.Fatalf("bind after bad restore = %+v/%v, want an idempotent success", result, err)
	}
}
