package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-13"
)

const (
	offerHolderKey = "holder-1"
	offerSecret    = "holder-secret-0001"
	offerTxCode    = "tx-code-0001"
)

var offerNow = time.Date(2026, 10, 6, 11, 0, 0, 0, time.UTC)

func newRedeemer(cfg impl.OfferConfig) *impl.CredentialOfferRedeemer {
	r := impl.NewCredentialOfferRedeemer(cfg)
	r.SetNow(offerNow)
	return r
}

func offerConfig() impl.OfferConfig {
	return impl.OfferConfig{MaxIssuesPerOffer: 2, MaxPendingOffers: 4}
}

func mustRegisterHolder(t *testing.T, r *impl.CredentialOfferRedeemer) {
	t.Helper()
	if err := r.RegisterHolderKey(offerHolderKey, offerSecret); err != nil {
		t.Fatalf("RegisterHolderKey failed: %v", err)
	}
}

func defaultOfferInput(id string) impl.OfferInput {
	return impl.OfferInput{
		OfferID:         id,
		CredentialType:  "credential-a",
		TransactionCode: offerTxCode,
		HolderKeyID:     offerHolderKey,
	}
}

func mustIssueOffer(t *testing.T, r *impl.CredentialOfferRedeemer, id string) impl.CredentialOffer {
	t.Helper()
	offer, err := r.IssueOffer(defaultOfferInput(id))
	if err != nil {
		t.Fatalf("IssueOffer(%q) failed: %v", id, err)
	}
	return offer
}

func mustChallenge(t *testing.T, r *impl.CredentialOfferRedeemer, offerID string) impl.ProofChallenge {
	t.Helper()
	challenge, err := r.BeginProof(offerID)
	if err != nil {
		t.Fatalf("BeginProof(%q) failed: %v", offerID, err)
	}
	return challenge
}

func holderSignature(secret, offerID, challenge string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(offerID + "\n" + challenge))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func holderProof(secret, offerID, challenge string) impl.HolderProof {
	return impl.HolderProof{KeyID: offerHolderKey, Signature: holderSignature(secret, offerID, challenge)}
}

func mustRedeemOffer(t *testing.T, r *impl.CredentialOfferRedeemer, offerID string) impl.Issuance {
	t.Helper()
	challenge := mustChallenge(t, r, offerID)
	issuance, err := r.Redeem(offerID, offerTxCode, holderProof(offerSecret, offerID, challenge.Challenge))
	if err != nil {
		t.Fatalf("Redeem(%q) failed: %v", offerID, err)
	}
	return issuance
}

func TestIssueOfferValidationAndDefaults(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	if _, err := r.IssueOffer(impl.OfferInput{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank offer error = %v, want ErrInvalidRequest", err)
	}
	for _, input := range []impl.OfferInput{
		{OfferID: "offer-x", TransactionCode: offerTxCode, HolderKeyID: offerHolderKey},
		{OfferID: "offer-x", CredentialType: "credential-a", HolderKeyID: offerHolderKey},
		{OfferID: "offer-x", CredentialType: "credential-a", TransactionCode: offerTxCode},
	} {
		if _, err := r.IssueOffer(input); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("IssueOffer(%+v) error = %v, want ErrInvalidRequest", input, err)
		}
	}
	offer := mustIssueOffer(t, r, "offer-1")
	if offer.State != impl.OfferPending || offer.Issues != 0 || offer.Remaining != 2 {
		t.Fatalf("offer = %+v, want pending with two remaining issues", offer)
	}
	if _, err := r.IssueOffer(defaultOfferInput("offer-1")); !errors.Is(err, impl.ErrOfferExists) {
		t.Fatalf("duplicate offer error = %v, want ErrOfferExists", err)
	}
	if cfg := r.Config(); cfg.MaxIssuesPerOffer != 2 || cfg.MaxPendingOffers != 4 {
		t.Fatalf("Config = %+v, want the configured bounds", cfg)
	}
}

