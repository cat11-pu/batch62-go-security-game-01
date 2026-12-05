package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering unverified accounts and reclaiming them
// after mailbox control verification.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrInvalidEmail         = errors.New("invalid email")
	ErrEmailTaken           = errors.New("email already verified")
	ErrAccountNotFound      = errors.New("account not found")
	ErrAccountDormant       = errors.New("account dormant")
	ErrAccountReclaimed     = errors.New("account reclaimed")
	ErrAlreadyVerified      = errors.New("account already verified")
	ErrCredentialExists     = errors.New("credential already exists")
	ErrCredentialInvalid    = errors.New("credential invalid")
	ErrChannelExists        = errors.New("recovery channel already exists")
	ErrSessionBudget        = errors.New("session budget exhausted")
	ErrSessionInvalid       = errors.New("session invalid")
	ErrVerificationNotFound = errors.New("verification not found")
	ErrVerificationUsed     = errors.New("verification already used")
	ErrVerificationExpired  = errors.New("verification expired")
	ErrVerificationBudget   = errors.New("verification budget exhausted")
	ErrEmailMismatch        = errors.New("verification email mismatch")
	ErrBadVerification      = errors.New("bad verification code")
	ErrBadSnapshot          = errors.New("malformed account snapshot")
)

// AccountState is the state of one account.
type AccountState string

const (
	AccountUnverified AccountState = "unverified"
	AccountDormant    AccountState = "dormant"
	AccountVerified   AccountState = "verified"
	AccountReclaimed  AccountState = "reclaimed"
)

// ReclaimConfig carries the dormancy delay, verification lifetime and the
// session and pending-verification bounds. Non-positive bounds are unlimited.
type ReclaimConfig struct {
	DormantAfter            time.Duration
	VerificationTTL         time.Duration
	MaxSessionsPerAccount   int
	MaxPendingVerifications int
}

// Account is the public view of one account.
type Account struct {
	AccountID  string
	Email      string
	State      AccountState
	Generation int
	CreatedAt  time.Time
	VerifiedAt time.Time
}

// Verification is one single-use mailbox control assertion.
type Verification struct {
	VerificationID string
	Email          string
	Code           string
	IssuedAt       time.Time
	ExpiresAt      time.Time
	Used           bool
}

// RecoveryChannel is one recovery destination bound to an account.
type RecoveryChannel struct {
	ChannelID   string
	Destination string
}

// AccountSession is one session opened for an account.
type AccountSession struct {
	SessionID string
	AccountID string
	IssuedAt  time.Time
}

// AccountStats reports account, credential, channel and session accounting.
type AccountStats struct {
	Accounts       int
	Unverified     int
	Dormant        int
	Verified       int
	Reclaimed      int
	ActiveSessions int
	Credentials    int
	Channels       int
	Verifications  int
}

// UnverifiedAccountReclaimer owns accounts, credential digests, recovery
// channels, sessions and mailbox verification assertions.
type UnverifiedAccountReclaimer struct {
	cfg ReclaimConfig
	now time.Time
	mu  sync.Mutex
}

// NewUnverifiedAccountReclaimer builds an empty reclaimer with the given
// config.
func NewUnverifiedAccountReclaimer(cfg ReclaimConfig) *UnverifiedAccountReclaimer {
	return &UnverifiedAccountReclaimer{cfg: cfg}
}

// Config returns the limits the reclaimer was built with.
func (r *UnverifiedAccountReclaimer) Config() ReclaimConfig {
	return r.cfg
}

// SetNow moves the module clock used for dormancy and verification deadlines.
func (r *UnverifiedAccountReclaimer) SetNow(now time.Time) {
	r.now = now
}

// Register creates one unverified account for the normalized email.
func (r *UnverifiedAccountReclaimer) Register(email string) (Account, error) {
	return Account{}, errNotImplemented
}

// LookupAccount returns one account by identifier.
func (r *UnverifiedAccountReclaimer) LookupAccount(accountID string) (Account, bool) {
	return Account{}, false
}

// AddCredential attaches one credential to an account.
func (r *UnverifiedAccountReclaimer) AddCredential(accountID, credentialID, secret string) error {
	return errNotImplemented
}

// VerifyCredential checks one credential without changing account state.
func (r *UnverifiedAccountReclaimer) VerifyCredential(accountID, credentialID, secret string) error {
	return errNotImplemented
}

// AddRecoveryChannel attaches one recovery destination to an account.
func (r *UnverifiedAccountReclaimer) AddRecoveryChannel(accountID, channelID, destination string) error {
	return errNotImplemented
}

// RecoveryChannels returns the still valid recovery channels of an account.
func (r *UnverifiedAccountReclaimer) RecoveryChannels(accountID string) ([]RecoveryChannel, error) {
	return nil, errNotImplemented
}

// OpenSession creates one session for an account.
func (r *UnverifiedAccountReclaimer) OpenSession(accountID string) (AccountSession, error) {
	return AccountSession{}, errNotImplemented
}

// ValidateSession returns one active session.
func (r *UnverifiedAccountReclaimer) ValidateSession(sessionID string) (AccountSession, error) {
	return AccountSession{}, errNotImplemented
}

// RevokeSession retires one active session.
func (r *UnverifiedAccountReclaimer) RevokeSession(sessionID string) error {
	return errNotImplemented
}

// IssueVerification creates one single-use mailbox verification assertion.
func (r *UnverifiedAccountReclaimer) IssueVerification(email string) (Verification, error) {
	return Verification{}, errNotImplemented
}

// VerifyEmail proves control of the mailbox and reclaims every unverified
// account bound to that mailbox.
func (r *UnverifiedAccountReclaimer) VerifyEmail(accountID, verificationID, code string) (Account, error) {
	return Account{}, errNotImplemented
}

// Sweep moves expired unverified accounts into dormancy.
func (r *UnverifiedAccountReclaimer) Sweep() int {
	return 0
}

// Stats reports account, credential, channel and session counters.
func (r *UnverifiedAccountReclaimer) Stats() AccountStats {
	return AccountStats{}
}

// Snapshot exports accounts, credentials, channels, sessions and assertions.
func (r *UnverifiedAccountReclaimer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reclaimer state from a snapshot.
func (r *UnverifiedAccountReclaimer) Restore(data []byte) error {
	return errNotImplemented
}
