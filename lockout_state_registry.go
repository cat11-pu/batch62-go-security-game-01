package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// LockoutStateRegistry keeps failure counters per subject and per source,
// derives locks from them and issues one-time subject unlock credentials.
type LockoutStateRegistry struct {
	cfg LockoutConfig
	mu  sync.Mutex
}

// NewLockoutStateRegistry builds an empty registry with the given thresholds
// and tracking budgets.
func NewLockoutStateRegistry(cfg LockoutConfig) *LockoutStateRegistry {
	return &LockoutStateRegistry{cfg: cfg}
}

// Config returns the thresholds and budgets the registry was built with.
func (r *LockoutStateRegistry) Config() LockoutConfig {
	return r.cfg
}

// SetThresholds replaces both thresholds. Existing counters are not
// recomputed.
func (r *LockoutStateRegistry) SetThresholds(subjectThreshold, sourceThreshold int) error {
	return errNotImplemented
}

// RecordFailure increments both counters of a pair atomically.
func (r *LockoutStateRegistry) RecordFailure(subjectID, sourceID string) (FailureVerdict, error) {
	return FailureVerdict{}, errNotImplemented
}

// CheckAccess reports whether the pair is currently allowed to authenticate.
func (r *LockoutStateRegistry) CheckAccess(subjectID, sourceID string) (AccessDecision, error) {
	return AccessDecision{}, errNotImplemented
}

// AuthenticateSuccess clears the subject dimension of a pair after a
// successful authentication.
func (r *LockoutStateRegistry) AuthenticateSuccess(subjectID, sourceID string) error {
	return errNotImplemented
}

// IssueUnlockCredential issues one single-use subject unlock credential.
func (r *LockoutStateRegistry) IssueUnlockCredential(subjectID string) (string, error) {
	return "", errNotImplemented
}

// UnlockSubject consumes one unlock credential and clears the subject lock and
// counters.
func (r *LockoutStateRegistry) UnlockSubject(subjectID, credential string) error {
	return errNotImplemented
}

// ClearSource resets the counter and lock of one source.
func (r *LockoutStateRegistry) ClearSource(sourceID string) error {
	return errNotImplemented
}

// Counts returns the counters and lock flags of one pair.
func (r *LockoutStateRegistry) Counts(subjectID, sourceID string) (FailureCounts, bool) {
	return FailureCounts{}, false
}

// Stats reports tracked dimensions, locks and active unlock credentials.
func (r *LockoutStateRegistry) Stats() LockoutStats {
	return LockoutStats{}
}

// Snapshot exports counters, locks, unlock credentials, sequence counters and
// configuration.
func (r *LockoutStateRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *LockoutStateRegistry) Restore(data []byte) error {
	return errNotImplemented
}
