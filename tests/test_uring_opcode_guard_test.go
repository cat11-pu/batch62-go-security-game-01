package task

import (
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-12"
)

func newUringGuard(maxFiles, maxIdentities, maxPending int) *impl.UringOpcodeGuard {
	return impl.NewUringOpcodeGuard(impl.UringConfig{
		MaxRegisteredFiles: maxFiles,
		MaxIdentities:      maxIdentities,
		MaxPending:         maxPending,
	})
}

func mustRestrictions(t *testing.T, g *impl.UringOpcodeGuard, opcodes, flags []string) impl.RestrictionSet {
	t.Helper()
	set, err := g.RegisterRestrictions(opcodes, flags)
	if err != nil {
		t.Fatalf("RegisterRestrictions(%v, %v) failed: %v", opcodes, flags, err)
	}
	return set
}

func mustIdentity(t *testing.T, g *impl.UringOpcodeGuard, credentialID string) {
	t.Helper()
	if err := g.RegisterIdentity(credentialID); err != nil {
		t.Fatalf("RegisterIdentity(%q) failed: %v", credentialID, err)
	}
}

func mustFile(t *testing.T, g *impl.UringOpcodeGuard, slot int, label, credentialID string) {
	t.Helper()
	if err := g.RegisterFile(slot, label, credentialID); err != nil {
		t.Fatalf("RegisterFile(%d, %q, %q) failed: %v", slot, label, credentialID, err)
	}
}

func uringRequest(opcode string, slot int, credentialID string, flags ...string) impl.OpRequest {
	return impl.OpRequest{
		Opcode:       opcode,
		Flags:        flags,
		FileSlot:     slot,
		CredentialID: credentialID,
	}
}

func TestConfigAndInitialState(t *testing.T) {
	g := newUringGuard(2, 3, 4)
	if cfg := g.Config(); cfg.MaxRegisteredFiles != 2 || cfg.MaxIdentities != 3 || cfg.MaxPending != 4 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if g.Sealed() {
		t.Fatal("fresh guard reports sealed")
	}
	if set := g.Restrictions(); set.Registered || len(set.Opcodes) != 0 || len(set.Flags) != 0 {
		t.Fatalf("Restrictions on a fresh guard = %+v, want unregistered", set)
	}
	if stats := g.Stats(); stats != (impl.UringStats{}) {
		t.Fatalf("Stats on a fresh guard = %+v, want zero", stats)
	}
	if _, err := g.Submit(uringRequest("read", 0, "cred-ghost")); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("submit with unknown identity error = %v, want ErrIdentityUnknown", err)
	}
	stats := g.Stats()
	if stats.Rejected != 1 || stats.Accepted != 0 || stats.Pending != 0 {
		t.Fatalf("stats after rejected submit = %+v, want one rejection", stats)
	}
}

func TestRegisterRestrictionsSetsWhitelist(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	set := mustRestrictions(t, g, []string{"write", "read"}, []string{"direct"})
	if !set.Registered || !reflect.DeepEqual(set.Opcodes, []string{"read", "write"}) || !reflect.DeepEqual(set.Flags, []string{"direct"}) {
		t.Fatalf("restriction set = %+v, want sorted read/write and direct", set)
	}
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 3, "buffer", "cred-a")
	submission, err := g.Submit(uringRequest("read", 3, "cred-a", "direct"))
	if err != nil {
		t.Fatalf("allowed submit failed: %v", err)
	}
	if submission.Sequence != 1 || submission.Opcode != "read" || submission.FileSlot != 3 || submission.CredentialID != "cred-a" {
		t.Fatalf("submission = %+v, want sequence 1 read on slot 3", submission)
	}
	if _, err := g.Submit(uringRequest("delete", 3, "cred-a", "direct")); !errors.Is(err, impl.ErrOpcodeDenied) {
		t.Fatalf("outside opcode error = %v, want ErrOpcodeDenied", err)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one accepted and one rejected", stats)
	}
}

