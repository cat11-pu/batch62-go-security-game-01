package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering credentials, running SCRAM exchanges and
// verifying channel binding.
var (
	ErrInvalidRequest         = errors.New("invalid request")
	ErrCredentialExists       = errors.New("credential already registered")
	ErrCredentialUnknown      = errors.New("credential unknown")
	ErrWeakIterations         = errors.New("iteration count below floor")
	ErrBindingRequired        = errors.New("channel binding required")
	ErrBindingTooLarge        = errors.New("channel binding too large")
	ErrExchangeUnknown        = errors.New("exchange unknown")
	ErrExchangeExpired        = errors.New("exchange expired")
	ErrExchangeConsumed       = errors.New("exchange already authenticated")
	ErrMalformedFinal         = errors.New("malformed client-final message")
	ErrChannelBindingMismatch = errors.New("channel binding mismatch")
	ErrNonceMismatch          = errors.New("nonce mismatch")
	ErrProofMismatch          = errors.New("client proof mismatch")
	ErrBadSnapshot            = errors.New("malformed scram snapshot")
)

// ScramConfig carries the iteration floor, the channel binding requirement,
// the exchange lifetime and the binding data budget.
type ScramConfig struct {
	MinIterations         int
	RequireChannelBinding bool
	ExchangeTTL           time.Duration
	MaxBindingBytes       int
}

// ScramCredential is one registered authentication entry. The salted password
// is supplied by the caller; Iterations is the policy value declared for it.
type ScramCredential struct {
	ID             string
	Salt           []byte
	SaltedPassword []byte
	Iterations     int
}

// ServerFirst is the server-first message handed to one client together with
// the exchange handle.
type ServerFirst struct {
	ExchangeID    string
	CredentialID  string
	Salt          []byte
	Iterations    int
	CombinedNonce string
	Message       string
}

// AuthResult is the outcome of a verified client-final message.
type AuthResult struct {
	CredentialID    string
	Authenticated   bool
	ServerSignature []byte
	ChannelBinding  []byte
}

// ScramStats reports credential and exchange occupancy.
type ScramStats struct {
	Credentials   int
	Pending       int
	Authenticated int
	Rejected      int
}

// ScramChannelBinder owns credential registrations and the server side of
// in-memory SCRAM exchanges.
type ScramChannelBinder struct {
	cfg ScramConfig
	now time.Time
	mu  sync.Mutex
}

// NewScramChannelBinder builds an empty binder with the given policy.
func NewScramChannelBinder(cfg ScramConfig) *ScramChannelBinder {
	return &ScramChannelBinder{cfg: cfg}
}

// Config returns the policy the binder was built with.
func (b *ScramChannelBinder) Config() ScramConfig {
	return b.cfg
}

// SetNow moves the module clock used for exchange expiry.
func (b *ScramChannelBinder) SetNow(now time.Time) {
	b.now = now
}

// RegisterCredential registers one salted credential.
func (b *ScramChannelBinder) RegisterCredential(cred ScramCredential) error {
	return errNotImplemented
}

// Credential returns one registered credential.
func (b *ScramChannelBinder) Credential(id string) (ScramCredential, bool) {
	return ScramCredential{}, false
}

// Begin issues a server-first message for one credential and records the
// channel binding expected in the client-final message.
func (b *ScramChannelBinder) Begin(credentialID, clientFirstBare, clientNonce string, channelBinding []byte) (ServerFirst, error) {
	return ServerFirst{}, errNotImplemented
}

// Finish validates one client-final message, verifies the proof and returns
// the server signature.
func (b *ScramChannelBinder) Finish(exchangeID, clientFinal string) (AuthResult, error) {
	return AuthResult{}, errNotImplemented
}

// Lookup returns the server-first message recorded for one exchange.
func (b *ScramChannelBinder) Lookup(exchangeID string) (ServerFirst, bool) {
	return ServerFirst{}, false
}

// Abort retires one unfinished exchange.
func (b *ScramChannelBinder) Abort(exchangeID string) error {
	return errNotImplemented
}

// Stats reports credentials, pending exchanges, authenticated exchanges and
// rejected attempts.
func (b *ScramChannelBinder) Stats() ScramStats {
	return ScramStats{}
}

// Snapshot exports credentials and exchange states.
func (b *ScramChannelBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *ScramChannelBinder) Restore(data []byte) error {
	return errNotImplemented
}
