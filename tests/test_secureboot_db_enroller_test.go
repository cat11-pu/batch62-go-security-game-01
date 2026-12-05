package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-01"
)

func newEnroller(maxAllowed, maxForbidden int) *impl.SecureBootDbEnroller {
	return impl.NewSecureBootDbEnroller(impl.SecureBootConfig{
		MaxAllowedEntries:   maxAllowed,
		MaxForbiddenEntries: maxForbidden,
	})
}

func platformKey() impl.EfiEntry {
	return impl.EfiEntry{Owner: "platform-key", Fingerprint: "fp-pk-1", Kind: "cert"}
}

func efiCert(owner, fingerprint string) impl.EfiEntry {
	return impl.EfiEntry{Owner: owner, Fingerprint: fingerprint, Kind: "cert"}
}

func signedUpdate(variable, signer string, timestamp int64, entries []impl.EfiEntry, signatures ...string) impl.SecureBootUpdate {
	return impl.SecureBootUpdate{
		Variable:   variable,
		Signer:     signer,
		Timestamp:  timestamp,
		Entries:    entries,
		Signatures: signatures,
	}
}

func mustInitializeEnroller(t *testing.T, e *impl.SecureBootDbEnroller) impl.SecureBootVersion {
	t.Helper()
	version, err := e.Initialize(platformKey(), "fp-pk-1", 100)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	return version
}

func mustApplyUpdate(t *testing.T, e *impl.SecureBootDbEnroller, update impl.SecureBootUpdate) impl.SecureBootVersion {
	t.Helper()
	version, err := e.Apply(update)
	if err != nil {
		t.Fatalf("Apply(%+v) failed: %v", update, err)
	}
	return version
}

func TestInitializeEnrollsPKAndRejectsSecondInit(t *testing.T) {
	e := newEnroller(4, 4)
	if got := e.Config(); got.MaxAllowedEntries != 4 || got.MaxForbiddenEntries != 4 {
		t.Fatalf("Config = %+v, want the constructed limits", got)
	}
	if _, ok := e.Version("PK"); ok {
		t.Fatal("Version reported a variable before initialization")
	}
	if _, err := e.Initialize(impl.EfiEntry{}, "fp-pk-1", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty platform key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.Initialize(platformKey(), "other-fp", 100); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("self signature error = %v, want ErrSignatureMismatch", err)
	}
	version := mustInitializeEnroller(t, e)
	if version.Variable != "PK" || version.Timestamp != 100 || version.Entries != 1 {
		t.Fatalf("initial version = %+v, want PK at 100 with one entry", version)
	}
	if timestamp, ok := e.Version("PK"); !ok || timestamp != 100 {
		t.Fatalf("PK version = %d/%v, want 100", timestamp, ok)
	}
	entries, ok := e.Entries("PK")
	if !ok || len(entries) != 1 || entries[0] != platformKey() {
		t.Fatalf("PK entries = %+v/%v, want the platform key", entries, ok)
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 0 {
		t.Fatalf("DB version = %d/%v, want 0", timestamp, ok)
	}
	if entries, ok := e.Entries("DB"); !ok || len(entries) != 0 {
		t.Fatalf("DB entries = %+v/%v, want an empty set", entries, ok)
	}
	if _, err := e.Initialize(platformKey(), "fp-pk-1", 101); !errors.Is(err, impl.ErrAlreadyInitialized) {
		t.Fatalf("second initialization error = %v, want ErrAlreadyInitialized", err)
	}
	if signers := e.AuthorizedSigners(); !reflect.DeepEqual(signers, []string{"fp-pk-1"}) {
		t.Fatalf("AuthorizedSigners = %v, want [fp-pk-1]", signers)
	}
	want := impl.SecureBootStats{Updates: 1, PkUpdates: 1}
	if got := e.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestApplyRequiresInitializationAndKnownVariable(t *testing.T) {
	e := newEnroller(4, 4)
	pending := signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1")
	if _, err := e.Apply(pending); !errors.Is(err, impl.ErrNotInitialized) {
		t.Fatalf("apply before initialization error = %v, want ErrNotInitialized", err)
	}
	mustInitializeEnroller(t, e)
	if _, err := e.Apply(impl.SecureBootUpdate{
		Variable:   "dbx2",
		Signer:     "fp-pk-1",
		Timestamp:  200,
		Entries:    []impl.EfiEntry{efiCert("allowed", "fp-a")},
		Signatures: []string{"fp-pk-1"},
	}); !errors.Is(err, impl.ErrUnknownVariable) {
		t.Fatalf("unknown variable error = %v, want ErrUnknownVariable", err)
	}
	if _, err := e.Apply(impl.SecureBootUpdate{
		Variable:   "DB",
		Signer:     "",
		Timestamp:  200,
		Entries:    []impl.EfiEntry{efiCert("allowed", "fp-a")},
		Signatures: []string{"fp-pk-1"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 200, nil, "fp-pk-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty entries error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{{Owner: "broken", Fingerprint: "", Kind: "cert"}}, "fp-pk-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty fingerprint error = %v, want ErrInvalidRequest", err)
	}
	if got := e.Stats().Rejections; got != 5 {
		t.Fatalf("Rejections = %d, want 5", got)
	}
}

func TestApplyRejectsStaleTimestamp(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	entry := []impl.EfiEntry{efiCert("allowed", "fp-a")}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 100, entry, "fp-pk-1")); !errors.Is(err, impl.ErrStaleUpdate) {
		t.Fatalf("equal timestamp error = %v, want ErrStaleUpdate", err)
	}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 99, entry, "fp-pk-1")); !errors.Is(err, impl.ErrStaleUpdate) {
		t.Fatalf("older timestamp error = %v, want ErrStaleUpdate", err)
	}
	version := mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 101, entry, "fp-pk-1"))
	if version.Timestamp != 101 || version.Entries != 1 {
		t.Fatalf("version = %+v, want DB at 101 with one entry", version)
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 101 {
		t.Fatalf("DB version = %d/%v, want 101", timestamp, ok)
	}
}

