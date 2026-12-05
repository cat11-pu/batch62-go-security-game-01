package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-safety-auth-15/unverified_account_reclaimer"
	snapshotVersion = 1

	accountIDPrefix      = "acct-"
	sessionIDPrefix      = "sess-"
	verificationIDPrefix = "verif-"
	codeDigits           = 6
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

type accountRecord struct {
	accountID  string
	email      string
	state      AccountState
	generation int
	createdAt  time.Time
	verifiedAt time.Time
}

type credentialRecord struct {
	credentialID string
	digest       string
	valid        bool
}

type channelRecord struct {
	channelID   string
	destination string
	valid       bool
}

type sessionRecord struct {
	sessionID string
	accountID string
	issuedAt  time.Time
	active    bool
}

type verificationRecord struct {
	verificationID string
	email          string
	codeDigest     string
	issuedAt       time.Time
	expiresAt      time.Time
	used           bool
}

// UnverifiedAccountReclaimer owns accounts, credential digests, recovery
// channels, sessions and mailbox verification assertions.
type UnverifiedAccountReclaimer struct {
	cfg ReclaimConfig
	now time.Time
	mu  sync.Mutex

	accountSeq      uint64
	sessionSeq      uint64
	verificationSeq uint64
	codeSeq         uint64

	accounts      map[string]*accountRecord
	credentials   map[string]map[string]*credentialRecord
	channels      map[string]map[string]*channelRecord
	sessions      map[string]*sessionRecord
	verifications map[string]*verificationRecord
}

// NewUnverifiedAccountReclaimer builds an empty reclaimer with the given
// config.
func NewUnverifiedAccountReclaimer(cfg ReclaimConfig) *UnverifiedAccountReclaimer {
	return &UnverifiedAccountReclaimer{
		cfg:           cfg,
		accounts:      make(map[string]*accountRecord),
		credentials:   make(map[string]map[string]*credentialRecord),
		channels:      make(map[string]map[string]*channelRecord),
		sessions:      make(map[string]*sessionRecord),
		verifications: make(map[string]*verificationRecord),
	}
}

// Config returns the limits the reclaimer was built with.
func (r *UnverifiedAccountReclaimer) Config() ReclaimConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for dormancy and verification deadlines.
func (r *UnverifiedAccountReclaimer) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// currentTime returns the injected clock, falling back to the wall clock when
// no clock has been installed.
func (r *UnverifiedAccountReclaimer) currentTime() time.Time {
	if r.now.IsZero() {
		return time.Now()
	}
	return r.now
}

