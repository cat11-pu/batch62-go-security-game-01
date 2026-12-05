package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSubjectLocked  = errors.New("subject is locked")
	ErrSourceLocked   = errors.New("source is locked")
	ErrNotLocked      = errors.New("subject is not locked")
	ErrUnlockPending  = errors.New("an unlock credential is already active")
	ErrUnlockInvalid  = errors.New("unlock credential is invalid")
	ErrUnlockConsumed = errors.New("unlock credential already used")
	ErrTrackingBudget = errors.New("tracking budget exhausted")
	ErrSourceUnknown  = errors.New("source unknown")
	ErrBadSnapshot    = errors.New("malformed lockout snapshot")
)

const lockoutSnapshotFormat = "gsb-batch62-go-safety-auth-20-lockout"
const lockoutSnapshotVersion = 1

// LockoutConfig carries the two lock thresholds and the tracking budgets. A
// non-positive budget means no bound.
type LockoutConfig struct {
	SubjectThreshold   int
	SourceThreshold    int
	MaxTrackedSubjects int
	MaxTrackedSources  int
}

// FailureVerdict reports the counters and lock flags after one failure.
type FailureVerdict struct {
	SubjectID     string
	SourceID      string
	SubjectCount  int
	SourceCount   int
	SubjectLocked bool
	SourceLocked  bool
}

// AccessDecision reports whether a pair may authenticate and how much room is
// left on each dimension.
type AccessDecision struct {
	Allowed          bool
	SubjectLocked    bool
	SourceLocked     bool
	SubjectRemaining int
	SourceRemaining  int
}

// FailureCounts is the durable counter view of one subject/source pair.
type FailureCounts struct {
	SubjectID     string
	SourceID      string
	SubjectCount  int
	SourceCount   int
	SubjectLocked bool
	SourceLocked  bool
}

// LockoutStats reports tracked dimensions, locks and active unlock
// credentials.
type LockoutStats struct {
	Subjects      int
	Sources       int
	SubjectLocks  int
	SourceLocks   int
	ActiveUnlocks int
}

type dimensionState struct {
	Count  int  `json:"count"`
	Locked bool `json:"locked"`
}

type credentialState struct {
	Token     string `json:"token"`
	SubjectID string `json:"subject_id"`
	Sequence  uint64 `json:"sequence"`
	Used      bool   `json:"used"`
}

type lockoutSnapshot struct {
	Format                 string                      `json:"format"`
	Version                int                         `json:"version"`
	Config                 LockoutConfig               `json:"config"`
	NextCredentialSequence uint64                      `json:"next_credential_sequence"`
	Subjects               map[string]*dimensionState  `json:"subjects"`
	Sources                map[string]*dimensionState  `json:"sources"`
	Credentials            map[string]*credentialState `json:"credentials"`
}

// LockoutStateRegistry keeps failure counters per subject and per source,
// derives locks from them and issues one-time subject unlock credentials.
type LockoutStateRegistry struct {
	mu                     sync.Mutex
	cfg                    LockoutConfig
	subjects               map[string]*dimensionState
	sources                map[string]*dimensionState
	credentials            map[string]*credentialState
	nextCredentialSequence uint64
}

// NewLockoutStateRegistry builds an empty registry with the given thresholds
// and tracking budgets.
func NewLockoutStateRegistry(cfg LockoutConfig) *LockoutStateRegistry {
	return &LockoutStateRegistry{
		cfg:         cfg,
		subjects:    make(map[string]*dimensionState),
		sources:     make(map[string]*dimensionState),
		credentials: make(map[string]*credentialState),
	}
}

