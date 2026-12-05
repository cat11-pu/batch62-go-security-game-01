package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-safety-auth-18:credential-removal-gate"
	snapshotVersion = 1
)

// accountState is the mutable credential set of one account.
type accountState struct {
	AccountID   string                 `json:"account_id"`
	Credentials map[string]*Credential `json:"credentials"`
}

// grantState is a single-use reauthentication capability bound to one account.
type grantState struct {
	GrantID      string `json:"grant_id"`
	AccountID    string `json:"account_id"`
	CredentialID string `json:"credential_id"`
	Consumed     bool   `json:"consumed"`
}

// requestState is one recorded removal request waiting for adjudication.
type requestState struct {
	RequestID     string   `json:"request_id"`
	AccountID     string   `json:"account_id"`
	CredentialIDs []string `json:"credential_ids"`
}

// snapshotDoc is the versioned, self-describing wire format of the whole gate.
type snapshotDoc struct {
	Magic    string                   `json:"magic"`
	Version  int                      `json:"version"`
	Config   GateConfig               `json:"config"`
	Rejected int                      `json:"rejected"`
	Accounts map[string]*accountState `json:"accounts"`
	Grants   map[string]*grantState   `json:"grants"`
	Pending  map[string]*requestState `json:"pending"`
	Results  map[string]RemovalResult `json:"results"`
}

// CredentialRemovalGate owns account credential sets, reauthentication grants
// and removal transactions. Every mutating or observing operation takes the
// same mutex, so a commit is an atomic check-and-apply critical section.
type CredentialRemovalGate struct {
	cfg      GateConfig
	mu       sync.Mutex
	accounts map[string]*accountState
	grants   map[string]*grantState
	pending  map[string]*requestState
	results  map[string]RemovalResult
	rejected int
}

// NewCredentialRemovalGate builds an empty gate with the given grant budget.
func NewCredentialRemovalGate(cfg GateConfig) *CredentialRemovalGate {
	return &CredentialRemovalGate{
		cfg:      cfg,
		accounts: make(map[string]*accountState),
		grants:   make(map[string]*grantState),
		pending:  make(map[string]*requestState),
		results:  make(map[string]RemovalResult),
	}
}