func TestApplyRequiresAuthorizedSigner(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	if _, err := e.Apply(signedUpdate("DB", "intruder", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "intruder")); !errors.Is(err, impl.ErrUnauthorizedSigner) {
		t.Fatalf("intruder update error = %v, want ErrUnauthorizedSigner", err)
	}
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1"))
	kek := efiCert("key-exchange", "fp-kek-1")
	mustApplyUpdate(t, e, signedUpdate("KEK", "fp-kek-1", 150, []impl.EfiEntry{kek}, "fp-pk-1", "fp-kek-1"))
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-kek-1", 201, []impl.EfiEntry{efiCert("second", "fp-b")}, "fp-kek-1"))
	if _, err := e.Apply(signedUpdate("DB", "fp-a", 202, []impl.EfiEntry{efiCert("third", "fp-c")}, "fp-a")); !errors.Is(err, impl.ErrUnauthorizedSigner) {
		t.Fatalf("allowed-library signer error = %v, want ErrUnauthorizedSigner", err)
	}
}

func TestEnrollKekRequiresDualSignature(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	first := efiCert("key-exchange-1", "fp-kek-1")
	if _, err := e.Apply(signedUpdate("KEK", "fp-kek-1", 150, []impl.EfiEntry{first}, "fp-kek-1")); !errors.Is(err, impl.ErrDualSignatureRequired) {
		t.Fatalf("missing platform signature error = %v, want ErrDualSignatureRequired", err)
	}
	if _, err := e.Apply(signedUpdate("KEK", "fp-pk-1", 150, []impl.EfiEntry{first}, "fp-pk-1")); !errors.Is(err, impl.ErrDualSignatureRequired) {
		t.Fatalf("missing new key signature error = %v, want ErrDualSignatureRequired", err)
	}
	mustApplyUpdate(t, e, signedUpdate("KEK", "fp-kek-1", 150, []impl.EfiEntry{first}, "fp-pk-1", "fp-kek-1"))
	second := efiCert("key-exchange-2", "fp-kek-2")
	mustApplyUpdate(t, e, signedUpdate("KEK", "fp-kek-2", 160, []impl.EfiEntry{second}, "fp-kek-1", "fp-kek-2"))
	if _, err := e.Apply(signedUpdate("KEK", "fp-kek-2", 170, []impl.EfiEntry{second, efiCert("extra", "fp-kek-3")}, "fp-kek-1", "fp-kek-2")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("multi-entry key exchange update error = %v, want ErrInvalidRequest", err)
	}
}

func TestApplyAppendsEntries(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	update := signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a"), efiCert("other", "fp-b")}, "fp-pk-1")
	version := mustApplyUpdate(t, e, update)
	if version.Entries != 2 {
		t.Fatalf("version entries = %d, want 2", version.Entries)
	}
	entries, ok := e.Entries("DB")
	if !ok || len(entries) != 2 {
		t.Fatalf("DB entries = %+v/%v, want two entries", entries, ok)
	}
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 201, []impl.EfiEntry{efiCert("third", "fp-c")}, "fp-pk-1"))
	if entries, ok := e.Entries("DB"); !ok || len(entries) != 3 {
		t.Fatalf("DB entries after second update = %+v/%v, want three entries", entries, ok)
	}
	if got := e.Stats().AllowedEntries; got != 3 {
		t.Fatalf("AllowedEntries = %d, want 3", got)
	}
}