// Config returns the thresholds and budgets the registry was built with.
func (r *LockoutStateRegistry) Config() LockoutConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetThresholds replaces both thresholds. Existing counters are not
// recomputed.
func (r *LockoutStateRegistry) SetThresholds(subjectThreshold, sourceThreshold int) error {
	if subjectThreshold <= 0 || sourceThreshold <= 0 {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg.SubjectThreshold = subjectThreshold
	r.cfg.SourceThreshold = sourceThreshold
	return nil
}

// RecordFailure increments both counters of a pair atomically.
func (r *LockoutStateRegistry) RecordFailure(subjectID, sourceID string) (FailureVerdict, error) {
	if !validIdentifier(subjectID) || !validIdentifier(sourceID) {
		return FailureVerdict{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initializeLocked()

	subject, subjectExists := r.subjects[subjectID]
	source, sourceExists := r.sources[sourceID]

	if !subjectExists && r.cfg.MaxTrackedSubjects > 0 && len(r.subjects) >= r.cfg.MaxTrackedSubjects {
		return FailureVerdict{}, ErrTrackingBudget
	}
	if !sourceExists && r.cfg.MaxTrackedSources > 0 && len(r.sources) >= r.cfg.MaxTrackedSources {
		return FailureVerdict{}, ErrTrackingBudget
	}

	if !subjectExists {
		subject = &dimensionState{}
		r.subjects[subjectID] = subject
	}
	if !sourceExists {
		source = &dimensionState{}
		r.sources[sourceID] = source
	}

	subject.Count++
	source.Count++
	if subject.Count >= r.cfg.SubjectThreshold {
		subject.Locked = true
	}
	if source.Count >= r.cfg.SourceThreshold {
		source.Locked = true
	}

	return FailureVerdict{
		SubjectID:     subjectID,
		SourceID:      sourceID,
		SubjectCount:  subject.Count,
		SourceCount:   source.Count,
		SubjectLocked: subject.Locked,
		SourceLocked:  source.Locked,
	}, nil
}

// CheckAccess reports whether the pair is currently allowed to authenticate.
func (r *LockoutStateRegistry) CheckAccess(subjectID, sourceID string) (AccessDecision, error) {
	if !validIdentifier(subjectID) || !validIdentifier(sourceID) {
		return AccessDecision{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	subject := r.subjects[subjectID]
	source := r.sources[sourceID]

	subjectCount := 0
	sourceCount := 0
	subjectLocked := false
	sourceLocked := false
	if subject != nil {
		subjectCount = subject.Count
		subjectLocked = subject.Locked
	}
	if source != nil {
		sourceCount = source.Count
		sourceLocked = source.Locked
	}

	return AccessDecision{
		Allowed:          !subjectLocked && !sourceLocked,
		SubjectLocked:    subjectLocked,
		SourceLocked:     sourceLocked,
		SubjectRemaining: remainingAttempts(r.cfg.SubjectThreshold, subjectCount),
		SourceRemaining:  remainingAttempts(r.cfg.SourceThreshold, sourceCount),
	}, nil
}

// AuthenticateSuccess clears the subject dimension of a pair after a
// successful authentication.
func (r *LockoutStateRegistry) AuthenticateSuccess(subjectID, sourceID string) error {
	if !validIdentifier(subjectID) || !validIdentifier(sourceID) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	subject := r.subjects[subjectID]
	source := r.sources[sourceID]
	if subject != nil && subject.Locked {
		return ErrSubjectLocked
	}
	if source != nil && source.Locked {
		return ErrSourceLocked
	}

	if subject != nil {
		subject.Count = 0
		subject.Locked = false
	}
	return nil
}

// IssueUnlockCredential issues one single-use subject unlock credential.
func (r *LockoutStateRegistry) IssueUnlockCredential(subjectID string) (string, error) {
	if !validIdentifier(subjectID) {
		return "", ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initializeLocked()

	subject := r.subjects[subjectID]
	if subject == nil || !subject.Locked {
		return "", ErrNotLocked
	}

	for _, credential := range r.credentials {
		if credential.SubjectID == subjectID && !credential.Used {
			return "", ErrUnlockPending
		}
	}

	sequence := r.nextCredentialSequence + 1
	token, err := newCredentialToken(sequence)
	if err != nil {
		return "", err
	}
	r.nextCredentialSequence = sequence
	r.credentials[token] = &credentialState{
		Token:     token,
		SubjectID: subjectID,
		Sequence:  sequence,
	}
	return token, nil
}

// UnlockSubject consumes one unlock credential and clears the subject lock and
// counters.
func (r *LockoutStateRegistry) UnlockSubject(subjectID, credential string) error {
	if !validIdentifier(subjectID) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	storedCredential, exists := r.credentials[credential]
	if !exists {
		return ErrUnlockInvalid
	}
	if storedCredential.SubjectID != subjectID {
		return ErrUnlockInvalid
	}
	if storedCredential.Used {
		return ErrUnlockConsumed
	}

	storedCredential.Used = true
	if subject := r.subjects[subjectID]; subject != nil {
		subject.Count = 0
		subject.Locked = false
	}
	return nil
}

// ClearSource resets the counter and lock of one source.
func (r *LockoutStateRegistry) ClearSource(sourceID string) error {
	if !validIdentifier(sourceID) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	source, exists := r.sources[sourceID]
	if !exists {
		return ErrSourceUnknown
	}

	source.Count = 0
	source.Locked = false
	return nil
}

// Counts returns the counters and lock flags of one pair.
func (r *LockoutStateRegistry) Counts(subjectID, sourceID string) (FailureCounts, bool) {
	if !validIdentifier(subjectID) || !validIdentifier(sourceID) {
		return FailureCounts{}, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	subject, subjectExists := r.subjects[subjectID]
	source, sourceExists := r.sources[sourceID]
	if !subjectExists || !sourceExists {
		return FailureCounts{}, false
	}

	return FailureCounts{
		SubjectID:     subjectID,
		SourceID:      sourceID,
		SubjectCount:  subject.Count,
		SourceCount:   source.Count,
		SubjectLocked: subject.Locked,
		SourceLocked:  source.Locked,
	}, true
}

// Stats reports tracked dimensions, locks and active unlock credentials.
func (r *LockoutStateRegistry) Stats() LockoutStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := LockoutStats{
		Subjects: len(r.subjects),
		Sources:  len(r.sources),
	}
	for _, subject := range r.subjects {
		if subject.Locked {
			stats.SubjectLocks++
		}
	}
	for _, source := range r.sources {
		if source.Locked {
			stats.SourceLocks++
		}
	}
	for _, credential := range r.credentials {
		if !credential.Used {
			stats.ActiveUnlocks++
		}
	}
	return stats
}

// Snapshot exports counters, locks, unlock credentials, sequence counters and
// configuration.
func (r *LockoutStateRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := lockoutSnapshot{
		Format:                 lockoutSnapshotFormat,
		Version:                lockoutSnapshotVersion,
		Config:                 r.cfg,
		NextCredentialSequence: r.nextCredentialSequence,
		Subjects:               r.subjects,
		Sources:                r.sources,
		Credentials:            r.credentials,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole registry state from a snapshot.
func (r *LockoutStateRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var snapshot lockoutSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(snapshot) {
		return ErrBadSnapshot
	}

	r.cfg = snapshot.Config
	r.subjects = snapshot.Subjects
	r.sources = snapshot.Sources
	r.credentials = snapshot.Credentials
	r.nextCredentialSequence = snapshot.NextCredentialSequence
	return nil
}

func (r *LockoutStateRegistry) initializeLocked() {
	if r.subjects == nil {
		r.subjects = make(map[string]*dimensionState)
	}
	if r.sources == nil {
		r.sources = make(map[string]*dimensionState)
	}
	if r.credentials == nil {
		r.credentials = make(map[string]*credentialState)
	}
}

func validIdentifier(identifier string) bool {
	return strings.TrimSpace(identifier) != ""
}

func remainingAttempts(threshold, count int) int {
	remaining := threshold - count
	if remaining < 0 {
		return 0
	}
	return remaining
}

func newCredentialToken(sequence uint64) (string, error) {
	var randomBytes [16]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return "", err
	}
	return "lco_" + strconv.FormatUint(sequence, 10) + "_" + hex.EncodeToString(randomBytes[:]), nil
}

func validSnapshot(snapshot lockoutSnapshot) bool {
	if snapshot.Format != lockoutSnapshotFormat || snapshot.Version != lockoutSnapshotVersion {
		return false
	}
	if snapshot.Subjects == nil || snapshot.Sources == nil || snapshot.Credentials == nil {
		return false
	}
	if !validDimensions(snapshot.Subjects) || !validDimensions(snapshot.Sources) {
		return false
	}

	for token, credential := range snapshot.Credentials {
		if credential == nil || token == "" || credential.Token != token {
			return false
		}
		if !validIdentifier(credential.SubjectID) || credential.Sequence == 0 {
			return false
		}
		if _, exists := snapshot.Subjects[credential.SubjectID]; !exists {
			return false
		}
	}
	return true
}

func validDimensions(dimensions map[string]*dimensionState) bool {
	for identifier, state := range dimensions {
		if !validIdentifier(identifier) || state == nil || state.Count < 0 {
			return false
		}
	}
	return true
}
