package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-06"
)

func standardPACConfig() impl.PacConfig {
	return impl.PacConfig{MaxBuffers: 4, MaxBufferBytes: 16, MaxTotalBytes: 64}
}

func newPACVerifier(t *testing.T, cfg impl.PacConfig) *impl.PacBufferVerifier {
	t.Helper()
	v := impl.NewPacBufferVerifier(cfg)
	if err := v.SetKeys([]byte("kdc-key-material"), []byte("service-key-material")); err != nil {
		t.Fatalf("SetKeys failed: %v", err)
	}
	return v
}

func standardPACTicket() impl.PacTicket {
	return impl.PacTicket{
		Subject: "alice",
		Service: "fileservice",
		Buffers: []impl.PacBuffer{
			{Kind: impl.PacLogonInfo, Index: 0, Payload: []byte("logon")},
			{Kind: impl.PacUPN, Index: 1, Payload: []byte("alice@EXAMPLE")},
			{Kind: impl.PacGroup, Index: 3, Payload: []byte("ops")},
			{Kind: impl.PacGroup, Index: 2, Payload: []byte("dev")},
		},
	}
}

func mustPACSignature(t *testing.T, v *impl.PacBufferVerifier, ticket impl.PacTicket) impl.PacSignatures {
	t.Helper()
	sig, err := v.SignPAC(ticket)
	if err != nil {
		t.Fatalf("SignPAC failed: %v", err)
	}
	return sig
}

func TestConfigAndKeys(t *testing.T) {
	cfg := standardPACConfig()
	v := impl.NewPacBufferVerifier(cfg)
	if got := v.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if err := v.SetKeys(nil, []byte("service-key")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("SetKeys with nil KDC key error = %v, want ErrInvalidRequest", err)
	}
	unsigned := impl.NewPacBufferVerifier(cfg)
	if _, err := unsigned.SignPAC(standardPACTicket()); !errors.Is(err, impl.ErrKeysNotSet) {
		t.Fatalf("SignPAC without keys error = %v, want ErrKeysNotSet", err)
	}
	if err := v.SetKeys([]byte("kdc-key"), []byte("service-key")); err != nil {
		t.Fatalf("SetKeys failed: %v", err)
	}
}

func TestSignAndVerifyValidTicket(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	identity, err := v.Verify(ticket, sig)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if identity.Subject != "alice" || identity.Service != "fileservice" {
		t.Fatalf("identity = %+v, want alice on fileservice", identity)
	}
	if identity.UPN != "alice@EXAMPLE" {
		t.Fatalf("UPN = %q, want alice@EXAMPLE", identity.UPN)
	}
	if len(identity.Groups) != 2 || identity.Groups[0] != "dev" || identity.Groups[1] != "ops" {
		t.Fatalf("groups = %v, want [dev ops] in buffer index order", identity.Groups)
	}
	if stats := v.Stats(); stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted and no rejections", stats)
	}
}

func TestVerifyRequiresBothSignatures(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	if _, err := v.Verify(ticket, impl.PacSignatures{KDC: sig.KDC}); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("KDC-only error = %v, want ErrSignature", err)
	}
	if _, err := v.Verify(ticket, impl.PacSignatures{Service: sig.Service}); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("service-only error = %v, want ErrSignature", err)
	}
	tampered := impl.PacSignatures{KDC: sig.KDC, Service: append([]byte(nil), sig.Service...)}
	tampered.Service[0] ^= 0xff
	if _, err := v.Verify(ticket, tampered); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("tampered service signature error = %v, want ErrSignature", err)
	}
	if stats := v.Stats(); stats.RejectedSignature != 3 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want three signature rejections", stats)
	}
}