func TestHolderKeyRotationReplacesSecret(t *testing.T) {
	r := newRedeemer(offerConfig())
	if err := r.RegisterHolderKey(" ", offerSecret); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank holder key error = %v, want ErrInvalidKey", err)
	}
	if err := r.RegisterHolderKey("holder-1", "short"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("short holder secret error = %v, want ErrInvalidKey", err)
	}
	if err := r.RevokeHolderKey("holder-ghost"); !errors.Is(err, impl.ErrUnknownHolderKey) {
		t.Fatalf("revoke unknown holder key error = %v, want ErrUnknownHolderKey", err)
	}
	mustRegisterHolder(t, r)
	if _, err := r.IssueOffer(defaultOfferInput("offer-1")); err != nil {
		t.Fatalf("IssueOffer failed: %v", err)
	}
	mustRedeemOffer(t, r, "offer-1")
	rotated := "holder-secret-0002"
	if err := r.RegisterHolderKey(offerHolderKey, rotated); err != nil {
		t.Fatalf("rotation failed: %v", err)
	}
	if _, err := r.IssueOffer(defaultOfferInput("offer-2")); err != nil {
		t.Fatalf("IssueOffer after rotation failed: %v", err)
	}
	challenge := mustChallenge(t, r, "offer-2")
	if _, err := r.Redeem("offer-2", offerTxCode, holderProof(offerSecret, "offer-2", challenge.Challenge)); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("old holder secret error = %v, want ErrBadProof", err)
	}
	challenge = mustChallenge(t, r, "offer-2")
	if _, err := r.Redeem("offer-2", offerTxCode, holderProof(rotated, "offer-2", challenge.Challenge)); err != nil {
		t.Fatalf("redeem with rotated secret failed: %v", err)
	}
}

func TestIssueOfferRequiresRegisteredHolderKey(t *testing.T) {
	r := newRedeemer(offerConfig())
	input := defaultOfferInput("offer-1")
	input.HolderKeyID = "holder-ghost"
	if _, err := r.IssueOffer(input); !errors.Is(err, impl.ErrUnknownHolderKey) {
		t.Fatalf("unknown holder key error = %v, want ErrUnknownHolderKey", err)
	}
	if _, ok := r.LookupOffer("offer-1"); ok {
		t.Fatal("rejected offer was registered")
	}
}

func TestBeginProofRequiresRedeemableOffer(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	if _, err := r.BeginProof("offer-ghost"); !errors.Is(err, impl.ErrOfferNotFound) {
		t.Fatalf("unknown offer error = %v, want ErrOfferNotFound", err)
	}
	if _, err := r.IssueOffer(defaultOfferInput("offer-2")); err != nil {
		t.Fatalf("IssueOffer failed: %v", err)
	}
	if err := r.WithdrawOffer("offer-2"); err != nil {
		t.Fatalf("WithdrawOffer failed: %v", err)
	}
	if _, err := r.BeginProof("offer-2"); !errors.Is(err, impl.ErrOfferWithdrawn) {
		t.Fatalf("withdrawn offer error = %v, want ErrOfferWithdrawn", err)
	}
	exhaustedCfg := impl.OfferConfig{MaxIssuesPerOffer: 1, MaxPendingOffers: 4}
	exhausted := newRedeemer(exhaustedCfg)
	mustRegisterHolder(t, exhausted)
	mustIssueOffer(t, exhausted, "offer-3")
	mustRedeemOffer(t, exhausted, "offer-3")
	if _, err := exhausted.BeginProof("offer-3"); !errors.Is(err, impl.ErrOfferExhausted) {
		t.Fatalf("exhausted offer error = %v, want ErrOfferExhausted", err)
	}
}

func TestBeginProofRejectsSecondActiveChallenge(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	first := mustChallenge(t, r, "offer-1")
	if first.Challenge == "" || first.OfferID != "offer-1" {
		t.Fatalf("challenge = %+v, want offer-1 with a value", first)
	}
	if _, err := r.BeginProof("offer-1"); !errors.Is(err, impl.ErrChallengeActive) {
		t.Fatalf("second challenge error = %v, want ErrChallengeActive", err)
	}
	if offer, ok := r.LookupOffer("offer-1"); !ok || offer.State != impl.OfferPending || offer.Issues != 0 {
		t.Fatalf("offer after challenge = %+v/%v, want untouched pending offer", offer, ok)
	}
}

func TestRedeemHappyPathIssuesOneCredential(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	issuance := mustRedeemOffer(t, r, "offer-1")
	if issuance.CredentialID == "" || issuance.OfferID != "offer-1" || issuance.CredentialType != "credential-a" {
		t.Fatalf("issuance = %+v, want a credential for offer-1", issuance)
	}
	if !issuance.IssuedAt.Equal(offerNow) {
		t.Fatalf("IssuedAt = %v, want %v", issuance.IssuedAt, offerNow)
	}
	offer, ok := r.LookupOffer("offer-1")
	if !ok || offer.Issues != 1 || offer.Remaining != 1 || offer.State != impl.OfferPending {
		t.Fatalf("offer = %+v/%v, want one issued and one remaining", offer, ok)
	}
	if stats := r.Stats(); stats.Issued != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one issuance and one pending offer", stats)
	}
}