// Config returns the grant budget the gate was built with.
func (g *CredentialRemovalGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// CreateAccount registers an empty account.
func (g *CredentialRemovalGate) CreateAccount(accountID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlankID(accountID) {
		return ErrInvalidRequest
	}
	if _, exists := g.accounts[accountID]; exists {
		return ErrAccountExists
	}
	g.accounts[accountID] = &accountState{
		AccountID:   accountID,
		Credentials: make(map[string]*Credential),
	}
	return nil
}

// AddCredential adds one credential to an existing account. Verification state
// is fixed at creation and never changes afterwards.
func (g *CredentialRemovalGate) AddCredential(accountID, credentialID string, kind CredentialKind, verified bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlankID(accountID) {
		return ErrInvalidRequest
	}
	account, ok := g.accounts[accountID]
	if !ok {
		return ErrAccountNotFound
	}
	if isBlankID(credentialID) {
		return ErrInvalidRequest
	}
	if !validCredentialKind(kind) {
		return ErrInvalidRequest
	}
	if _, exists := account.Credentials[credentialID]; exists {
		return ErrCredentialExists
	}
	account.Credentials[credentialID] = &Credential{
		CredentialID: credentialID,
		Kind:         kind,
		Verified:     verified,
	}
	return nil
}

// AccountSummary reports the credential mix of one account.
func (g *CredentialRemovalGate) AccountSummary(accountID string) (AccountSummary, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	account, ok := g.accounts[accountID]
	if !ok {
		return AccountSummary{}, ErrAccountNotFound
	}
	strong, weak, verifiedRecovery := strengthMix(account.Credentials)
	return AccountSummary{
		AccountID:        accountID,
		Credentials:      len(account.Credentials),
		Strong:           strong,
		Weak:             weak,
		VerifiedRecovery: verifiedRecovery,
	}, nil
}

// IssueReauthGrant issues a single-use grant after a strong-factor
// reauthentication.
func (g *CredentialRemovalGate) IssueReauthGrant(accountID, credentialID string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlankID(accountID) {
		return "", ErrInvalidRequest
	}
	account, ok := g.accounts[accountID]
	if !ok {
		return "", ErrAccountNotFound
	}
	credential, ok := account.Credentials[credentialID]
	if !ok {
		return "", ErrCredentialNotFound
	}
	if !isStrongKind(credential.Kind) {
		return "", ErrInvalidRequest
	}
	if g.cfg.MaxActiveGrants > 0 {
		active := 0
		for _, grant := range g.grants {
			if grant.AccountID == accountID && !grant.Consumed {
				active++
			}
		}
		if active >= g.cfg.MaxActiveGrants {
			return "", ErrGrantBudget
		}
	}

	grantID := g.newGrantID()
	g.grants[grantID] = &grantState{
		GrantID:      grantID,
		AccountID:    accountID,
		CredentialID: credentialID,
		Consumed:     false,
	}
	return grantID, nil
}

// RequestRemoval records one pending removal of a set of credentials.
func (g *CredentialRemovalGate) RequestRemoval(accountID, requestID string, credentialIDs []string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlankID(accountID) {
		return ErrInvalidRequest
	}
	account, ok := g.accounts[accountID]
	if !ok {
		return ErrAccountNotFound
	}
	if isBlankID(requestID) {
		return ErrInvalidRequest
	}
	if len(credentialIDs) == 0 {
		return ErrInvalidRequest
	}

	members := make([]string, 0, len(credentialIDs))
	seen := make(map[string]struct{}, len(credentialIDs))
	for _, credentialID := range credentialIDs {
		if isBlankID(credentialID) {
			return ErrInvalidRequest
		}
		if _, duplicate := seen[credentialID]; duplicate {
			return ErrInvalidRequest
		}
		seen[credentialID] = struct{}{}
		members = append(members, credentialID)
	}
	for _, credentialID := range members {
		if _, exists := account.Credentials[credentialID]; !exists {
			return ErrCredentialNotFound
		}
	}

	// A request identity is unique gate-wide. Re-submitting the same account
	// and the same credential set is an idempotent no-op; any divergence is a
	// conflict. This covers both pending and already committed requests.
	if existing, ok := g.pending[requestID]; ok {
		if existing.AccountID != accountID || !sameCredentialSet(existing.CredentialIDs, members) {
			return ErrRequestConflict
		}
		return nil
	}
	if result, ok := g.results[requestID]; ok {
		if result.AccountID != accountID || !sameCredentialSet(result.Removed, members) {
			return ErrRequestConflict
		}
		return nil
	}

	g.pending[requestID] = &requestState{
		RequestID:     requestID,
		AccountID:     accountID,
		CredentialIDs: members,
	}
	return nil
}

// PendingRequest returns one pending removal request.
func (g *CredentialRemovalGate) PendingRequest(requestID string) (RemovalRequest, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, ok := g.pending[requestID]
	if !ok {
		return RemovalRequest{}, false
	}
	return RemovalRequest{
		RequestID:     request.RequestID,
		AccountID:     request.AccountID,
		CredentialIDs: cloneStrings(request.CredentialIDs),
	}, true
}

// ApproveRemoval commits one pending removal after checking the grant and the
// remaining strength of the account. The whole check-and-apply runs under the
// gate mutex, making concurrent adjudications atomic.
func (g *CredentialRemovalGate) ApproveRemoval(requestID, grantID string) (RemovalResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Idempotent replay of a committed request returns the durable result
	// before any grant validation, so a consumed or reused grant never changes
	// the outcome and nothing is counted twice.
	if result, ok := g.results[requestID]; ok {
		return cloneRemovalResult(result), nil
	}

	request, ok := g.pending[requestID]
	if !ok {
		return RemovalResult{}, ErrRequestNotFound
	}

	grant, ok := g.grants[grantID]
	if !ok || grant.Consumed || grant.AccountID != request.AccountID {
		g.rejected++
		return RemovalResult{}, ErrGrantInvalid
	}

	account := g.accounts[request.AccountID]
	removing := make(map[string]struct{}, len(request.CredentialIDs))
	for _, credentialID := range request.CredentialIDs {
		removing[credentialID] = struct{}{}
	}

	// Project the post-removal set from the current committed credential set.
	// Credentials already removed by another committed request are simply
	// absent from the projection.
	remaining := make(map[string]*Credential, len(account.Credentials))
	for credentialID, credential := range account.Credentials {
		if _, drop := removing[credentialID]; !drop {
			remaining[credentialID] = credential
		}
	}
	strong, weak, verifiedRecovery := strengthMix(remaining)
	if strong == 0 && verifiedRecovery == 0 {
		// Keep the request pending and the grant unconsumed.
		g.rejected++
		return RemovalResult{}, ErrLastFactor
	}

	// Commit the whole request in one critical section.
	for _, credentialID := range request.CredentialIDs {
		delete(account.Credentials, credentialID)
	}
	grant.Consumed = true

	result := RemovalResult{
		RequestID:        request.RequestID,
		AccountID:        request.AccountID,
		Removed:          cloneStrings(request.CredentialIDs),
		Strong:           strong,
		Weak:             weak,
		VerifiedRecovery: verifiedRecovery,
		Approved:         true,
	}
	g.results[requestID] = cloneRemovalResult(result)
	delete(g.pending, requestID)
	return cloneRemovalResult(result), nil
}

// RevokeRequest drops one pending removal request. Committed and unknown
// requests are not revocable and report ErrRequestNotFound.
func (g *CredentialRemovalGate) RevokeRequest(requestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.pending[requestID]; !ok {
		return ErrRequestNotFound
	}
	delete(g.pending, requestID)
	return nil
}

// Stats reports accounts, grants, pending requests and outcomes.
func (g *CredentialRemovalGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		Accounts:        len(g.accounts),
		PendingRemovals: len(g.pending),
		Approved:        len(g.results),
		Rejected:        g.rejected,
	}
	for _, grant := range g.grants {
		if !grant.Consumed {
			stats.ActiveGrants++
		}
	}
	return stats
}