func TestApplyRejectsRemovalRequests(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1"))
	remove := signedUpdate("DB", "fp-pk-1", 201, []impl.EfiEntry{efiCert("other", "fp-b")}, "fp-pk-1")
	remove.Remove = []string{"fp-a"}
	if _, err := e.Apply(remove); !errors.Is(err, impl.ErrRemovalForbidden) {
		t.Fatalf("removal error = %v, want ErrRemovalForbidden", err)
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 200 {
		t.Fatalf("DB version after removal = %d/%v, want 200", timestamp, ok)
	}
	if entries, ok := e.Entries("DB"); !ok || len(entries) != 1 || entries[0].Fingerprint != "fp-a" {
		t.Fatalf("DB entries after removal = %+v/%v, want the original entry", entries, ok)
	}
	if got := e.Stats().AllowedEntries; got != 1 {
		t.Fatalf("AllowedEntries = %d, want 1", got)
	}
}

func TestApplyEnforcesEntryBudget(t *testing.T) {
	e := newEnroller(2, 2)
	mustInitializeEnroller(t, e)
	entries := []impl.EfiEntry{
		efiCert("one", "fp-a"),
		efiCert("two", "fp-b"),
		efiCert("three", "fp-c"),
	}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 200, entries, "fp-pk-1")); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("over-budget update error = %v, want ErrEntryBudget", err)
	}
	if entries, ok := e.Entries("DB"); !ok || len(entries) != 0 {
		t.Fatalf("DB entries after budget rejection = %+v/%v, want empty", entries, ok)
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 0 {
		t.Fatalf("DB version after budget rejection = %d/%v, want 0", timestamp, ok)
	}
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, entries[:2], "fp-pk-1"))
	if got := e.Stats().AllowedEntries; got != 2 {
		t.Fatalf("AllowedEntries = %d, want 2", got)
	}
}