// normalizeEmail trims whitespace, lowercases the address and drops the
// terminal dot before validating that both the local part and domain exist.
func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	email = strings.TrimRight(email, ".")

	at := strings.IndexByte(email, '@')
	if at < 1 || at >= len(email)-1 {
		return "", ErrInvalidEmail
	}
	local := email[:at]
	domain := email[at+1:]
	if local == "" || domain == "" {
		return "", ErrInvalidEmail
	}
	if strings.ContainsAny(local, " \t\r\n") || strings.ContainsAny(domain, " \t\r\n") {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func secretDigest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func digestMatches(digest, candidate string) bool {
	return subtle.ConstantTimeCompare([]byte(digest), []byte(secretDigest(candidate))) == 1
}

func publicAccount(account *accountRecord) Account {
	return Account{
		AccountID:  account.accountID,
		Email:      account.email,
		State:      account.state,
		Generation: account.generation,
		CreatedAt:  account.createdAt,
		VerifiedAt: account.verifiedAt,
	}
}

func sortedKeys[Value any](values map[string]Value) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Register creates one unverified account for the normalized email.
func (r *UnverifiedAccountReclaimer) Register(email string) (Account, error) {
	normalized, err := normalizeEmail(email)
	if err != nil {
		return Account{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, account := range r.accounts {
		if account.email == normalized && account.state == AccountVerified {
			return Account{}, ErrEmailTaken
		}
	}

	r.accountSeq++
	account := &accountRecord{
		accountID:  fmt.Sprintf("%s%d", accountIDPrefix, r.accountSeq),
		email:      normalized,
		state:      AccountUnverified,
		generation: 1,
		createdAt:  r.currentTime(),
	}
	r.accounts[account.accountID] = account
	return publicAccount(account), nil
}

// LookupAccount returns one account by identifier as an independent copy.
func (r *UnverifiedAccountReclaimer) LookupAccount(accountID string) (Account, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return Account{}, false
	}
	return publicAccount(account), true
}

// AddCredential attaches one credential to an account, storing only a digest.
func (r *UnverifiedAccountReclaimer) AddCredential(accountID, credentialID, secret string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return ErrAccountNotFound
	}
	switch account.state {
	case AccountDormant:
		return ErrAccountDormant
	case AccountReclaimed:
		return ErrAccountReclaimed
	case AccountUnverified, AccountVerified:
	default:
		return ErrInvalidRequest
	}

	if strings.TrimSpace(credentialID) == "" || strings.TrimSpace(secret) == "" {
		return ErrInvalidRequest
	}

	bucket := r.credentials[accountID]
	if bucket == nil {
		bucket = make(map[string]*credentialRecord)
		r.credentials[accountID] = bucket
	}
	if _, exists := bucket[credentialID]; exists {
		return ErrCredentialExists
	}

	bucket[credentialID] = &credentialRecord{
		credentialID: credentialID,
		digest:       secretDigest(secret),
		valid:        true,
	}
	return nil
}

// VerifyCredential checks one credential without changing account state.
func (r *UnverifiedAccountReclaimer) VerifyCredential(accountID, credentialID, secret string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return ErrCredentialInvalid
	}
	switch account.state {
	case AccountDormant:
		return ErrAccountDormant
	case AccountReclaimed:
		return ErrAccountReclaimed
	case AccountUnverified, AccountVerified:
	default:
		return ErrCredentialInvalid
	}

	credential := r.credentials[accountID][credentialID]
	if credential == nil || !credential.valid || !digestMatches(credential.digest, secret) {
		return ErrCredentialInvalid
	}
	return nil
}

// AddRecoveryChannel attaches one recovery destination to an account.
func (r *UnverifiedAccountReclaimer) AddRecoveryChannel(accountID, channelID, destination string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return ErrAccountNotFound
	}
	switch account.state {
	case AccountDormant:
		return ErrAccountDormant
	case AccountReclaimed:
		return ErrAccountReclaimed
	case AccountUnverified, AccountVerified:
	default:
		return ErrInvalidRequest
	}

	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(destination) == "" {
		return ErrInvalidRequest
	}

	bucket := r.channels[accountID]
	if bucket == nil {
		bucket = make(map[string]*channelRecord)
		r.channels[accountID] = bucket
	}
	if _, exists := bucket[channelID]; exists {
		return ErrChannelExists
	}

	bucket[channelID] = &channelRecord{
		channelID:   channelID,
		destination: destination,
		valid:       true,
	}
	return nil
}

// RecoveryChannels returns the still valid recovery channels of an account.
func (r *UnverifiedAccountReclaimer) RecoveryChannels(accountID string) ([]RecoveryChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return nil, ErrAccountNotFound
	}
	switch account.state {
	case AccountDormant:
		return nil, ErrAccountDormant
	case AccountReclaimed:
		return nil, ErrAccountReclaimed
	case AccountUnverified, AccountVerified:
	default:
		return nil, ErrInvalidRequest
	}

	channels := make([]RecoveryChannel, 0, len(r.channels[accountID]))
	for _, channelID := range sortedKeys(r.channels[accountID]) {
		channel := r.channels[accountID][channelID]
		if channel.valid {
			channels = append(channels, RecoveryChannel{
				ChannelID:   channel.channelID,
				Destination: channel.destination,
			})
		}
	}
	return channels, nil
}

