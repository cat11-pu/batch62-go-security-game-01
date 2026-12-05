package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while activating keys and while sealing or opening payloads.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrKeyExists      = errors.New("key already activated")
	ErrKeyUnknown     = errors.New("key unknown")
	ErrKeyRetired     = errors.New("key generation retired")
	ErrKeyExhausted   = errors.New("key generation encryption cap reached")
	ErrNonceReused    = errors.New("nonce already registered for this key generation")
	ErrInvalidNonce   = errors.New("nonce length not accepted")
	ErrNonceBudget    = errors.New("nonce registry budget exhausted")
	ErrTokenInvalid   = errors.New("ciphertext token invalid")
	ErrBadSnapshot    = errors.New("malformed nonce ledger snapshot")
)

// NonceConfig carries the nonce length and the per-generation registry bound.
// A non-positive registry bound means no bound.
type NonceConfig struct {
	NonceSize       int
	MaxNoncesPerKey int
}

// KeyInfo describes the current generation of one key.
type KeyInfo struct {
	KeyID       string
	Generation  int
	Cap         int
	Encryptions int
	Nonces      int
	State       string
}

// SealResult is one accepted encryption request.
type SealResult struct {
	KeyID       string
	Generation  int
	Nonce       string
	Encryptions int
	Token       string
}

// NonceStats reports key, generation, encryption and registry counters.
type NonceStats struct {
	Keys         int
	Generations  int
	Encryptions  int
	Decryptions  int
	NonceEntries int
}

// AeadNonceLedger owns key generations, registered nonces and the encryption
// cap of each generation.
type AeadNonceLedger struct {
	cfg NonceConfig
	mu  sync.Mutex
}

// NewAeadNonceLedger builds an empty ledger with the given limits.
func NewAeadNonceLedger(cfg NonceConfig) *AeadNonceLedger {
	return &AeadNonceLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *AeadNonceLedger) Config() NonceConfig {
	return l.cfg
}

// ActivateKey starts generation 1 of one key with the given encryption cap.
func (l *AeadNonceLedger) ActivateKey(keyID string, cap int) error {
	return errNotImplemented
}

// RotateKey retires the current generation and starts the next one.
func (l *AeadNonceLedger) RotateKey(keyID string) (int, error) {
	return 0, errNotImplemented
}

// KeyInfo returns the current generation of one key.
func (l *AeadNonceLedger) KeyInfo(keyID string) (KeyInfo, bool) {
	return KeyInfo{}, false
}

// Keys returns the current generation of every key in key order.
func (l *AeadNonceLedger) Keys() []KeyInfo {
	return nil
}

// Encrypt registers one nonce and seals one payload under the given
// generation.
func (l *AeadNonceLedger) Encrypt(keyID string, generation int, nonce string, plaintext []byte) (SealResult, error) {
	return SealResult{}, errNotImplemented
}

// Decrypt opens one token under the given key and nonce.
func (l *AeadNonceLedger) Decrypt(keyID, nonce, token string) ([]byte, error) {
	return nil, errNotImplemented
}

// Stats reports key, generation, encryption and registry counters.
func (l *AeadNonceLedger) Stats() NonceStats {
	return NonceStats{}
}

// Snapshot exports keys, generations, registered nonces and counters.
func (l *AeadNonceLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *AeadNonceLedger) Restore(data []byte) error {
	return errNotImplemented
}
