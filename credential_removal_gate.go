package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrAccountExists      = errors.New("account already exists")
	ErrAccountNotFound    = errors.New("account not found")
	ErrCredentialExists   = errors.New("credential already exists")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrRequestConflict    = errors.New("removal request conflicts with an existing request")
	ErrRequestNotFound    = errors.New("removal request not found")
	ErrGrantInvalid       = errors.New("reauthentication grant is invalid")
	ErrGrantBudget        = errors.New("reauthentication grant budget exhausted")
	ErrLastFactor         = errors.New("removal would leave no strong factor or recovery channel")
	ErrBadSnapshot        = errors.New("malformed removal gate snapshot")
)

// CredentialKind classifies one credential in an account.
type CredentialKind string

const (
	KindPasskey      CredentialKind = "passkey"
	KindSecurityKey  CredentialKind = "security_key"
	KindPassword     CredentialKind = "password"
	KindRecoveryCode CredentialKind = "recovery_code"
)

// GateConfig bounds the unconsumed reauthentication grants kept per account. A
// non-positive value means no bound.
type GateConfig struct {
	MaxActiveGrants int
}

// Credential is one removable authentication factor.
type Credential struct {
	CredentialID string
	Kind         CredentialKind
	Verified     bool
}

// AccountSummary reports the credential strength mix of one account.
type AccountSummary struct {
	AccountID        string
	Credentials      int
	Strong           int
	Weak             int
	VerifiedRecovery int
}

// RemovalRequest is one pending multi-credential removal.
type RemovalRequest struct {
	RequestID     string
	AccountID     string
	CredentialIDs []string
}

// RemovalResult is the durable outcome of an approved removal.
type RemovalResult struct {
	RequestID        string
	AccountID        string
	Removed          []string
	Strong           int
	Weak             int
	VerifiedRecovery int
	Approved         bool
}

// GateStats reports accounts, grants, requests and outcomes.
type GateStats struct {
	Accounts        int
	ActiveGrants    int
	PendingRemovals int
	Approved        int
	Rejected        int
}

// CredentialRemovalGate owns account credential sets, reauthentication grants
// and removal transactions.
type CredentialRemovalGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewCredentialRemovalGate builds an empty gate with the given grant budget.
func NewCredentialRemovalGate(cfg GateConfig) *CredentialRemovalGate {
	return &CredentialRemovalGate{cfg: cfg}
}

// Config returns the grant budget the gate was built with.
func (g *CredentialRemovalGate) Config() GateConfig {
	return g.cfg
}

// CreateAccount registers an empty account.
func (g *CredentialRemovalGate) CreateAccount(accountID string) error {
	return errNotImplemented
}

// AddCredential adds one credential to an existing account.
func (g *CredentialRemovalGate) AddCredential(accountID, credentialID string, kind CredentialKind, verified bool) error {
	return errNotImplemented
}

// AccountSummary reports the credential mix of one account.
func (g *CredentialRemovalGate) AccountSummary(accountID string) (AccountSummary, error) {
	return AccountSummary{}, errNotImplemented
}

// IssueReauthGrant issues a single-use grant after a strong-factor
// reauthentication.
func (g *CredentialRemovalGate) IssueReauthGrant(accountID, credentialID string) (string, error) {
	return "", errNotImplemented
}

// RequestRemoval records one pending removal of a set of credentials.
func (g *CredentialRemovalGate) RequestRemoval(accountID, requestID string, credentialIDs []string) error {
	return errNotImplemented
}

// PendingRequest returns one pending removal request.
func (g *CredentialRemovalGate) PendingRequest(requestID string) (RemovalRequest, bool) {
	return RemovalRequest{}, false
}

// ApproveRemoval commits one pending removal after checking the grant and the
// remaining strength of the account.
func (g *CredentialRemovalGate) ApproveRemoval(requestID, grantID string) (RemovalResult, error) {
	return RemovalResult{}, errNotImplemented
}

// RevokeRequest drops one pending removal request.
func (g *CredentialRemovalGate) RevokeRequest(requestID string) error {
	return errNotImplemented
}

// Stats reports accounts, grants, pending requests and outcomes.
func (g *CredentialRemovalGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports accounts, credentials, grants, pending requests and
// approved results.
func (g *CredentialRemovalGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *CredentialRemovalGate) Restore(data []byte) error {
	return errNotImplemented
}