func TestRegisterRestrictionsRejectsWideningAndAcceptsNarrowing(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read", "write"}, []string{"direct"})
	if _, err := g.RegisterRestrictions([]string{"read", "write", "delete"}, []string{"direct"}); !errors.Is(err, impl.ErrRestrictionWiden) {
		t.Fatalf("widening opcode registration error = %v, want ErrRestrictionWiden", err)
	}
	if _, err := g.RegisterRestrictions([]string{"read"}, []string{"direct", "sync"}); !errors.Is(err, impl.ErrRestrictionWiden) {
		t.Fatalf("widening flag registration error = %v, want ErrRestrictionWiden", err)
	}
	if set := g.Restrictions(); !reflect.DeepEqual(set.Opcodes, []string{"read", "write"}) || !reflect.DeepEqual(set.Flags, []string{"direct"}) {
		t.Fatalf("restrictions after rejected widening = %+v, want unchanged", set)
	}
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	if _, err := g.Submit(uringRequest("delete", 1, "cred-a", "direct")); !errors.Is(err, impl.ErrOpcodeDenied) {
		t.Fatalf("rejected-widening opcode submit error = %v, want ErrOpcodeDenied", err)
	}
	narrowed := mustRestrictions(t, g, []string{"read"}, []string{"direct"})
	if !reflect.DeepEqual(narrowed.Opcodes, []string{"read"}) {
		t.Fatalf("narrowed set = %+v, want only read", narrowed)
	}
	if _, err := g.Submit(uringRequest("write", 1, "cred-a", "direct")); !errors.Is(err, impl.ErrOpcodeDenied) {
		t.Fatalf("narrowed-out opcode submit error = %v, want ErrOpcodeDenied", err)
	}
}

func TestSubmitEnforcesAllowedFlags(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read"}, []string{"direct"})
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 2, "buffer", "cred-a")
	if _, err := g.Submit(uringRequest("read", 2, "cred-a", "direct")); err != nil {
		t.Fatalf("submit with allowed flag failed: %v", err)
	}
	if _, err := g.Submit(uringRequest("read", 2, "cred-a", "sync")); !errors.Is(err, impl.ErrFlagDenied) {
		t.Fatalf("submit with unknown flag error = %v, want ErrFlagDenied", err)
	}
	if _, err := g.Submit(uringRequest("read", 2, "cred-a")); err != nil {
		t.Fatalf("submit without flags failed: %v", err)
	}
	stats := g.Stats()
	if stats.Accepted != 2 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two accepted and one rejected", stats)
	}
}

func TestRegisterIdentityAndFile(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustIdentity(t, g, "cred-a")
	if err := g.RegisterIdentity("cred-a"); err != nil {
		t.Fatalf("duplicate identity registration failed: %v", err)
	}
	mustFile(t, g, 4, "buffer", "cred-a")
	slot, ok := g.LookupFile(4)
	if !ok || slot.Slot != 4 || slot.Label != "buffer" || slot.CredentialID != "cred-a" {
		t.Fatalf("LookupFile = %+v/%v, want slot 4 bound to cred-a", slot, ok)
	}
	if err := g.RegisterFile(4, "other", "cred-a"); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("duplicate slot error = %v, want ErrSlotExists", err)
	}
	if err := g.RegisterFile(5, " ", "cred-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank label error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterFile(5, "buffer", "cred-ghost"); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("unknown identity file error = %v, want ErrIdentityUnknown", err)
	}
	stats := g.Stats()
	if stats.Identities != 1 || stats.RegisteredFiles != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one identity and one file", stats)
	}
}

func TestRegistrationBudgets(t *testing.T) {
	g := newUringGuard(1, 1, 0)
	mustIdentity(t, g, "cred-a")
	if err := g.RegisterIdentity("cred-b"); !errors.Is(err, impl.ErrIdentityBudget) {
		t.Fatalf("second identity error = %v, want ErrIdentityBudget", err)
	}
	if stats := g.Stats(); stats.Identities != 1 {
		t.Fatalf("identities after budget rejection = %d, want 1", stats.Identities)
	}
	mustFile(t, g, 1, "buffer", "cred-a")
	if err := g.RegisterFile(2, "second", "cred-a"); !errors.Is(err, impl.ErrFileBudget) {
		t.Fatalf("second file slot error = %v, want ErrFileBudget", err)
	}
	if stats := g.Stats(); stats.RegisteredFiles != 1 {
		t.Fatalf("registered files after budget rejection = %d, want 1", stats.RegisteredFiles)
	}
}

func TestSubmitEnforcesFileOwnership(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustIdentity(t, g, "cred-a")
	mustIdentity(t, g, "cred-b")
	mustFile(t, g, 5, "buffer", "cred-a")
	if _, err := g.Submit(uringRequest("read", 5, "cred-b")); !errors.Is(err, impl.ErrFileOwnership) {
		t.Fatalf("foreign slot submit error = %v, want ErrFileOwnership", err)
	}
	if _, err := g.Submit(uringRequest("", 5, "cred-a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank opcode submit error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Submit(uringRequest("read", 5, "cred-ghost")); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("unknown credential submit error = %v, want ErrIdentityUnknown", err)
	}
	stats := g.Stats()
	if stats.Accepted != 0 || stats.Rejected != 3 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want three rejections and no pending", stats)
	}
}

