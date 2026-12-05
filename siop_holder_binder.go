package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrSubjectUnknown    = errors.New("subject has no registered holder key")
	ErrKeyMismatch       = errors.New("holder key does not match the registration")
	ErrKeyNotRegistered  = errors.New("holder key is not registered for the subject")
	ErrSignatureInvalid  = errors.New("holder signature is invalid")
	ErrChallengeNotFound = errors.New("challenge not found")
	ErrChallengeConsumed = errors.New("challenge already consumed")
	ErrChallengeBudget   = errors.New("challenge budget exhausted")
	ErrChallengeMismatch = errors.New("challenge does not belong to the relying party")
	ErrBadSnapshot       = errors.New("malformed holder binder snapshot")
)

// HolderConfig bounds the number of unconsumed challenges kept for one subject.
// A non-positive value means no bound.
type HolderConfig struct {
	MaxActiveChallenges int
}

// HolderKey is the public key material a subject registers and signs with.
type HolderKey struct {
	KeyID     string
	Algorithm string
	Material  string
}

// HolderRegistration is the stable subject-to-key binding.
type HolderRegistration struct {
	Subject     string
	KeyID       string
	Fingerprint string
	Generation  int
}

// Challenge is one relying-party challenge issued for a subject.
type Challenge struct {
	ChallengeID  string
	Subject      string
	RelyingParty string
	Value        string
	Consumed     bool
}

// SelfIssuedToken is a subject-issued assertion that names the holder key and
// challenge it was built for.
type SelfIssuedToken struct {
	Subject        string
	RelyingParty   string
	ChallengeValue string
	PublicKey      HolderKey
	Signature      string
}

// HolderAssertion is the verified result of one self-issued token.
type HolderAssertion struct {
	Subject      string
	KeyID        string
	Fingerprint  string
	RelyingParty string
	Generation   int
}

// HolderStats reports registrations, challenges and verification counters.
type HolderStats struct {
	Subjects         int
	ActiveChallenges int
	Authenticated    int
	Rejected         int
}

type subjectState struct {
	key         HolderKey
	fingerprint string
	generation  int
	sequence    int
}

// SiopHolderBinder owns holder key registrations and the challenge state used
// to verify self-issued identity tokens.
type SiopHolderBinder struct {
	cfg           HolderConfig
	mu            sync.Mutex
	subjects      map[string]*subjectState
	challenges    map[string]*Challenge
	authenticated int
	rejected      int
}

// NewSiopHolderBinder builds an empty binder with the given challenge budget.
func NewSiopHolderBinder(cfg HolderConfig) *SiopHolderBinder {
	return &SiopHolderBinder{
		cfg:        cfg,
		subjects:   make(map[string]*subjectState),
		challenges: make(map[string]*Challenge),
	}
}

// Config returns the challenge budget the binder was built with.
func (b *SiopHolderBinder) Config() HolderConfig {
	return b.cfg
}

