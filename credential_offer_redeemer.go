package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while issuing and redeeming pre-authorized credential offers.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidKey         = errors.New("invalid holder key")
	ErrUnknownHolderKey   = errors.New("unknown holder key")
	ErrOfferExists        = errors.New("offer already exists")
	ErrOfferNotFound      = errors.New("offer not found")
	ErrOfferBudget        = errors.New("pending offer budget exhausted")
	ErrOfferExhausted     = errors.New("offer exhausted")
	ErrOfferWithdrawn     = errors.New("offer withdrawn")
	ErrChallengeActive    = errors.New("proof challenge already active")
	ErrChallengeRequired  = errors.New("proof challenge required")
	ErrChallengeMismatch  = errors.New("proof challenge mismatch")
	ErrBadTransactionCode = errors.New("bad transaction code")
	ErrBadProof           = errors.New("bad holder proof")
	ErrBadSnapshot        = errors.New("malformed offer snapshot")
)

// OfferState is the state of one credential offer.
type OfferState string

const (
	OfferPending   OfferState = "pending"
	OfferExhausted OfferState = "exhausted"
	OfferWithdrawn OfferState = "withdrawn"
)

const (
	snapshotMagic   = "gsb/batch62-go-safety-auth-13/credential-offer-redeemer"
	snapshotVersion = 1

	challengeIDPrefix  = "challenge-"
	credentialIDPrefix = "credential-"
	challengeIDWidth   = 12
	credentialIDWidth  = 8

	minHolderSecretBytes = 16
)

// OfferConfig carries the per-offer issuance bound and the pending-offer
// bound. Non-positive values disable the corresponding bound, except
// MaxIssuesPerOffer, which defaults to one.
type OfferConfig struct {
	MaxIssuesPerOffer int
	MaxPendingOffers  int
}

// OfferInput describes one offer to register.
type OfferInput struct {
	OfferID         string
	CredentialType  string
	TransactionCode string
	HolderKeyID     string
}

// CredentialOffer is the public view of one offer.
type CredentialOffer struct {
	OfferID        string
	CredentialType string
	HolderKeyID    string
	State          OfferState
	Issues         int
	Remaining      int
	Failures       int
	CreatedAt      time.Time
}

// ProofChallenge is one single-use holder proof challenge.
type ProofChallenge struct {
	OfferID   string
	Challenge string
	IssuedAt  time.Time
}

// HolderProof carries the holder key identifier and its proof signature.
type HolderProof struct {
	KeyID     string
	Signature string
}

// Issuance is one credential issued from an offer.
type Issuance struct {
	CredentialID   string
	OfferID        string
	CredentialType string
	IssuedAt       time.Time
}

// OfferStats reports offer and issuance accounting.
type OfferStats struct {
	Offers       int
	Pending      int
	Exhausted    int
	Withdrawn    int
	Issued       int
	FailedProofs int
}

type holderKeyRecord struct {
	secret string
}

type challengeRecord struct {
	value    string
	issuedAt time.Time
	consumed bool
}

type offerRecord struct {
	offerID        string
	credentialType string
	holderKeyID    string
	state          OfferState
	txDigest       []byte
	maxIssues      int
	issues         int
	remaining      int
	failures       int
	createdAt      time.Time
	challenge      *challengeRecord
}

// CredentialOfferRedeemer owns holder keys, offers, challenges and issued
// credential identifiers.
type CredentialOfferRedeemer struct {
	cfg OfferConfig
	now time.Time
	mu  sync.Mutex

	keys          map[string]*holderKeyRecord
	offers        map[string]*offerRecord
	challengeSeq  uint64
	credentialSeq uint64
	issuedTotal   int
	failedTotal   int
}

// NewCredentialOfferRedeemer builds an empty redeemer with the given config.
func NewCredentialOfferRedeemer(cfg OfferConfig) *CredentialOfferRedeemer {
	return &CredentialOfferRedeemer{
		cfg:    cfg,
		keys:   make(map[string]*holderKeyRecord),
		offers: make(map[string]*offerRecord),
	}
}

// Config returns the bounds the redeemer was built with.
func (r *CredentialOfferRedeemer) Config() OfferConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for challenge and issuance timestamps.
func (r *CredentialOfferRedeemer) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

func (r *CredentialOfferRedeemer) currentTime() time.Time {
	if r.now.IsZero() {
		return time.Now().UTC()
	}
	return r.now
}

