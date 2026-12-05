package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// MixupIssuerBinder owns issuer registrations, per-issuer login transactions
// and the sessions created after a code exchange.
type MixupIssuerBinder struct {
	cfg MixupConfig
	now time.Time
	mu  sync.Mutex
}

// NewMixupIssuerBinder builds an empty binder with the given limits.
func NewMixupIssuerBinder(cfg MixupConfig) *MixupIssuerBinder {
	return &MixupIssuerBinder{cfg: cfg}
}

// Config returns the limits the binder was built with.
func (b *MixupIssuerBinder) Config() MixupConfig {
	return b.cfg
}

// SetNow moves the module clock used for transaction timestamps and expiry.
func (b *MixupIssuerBinder) SetNow(now time.Time) {
	b.now = now
}

// RegisterIssuer registers one issuer together with its authorization and
// token endpoints.
func (b *MixupIssuerBinder) RegisterIssuer(issuer, authorizationEndpoint, tokenEndpoint string) error {
	return errNotImplemented
}

// Issuer returns the registration of one issuer.
func (b *MixupIssuerBinder) Issuer(issuer string) (IssuerInfo, bool) {
	return IssuerInfo{}, false
}

// BeginLogin starts one login transaction against a registered issuer.
func (b *MixupIssuerBinder) BeginLogin(issuer string) (LoginTransaction, error) {
	return LoginTransaction{}, errNotImplemented
}

// HandleCallback validates the authorization response against the
// transaction issuer and state.
func (b *MixupIssuerBinder) HandleCallback(state, iss, code string) (CallbackReceipt, error) {
	return CallbackReceipt{}, errNotImplemented
}

// Exchange exchanges the code recorded by an accepted callback, using only the
// token endpoint registered for that transaction issuer.
func (b *MixupIssuerBinder) Exchange(receipt CallbackReceipt) (Session, error) {
	return Session{}, errNotImplemented
}

// LookupTransaction returns one transaction by state.
func (b *MixupIssuerBinder) LookupTransaction(state string) (LoginTransaction, bool) {
	return LoginTransaction{}, false
}

// Invalidate retires a pending transaction without creating a session.
func (b *MixupIssuerBinder) Invalidate(state string) error {
	return errNotImplemented
}

// Stats reports issuers, pending transactions, sessions and invalidated
// transactions.
func (b *MixupIssuerBinder) Stats() MixupStats {
	return MixupStats{}
}

// Snapshot exports issuers and every transaction state.
func (b *MixupIssuerBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *MixupIssuerBinder) Restore(data []byte) error {
	return errNotImplemented
}
