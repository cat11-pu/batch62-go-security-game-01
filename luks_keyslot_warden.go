package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while activating slots, binding tokens, unlocking devices
// and restoring header state.
var (
	ErrInvalidSlot    = errors.New("invalid keyslot index")
	ErrSlotNotFound   = errors.New("keyslot not found")
	ErrSlotErased     = errors.New("keyslot already erased")
	ErrSlotBusy       = errors.New("keyslot already has an open session")
	ErrBadCredential  = errors.New("credential rejected")
	ErrDeviceLocked   = errors.New("device locked after repeated failures")
	ErrInvalidDevice  = errors.New("invalid device identifier")
	ErrTokenExists    = errors.New("token already bound")
	ErrTokenInvalid   = errors.New("token invalid for this keyslot")
	ErrTokenLimit     = errors.New("token limit exceeded")
	ErrSessionUnknown = errors.New("session not found")
	ErrBackupAhead    = errors.New("backup generation ahead of header")
	ErrBackupBehind   = errors.New("backup generation behind header")
	ErrBadSnapshot    = errors.New("malformed keyslot snapshot")
)

// LuksConfig carries the header and lockout bounds.
type LuksConfig struct {
	Slots       int
	MaxFailures int
	MaxTokens   int
}

// Keyslot is the externally visible state of one keyslot.
type Keyslot struct {
	Slot  int
	State string
	Salt  []byte
}

// Token is one credential bound to a keyslot.
type Token struct {
	TokenID string
	Slot    int
	Active  bool
}

// Header is the externally visible header generation summary.
type Header struct {
	Generation       int
	BackupGeneration int
	Slots            int
	Tokens           int
}

// UnlockSession is one open unlock of a keyslot.
type UnlockSession struct {
	SessionID  string
	DeviceID   string
	Slot       int
	Generation int
	TokenBound bool
}

// LuksStats reports header occupancy.
type LuksStats struct {
	ActiveSlots   int
	ErasedSlots   int
	Tokens        int
	Sessions      int
	LockedDevices int
}

// LuksKeyslotWarden owns the encrypted header, keyslot lifecycle, tokens,
// per-device failure counters and open unlock sessions.
type LuksKeyslotWarden struct {
	cfg LuksConfig
	mu  sync.Mutex
}

// NewLuksKeyslotWarden builds an empty header with the given bounds.
func NewLuksKeyslotWarden(cfg LuksConfig) *LuksKeyslotWarden {
	return &LuksKeyslotWarden{cfg: cfg}
}

// Config returns the bounds the warden was built with.
func (w *LuksKeyslotWarden) Config() LuksConfig {
	return w.cfg
}

// ActivateSlot activates one keyslot or rotates its credential.
func (w *LuksKeyslotWarden) ActivateSlot(slot int, passphrase string) error {
	return errNotImplemented
}

// EraseSlot destroys one keyslot and invalidates tokens bound to it.
func (w *LuksKeyslotWarden) EraseSlot(slot int) error {
	return errNotImplemented
}

// BindToken binds one credential to an active keyslot.
func (w *LuksKeyslotWarden) BindToken(tokenID string, slot int, credential string) error {
	return errNotImplemented
}

// Unlock opens a session on the first matching active keyslot.
func (w *LuksKeyslotWarden) Unlock(deviceID, passphrase string) (UnlockSession, error) {
	return UnlockSession{}, errNotImplemented
}

// UnlockWithToken opens a session on the keyslot bound to one token.
func (w *LuksKeyslotWarden) UnlockWithToken(deviceID, tokenID, credential string) (UnlockSession, error) {
	return UnlockSession{}, errNotImplemented
}

// CloseSession releases the keyslot claimed by one session.
func (w *LuksKeyslotWarden) CloseSession(sessionID string) error {
	return errNotImplemented
}

// SlotState returns one keyslot state.
func (w *LuksKeyslotWarden) SlotState(slot int) (Keyslot, bool) {
	return Keyslot{}, false
}

// TokenState returns one token binding.
func (w *LuksKeyslotWarden) TokenState(tokenID string) (Token, bool) {
	return Token{}, false
}

// FailureCount returns the consecutive failure count of one device.
func (w *LuksKeyslotWarden) FailureCount(deviceID string) int {
	return 0
}

// HeaderView returns the current header generation summary.
func (w *LuksKeyslotWarden) HeaderView() Header {
	return Header{}
}

// MarkBackup records the generation held by the external header backup.
func (w *LuksKeyslotWarden) MarkBackup(generation int) error {
	return errNotImplemented
}

// Stats reports slot, token, session and lockout counts.
func (w *LuksKeyslotWarden) Stats() LuksStats {
	return LuksStats{}
}

// Snapshot exports the header, tokens and per-device failure counters.
func (w *LuksKeyslotWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the header state from a snapshot.
func (w *LuksKeyslotWarden) Restore(data []byte) error {
	return errNotImplemented
}