func TestApplyAtomicOnPartialFailure(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	entries := []impl.EfiEntry{
		efiCert("valid", "fp-a"),
		{Owner: "", Fingerprint: "fp-b", Kind: "cert"},
	}
	if _, err := e.Apply(signedUpdate("DB", "fp-pk-1", 200, entries, "fp-pk-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("partial failure error = %v, want ErrInvalidRequest", err)
	}
	if got, ok := e.Entries("DB"); !ok || len(got) != 0 {
		t.Fatalf("DB entries after partial failure = %+v/%v, want empty", got, ok)
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 0 {
		t.Fatalf("DB version after partial failure = %d/%v, want 0", timestamp, ok)
	}
}

func TestJudgeAllowedAndUnknown(t *testing.T) {
	fresh := newEnroller(4, 4)
	if _, err := fresh.Judge(efiCert("allowed", "fp-a")); !errors.Is(err, impl.ErrNotInitialized) {
		t.Fatalf("judge before initialization error = %v, want ErrNotInitialized", err)
	}
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1"))
	verdict, err := e.Judge(efiCert("allowed", "fp-a"))
	if err != nil || !verdict.Allowed || verdict.Reason != "allowed" {
		t.Fatalf("allowed verdict = %+v/%v, want allowed", verdict, err)
	}
	unknown, err := e.Judge(efiCert("unknown", "fp-z"))
	if err != nil || unknown.Allowed || unknown.Reason != "unknown" {
		t.Fatalf("unknown verdict = %+v/%v, want denied", unknown, err)
	}
}

func TestApplyDbxAppendOnlyAcrossUpdates(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	mustApplyUpdate(t, e, signedUpdate("DBX", "fp-pk-1", 200, []impl.EfiEntry{efiCert("first", "fp-a")}, "fp-pk-1"))
	mustApplyUpdate(t, e, signedUpdate("DBX", "fp-pk-1", 201, []impl.EfiEntry{efiCert("second", "fp-b")}, "fp-pk-1"))
	if entries, ok := e.Entries("DBX"); !ok || len(entries) != 2 {
		t.Fatalf("DBX entries = %+v/%v, want two entries", entries, ok)
	}
	mustApplyUpdate(t, e, signedUpdate("DBX", "fp-pk-1", 202, []impl.EfiEntry{efiCert("third", "fp-c")}, "fp-pk-1"))
	if entries, ok := e.Entries("DBX"); !ok || len(entries) != 3 {
		t.Fatalf("DBX entries after third update = %+v/%v, want three entries", entries, ok)
	}
	if timestamp, ok := e.Version("DBX"); !ok || timestamp != 202 {
		t.Fatalf("DBX version = %d/%v, want 202", timestamp, ok)
	}
	if got := e.Stats().ForbiddenEntries; got != 3 {
		t.Fatalf("ForbiddenEntries = %d, want 3", got)
	}
}

func TestApplyPkUpdateRequiresCurrentPkSignature(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	kek := efiCert("key-exchange", "fp-kek-1")
	mustApplyUpdate(t, e, signedUpdate("KEK", "fp-kek-1", 150, []impl.EfiEntry{kek}, "fp-pk-1", "fp-kek-1"))
	newPk := efiCert("platform-key-2", "fp-pk-2")
	if _, err := e.Apply(signedUpdate("PK", "fp-kek-1", 160, []impl.EfiEntry{newPk}, "fp-kek-1")); !errors.Is(err, impl.ErrUnauthorizedSigner) {
		t.Fatalf("key exchange signed PK update error = %v, want ErrUnauthorizedSigner", err)
	}
	mustApplyUpdate(t, e, signedUpdate("PK", "fp-pk-1", 160, []impl.EfiEntry{newPk}, "fp-pk-1"))
	if entries, ok := e.Entries("PK"); !ok || len(entries) != 1 || entries[0].Fingerprint != "fp-pk-2" {
		t.Fatalf("PK entries = %+v/%v, want fp-pk-2", entries, ok)
	}
	if signers := e.AuthorizedSigners(); !reflect.DeepEqual(signers, []string{"fp-pk-2", "fp-kek-1"}) {
		t.Fatalf("AuthorizedSigners = %v, want [fp-pk-2 fp-kek-1]", signers)
	}
}

func TestConcurrentApplySameTimestampAppliesOnce(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	update := signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a"), efiCert("other", "fp-b")}, "fp-pk-1")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Apply(update)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	applied := 0
	stale := 0
	for err := range errs {
		switch {
		case err == nil:
			applied++
		case errors.Is(err, impl.ErrStaleUpdate):
			stale++
		default:
			t.Fatalf("concurrent apply error = %v, want nil or ErrStaleUpdate", err)
		}
	}
	if applied != 1 || stale != workers-1 {
		t.Fatalf("applied/stale = %d/%d, want 1/%d", applied, stale, workers-1)
	}
	if entries, ok := e.Entries("DB"); !ok || len(entries) != 2 {
		t.Fatalf("DB entries = %+v/%v, want two entries", entries, ok)
	}
	stats := e.Stats()
	if stats.Updates != 2 || stats.DbUpdates != 1 || stats.Rejections != workers-1 {
		t.Fatalf("stats = %+v, want one applied update and %d rejections", stats, workers-1)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	mustApplyUpdate(t, e, signedUpdate("KEK", "fp-kek-1", 150, []impl.EfiEntry{efiCert("key-exchange", "fp-kek-1")}, "fp-pk-1", "fp-kek-1"))
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1"))
	mustApplyUpdate(t, e, signedUpdate("DBX", "fp-pk-1", 250, []impl.EfiEntry{efiCert("revoked", "fp-b")}, "fp-pk-1"))
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEnroller(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != e.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), e.Config())
	}
	if timestamp, ok := restored.Version("DB"); !ok || timestamp != 200 {
		t.Fatalf("restored DB version = %d/%v, want 200", timestamp, ok)
	}
	if entries, ok := restored.Entries("DB"); !ok || len(entries) != 1 || entries[0].Fingerprint != "fp-a" {
		t.Fatalf("restored DB entries = %+v/%v, want fp-a", entries, ok)
	}
	if signers := restored.AuthorizedSigners(); !reflect.DeepEqual(signers, e.AuthorizedSigners()) {
		t.Fatalf("restored signers = %v, want %v", signers, e.AuthorizedSigners())
	}
	if entries, ok := restored.Entries("DBX"); !ok || len(entries) != 1 || entries[0].Fingerprint != "fp-b" {
		t.Fatalf("restored DBX entries = %+v/%v, want fp-b", entries, ok)
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	if _, err := restored.Apply(signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("later", "fp-c")}, "fp-pk-1")); !errors.Is(err, impl.ErrStaleUpdate) {
		t.Fatalf("stale update after restore error = %v, want ErrStaleUpdate", err)
	}
	mustApplyUpdate(t, restored, signedUpdate("DB", "fp-pk-1", 201, []impl.EfiEntry{efiCert("later", "fp-c")}, "fp-pk-1"))
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	e := newEnroller(4, 4)
	mustInitializeEnroller(t, e)
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 200, []impl.EfiEntry{efiCert("allowed", "fp-a")}, "fp-pk-1"))
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := e.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if timestamp, ok := e.Version("DB"); !ok || timestamp != 200 {
		t.Fatalf("DB version after bad restore = %d/%v, want 200", timestamp, ok)
	}
	if verdict, err := e.Judge(efiCert("allowed", "fp-a")); err != nil || !verdict.Allowed {
		t.Fatalf("judge after bad restore = %+v/%v, want allowed", verdict, err)
	}
	mustApplyUpdate(t, e, signedUpdate("DB", "fp-pk-1", 201, []impl.EfiEntry{efiCert("other", "fp-b")}, "fp-pk-1"))
}