// RegisterHolder records the first holder key for a subject. Registering the
// same key again is accepted.
func (b *SiopHolderBinder) RegisterHolder(subject string, key HolderKey) (HolderRegistration, error) {
	if strings.TrimSpace(subject) == "" {
		return HolderRegistration{}, ErrInvalidRequest
	}
	fingerprint, err := Fingerprint(key)
	if err != nil {
		return HolderRegistration{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if state, ok := b.subjects[subject]; ok {
		if state.fingerprint != fingerprint {
			return HolderRegistration{}, ErrKeyMismatch
		}
		return HolderRegistration{
			Subject:     subject,
			KeyID:       state.key.KeyID,
			Fingerprint: state.fingerprint,
			Generation:  state.generation,
		}, nil
	}

	b.subjects[subject] = &subjectState{
		key:         key,
		fingerprint: fingerprint,
		generation:  1,
	}
	return HolderRegistration{
		Subject:     subject,
		KeyID:       key.KeyID,
		Fingerprint: fingerprint,
		Generation:  1,
	}, nil
}

// RotateHolderKey replaces the registered holder key after proving knowledge of
// the current key.
func (b *SiopHolderBinder) RotateHolderKey(subject string, currentKey, newKey HolderKey) (HolderRegistration, error) {
	if strings.TrimSpace(subject) == "" {
		return HolderRegistration{}, ErrInvalidRequest
	}
	currentFingerprint, err := Fingerprint(currentKey)
	if err != nil {
		return HolderRegistration{}, err
	}
	newFingerprint, err := Fingerprint(newKey)
	if err != nil {
		return HolderRegistration{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.subjects[subject]
	if !ok {
		return HolderRegistration{}, ErrSubjectUnknown
	}
	if state.fingerprint != currentFingerprint {
		return HolderRegistration{}, ErrKeyMismatch
	}
	if newFingerprint == currentFingerprint {
		return HolderRegistration{}, ErrInvalidRequest
	}

	state.key = newKey
	state.fingerprint = newFingerprint
	state.generation++
	for id, challenge := range b.challenges {
		if challenge.Subject == subject && !challenge.Consumed {
			delete(b.challenges, id)
		}
	}
	return HolderRegistration{
		Subject:     subject,
		KeyID:       newKey.KeyID,
		Fingerprint: newFingerprint,
		Generation:  state.generation,
	}, nil
}

// IssueChallenge creates one challenge for a registered subject and relying
// party.
func (b *SiopHolderBinder) IssueChallenge(subject, relyingParty string) (Challenge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.subjects[subject]
	if !ok {
		return Challenge{}, ErrSubjectUnknown
	}
	if strings.TrimSpace(relyingParty) == "" {
		return Challenge{}, ErrInvalidRequest
	}
	if b.cfg.MaxActiveChallenges > 0 && b.activeChallengesLocked(subject) >= b.cfg.MaxActiveChallenges {
		return Challenge{}, ErrChallengeBudget
	}

	state.sequence++
	seed := fmt.Sprintf("%s\n%s\n%d", subject, relyingParty, state.sequence)
	challenge := &Challenge{
		ChallengeID:  "challenge-" + digest("id", seed),
		Subject:      subject,
		RelyingParty: relyingParty,
		Value:        digest("value", seed),
	}
	b.challenges[challenge.ChallengeID] = challenge
	return *challenge, nil
}

// ChallengeStatus returns one challenge by identifier.
func (b *SiopHolderBinder) ChallengeStatus(challengeID string) (Challenge, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	challenge, ok := b.challenges[challengeID]
	if !ok {
		return Challenge{}, false
	}
	return *challenge, true
}

// VerifyToken checks the holder key binding, the challenge and the signature,
// then consumes the challenge.
func (b *SiopHolderBinder) VerifyToken(token SelfIssuedToken) (HolderAssertion, error) {
	if strings.TrimSpace(token.Subject) == "" ||
		strings.TrimSpace(token.RelyingParty) == "" ||
		strings.TrimSpace(token.ChallengeValue) == "" ||
		strings.TrimSpace(token.PublicKey.KeyID) == "" ||
		strings.TrimSpace(token.PublicKey.Material) == "" ||
		strings.TrimSpace(token.Signature) == "" {
		return HolderAssertion{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.subjects[token.Subject]
	if !ok {
		return HolderAssertion{}, ErrSubjectUnknown
	}

	fingerprint, err := Fingerprint(token.PublicKey)
	if err != nil {
		return HolderAssertion{}, ErrInvalidRequest
	}
	if fingerprint != state.fingerprint || token.PublicKey.KeyID != state.key.KeyID {
		b.rejected++
		return HolderAssertion{}, ErrKeyNotRegistered
	}

	var challenge *Challenge
	for _, candidate := range b.challenges {
		if candidate.Subject == token.Subject && candidate.Value == token.ChallengeValue {
			challenge = candidate
			break
		}
	}
	if challenge == nil {
		b.rejected++
		return HolderAssertion{}, ErrChallengeNotFound
	}
	if challenge.Consumed {
		b.rejected++
		return HolderAssertion{}, ErrChallengeConsumed
	}
	if challenge.RelyingParty != token.RelyingParty {
		b.rejected++
		return HolderAssertion{}, ErrChallengeMismatch
	}

	if !validSignature(state.key, token) {
		b.rejected++
		return HolderAssertion{}, ErrSignatureInvalid
	}

	challenge.Consumed = true
	b.authenticated++
	return HolderAssertion{
		Subject:      token.Subject,
		KeyID:        state.key.KeyID,
		Fingerprint:  state.fingerprint,
		RelyingParty: token.RelyingParty,
		Generation:   state.generation,
	}, nil
}

// RevokeSubject removes the registration and every challenge of a subject.
func (b *SiopHolderBinder) RevokeSubject(subject string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subjects[subject]; !ok {
		return ErrSubjectUnknown
	}
	delete(b.subjects, subject)
	for id, challenge := range b.challenges {
		if challenge.Subject == subject {
			delete(b.challenges, id)
		}
	}
	return nil
}

// Stats reports registrations, active challenges and verification counters.
func (b *SiopHolderBinder) Stats() HolderStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := HolderStats{
		Subjects:      len(b.subjects),
		Authenticated: b.authenticated,
		Rejected:      b.rejected,
	}
	for _, challenge := range b.challenges {
		if !challenge.Consumed {
			stats.ActiveChallenges++
		}
	}
	return stats
}

type snapshotState struct {
	Config        HolderConfig               `json:"config"`
	Subjects      map[string]snapshotSubject `json:"subjects"`
	Challenges    []Challenge                `json:"challenges"`
	Authenticated int                        `json:"authenticated"`
	Rejected      int                        `json:"rejected"`
}

type snapshotSubject struct {
	Key         HolderKey `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	Generation  int       `json:"generation"`
	Sequence    int       `json:"sequence"`
}

// Snapshot exports registrations, pending and consumed challenges, sequence
// counters and statistics.
func (b *SiopHolderBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := snapshotState{
		Config:        b.cfg,
		Subjects:      make(map[string]snapshotSubject, len(b.subjects)),
		Challenges:    make([]Challenge, 0, len(b.challenges)),
		Authenticated: b.authenticated,
		Rejected:      b.rejected,
	}
	for subject, record := range b.subjects {
		state.Subjects[subject] = snapshotSubject{
			Key:         record.key,
			Fingerprint: record.fingerprint,
			Generation:  record.generation,
			Sequence:    record.sequence,
		}
	}
	for _, challenge := range b.challenges {
		state.Challenges = append(state.Challenges, *challenge)
	}
	return json.Marshal(state)
}

// Restore replaces the whole binder state from a snapshot.
func (b *SiopHolderBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Subjects == nil || state.Challenges == nil {
		return ErrBadSnapshot
	}

	subjects := make(map[string]*subjectState, len(state.Subjects))
	for subject, record := range state.Subjects {
		if strings.TrimSpace(subject) == "" || record.Fingerprint == "" || record.Generation < 1 {
			return ErrBadSnapshot
		}
		fingerprint, err := Fingerprint(record.Key)
		if err != nil || fingerprint != record.Fingerprint {
			return ErrBadSnapshot
		}
		subjects[subject] = &subjectState{
			key:         record.Key,
			fingerprint: record.Fingerprint,
			generation:  record.Generation,
			sequence:    record.Sequence,
		}
	}

	challenges := make(map[string]*Challenge, len(state.Challenges))
	for _, challenge := range state.Challenges {
		if challenge.ChallengeID == "" || challenge.Value == "" {
			return ErrBadSnapshot
		}
		if _, ok := subjects[challenge.Subject]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := challenges[challenge.ChallengeID]; dup {
			return ErrBadSnapshot
		}
		record := challenge
		challenges[challenge.ChallengeID] = &record
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = state.Config
	b.subjects = subjects
	b.challenges = challenges
	b.authenticated = state.Authenticated
	b.rejected = state.Rejected
	return nil
}

// Fingerprint derives the stable fingerprint of a holder key.
func Fingerprint(key HolderKey) (string, error) {
	if strings.TrimSpace(key.KeyID) == "" || strings.TrimSpace(key.Material) == "" {
		return "", ErrInvalidRequest
	}
	sum := sha256.Sum256([]byte(key.KeyID + "\x00" + key.Algorithm + "\x00" + key.Material))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func (b *SiopHolderBinder) activeChallengesLocked(subject string) int {
	active := 0
	for _, challenge := range b.challenges {
		if challenge.Subject == subject && !challenge.Consumed {
			active++
		}
	}
	return active
}

func digest(kind, seed string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + seed))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func validSignature(key HolderKey, token SelfIssuedToken) bool {
	message := token.Subject + "\n" + token.RelyingParty + "\n" + token.ChallengeValue + "\n" + key.KeyID
	mac := hmac.New(sha256.New, []byte(key.Material))
	mac.Write([]byte(message))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(token.Signature))
}