// OpenSession creates one session for an account while the per-account budget
// is respected.
func (r *UnverifiedAccountReclaimer) OpenSession(accountID string) (AccountSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	account, ok := r.accounts[accountID]
	if !ok {
		return AccountSession{}, ErrAccountNotFound
	}
	switch account.state {
	case AccountDormant:
		return AccountSession{}, ErrAccountDormant
	case AccountReclaimed:
		return AccountSession{}, ErrAccountReclaimed
	case AccountUnverified, AccountVerified:
	default:
		return AccountSession{}, ErrInvalidRequest
	}

	if r.cfg.MaxSessionsPerAccount > 0 {
		active := 0
		for _, session := range r.sessions {
			if session.accountID == accountID && session.active {
				active++
			}
		}
		if active >= r.cfg.MaxSessionsPerAccount {
			return AccountSession{}, ErrSessionBudget
		}
	}

	r.sessionSeq++
	session := &sessionRecord{
		sessionID: fmt.Sprintf("%s%d", sessionIDPrefix, r.sessionSeq),
		accountID: accountID,
		issuedAt:  r.currentTime(),
		active:    true,
	}
	r.sessions[session.sessionID] = session

	return AccountSession{
		SessionID: session.sessionID,
		AccountID: session.accountID,
		IssuedAt:  session.issuedAt,
	}, nil
}

// ValidateSession returns one active session; revoked and reclaimed sessions
// are never accepted.
func (r *UnverifiedAccountReclaimer) ValidateSession(sessionID string) (AccountSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok || !session.active {
		return AccountSession{}, ErrSessionInvalid
	}
	return AccountSession{
		SessionID: session.sessionID,
		AccountID: session.accountID,
		IssuedAt:  session.issuedAt,
	}, nil
}

// RevokeSession retires one active session. Repeated revocation is invalid.
func (r *UnverifiedAccountReclaimer) RevokeSession(sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok || !session.active {
		return ErrSessionInvalid
	}
	session.active = false
	return nil
}