func TestVerifyRejectsInvalidTicket(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	badSubject := standardPACTicket()
	badSubject.Subject = "   "
	if _, err := v.Verify(badSubject, impl.PacSignatures{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	badService := standardPACTicket()
	badService.Service = ""
	if _, err := v.Verify(badService, impl.PacSignatures{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	badIndex := standardPACTicket()
	badIndex.Buffers[0].Index = -1
	if _, err := v.Verify(badIndex, impl.PacSignatures{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative index error = %v, want ErrInvalidRequest", err)
	}
	badKind := standardPACTicket()
	badKind.Buffers[2].Kind = " "
	if _, err := v.Verify(badKind, impl.PacSignatures{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank kind error = %v, want ErrInvalidRequest", err)
	}
}

func TestBufferCountBudget(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	buffers := []impl.PacBuffer{
		{Kind: impl.PacLogonInfo, Index: 0, Payload: []byte("logon")},
		{Kind: impl.PacGroup, Index: 1, Payload: []byte("one")},
		{Kind: impl.PacGroup, Index: 2, Payload: []byte("two")},
		{Kind: impl.PacGroup, Index: 3, Payload: []byte("three")},
		{Kind: impl.PacGroup, Index: 4, Payload: []byte("four")},
	}
	if err := v.ValidateBuffers(buffers); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("ValidateBuffers error = %v, want ErrBufferBudget", err)
	}
	ticket := impl.PacTicket{Subject: "alice", Service: "fileservice", Buffers: buffers}
	if _, err := v.Verify(ticket, impl.PacSignatures{}); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("Verify over-count error = %v, want ErrBufferBudget", err)
	}
}

func TestBufferByteBudgets(t *testing.T) {
	cfg := impl.PacConfig{MaxBuffers: 8, MaxBufferBytes: 16, MaxTotalBytes: 40}
	v := newPACVerifier(t, cfg)
	overSingle := []impl.PacBuffer{
		{Kind: impl.PacLogonInfo, Index: 0, Payload: make([]byte, 17)},
	}
	if err := v.ValidateBuffers(overSingle); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("over-single error = %v, want ErrBufferBudget", err)
	}
	overTotal := []impl.PacBuffer{
		{Kind: impl.PacLogonInfo, Index: 0, Payload: make([]byte, 16)},
		{Kind: impl.PacUPN, Index: 1, Payload: make([]byte, 16)},
		{Kind: impl.PacGroup, Index: 2, Payload: make([]byte, 16)},
	}
	if err := v.ValidateBuffers(overTotal); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("over-total error = %v, want ErrBufferBudget", err)
	}
}

func TestDuplicateIndexRejected(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	ticket.Buffers[2].Index = 2
	if err := v.ValidateBuffers(ticket.Buffers); !errors.Is(err, impl.ErrDuplicateBuffer) {
		t.Fatalf("duplicate index error = %v, want ErrDuplicateBuffer", err)
	}
}

func TestDuplicateLogonOrUPNRejected(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	doubleLogon := []impl.PacBuffer{
		{Kind: impl.PacLogonInfo, Index: 0, Payload: []byte("a")},
		{Kind: impl.PacLogonInfo, Index: 1, Payload: []byte("b")},
	}
	if err := v.ValidateBuffers(doubleLogon); !errors.Is(err, impl.ErrDuplicateBuffer) {
		t.Fatalf("duplicate logon error = %v, want ErrDuplicateBuffer", err)
	}
	doubleUPN := []impl.PacBuffer{
		{Kind: impl.PacUPN, Index: 0, Payload: []byte("a@EXAMPLE")},
		{Kind: impl.PacUPN, Index: 1, Payload: []byte("b@EXAMPLE")},
	}
	if err := v.ValidateBuffers(doubleUPN); !errors.Is(err, impl.ErrDuplicateBuffer) {
		t.Fatalf("duplicate UPN error = %v, want ErrDuplicateBuffer", err)
	}
}

func TestMissingLogonInfoRejected(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := impl.PacTicket{
		Subject: "alice",
		Service: "fileservice",
		Buffers: []impl.PacBuffer{
			{Kind: impl.PacUPN, Index: 0, Payload: []byte("alice@EXAMPLE")},
			{Kind: impl.PacGroup, Index: 1, Payload: []byte("dev")},
		},
	}
	sig := mustPACSignature(t, v, ticket)
	if _, err := v.Verify(ticket, sig); !errors.Is(err, impl.ErrMissingLogonInfo) {
		t.Fatalf("Verify error = %v, want ErrMissingLogonInfo", err)
	}
	if _, err := v.MapIdentity(ticket); !errors.Is(err, impl.ErrMissingLogonInfo) {
		t.Fatalf("MapIdentity error = %v, want ErrMissingLogonInfo", err)
	}
	if stats := v.Stats(); stats.RejectedMapping != 1 {
		t.Fatalf("stats = %+v, want one mapping rejection", stats)
	}
}

func TestUPNDefaultsAndMatching(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	withUPN := standardPACTicket()
	identity, err := v.MapIdentity(withUPN)
	if err != nil {
		t.Fatalf("MapIdentity with UPN failed: %v", err)
	}
	if identity.UPN != "alice@EXAMPLE" {
		t.Fatalf("UPN = %q, want alice@EXAMPLE", identity.UPN)
	}
	withoutUPN := impl.PacTicket{
		Subject: "alice",
		Service: "fileservice",
		Buffers: []impl.PacBuffer{
			{Kind: impl.PacLogonInfo, Index: 0, Payload: []byte("logon")},
			{Kind: impl.PacGroup, Index: 1, Payload: []byte("dev")},
		},
	}
	identity, err = v.MapIdentity(withoutUPN)
	if err != nil {
		t.Fatalf("MapIdentity without UPN failed: %v", err)
	}
	if identity.UPN != "alice" {
		t.Fatalf("default UPN = %q, want alice", identity.UPN)
	}
}

func TestBufferOrderIndependence(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	shuffled := ticket
	shuffled.Buffers = []impl.PacBuffer{ticket.Buffers[3], ticket.Buffers[1], ticket.Buffers[0], ticket.Buffers[2]}
	identity, err := v.Verify(shuffled, sig)
	if err != nil {
		t.Fatalf("Verify shuffled buffers failed: %v", err)
	}
	if len(identity.Groups) != 2 || identity.Groups[0] != "dev" || identity.Groups[1] != "ops" {
		t.Fatalf("shuffled groups = %v, want [dev ops]", identity.Groups)
	}
}

func TestStatsCounters(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	if _, err := v.Verify(ticket, sig); err != nil {
		t.Fatalf("valid Verify failed: %v", err)
	}
	bad := standardPACTicket()
	bad.Subject = ""
	if _, err := v.Verify(bad, impl.PacSignatures{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid Verify error = %v, want ErrInvalidRequest", err)
	}
	over := standardPACTicket()
	over.Buffers = append(over.Buffers, impl.PacBuffer{Kind: impl.PacGroup, Index: 4, Payload: []byte("x")})
	if _, err := v.Verify(over, impl.PacSignatures{}); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("over-budget Verify error = %v, want ErrBufferBudget", err)
	}
	tampered := impl.PacSignatures{KDC: sig.KDC, Service: append([]byte(nil), sig.Service...)}
	tampered.Service[0] ^= 0xff
	if _, err := v.Verify(ticket, tampered); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("tampered Verify error = %v, want ErrSignature", err)
	}
	stats := v.Stats()
	if stats.Accepted != 1 || stats.Rejected != 3 || stats.RejectedSignature != 1 {
		t.Fatalf("stats = %+v, want one accepted and three rejected", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	if _, err := v.Verify(ticket, sig); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPACVerifier(t, standardPACConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), v.Config())
	}
	if restored.Stats() != v.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), v.Stats())
	}
	if _, err := restored.Verify(ticket, sig); err != nil {
		t.Fatalf("Verify after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Accepted != 2 {
		t.Fatalf("stats after restore = %+v, want two accepted", stats)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	if _, err := v.Verify(ticket, sig); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	before := v.Stats()
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk Restore error = %v, want ErrBadSnapshot", err)
	}
	if after := v.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, err := v.Verify(ticket, sig); err != nil {
		t.Fatalf("Verify after bad restore failed: %v", err)
	}
}

func TestConcurrentVerify(t *testing.T) {
	v := newPACVerifier(t, standardPACConfig())
	ticket := standardPACTicket()
	sig := mustPACSignature(t, v, ticket)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	identities := make(chan impl.PacIdentity, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			identity, err := v.Verify(ticket, sig)
			errs <- err
			identities <- identity
		}()
	}
	wg.Wait()
	close(errs)
	close(identities)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Verify error = %v, want nil", err)
		}
	}
	for identity := range identities {
		if identity.UPN != "alice@EXAMPLE" {
			t.Fatalf("concurrent identity = %+v, want alice@EXAMPLE", identity)
		}
	}
	if stats := v.Stats(); stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted", stats, workers)
	}
}