// Snapshot exports the complete durable gate state as a versioned JSON payload.
func (g *CredentialRemovalGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := snapshotDoc{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   g.cfg,
		Rejected: g.rejected,
		Accounts: g.accounts,
		Grants:   g.grants,
		Pending:  g.pending,
		Results:  g.results,
	}
	return json.Marshal(doc)
}

// Restore replaces the whole gate state from a snapshot. Any empty,
// unrecognized or inconsistent payload is rejected with ErrBadSnapshot and the
// live state is left untouched.
func (g *CredentialRemovalGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	doc := &snapshotDoc{}
	if err := json.Unmarshal(data, doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(doc); err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = doc.Config
	g.rejected = doc.Rejected
	g.accounts = doc.Accounts
	g.grants = doc.Grants
	g.pending = doc.Pending
	g.results = doc.Results
	return nil
}

// newGrantID mints an unguessable single-use grant identifier.
func (g *CredentialRemovalGate) newGrantID() string {
	for {
		var raw [16]byte
		_, _ = rand.Read(raw[:])
		grantID := "gr_" + hex.EncodeToString(raw[:])
		if _, exists := g.grants[grantID]; !exists {
			return grantID
		}
	}
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

func validCredentialKind(kind CredentialKind) bool {
	switch kind {
	case KindPasskey, KindSecurityKey, KindPassword, KindRecoveryCode:
		return true
	default:
		return false
	}
}

func isStrongKind(kind CredentialKind) bool {
	return kind == KindPasskey || kind == KindSecurityKey
}

// strengthMix classifies every credential in a set. Passkey and security key
// are strong; password and unverified recovery codes are weak; only verified
// recovery codes count as a recovery channel.
func strengthMix(credentials map[string]*Credential) (strong, weak, verifiedRecovery int) {
	for _, credential := range credentials {
		switch credential.Kind {
		case KindPasskey, KindSecurityKey:
			strong++
		case KindRecoveryCode:
			if credential.Verified {
				verifiedRecovery++
			} else {
				weak++
			}
		case KindPassword:
			weak++
		}
	}
	return strong, weak, verifiedRecovery
}

// sameCredentialSet reports whether two ID lists contain the same members
// regardless of order or repeated presentation. Request lists are validated
// duplicate-free, but the multiset comparison keeps the check robust.
func sameCredentialSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	counts := make(map[string]int, len(left))
	for _, id := range left {
		counts[id]++
	}
	for _, id := range right {
		counts[id]--
		if counts[id] < 0 {
			return false
		}
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneRemovalResult(result RemovalResult) RemovalResult {
	result.Removed = cloneStrings(result.Removed)
	return result
}

// validateSnapshot checks that a decoded document is structurally consistent
// with this gate before it is allowed to replace live state.
func validateSnapshot(doc *snapshotDoc) error {
	if doc.Accounts == nil || doc.Grants == nil || doc.Pending == nil || doc.Results == nil {
		return errors.New("snapshot is missing state sections")
	}

	for accountID, account := range doc.Accounts {
		if account == nil || isBlankID(account.AccountID) || account.AccountID != accountID {
			return errors.New("snapshot account identity mismatch")
		}
		if account.Credentials == nil {
			return errors.New("snapshot account has no credential map")
		}
		for credentialID, credential := range account.Credentials {
			if credential == nil || isBlankID(credentialID) || credential.CredentialID != credentialID {
				return errors.New("snapshot credential identity mismatch")
			}
			if !validCredentialKind(credential.Kind) {
				return errors.New("snapshot credential has unknown kind")
			}
		}
	}

	for grantID, grant := range doc.Grants {
		if grant == nil || isBlankID(grant.GrantID) || grant.GrantID != grantID {
			return errors.New("snapshot grant identity mismatch")
		}
		if _, ok := doc.Accounts[grant.AccountID]; !ok {
			return errors.New("snapshot grant references unknown account")
		}
	}

	for requestID, request := range doc.Pending {
		if request == nil || isBlankID(request.RequestID) || request.RequestID != requestID {
			return errors.New("snapshot request identity mismatch")
		}
		if isBlankID(request.AccountID) {
			return errors.New("snapshot request has no account")
		}
		if _, ok := doc.Accounts[request.AccountID]; !ok {
			return errors.New("snapshot request references unknown account")
		}
		if len(request.CredentialIDs) == 0 {
			return errors.New("snapshot request has empty credential set")
		}
		members := make(map[string]struct{}, len(request.CredentialIDs))
		for _, credentialID := range request.CredentialIDs {
			if isBlankID(credentialID) {
				return errors.New("snapshot request has blank member")
			}
			if _, duplicate := members[credentialID]; duplicate {
				return errors.New("snapshot request has duplicate member")
			}
			members[credentialID] = struct{}{}
		}
	}

	for requestID, result := range doc.Results {
		if result.RequestID != requestID || isBlankID(result.RequestID) || isBlankID(result.AccountID) {
			return errors.New("snapshot result identity mismatch")
		}
		if !result.Approved {
			return errors.New("snapshot result is not approved")
		}
		if _, ok := doc.Accounts[result.AccountID]; !ok {
			return errors.New("snapshot result references unknown account")
		}
		if len(result.Removed) == 0 {
			return errors.New("snapshot result has empty removed list")
		}
	}

	return nil
}