func TestRedeemRequiresChallenge(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	if _, err := r.Redeem("offer-1", offerTxCode, impl.HolderProof{KeyID: offerHolderKey, Signature: "unused"}); !errors.Is(err, impl.ErrChallengeRequired) {
		t.Fatalf("missing challenge error = %v, want ErrChallengeRequired", err)
	}
	if offer, ok := r.LookupOffer("offer-1"); !ok || offer.Issues != 0 || offer.Remaining != 2 {
		t.Fatalf("offer after missing challenge = %+v/%v, want full remaining", offer, ok)
	}
}

func TestRedeemRejectsWrongTransactionCode(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	challenge := mustChallenge(t, r, "offer-1")
	proof := holderProof(offerSecret, "offer-1", challenge.Challenge)
	if _, err := r.Redeem("offer-1", "wrong-transaction", proof); !errors.Is(err, impl.ErrBadTransactionCode) {
		t.Fatalf("wrong transaction code error = %v, want ErrBadTransactionCode", err)
	}
	offer, ok := r.LookupOffer("offer-1")
	if !ok || offer.Issues != 0 || offer.Remaining != 2 || offer.Failures != 1 || offer.State != impl.OfferPending {
		t.Fatalf("offer after wrong code = %+v/%v, want untouched pending offer with one failure", offer, ok)
	}
	if stats := r.Stats(); stats.FailedProofs != 1 || stats.Issued != 0 {
		t.Fatalf("stats = %+v, want one failed proof and no issuance", stats)
	}
}

func TestRedeemRejectsWrongProofSignature(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	challenge := mustChallenge(t, r, "offer-1")
	wrong := holderProof("wrong-secret-0001", "offer-1", challenge.Challenge)
	if _, err := r.Redeem("offer-1", offerTxCode, wrong); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("wrong proof error = %v, want ErrBadProof", err)
	}
	offer, ok := r.LookupOffer("offer-1")
	if !ok || offer.Issues != 0 || offer.Remaining != 2 || offer.Failures != 1 {
		t.Fatalf("offer after wrong proof = %+v/%v, want untouched pending offer", offer, ok)
	}
}

func TestRedeemRejectsMismatchedHolderKey(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	if err := r.RegisterHolderKey("holder-2", "holder-secret-0002"); err != nil {
		t.Fatalf("RegisterHolderKey failed: %v", err)
	}
	mustIssueOffer(t, r, "offer-1")
	challenge := mustChallenge(t, r, "offer-1")
	proof := impl.HolderProof{
		KeyID:     "holder-2",
		Signature: holderSignature("holder-secret-0002", "offer-1", challenge.Challenge),
	}
	if _, err := r.Redeem("offer-1", offerTxCode, proof); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("mismatched holder key error = %v, want ErrBadProof", err)
	}
	if offer, ok := r.LookupOffer("offer-1"); !ok || offer.Issues != 0 {
		t.Fatalf("offer after mismatched key = %+v/%v, want no issuance", offer, ok)
	}
}

func TestRedeemStopsAtIssueCap(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	first := mustRedeemOffer(t, r, "offer-1")
	second := mustRedeemOffer(t, r, "offer-1")
	if first.CredentialID == second.CredentialID {
		t.Fatalf("two issuances share credential id %q", first.CredentialID)
	}
	offer, ok := r.LookupOffer("offer-1")
	if !ok || offer.State != impl.OfferExhausted || offer.Issues != 2 || offer.Remaining != 0 {
		t.Fatalf("offer = %+v/%v, want exhausted after two issues", offer, ok)
	}
	if _, err := r.BeginProof("offer-1"); !errors.Is(err, impl.ErrOfferExhausted) {
		t.Fatalf("BeginProof after cap error = %v, want ErrOfferExhausted", err)
	}
	if _, err := r.Redeem("offer-1", offerTxCode, impl.HolderProof{KeyID: offerHolderKey}); !errors.Is(err, impl.ErrOfferExhausted) {
		t.Fatalf("Redeem after cap error = %v, want ErrOfferExhausted", err)
	}
}