func normalizeIssueCap(cfg OfferConfig) int {
	if cfg.MaxIssuesPerOffer <= 0 {
		return 1
	}
	return cfg.MaxIssuesPerOffer
}

// RegisterHolderKey adds or atomically replaces one holder key.
func (r *CredentialOfferRedeemer) RegisterHolderKey(keyID, secret string) error {
	if strings.TrimSpace(keyID) == "" || len(secret) < minHolderSecretBytes {
		return ErrInvalidKey
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys == nil {
		r.keys = make(map[string]*holderKeyRecord)
	}
	r.keys[keyID] = &holderKeyRecord{secret: secret}
	return nil
}

// RevokeHolderKey removes one holder key.
func (r *CredentialOfferRedeemer) RevokeHolderKey(keyID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.keys[keyID]; !ok {
		return ErrUnknownHolderKey
	}
	delete(r.keys, keyID)
	return nil
}

// IssueOffer registers one pre-authorized credential offer.
func (r *CredentialOfferRedeemer) IssueOffer(input OfferInput) (CredentialOffer, error) {
	if strings.TrimSpace(input.OfferID) == "" ||
		strings.TrimSpace(input.CredentialType) == "" ||
		strings.TrimSpace(input.TransactionCode) == "" ||
		strings.TrimSpace(input.HolderKeyID) == "" {
		return CredentialOffer{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.keys[input.HolderKeyID]; !ok {
		return CredentialOffer{}, ErrUnknownHolderKey
	}
	if _, exists := r.offers[input.OfferID]; exists {
		return CredentialOffer{}, ErrOfferExists
	}

	maxIssues := normalizeIssueCap(r.cfg)
	if r.cfg.MaxPendingOffers > 0 {
		pending := 0
		for _, offer := range r.offers {
			if offer.state == OfferPending {
				pending++
			}
		}
		if pending >= r.cfg.MaxPendingOffers {
			return CredentialOffer{}, ErrOfferBudget
		}
	}

	digest := sha256.Sum256([]byte(input.TransactionCode))
	offer := &offerRecord{
		offerID:        input.OfferID,
		credentialType: input.CredentialType,
		holderKeyID:    input.HolderKeyID,
		state:          OfferPending,
		txDigest:       digest[:],
		maxIssues:      maxIssues,
		issues:         0,
		remaining:      maxIssues,
		createdAt:      r.currentTime(),
	}
	r.offers[input.OfferID] = offer
	return r.publicOffer(offer), nil
}

func (r *CredentialOfferRedeemer) publicOffer(offer *offerRecord) CredentialOffer {
	return CredentialOffer{
		OfferID:        offer.offerID,
		CredentialType: offer.credentialType,
		HolderKeyID:    offer.holderKeyID,
		State:          offer.state,
		Issues:         offer.issues,
		Remaining:      offer.remaining,
		Failures:       offer.failures,
		CreatedAt:      offer.createdAt,
	}
}

// LookupOffer returns the public view of one offer.
func (r *CredentialOfferRedeemer) LookupOffer(offerID string) (CredentialOffer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	offer, ok := r.offers[offerID]
	if !ok {
		return CredentialOffer{}, false
	}
	return r.publicOffer(offer), true
}

// BeginProof issues a single-use challenge for one offer.
func (r *CredentialOfferRedeemer) BeginProof(offerID string) (ProofChallenge, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	offer, ok := r.offers[offerID]
	if !ok {
		return ProofChallenge{}, ErrOfferNotFound
	}
	switch offer.state {
	case OfferExhausted:
		return ProofChallenge{}, ErrOfferExhausted
	case OfferWithdrawn:
		return ProofChallenge{}, ErrOfferWithdrawn
	}

	if offer.challenge != nil && !offer.challenge.consumed {
		return ProofChallenge{}, ErrChallengeActive
	}

	r.challengeSeq++
	challenge := &challengeRecord{
		value:    fmt.Sprintf("%s%0*d", challengeIDPrefix, challengeIDWidth, r.challengeSeq),
		issuedAt: r.currentTime(),
	}
	offer.challenge = challenge
	return ProofChallenge{
		OfferID:   offer.offerID,
		Challenge: challenge.value,
		IssuedAt:  challenge.issuedAt,
	}, nil
}

func decodeProofSignature(signature string) ([]byte, error) {
	if raw, err := base64.RawURLEncoding.DecodeString(signature); err == nil {
		return raw, nil
	}
	if raw, err := base64.URLEncoding.DecodeString(signature); err == nil {
		return raw, nil
	}
	return base64.StdEncoding.DecodeString(signature)
}

// proofMatches reports whether the proof is a valid HMAC-SHA256 over
// offerID+"\n"+challengeValue signed with the key currently bound to the offer.
// The caller must hold r.mu.
func (r *CredentialOfferRedeemer) proofMatches(offer *offerRecord, challengeValue string, proof HolderProof) bool {
	if proof.KeyID != offer.holderKeyID {
		return false
	}
	key, ok := r.keys[offer.holderKeyID]
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, []byte(key.secret))
	mac.Write([]byte(offer.offerID + "\n" + challengeValue))
	expected := mac.Sum(nil)

	provided, err := decodeProofSignature(proof.Signature)
	if err != nil {
		return false
	}
	return hmac.Equal(expected, provided)
}

// Redeem validates the transaction code and holder proof and issues one
// credential.
func (r *CredentialOfferRedeemer) Redeem(offerID, transactionCode string, proof HolderProof) (Issuance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	offer, ok := r.offers[offerID]
	if !ok {
		return Issuance{}, ErrOfferNotFound
	}
	switch offer.state {
	case OfferExhausted:
		return Issuance{}, ErrOfferExhausted
	case OfferWithdrawn:
		return Issuance{}, ErrOfferWithdrawn
	}

	challenge := offer.challenge
	if challenge == nil {
		return Issuance{}, ErrChallengeRequired
	}
	if challenge.consumed {
		// The latest challenge is already spent. A proof that still
		// authenticates against it is a replay of the same challenge.
		if r.proofMatches(offer, challenge.value, proof) {
			return Issuance{}, ErrChallengeMismatch
		}
		return Issuance{}, ErrChallengeRequired
	}

	codeDigest := sha256.Sum256([]byte(transactionCode))
	if !hmac.Equal(offer.txDigest, codeDigest[:]) {
		challenge.consumed = true
		offer.failures++
		r.failedTotal++
		return Issuance{}, ErrBadTransactionCode
	}

	if !r.proofMatches(offer, challenge.value, proof) {
		challenge.consumed = true
		offer.failures++
		r.failedTotal++
		return Issuance{}, ErrBadProof
	}

	// Single locked critical section: invalidate the challenge, advance the
	// issuance counters and allocate the next credential number atomically.
	challenge.consumed = true
	offer.issues++
	offer.remaining--
	r.credentialSeq++
	r.issuedTotal++
	if offer.issues >= offer.maxIssues {
		offer.state = OfferExhausted
	}

	return Issuance{
		CredentialID:   fmt.Sprintf("%s%0*d", credentialIDPrefix, credentialIDWidth, r.credentialSeq),
		OfferID:        offer.offerID,
		CredentialType: offer.credentialType,
		IssuedAt:       r.currentTime(),
	}, nil
}

// WithdrawOffer retires one pending offer.
func (r *CredentialOfferRedeemer) WithdrawOffer(offerID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	offer, ok := r.offers[offerID]
	if !ok {
		return ErrOfferNotFound
	}
	switch offer.state {
	case OfferExhausted:
		return ErrOfferExhausted
	case OfferWithdrawn:
		return nil
	default:
		offer.state = OfferWithdrawn
		if offer.challenge != nil {
			offer.challenge.consumed = true
		}
		return nil
	}
}

// Stats reports offer and issuance accounting.
func (r *CredentialOfferRedeemer) Stats() OfferStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := OfferStats{
		Offers:       len(r.offers),
		Issued:       r.issuedTotal,
		FailedProofs: r.failedTotal,
	}
	for _, offer := range r.offers {
		switch offer.state {
		case OfferPending:
			stats.Pending++
		case OfferExhausted:
			stats.Exhausted++
		case OfferWithdrawn:
			stats.Withdrawn++
		}
	}
	return stats
}

type snapshotFile struct {
	Magic         string          `json:"magic"`
	Version       int             `json:"version"`
	Config        OfferConfig     `json:"config"`
	ChallengeSeq  uint64          `json:"challenge_seq"`
	CredentialSeq uint64          `json:"credential_seq"`
	IssuedTotal   int             `json:"issued_total"`
	FailedTotal   int             `json:"failed_proof_total"`
	Offers        []snapshotOffer `json:"offers"`
}

type snapshotOffer struct {
	OfferID        string             `json:"offer_id"`
	CredentialType string             `json:"credential_type"`
	HolderKeyID    string             `json:"holder_key_id"`
	State          string             `json:"state"`
	TxDigest       string             `json:"tx_digest"`
	MaxIssues      int                `json:"max_issues"`
	Issues         int                `json:"issues"`
	Remaining      int                `json:"remaining"`
	Failures       int                `json:"failures"`
	CreatedAt      time.Time          `json:"created_at"`
	Challenge      *snapshotChallenge `json:"challenge,omitempty"`
}

type snapshotChallenge struct {
	Value    string    `json:"value"`
	IssuedAt time.Time `json:"issued_at"`
	Consumed bool      `json:"consumed"`
}

// Snapshot exports offers, digests, challenges and issuance counters.
// Holder keys are never serialized.
func (r *CredentialOfferRedeemer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	file := snapshotFile{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Config:        r.cfg,
		ChallengeSeq:  r.challengeSeq,
		CredentialSeq: r.credentialSeq,
		IssuedTotal:   r.issuedTotal,
		FailedTotal:   r.failedTotal,
		Offers:        make([]snapshotOffer, 0, len(r.offers)),
	}

	offerIDs := make([]string, 0, len(r.offers))
	for offerID := range r.offers {
		offerIDs = append(offerIDs, offerID)
	}
	sort.Strings(offerIDs)

	for _, offerID := range offerIDs {
		offer := r.offers[offerID]
		entry := snapshotOffer{
			OfferID:        offer.offerID,
			CredentialType: offer.credentialType,
			HolderKeyID:    offer.holderKeyID,
			State:          string(offer.state),
			TxDigest:       hex.EncodeToString(offer.txDigest),
			MaxIssues:      offer.maxIssues,
			Issues:         offer.issues,
			Remaining:      offer.remaining,
			Failures:       offer.failures,
			CreatedAt:      offer.createdAt,
		}
		if offer.challenge != nil {
			entry.Challenge = &snapshotChallenge{
				Value:    offer.challenge.value,
				IssuedAt: offer.challenge.issuedAt,
				Consumed: offer.challenge.consumed,
			}
		}
		file.Offers = append(file.Offers, entry)
	}

	return json.Marshal(file)
}

// Restore replaces the whole redeemer state from a snapshot. Holder keys are
// not part of the snapshot and must be registered again afterwards.
func (r *CredentialOfferRedeemer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restoredOffers := make(map[string]*offerRecord, len(file.Offers))
	for _, entry := range file.Offers {
		if entry.OfferID == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := restoredOffers[entry.OfferID]; duplicated {
			return ErrBadSnapshot
		}

		state := OfferState(entry.State)
		switch state {
		case OfferPending, OfferExhausted, OfferWithdrawn:
		default:
			return ErrBadSnapshot
		}

		digest, err := hex.DecodeString(entry.TxDigest)
		if err != nil || len(digest) != sha256.Size {
			return ErrBadSnapshot
		}
		if entry.MaxIssues <= 0 || entry.Issues < 0 || entry.Remaining < 0 || entry.Failures < 0 {
			return ErrBadSnapshot
		}
		if entry.Issues+entry.Remaining != entry.MaxIssues {
			return ErrBadSnapshot
		}
		if state == OfferExhausted && (entry.Issues != entry.MaxIssues || entry.Remaining != 0) {
			return ErrBadSnapshot
		}
		if state == OfferPending && entry.Issues >= entry.MaxIssues {
			return ErrBadSnapshot
		}

		record := &offerRecord{
			offerID:        entry.OfferID,
			credentialType: entry.CredentialType,
			holderKeyID:    entry.HolderKeyID,
			state:          state,
			txDigest:       digest,
			maxIssues:      entry.MaxIssues,
			issues:         entry.Issues,
			remaining:      entry.Remaining,
			failures:       entry.Failures,
			createdAt:      entry.CreatedAt,
		}
		if entry.Challenge != nil {
			if entry.Challenge.Value == "" {
				return ErrBadSnapshot
			}
			record.challenge = &challengeRecord{
				value:    entry.Challenge.Value,
				issuedAt: entry.Challenge.IssuedAt,
				consumed: entry.Challenge.Consumed,
			}
		}
		restoredOffers[entry.OfferID] = record
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = file.Config
	r.offers = restoredOffers
	r.keys = make(map[string]*holderKeyRecord)
	r.challengeSeq = file.ChallengeSeq
	r.credentialSeq = file.CredentialSeq
	r.issuedTotal = file.IssuedTotal
	r.failedTotal = file.FailedTotal
	return nil
}