// IssueVerification creates one single-use mailbox control assertion.
func (r *UnverifiedAccountReclaimer) IssueVerification(email string) (Verification, error) {
	normalized, err := normalizeEmail(email)
	if err != nil {
		return Verification{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	hasVerified := false
	hasClaimable := false
	for _, account := range r.accounts {
		if account.email != normalized {
			continue
		}
		switch account.state {
		case AccountVerified:
			hasVerified = true
		case AccountUnverified, AccountDormant:
			hasClaimable = true
		}
	}
	if hasVerified {
		return Verification{}, ErrEmailTaken
	}
	if !hasClaimable {
		return Verification{}, ErrAccountNotFound
	}

	if r.cfg.MaxPendingVerifications > 0 {
		pending := 0
		for _, assertion := range r.verifications {
			if !assertion.used {
				pending++
			}
		}
		if pending >= r.cfg.MaxPendingVerifications {
			return Verification{}, ErrVerificationBudget
		}
	}

	now := r.currentTime()
	r.verificationSeq++
	r.codeSeq++
	verificationID := fmt.Sprintf("%s%d", verificationIDPrefix, r.verificationSeq)
	code := fmt.Sprintf("%0*d", codeDigits, r.codeSeq)
	expiresAt := now.Add(r.cfg.VerificationTTL)

	r.verifications[verificationID] = &verificationRecord{
		verificationID: verificationID,
		email:          normalized,
		codeDigest:     secretDigest(code),
		issuedAt:       now,
		expiresAt:      expiresAt,
		used:           false,
	}

	return Verification{
		VerificationID: verificationID,
		Email:          normalized,
		Code:           code,
		IssuedAt:       now,
		ExpiresAt:      expiresAt,
		Used:           false,
	}, nil
}

// invalidateAccountLocked voids every credential, recovery channel and
// session bound to one account. The caller must hold r.mu.
func (r *UnverifiedAccountReclaimer) invalidateAccountLocked(accountID string) {
	for _, credential := range r.credentials[accountID] {
		credential.valid = false
	}
	for _, channel := range r.channels[accountID] {
		channel.valid = false
	}
	for _, session := range r.sessions {
		if session.accountID == accountID {
			session.active = false
		}
	}
}

// VerifyEmail proves control of the mailbox and atomically reclaims every
// other account bound to that mailbox while resetting the winning account's
// pre-verification bindings.
func (r *UnverifiedAccountReclaimer) VerifyEmail(accountID, verificationID, code string) (Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	assertion, ok := r.verifications[verificationID]
	if !ok {
		return Account{}, ErrVerificationNotFound
	}
	if assertion.used {
		return Account{}, ErrVerificationUsed
	}

	account, ok := r.accounts[accountID]
	if !ok {
		return Account{}, ErrAccountNotFound
	}
	if assertion.email != account.email {
		return Account{}, ErrEmailMismatch
	}

	now := r.currentTime()
	// The deadline is exclusive: an assertion presented exactly at ExpiresAt
	// is expired.
	if !now.Before(assertion.expiresAt) {
		return Account{}, ErrVerificationExpired
	}
	if !digestMatches(assertion.codeDigest, code) {
		return Account{}, ErrBadVerification
	}

	switch account.state {
	case AccountVerified:
		return Account{}, ErrAlreadyVerified
	case AccountReclaimed:
		return Account{}, ErrAccountReclaimed
	case AccountUnverified, AccountDormant:
	default:
		return Account{}, ErrInvalidRequest
	}

	// Atomic commit: assertion consumption, the winning account's generation
	// bump and the whole-mailbox reclaim plus every binding invalidation happen
	// under the same lock, so no observer can see a partially reclaimed state.
	assertion.used = true

	account.generation++
	account.state = AccountVerified
	account.verifiedAt = now
	r.invalidateAccountLocked(account.accountID)

	for _, other := range r.accounts {
		if other.accountID == account.accountID {
			continue
		}
		if other.email == account.email && (other.state == AccountUnverified || other.state == AccountDormant) {
			other.state = AccountReclaimed
			r.invalidateAccountLocked(other.accountID)
		}
	}

	return publicAccount(account), nil
}

// Sweep moves due unverified accounts into dormancy and returns the number
// transitioned by this call. The dormancy boundary is inclusive.
func (r *UnverifiedAccountReclaimer) Sweep() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.DormantAfter <= 0 {
		return 0
	}

	now := r.currentTime()
	deadline := now.Add(-r.cfg.DormantAfter)
	transitioned := 0
	for _, account := range r.accounts {
		if account.state != AccountUnverified {
			continue
		}
		if !account.createdAt.After(deadline) {
			account.state = AccountDormant
			transitioned++
		}
	}
	return transitioned
}

// Stats reports account, credential, channel and session accounting.
func (r *UnverifiedAccountReclaimer) Stats() AccountStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := AccountStats{
		Accounts:      len(r.accounts),
		Verifications: len(r.verifications),
	}
	for _, account := range r.accounts {
		switch account.state {
		case AccountUnverified:
			stats.Unverified++
		case AccountDormant:
			stats.Dormant++
		case AccountVerified:
			stats.Verified++
		case AccountReclaimed:
			stats.Reclaimed++
		}
	}
	for _, bucket := range r.credentials {
		stats.Credentials += len(bucket)
	}
	for _, bucket := range r.channels {
		stats.Channels += len(bucket)
	}
	for _, session := range r.sessions {
		if session.active {
			stats.ActiveSessions++
		}
	}
	return stats
}

type snapshotFile struct {
	Magic           string                 `json:"magic"`
	Version         int                    `json:"version"`
	Config          ReclaimConfig          `json:"config"`
	Now             time.Time              `json:"now"`
	AccountSeq      uint64                 `json:"account_seq"`
	SessionSeq      uint64                 `json:"session_seq"`
	VerificationSeq uint64                 `json:"verification_seq"`
	CodeSeq         uint64                 `json:"code_seq"`
	Accounts        []snapshotAccount      `json:"accounts"`
	Credentials     []snapshotCredential   `json:"credentials"`
	Channels        []snapshotChannel      `json:"channels"`
	Sessions        []snapshotSession      `json:"sessions"`
	Verifications   []snapshotVerification `json:"verifications"`
}

type snapshotAccount struct {
	AccountID  string    `json:"account_id"`
	Email      string    `json:"email"`
	State      string    `json:"state"`
	Generation int       `json:"generation"`
	CreatedAt  time.Time `json:"created_at"`
	VerifiedAt time.Time `json:"verified_at"`
}