func TestRevokeIdentityBlocksSubmissions(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	if err := g.RevokeIdentity("cred-a"); err != nil {
		t.Fatalf("RevokeIdentity failed: %v", err)
	}
	if _, err := g.Submit(uringRequest("read", 1, "cred-a")); !errors.Is(err, impl.ErrIdentityRevoked) {
		t.Fatalf("revoked identity submit error = %v, want ErrIdentityRevoked", err)
	}
	if err := g.RevokeIdentity("cred-ghost"); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("unknown revoke error = %v, want ErrIdentityUnknown", err)
	}
	if err := g.RevokeIdentity("cred-a"); !errors.Is(err, impl.ErrIdentityRevoked) {
		t.Fatalf("second revoke error = %v, want ErrIdentityRevoked", err)
	}
	stats := g.Stats()
	if stats.Identities != 1 || stats.RevokedIdentities != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one revoked identity and one rejection", stats)
	}
}

func TestSealBlocksAllMutations(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read"}, nil)
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	if err := g.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if !g.Sealed() {
		t.Fatal("Sealed reports false after Seal")
	}
	if err := g.RegisterFile(2, "second", "cred-a"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("file registration after seal error = %v, want ErrSealed", err)
	}
	if err := g.RegisterIdentity("cred-b"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("identity registration after seal error = %v, want ErrSealed", err)
	}
	if _, err := g.RegisterRestrictions([]string{"read"}, nil); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("restriction registration after seal error = %v, want ErrSealed", err)
	}
	if _, err := g.Submit(uringRequest("read", 1, "cred-a")); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("submit after seal error = %v, want ErrSealed", err)
	}
	if err := g.Seal(); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("second Seal error = %v, want ErrAlreadySealed", err)
	}
	stats := g.Stats()
	if !stats.Sealed || stats.RegisteredFiles != 1 || stats.Identities != 1 {
		t.Fatalf("stats after seal = %+v, want sealed with unchanged slots", stats)
	}
}

func TestPendingBudgetAndCompletion(t *testing.T) {
	g := newUringGuard(4, 4, 1)
	mustRestrictions(t, g, []string{"read"}, nil)
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	first, err := g.Submit(uringRequest("read", 1, "cred-a"))
	if err != nil || first.Sequence != 1 {
		t.Fatalf("first submit = %+v/%v, want sequence 1", first, err)
	}
	if _, err := g.Submit(uringRequest("read", 1, "cred-a")); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("second pending submit error = %v, want ErrPendingBudget", err)
	}
	completion, ok := g.CompleteNext()
	if !ok || completion.Sequence != 1 || completion.Opcode != "read" || completion.FileSlot != 1 {
		t.Fatalf("CompleteNext = %+v/%v, want sequence 1", completion, ok)
	}
	second, err := g.Submit(uringRequest("read", 1, "cred-a"))
	if err != nil || second.Sequence != 2 {
		t.Fatalf("submit after completion = %+v/%v, want sequence 2", second, err)
	}
	completion, ok = g.CompleteNext()
	if !ok || completion.Sequence != 2 {
		t.Fatalf("second CompleteNext = %+v/%v, want sequence 2", completion, ok)
	}
	if _, ok := g.CompleteNext(); ok {
		t.Fatal("CompleteNext reported an event on an empty sequence")
	}
	stats := g.Stats()
	if stats.Accepted != 2 || stats.Completed != 2 || stats.Pending != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two accepted, two completed and one rejected", stats)
	}
}

func TestCompleteNextPreservesAcceptanceOrder(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read", "write"}, nil)
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	first, err := g.Submit(uringRequest("write", 1, "cred-a"))
	if err != nil || first.Sequence != 1 {
		t.Fatalf("first submit = %+v/%v", first, err)
	}
	second, err := g.Submit(uringRequest("read", 1, "cred-a"))
	if err != nil || second.Sequence != 2 {
		t.Fatalf("second submit = %+v/%v", second, err)
	}
	if _, err := g.Submit(uringRequest("delete", 1, "cred-a")); !errors.Is(err, impl.ErrOpcodeDenied) {
		t.Fatalf("denied submit error = %v, want ErrOpcodeDenied", err)
	}
	completion, ok := g.CompleteNext()
	if !ok || completion.Sequence != 1 || completion.Opcode != "write" {
		t.Fatalf("first completion = %+v/%v, want write sequence 1", completion, ok)
	}
	completion, ok = g.CompleteNext()
	if !ok || completion.Sequence != 2 || completion.Opcode != "read" {
		t.Fatalf("second completion = %+v/%v, want read sequence 2", completion, ok)
	}
	if _, ok := g.CompleteNext(); ok {
		t.Fatal("rejected submission produced a completion event")
	}
	stats := g.Stats()
	if stats.Accepted != 2 || stats.Rejected != 1 || stats.Completed != 2 {
		t.Fatalf("stats = %+v, want two accepted, one rejected and two completed", stats)
	}
}

