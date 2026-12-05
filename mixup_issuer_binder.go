package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering issuers, running login transactions and
// exchanging authorization codes.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrIssuerUnknown      = errors.New("issuer unknown")
	ErrIssuerExists       = errors.New("issuer already registered")
	ErrStateUnknown       = errors.New("login state unknown")
	ErrIssuerMismatch     = errors.New("issuer mismatch")
	ErrTransactionInvalid = errors.New("login transaction invalid")
	ErrCallbackConsumed   = errors.New("callback already consumed")
	ErrExchangeConsumed   = errors.New("authorization code already exchanged")
	ErrTransactionBudget  = errors.New("login transaction budget exhausted")
	ErrBadSnapshot        = errors.New("malformed mixup snapshot")
)

const (
	statusInitiated   = "initiated"
	statusCallback    = "callback"
	statusBound       = "bound"
	statusInvalidated = "invalidated"

	snapshotVersion = "mixup-issuer-binder.v1"
)

// MixupConfig carries the pending transaction bound kept for one issuer and
// the lifetime of a login transaction. A non-positive bound means no bound; a
// non-positive TTL means transactions do not expire.
type MixupConfig struct {
	MaxPendingPerIssuer int
	TransactionTTL      time.Duration
}

// IssuerInfo describes one registered authorization server and the endpoints
// bound to it.
type IssuerInfo struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
}