type snapshotCredential struct {
	AccountID    string `json:"account_id"`
	CredentialID string `json:"credential_id"`
	Digest       string `json:"digest"`
	Valid        bool   `json:"valid"`
}

type snapshotChannel struct {
	AccountID   string `json:"account_id"`
	ChannelID   string `json:"channel_id"`
	Destination string `json:"destination"`
	Valid       bool   `json:"valid"`
}

type snapshotSession struct {
	SessionID string    `json:"session_id"`
	AccountID string    `json:"account_id"`
	IssuedAt  time.Time `json:"issued_at"`
	Active    bool      `json:"active"`
}

type snapshotVerification struct {
	VerificationID string    `json:"verification_id"`
	Email          string    `json:"email"`
	CodeDigest     string    `json:"code_digest"`
	IssuedAt       time.Time `json:"issued_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	Used           bool      `json:"used"`
}

// Snapshot exports the full reclaimer state. Credential secrets and
// verification codes are represented by digests only.
func (r *UnverifiedAccountReclaimer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	file := snapshotFile{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		Config:          r.cfg,
		Now:             r.now,
		AccountSeq:      r.accountSeq,
		SessionSeq:      r.sessionSeq,
		VerificationSeq: r.verificationSeq,
		CodeSeq:         r.codeSeq,
		Accounts:        make([]snapshotAccount, 0, len(r.accounts)),
		Credentials:     make([]snapshotCredential, 0),
		Channels:        make([]snapshotChannel, 0),
		Sessions:        make([]snapshotSession, 0, len(r.sessions)),
		Verifications:   make([]snapshotVerification, 0, len(r.verifications)),
	}

	for _, accountID := range sortedKeys(r.accounts) {
		account := r.accounts[accountID]
		file.Accounts = append(file.Accounts, snapshotAccount{
			AccountID:  account.accountID,
			Email:      account.email,
			State:      string(account.state),
			Generation: account.generation,
			CreatedAt:  account.createdAt,
			VerifiedAt: account.verifiedAt,
		})

		for _, credentialID := range sortedKeys(r.credentials[accountID]) {
			credential := r.credentials[accountID][credentialID]
			file.Credentials = append(file.Credentials, snapshotCredential{
				AccountID:    accountID,
				CredentialID: credential.credentialID,
				Digest:       credential.digest,
				Valid:        credential.valid,
			})
		}
		for _, channelID := range sortedKeys(r.channels[accountID]) {
			channel := r.channels[accountID][channelID]
			file.Channels = append(file.Channels, snapshotChannel{
				AccountID:   accountID,
				ChannelID:   channel.channelID,
				Destination: channel.destination,
				Valid:       channel.valid,
			})
		}
	}

	for _, sessionID := range sortedKeys(r.sessions) {
		session := r.sessions[sessionID]
		file.Sessions = append(file.Sessions, snapshotSession{
			SessionID: session.sessionID,
			AccountID: session.accountID,
			IssuedAt:  session.issuedAt,
			Active:    session.active,
		})
	}

	for _, verificationID := range sortedKeys(r.verifications) {
		assertion := r.verifications[verificationID]
		file.Verifications = append(file.Verifications, snapshotVerification{
			VerificationID: assertion.verificationID,
			Email:          assertion.email,
			CodeDigest:     assertion.codeDigest,
			IssuedAt:       assertion.issuedAt,
			ExpiresAt:      assertion.expiresAt,
			Used:           assertion.used,
		})
	}

	return json.Marshal(file)
}

// Restore replaces the whole reclaimer state from a snapshot. Any rejection
// leaves the current state untouched.
func (r *UnverifiedAccountReclaimer) Restore(data []byte) error {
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

	accounts := make(map[string]*accountRecord, len(file.Accounts))
	for _, entry := range file.Accounts {
		if entry.AccountID == "" || entry.Email == "" || entry.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, duplicated := accounts[entry.AccountID]; duplicated {
			return ErrBadSnapshot
		}
		state := AccountState(entry.State)
		switch state {
		case AccountUnverified, AccountDormant, AccountVerified, AccountReclaimed:
		default:
			return ErrBadSnapshot
		}
		accounts[entry.AccountID] = &accountRecord{
			accountID:  entry.AccountID,
			email:      entry.Email,
			state:      state,
			generation: entry.Generation,
			createdAt:  entry.CreatedAt,
			verifiedAt: entry.VerifiedAt,
		}
	}

	credentials := make(map[string]map[string]*credentialRecord)
	for _, entry := range file.Credentials {
		if entry.AccountID == "" || entry.CredentialID == "" || entry.Digest == "" {
			return ErrBadSnapshot
		}
		if _, ok := accounts[entry.AccountID]; !ok {
			return ErrBadSnapshot
		}
		digestBytes, err := hex.DecodeString(entry.Digest)
		if err != nil || len(digestBytes) != sha256.Size {
			return ErrBadSnapshot
		}
		bucket := credentials[entry.AccountID]
		if bucket == nil {
			bucket = make(map[string]*credentialRecord)
			credentials[entry.AccountID] = bucket
		}
		if _, duplicated := bucket[entry.CredentialID]; duplicated {
			return ErrBadSnapshot
		}
		bucket[entry.CredentialID] = &credentialRecord{
			credentialID: entry.CredentialID,
			digest:       entry.Digest,
			valid:        entry.Valid,
		}
	}

	channels := make(map[string]map[string]*channelRecord)
	for _, entry := range file.Channels {
		if entry.AccountID == "" || entry.ChannelID == "" || entry.Destination == "" {
			return ErrBadSnapshot
		}
		if _, ok := accounts[entry.AccountID]; !ok {
			return ErrBadSnapshot
		}
		bucket := channels[entry.AccountID]
		if bucket == nil {
			bucket = make(map[string]*channelRecord)
			channels[entry.AccountID] = bucket
		}
		if _, duplicated := bucket[entry.ChannelID]; duplicated {
			return ErrBadSnapshot
		}
		bucket[entry.ChannelID] = &channelRecord{
			channelID:   entry.ChannelID,
			destination: entry.Destination,
			valid:       entry.Valid,
		}
	}

	sessions := make(map[string]*sessionRecord, len(file.Sessions))
	for _, entry := range file.Sessions {
		if entry.SessionID == "" || entry.AccountID == "" {
			return ErrBadSnapshot
		}
		if _, ok := accounts[entry.AccountID]; !ok {
			return ErrBadSnapshot
		}
		if _, duplicated := sessions[entry.SessionID]; duplicated {
			return ErrBadSnapshot
		}
		sessions[entry.SessionID] = &sessionRecord{
			sessionID: entry.SessionID,
			accountID: entry.AccountID,
			issuedAt:  entry.IssuedAt,
			active:    entry.Active,
		}
	}

	verifications := make(map[string]*verificationRecord, len(file.Verifications))
	for _, entry := range file.Verifications {
		if entry.VerificationID == "" || entry.Email == "" || entry.CodeDigest == "" {
			return ErrBadSnapshot
		}
		digestBytes, err := hex.DecodeString(entry.CodeDigest)
		if err != nil || len(digestBytes) != sha256.Size {
			return ErrBadSnapshot
		}
		if _, duplicated := verifications[entry.VerificationID]; duplicated {
			return ErrBadSnapshot
		}
		verifications[entry.VerificationID] = &verificationRecord{
			verificationID: entry.VerificationID,
			email:          entry.Email,
			codeDigest:     entry.CodeDigest,
			issuedAt:       entry.IssuedAt,
			expiresAt:      entry.ExpiresAt,
			used:           entry.Used,
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = file.Config
	r.now = file.Now
	r.accountSeq = file.AccountSeq
	r.sessionSeq = file.SessionSeq
	r.verificationSeq = file.VerificationSeq
	r.codeSeq = file.CodeSeq
	r.accounts = accounts
	r.credentials = credentials
	r.channels = channels
	r.sessions = sessions
	r.verifications = verifications
	return nil
}