func TestConcurrentSubmitAssignsUniqueSequences(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read"}, []string{"direct"})
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")

	const workers = 24
	var wg sync.WaitGroup
	sequences := make(chan uint64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			submission, err := g.Submit(uringRequest("read", 1, "cred-a", "direct"))
			if err != nil {
				errs <- err
				return
			}
			sequences <- submission.Sequence
		}()
	}
	wg.Wait()
	close(errs)
	close(sequences)
	for err := range errs {
		t.Fatalf("concurrent submit error = %v, want nil", err)
	}
	seen := make(map[uint64]bool, workers)
	values := make([]int, 0, workers)
	for sequence := range sequences {
		if seen[sequence] {
			t.Fatalf("sequence %d assigned twice", sequence)
		}
		seen[sequence] = true
		values = append(values, int(sequence))
	}
	sort.Ints(values)
	if len(values) != workers || values[0] != 1 || values[workers-1] != workers {
		t.Fatalf("sequences = %v, want 1..%d", values, workers)
	}
	stats := g.Stats()
	if stats.Accepted != workers || stats.Pending != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted and pending", stats, workers)
	}
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read", "write"}, []string{"direct"})
	mustRestrictions(t, g, []string{"read"}, []string{"direct"})
	mustIdentity(t, g, "cred-a")
	mustIdentity(t, g, "cred-b")
	if err := g.RevokeIdentity("cred-b"); err != nil {
		t.Fatalf("RevokeIdentity failed: %v", err)
	}
	mustFile(t, g, 1, "buffer", "cred-a")
	first, err := g.Submit(uringRequest("read", 1, "cred-a", "direct"))
	if err != nil || first.Sequence != 1 {
		t.Fatalf("first submit = %+v/%v", first, err)
	}
	second, err := g.Submit(uringRequest("read", 1, "cred-a", "direct"))
	if err != nil || second.Sequence != 2 {
		t.Fatalf("second submit = %+v/%v", second, err)
	}
	if _, ok := g.CompleteNext(); !ok {
		t.Fatal("CompleteNext failed before snapshot")
	}
	if err := g.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUringGuard(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	if !restored.Sealed() {
		t.Fatal("restored guard lost the sealed state")
	}
	if set := restored.Restrictions(); !reflect.DeepEqual(set.Opcodes, []string{"read"}) {
		t.Fatalf("restored restrictions = %+v, want only read", set)
	}
	if slot, ok := restored.LookupFile(1); !ok || slot.Label != "buffer" {
		t.Fatalf("restored file slot = %+v/%v, want slot 1", slot, ok)
	}
	completion, ok := restored.CompleteNext()
	if !ok || completion.Sequence != 2 {
		t.Fatalf("restored CompleteNext = %+v/%v, want sequence 2", completion, ok)
	}
	if _, err := restored.Submit(uringRequest("read", 1, "cred-a", "direct")); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("restored submit error = %v, want ErrSealed", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustRestrictions(t, g, []string{"read"}, nil)
	mustIdentity(t, g, "cred-a")
	mustFile(t, g, 1, "buffer", "cred-a")
	if _, err := g.Submit(uringRequest("read", 1, "cred-a")); err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	before := g.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
	if set := g.Restrictions(); !reflect.DeepEqual(set.Opcodes, []string{"read"}) {
		t.Fatalf("restrictions after malformed restore = %+v, want read", set)
	}
	completion, ok := g.CompleteNext()
	if !ok || completion.Sequence != 1 {
		t.Fatalf("CompleteNext after malformed restore = %+v/%v, want sequence 1", completion, ok)
	}
}

func TestConcurrentSealHasSingleWinner(t *testing.T) {
	g := newUringGuard(4, 4, 0)
	mustIdentity(t, g, "cred-a")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.Seal()
		}()
	}
	wg.Wait()
	close(errs)
	sealed := 0
	already := 0
	for err := range errs {
		switch {
		case err == nil:
			sealed++
		case errors.Is(err, impl.ErrAlreadySealed):
			already++
		default:
			t.Fatalf("concurrent Seal error = %v, want nil or ErrAlreadySealed", err)
		}
	}
	if sealed != 1 || already != workers-1 {
		t.Fatalf("sealed/already = %d/%d, want 1/%d", sealed, already, workers-1)
	}
	if !g.Sealed() {
		t.Fatal("guard is not sealed after concurrent Seal")
	}
}