func TestPendingOfferBudgetAndWithdrawFreesSlot(t *testing.T) {
	cfg := offerConfig()
	cfg.MaxPendingOffers = 1
	r := newRedeemer(cfg)
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	if _, err := r.IssueOffer(defaultOfferInput("offer-2")); !errors.Is(err, impl.ErrOfferBudget) {
		t.Fatalf("second pending offer error = %v, want ErrOfferBudget", err)
	}
	if err := r.WithdrawOffer("offer-1"); err != nil {
		t.Fatalf("WithdrawOffer failed: %v", err)
	}
	mustIssueOffer(t, r, "offer-2")
	if err := r.WithdrawOffer("offer-1"); err != nil {
		t.Fatalf("idempotent withdraw failed: %v", err)
	}
	if stats := r.Stats(); stats.Pending != 1 || stats.Offers != 2 {
		t.Fatalf("stats = %+v, want one pending and two offers", stats)
	}
}

func TestWithdrawOfferSemantics(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	if err := r.WithdrawOffer("offer-ghost"); !errors.Is(err, impl.ErrOfferNotFound) {
		t.Fatalf("withdraw unknown offer error = %v, want ErrOfferNotFound", err)
	}
	mustIssueOffer(t, r, "offer-1")
	if err := r.WithdrawOffer("offer-1"); err != nil {
		t.Fatalf("WithdrawOffer failed: %v", err)
	}
	if err := r.WithdrawOffer("offer-1"); err != nil {
		t.Fatalf("idempotent withdraw failed: %v", err)
	}
	if _, err := r.BeginProof("offer-1"); !errors.Is(err, impl.ErrOfferWithdrawn) {
		t.Fatalf("BeginProof on withdrawn offer error = %v, want ErrOfferWithdrawn", err)
	}
	if _, err := r.Redeem("offer-1", offerTxCode, impl.HolderProof{KeyID: offerHolderKey}); !errors.Is(err, impl.ErrOfferWithdrawn) {
		t.Fatalf("Redeem on withdrawn offer error = %v, want ErrOfferWithdrawn", err)
	}
	if stats := r.Stats(); stats.Withdrawn != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one withdrawn and no pending", stats)
	}
}

func TestConcurrentIssueOfferRespectsBudget(t *testing.T) {
	cfg := offerConfig()
	cfg.MaxPendingOffers = 4
	r := newRedeemer(cfg)
	mustRegisterHolder(t, r)
	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("offer-%02d", i)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := r.IssueOffer(defaultOfferInput(id))
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrOfferBudget) {
			t.Fatalf("losing offer error = %v, want ErrOfferBudget", err)
		}
	}
	if successes != 4 {
		t.Fatalf("successful offers = %d, want 4", successes)
	}
	if stats := r.Stats(); stats.Offers != 4 || stats.Pending != 4 {
		t.Fatalf("stats = %+v, want four pending offers", stats)
	}
}

func TestSnapshotRestorePreservesOffersAndChallenge(t *testing.T) {
	r := newRedeemer(offerConfig())
	mustRegisterHolder(t, r)
	mustIssueOffer(t, r, "offer-1")
	challenge := mustChallenge(t, r, "offer-1")
	mustIssueOffer(t, r, "offer-2")
	issued := mustRedeemOffer(t, r, "offer-2")
	mustIssueOffer(t, r, "offer-3")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if strings.Contains(string(data), offerTxCode) {
		t.Fatal("snapshot contains the plaintext transaction code")
	}
	if strings.Contains(string(data), offerSecret) {
		t.Fatal("snapshot contains a holder secret")
	}
	restored := impl.NewCredentialOfferRedeemer(impl.OfferConfig{})
	restored.SetNow(offerNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if err := restored.RegisterHolderKey(offerHolderKey, offerSecret); err != nil {
		t.Fatalf("re-register holder key failed: %v", err)
	}
	issuance, err := restored.Redeem("offer-1", offerTxCode, holderProof(offerSecret, "offer-1", challenge.Challenge))
	if err != nil {
		t.Fatalf("redeem restored offer failed: %v", err)
	}
	if issuance.CredentialID == issued.CredentialID {
		t.Fatalf("restored issuance reused credential id %q", issuance.CredentialID)
	}
	offer, ok := restored.LookupOffer("offer-2")
	if !ok || offer.Issues != 1 || offer.Remaining != 1 {
		t.Fatalf("restored offer-2 = %+v/%v, want one issued and one remaining", offer, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if offer, ok := restored.LookupOffer("offer-3"); !ok || offer.State != impl.OfferPending || offer.Issues != 0 {
		t.Fatalf("offer-3 after malformed restore = %+v/%v, want untouched pending offer", offer, ok)
	}
}