// LoginTransaction is one login started against exactly one issuer.
type LoginTransaction struct {
	State     string
	Issuer    string
	Nonce     string
	Status    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CallbackReceipt records the authorization response accepted for one
// transaction.
type CallbackReceipt struct {
	State         string
	Issuer        string
	Code          string
	TokenEndpoint string
}

// Session is the local session bound after a successful exchange.
type Session struct {
	SessionID     string
	Issuer        string
	TokenEndpoint string
	BoundAt       time.Time
}

// MixupStats reports the current binder occupancy.
type MixupStats struct {
	Issuers     int
	Pending     int
	Sessions    int
	Invalidated int
}

type loginRecord struct {
	LoginTransaction
	Code             string
	TokenEndpoint    string
	CallbackConsumed bool
	ExchangeConsumed bool
}

type snapshotTransaction struct {
	Transaction      LoginTransaction `json:"transaction"`
	Code             string           `json:"code,omitempty"`
	TokenEndpoint    string           `json:"token_endpoint,omitempty"`
	CallbackConsumed bool             `json:"callback_consumed"`
	ExchangeConsumed bool             `json:"exchange_consumed"`
}

type binderSnapshot struct {
	Version      string                `json:"version"`
	Config       MixupConfig           `json:"config"`
	Issuers      []IssuerInfo          `json:"issuers"`
	Transactions []snapshotTransaction `json:"transactions"`
	Sessions     []Session             `json:"sessions"`
	Sequence     uint64                `json:"sequence"`
	Invalidated  int                   `json:"invalidated"`
}

// MixupIssuerBinder owns issuer registrations, per-issuer login transactions
// and the sessions created after a code exchange.
type MixupIssuerBinder struct {
	cfg MixupConfig
	now time.Time

	mu          sync.Mutex
	issuers     map[string]IssuerInfo
	records     map[string]*loginRecord
	sessions    map[string]Session
	sequence    uint64
	invalidated int
}

// NewMixupIssuerBinder builds an empty binder with the given limits.
func NewMixupIssuerBinder(cfg MixupConfig) *MixupIssuerBinder {
	return &MixupIssuerBinder{
		cfg:      cfg,
		now:      time.Now(),
		issuers:  make(map[string]IssuerInfo),
		records:  make(map[string]*loginRecord),
		sessions: make(map[string]Session),
	}
}

// Config returns the limits the binder was built with.
func (b *MixupIssuerBinder) Config() MixupConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for transaction timestamps and expiry.
func (b *MixupIssuerBinder) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// RegisterIssuer registers one issuer together with its authorization and
// token endpoints.
func (b *MixupIssuerBinder) RegisterIssuer(issuer, authorizationEndpoint, tokenEndpoint string) error {
	if blank(issuer) || blank(authorizationEndpoint) || blank(tokenEndpoint) {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.issuers[issuer]; ok {
		return ErrIssuerExists
	}
	b.issuers[issuer] = IssuerInfo{
		Issuer:                issuer,
		AuthorizationEndpoint: authorizationEndpoint,
		TokenEndpoint:         tokenEndpoint,
	}
	return nil
}

// Issuer returns the registration of one issuer.
func (b *MixupIssuerBinder) Issuer(issuer string) (IssuerInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info, ok := b.issuers[issuer]
	return info, ok
}

// BeginLogin starts one login transaction against a registered issuer.
func (b *MixupIssuerBinder) BeginLogin(issuer string) (LoginTransaction, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.issuers[issuer]; !ok {
		return LoginTransaction{}, ErrIssuerUnknown
	}
	if b.cfg.MaxPendingPerIssuer > 0 && b.pendingFor(issuer) >= b.cfg.MaxPendingPerIssuer {
		return LoginTransaction{}, ErrTransactionBudget
	}

	b.sequence++
	id := b.sequence
	tx := LoginTransaction{
		State:     "state-" + strconv.FormatUint(id, 10),
		Issuer:    issuer,
		Nonce:     "nonce-" + strconv.FormatUint(id, 10),
		Status:    statusInitiated,
		CreatedAt: b.now,
	}
	if b.cfg.TransactionTTL > 0 {
		tx.ExpiresAt = b.now.Add(b.cfg.TransactionTTL)
	}
	b.records[tx.State] = &loginRecord{LoginTransaction: tx}
	return tx, nil
}

// HandleCallback validates the authorization response against the
// transaction issuer and state.
func (b *MixupIssuerBinder) HandleCallback(state, iss, code string) (CallbackReceipt, error) {
	if blank(state) || blank(code) {
		return CallbackReceipt{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.records[state]
	if !ok {
		return CallbackReceipt{}, ErrStateUnknown
	}

	// A callback accepted once stays consumed, including after an exchange or
	// an explicit invalidation. Replays never mutate the record.
	if rec.Status == statusCallback || rec.Status == statusBound || rec.CallbackConsumed {
		return CallbackReceipt{}, ErrCallbackConsumed
	}
	if rec.Status == statusInvalidated {
		return CallbackReceipt{}, ErrTransactionInvalid
	}
	if rec.Status != statusInitiated {
		return CallbackReceipt{}, ErrTransactionInvalid
	}

	if b.expired(rec) {
		b.invalidateRecord(rec)
		return CallbackReceipt{}, ErrTransactionInvalid
	}

	// An absent issuer field is a mismatch, not a request to use a default
	// issuer. Any mismatch permanently retires the login transaction.
	if iss != rec.Issuer {
		b.invalidateRecord(rec)
		return CallbackReceipt{}, ErrIssuerMismatch
	}

	info, ok := b.issuers[rec.Issuer]
	if !ok {
		b.invalidateRecord(rec)
		return CallbackReceipt{}, ErrIssuerUnknown
	}

	rec.Status = statusCallback
	rec.Code = code
	rec.TokenEndpoint = info.TokenEndpoint
	rec.CallbackConsumed = true

	return CallbackReceipt{
		State:         rec.State,
		Issuer:        rec.Issuer,
		Code:          rec.Code,
		TokenEndpoint: rec.TokenEndpoint,
	}, nil
}

// Exchange exchanges the code recorded by an accepted callback, using only the
// token endpoint registered for that transaction issuer.
func (b *MixupIssuerBinder) Exchange(receipt CallbackReceipt) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.records[receipt.State]
	if !ok {
		return Session{}, ErrStateUnknown
	}

	if rec.Status == statusBound || rec.ExchangeConsumed {
		return Session{}, ErrExchangeConsumed
	}
	if rec.Status == statusInvalidated {
		return Session{}, ErrTransactionInvalid
	}
	if rec.Status != statusCallback {
		return Session{}, ErrTransactionInvalid
	}

	if b.expired(rec) {
		b.invalidateRecord(rec)
		return Session{}, ErrTransactionInvalid
	}

	// Every field of the receipt must name the same transaction and the same
	// registered issuer. In particular, a receipt can never redirect the code
	// to a different token endpoint.
	if receipt.State != rec.State ||
		receipt.Issuer != rec.Issuer ||
		receipt.Code != rec.Code ||
		receipt.TokenEndpoint != rec.TokenEndpoint {
		return Session{}, ErrIssuerMismatch
	}

	b.sequence++
	rec.Status = statusBound
	rec.ExchangeConsumed = true
	session := Session{
		SessionID:     "session-" + strconv.FormatUint(b.sequence, 10),
		Issuer:        rec.Issuer,
		TokenEndpoint: rec.TokenEndpoint,
		BoundAt:       b.now,
	}
	b.sessions[session.SessionID] = session
	return session, nil
}

// LookupTransaction returns one transaction by state.
func (b *MixupIssuerBinder) LookupTransaction(state string) (LoginTransaction, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec, ok := b.records[state]
	if !ok {
		return LoginTransaction{}, false
	}
	return rec.LoginTransaction, true
}

// Invalidate retires a pending transaction without creating a session.
func (b *MixupIssuerBinder) Invalidate(state string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.records[state]
	if !ok {
		return ErrStateUnknown
	}
	if rec.Status != statusInitiated && rec.Status != statusCallback {
		return ErrTransactionInvalid
	}
	b.invalidateRecord(rec)
	return nil
}

// Stats reports issuers, pending transactions, sessions and invalidated
// transactions.
func (b *MixupIssuerBinder) Stats() MixupStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := MixupStats{
		Issuers:     len(b.issuers),
		Sessions:    len(b.sessions),
		Invalidated: b.invalidated,
	}
	for _, rec := range b.records {
		if rec.Status == statusInitiated || rec.Status == statusCallback {
			stats.Pending++
		}
	}
	return stats
}

// Snapshot exports issuers and every transaction state.
func (b *MixupIssuerBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := binderSnapshot{
		Version:      snapshotVersion,
		Config:       b.cfg,
		Sequence:     b.sequence,
		Invalidated:  b.invalidated,
		Issuers:      make([]IssuerInfo, 0, len(b.issuers)),
		Transactions: make([]snapshotTransaction, 0, len(b.records)),
		Sessions:     make([]Session, 0, len(b.sessions)),
	}
	for _, info := range b.issuers {
		snap.Issuers = append(snap.Issuers, info)
	}
	for _, rec := range b.records {
		snap.Transactions = append(snap.Transactions, snapshotTransaction{
			Transaction:      rec.LoginTransaction,
			Code:             rec.Code,
			TokenEndpoint:    rec.TokenEndpoint,
			CallbackConsumed: rec.CallbackConsumed,
			ExchangeConsumed: rec.ExchangeConsumed,
		})
	}
	for _, session := range b.sessions {
		snap.Sessions = append(snap.Sessions, session)
	}
	sort.Slice(snap.Issuers, func(i, j int) bool { return snap.Issuers[i].Issuer < snap.Issuers[j].Issuer })
	sort.Slice(snap.Transactions, func(i, j int) bool {
		return snap.Transactions[i].Transaction.State < snap.Transactions[j].Transaction.State
	})
	sort.Slice(snap.Sessions, func(i, j int) bool { return snap.Sessions[i].SessionID < snap.Sessions[j].SessionID })
	return json.Marshal(snap)
}

// Restore replaces the whole binder state from a snapshot.
func (b *MixupIssuerBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap binderSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	issuers := make(map[string]IssuerInfo, len(snap.Issuers))
	for _, info := range snap.Issuers {
		if blank(info.Issuer) || blank(info.AuthorizationEndpoint) || blank(info.TokenEndpoint) {
			return ErrBadSnapshot
		}
		if _, exists := issuers[info.Issuer]; exists {
			return ErrBadSnapshot
		}
		issuers[info.Issuer] = info
	}

	records := make(map[string]*loginRecord, len(snap.Transactions))
	for _, entry := range snap.Transactions {
		tx := entry.Transaction
		if blank(tx.State) || blank(tx.Issuer) || blank(tx.Nonce) {
			return ErrBadSnapshot
		}
		if _, ok := issuers[tx.Issuer]; !ok {
			return ErrBadSnapshot
		}
		switch tx.Status {
		case statusInitiated, statusCallback, statusBound, statusInvalidated:
		default:
			return ErrBadSnapshot
		}
		if _, exists := records[tx.State]; exists {
			return ErrBadSnapshot
		}
		rec := &loginRecord{
			LoginTransaction: tx,
			Code:             entry.Code,
			TokenEndpoint:    entry.TokenEndpoint,
			CallbackConsumed: entry.CallbackConsumed,
			ExchangeConsumed: entry.ExchangeConsumed,
		}
		if tx.Status == statusInitiated {
			rec.Code = ""
			rec.TokenEndpoint = ""
			rec.CallbackConsumed = false
			rec.ExchangeConsumed = false
		} else if tx.Status == statusCallback || tx.Status == statusBound {
			if blank(rec.Code) || blank(rec.TokenEndpoint) {
				return ErrBadSnapshot
			}
			if rec.TokenEndpoint != issuers[tx.Issuer].TokenEndpoint {
				return ErrBadSnapshot
			}
			rec.CallbackConsumed = true
			if tx.Status == statusBound {
				rec.ExchangeConsumed = true
			}
		}
		records[tx.State] = rec
	}

	sessions := make(map[string]Session, len(snap.Sessions))
	for _, session := range snap.Sessions {
		if blank(session.SessionID) || blank(session.Issuer) || blank(session.TokenEndpoint) {
			return ErrBadSnapshot
		}
		if _, ok := issuers[session.Issuer]; !ok {
			return ErrBadSnapshot
		}
		if session.TokenEndpoint != issuers[session.Issuer].TokenEndpoint {
			return ErrBadSnapshot
		}
		if _, exists := sessions[session.SessionID]; exists {
			return ErrBadSnapshot
		}
		sessions[session.SessionID] = session
	}
	if snap.Invalidated < 0 {
		return ErrBadSnapshot
	}

	sequence := snap.Sequence
	for state := range records {
		if id, ok := generatedID(state, "state-"); ok {
			sequence = maxSequence(sequence, id)
		}
	}
	for _, rec := range records {
		if id, ok := generatedID(rec.Nonce, "nonce-"); ok {
			sequence = maxSequence(sequence, id)
		}
	}
	for id := range sessions {
		if n, ok := generatedID(id, "session-"); ok {
			sequence = maxSequence(sequence, n)
		}
	}

	b.mu.Lock()
	b.cfg = snap.Config
	b.issuers = issuers
	b.records = records
	b.sessions = sessions
	b.sequence = sequence
	b.invalidated = snap.Invalidated
	b.mu.Unlock()
	return nil
}

func (b *MixupIssuerBinder) pendingFor(issuer string) int {
	count := 0
	for _, rec := range b.records {
		if rec.Issuer == issuer && (rec.Status == statusInitiated || rec.Status == statusCallback) {
			count++
		}
	}
	return count
}

func (b *MixupIssuerBinder) expired(rec *loginRecord) bool {
	if rec.ExpiresAt.IsZero() {
		return false
	}
	return !b.now.Before(rec.ExpiresAt)
}

func (b *MixupIssuerBinder) invalidateRecord(rec *loginRecord) {
	if rec.Status != statusInvalidated {
		rec.Status = statusInvalidated
		b.invalidated++
	}
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func generatedID(value, prefix string) (uint64, bool) {
	if !strings.HasPrefix(value, prefix) {
		return 0, false
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(value, prefix), 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

func maxSequence(current, candidate uint64) uint64 {
	if candidate > current {
		return candidate
	}
	return current
}
