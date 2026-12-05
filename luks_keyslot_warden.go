package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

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

const (
	slotInactive = "inactive"
	slotActive   = "active"
	slotErased   = "erased"

	initialGeneration = 1

	snapshotMagic      = "LKWSNAP1"
	snapshotVersion    = 1
	snapshotHeaderSize = 8 + 4 + 8 + 32
)

type keyslotState struct {
	state    string
	salt     []byte
	verifier []byte
}

type tokenState struct {
	token    Token
	verifier []byte
}

// LuksKeyslotWarden owns the encrypted header, keyslot lifecycle, tokens,
// per-device failure counters and open unlock sessions.
type LuksKeyslotWarden struct {
	cfg LuksConfig

	mu               sync.Mutex
	generation       int
	backupGeneration int
	slots            []keyslotState
	tokens           map[string]*tokenState
	failures         map[string]int
	sessions         map[string]UnlockSession
	nextSession      int
}

// NewLuksKeyslotWarden builds an empty header with the given bounds.
func NewLuksKeyslotWarden(cfg LuksConfig) *LuksKeyslotWarden {
	w := &LuksKeyslotWarden{
		cfg:              cfg,
		generation:       initialGeneration,
		backupGeneration: initialGeneration,
		tokens:           make(map[string]*tokenState),
		failures:         make(map[string]int),
		sessions:         make(map[string]UnlockSession),
	}
	if cfg.Slots > 0 {
		w.slots = make([]keyslotState, cfg.Slots)
	}
	for i := range w.slots {
		w.slots[i].state = slotInactive
	}
	return w
}

// Config returns the bounds the warden was built with.
func (w *LuksKeyslotWarden) Config() LuksConfig {
	return w.cfg
}

// ActivateSlot activates one keyslot or rotates its credential.
func (w *LuksKeyslotWarden) ActivateSlot(slot int, passphrase string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.slotError(slot); err != nil {
		return err
	}
	st := &w.slots[slot]
	switch st.state {
	case slotErased:
		return ErrSlotErased
	case slotActive:
		// Rotation keeps the salt and replaces only the credential verifier.
		st.verifier = slotVerifier(st.salt, passphrase)
	case slotInactive:
		salt := deriveSalt(slot)
		st.state = slotActive
		st.salt = salt
		st.verifier = slotVerifier(salt, passphrase)
	default:
		return ErrSlotErased
	}

	w.generation++
	return nil
}

// EraseSlot destroys one keyslot and invalidates tokens bound to it.
func (w *LuksKeyslotWarden) EraseSlot(slot int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.slotError(slot); err != nil {
		return err
	}
	st := &w.slots[slot]
	if st.state == slotErased {
		// Erasing an already erased slot is an idempotent success.
		return nil
	}

	st.state = slotErased
	st.salt = nil
	st.verifier = nil

	for _, tok := range w.tokens {
		if tok.token.Slot == slot {
			tok.token.Active = false
			tok.verifier = nil
			// Keep the identifier so a duplicate stays detectable.
		}
	}

	w.generation++
	return nil
}

// BindToken binds one credential to an active keyslot.
func (w *LuksKeyslotWarden) BindToken(tokenID string, slot int, credential string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.slotError(slot); err != nil {
		return err
	}
	if tokenID == "" {
		return ErrTokenInvalid
	}
	if _, exists := w.tokens[tokenID]; exists {
		return ErrTokenExists
	}
	if w.slots[slot].state != slotActive {
		return ErrTokenInvalid
	}
	if len(w.tokens) >= w.cfg.MaxTokens {
		return ErrTokenLimit
	}

	w.tokens[tokenID] = &tokenState{
		token: Token{
			TokenID: tokenID,
			Slot:    slot,
			Active:  true,
		},
		verifier: tokenVerifier(tokenID, credential),
	}
	w.generation++
	return nil
}

// Unlock opens a session on the first matching active keyslot.
func (w *LuksKeyslotWarden) Unlock(deviceID, passphrase string) (UnlockSession, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if deviceID == "" {
		return UnlockSession{}, ErrInvalidDevice
	}
	if w.isLocked(deviceID) {
		return UnlockSession{}, ErrDeviceLocked
	}

	for slot := range w.slots {
		st := &w.slots[slot]
		if st.state != slotActive {
			continue
		}
		if !verifierMatches(st.verifier, slotVerifier(st.salt, passphrase)) {
			continue
		}
		// The smallest matching slot wins. If it is already claimed, the
		// request is refused without touching the failure counter.
		if w.slotBusy(slot) {
			return UnlockSession{}, ErrSlotBusy
		}

		w.resetFailures(deviceID)
		return w.openSession(deviceID, slot, false), nil
	}

	return UnlockSession{}, w.recordFailure(deviceID)
}

// UnlockWithToken opens a session on the keyslot bound to one token.
func (w *LuksKeyslotWarden) UnlockWithToken(deviceID, tokenID, credential string) (UnlockSession, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if deviceID == "" {
		return UnlockSession{}, ErrInvalidDevice
	}
	if w.isLocked(deviceID) {
		return UnlockSession{}, ErrDeviceLocked
	}
	if tokenID == "" {
		return UnlockSession{}, ErrTokenInvalid
	}

	tok, exists := w.tokens[tokenID]
	if !exists || !tok.token.Active {
		return UnlockSession{}, ErrTokenInvalid
	}
	slot := tok.token.Slot
	if !w.validSlot(slot) || w.slots[slot].state != slotActive {
		return UnlockSession{}, ErrTokenInvalid
	}
	if !verifierMatches(tok.verifier, tokenVerifier(tokenID, credential)) {
		return UnlockSession{}, w.recordFailure(deviceID)
	}
	if w.slotBusy(slot) {
		return UnlockSession{}, ErrSlotBusy
	}

	w.resetFailures(deviceID)
	return w.openSession(deviceID, slot, true), nil
}

// CloseSession releases the keyslot claimed by one session.
func (w *LuksKeyslotWarden) CloseSession(sessionID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.sessions[sessionID]; !exists {
		return ErrSessionUnknown
	}
	delete(w.sessions, sessionID)
	return nil
}

// SlotState returns one keyslot state.
func (w *LuksKeyslotWarden) SlotState(slot int) (Keyslot, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.validSlot(slot) {
		return Keyslot{}, false
	}
	st := w.slots[slot]
	out := Keyslot{Slot: slot, State: st.state}
	if len(st.salt) > 0 {
		out.Salt = append([]byte(nil), st.salt...)
	}
	return out, true
}

// TokenState returns one token binding.
func (w *LuksKeyslotWarden) TokenState(tokenID string) (Token, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	tok, exists := w.tokens[tokenID]
	if !exists {
		return Token{}, false
	}
	return tok.token, true
}

// FailureCount returns the consecutive failure count of one device.
func (w *LuksKeyslotWarden) FailureCount(deviceID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failures[deviceID]
}

// HeaderView returns the current header generation summary.
func (w *LuksKeyslotWarden) HeaderView() Header {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Header{
		Generation:       w.generation,
		BackupGeneration: w.backupGeneration,
		Slots:            len(w.slots),
		Tokens:           len(w.tokens),
	}
}

// MarkBackup records the generation held by the external header backup.
func (w *LuksKeyslotWarden) MarkBackup(generation int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	switch {
	case generation > w.generation:
		return ErrBackupAhead
	case generation < w.generation:
		return ErrBackupBehind
	}
	w.backupGeneration = generation
	return nil
}

// Stats reports slot, token, session and lockout counts.
func (w *LuksKeyslotWarden) Stats() LuksStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	out := LuksStats{
		Tokens:   len(w.tokens),
		Sessions: len(w.sessions),
	}
	for i := range w.slots {
		switch w.slots[i].state {
		case slotActive:
			out.ActiveSlots++
		case slotErased:
			out.ErasedSlots++
		}
	}
	limit := w.maxFailures()
	for _, count := range w.failures {
		if count >= limit {
			out.LockedDevices++
		}
	}
	return out
}

// Snapshot exports the header, tokens and per-device failure counters.
func (w *LuksKeyslotWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return encodeSnapshot(w.snapshotLocked())
}

// Restore replaces the header state from a snapshot.
func (w *LuksKeyslotWarden) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	decoded, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if err := w.validateSnapshot(decoded); err != nil {
		return ErrBadSnapshot
	}
	if decoded.Generation < w.generation {
		// The restore flow may read a stale backup, but writing its
		// generation back into the live header would roll the header
		// backwards. Such a write-back is refused atomically.
		return ErrBackupBehind
	}

	newSlots := make([]keyslotState, len(w.slots))
	for i := range newSlots {
		ss := decoded.Slots[i]
		newSlots[i] = keyslotState{
			state:    ss.State,
			salt:     cloneBytes(ss.Salt),
			verifier: cloneBytes(ss.Verifier),
		}
	}

	newTokens := make(map[string]*tokenState, len(decoded.Tokens))
	for _, ts := range decoded.Tokens {
		newTokens[ts.TokenID] = &tokenState{
			token: Token{
				TokenID: ts.TokenID,
				Slot:    ts.Slot,
				Active:  ts.Active,
			},
			verifier: cloneBytes(ts.Verifier),
		}
	}

	newFailures := make(map[string]int, len(decoded.Failures))
	for device, count := range decoded.Failures {
		newFailures[device] = count
	}

	// Commit the whole header at once. Sessions are deliberately not part of
	// a snapshot, so a restore always starts with no open sessions.
	w.generation = decoded.Generation
	w.backupGeneration = decoded.BackupGeneration
	w.slots = newSlots
	w.tokens = newTokens
	w.failures = newFailures
	w.sessions = make(map[string]UnlockSession)
	// Keep the session counter monotonic so identifiers from before the
	// restore are never silently reused.
	return nil
}

func (w *LuksKeyslotWarden) validSlot(slot int) bool {
	return slot >= 0 && slot < len(w.slots)
}

func (w *LuksKeyslotWarden) slotError(slot int) error {
	switch {
	case slot < 0:
		// A negative index is both structurally invalid and out of range;
		// report both classifications while keeping the header untouched.
		return errors.Join(ErrInvalidSlot, ErrSlotNotFound)
	case slot >= len(w.slots):
		return ErrSlotNotFound
	default:
		return nil
	}
}

func (w *LuksKeyslotWarden) maxFailures() int {
	if w.cfg.MaxFailures > 0 {
		return w.cfg.MaxFailures
	}
	return 1
}

func (w *LuksKeyslotWarden) isLocked(deviceID string) bool {
	return w.failures[deviceID] >= w.maxFailures()
}

func (w *LuksKeyslotWarden) recordFailure(deviceID string) error {
	w.failures[deviceID]++
	if w.isLocked(deviceID) {
		return ErrDeviceLocked
	}
	return ErrBadCredential
}

func (w *LuksKeyslotWarden) resetFailures(deviceID string) {
	delete(w.failures, deviceID)
}

func (w *LuksKeyslotWarden) slotBusy(slot int) bool {
	for _, session := range w.sessions {
		if session.Slot == slot {
			return true
		}
	}
	return false
}

func (w *LuksKeyslotWarden) openSession(deviceID string, slot int, tokenBound bool) UnlockSession {
	w.nextSession++
	session := UnlockSession{
		SessionID:  "session-" + strconv.Itoa(w.nextSession),
		DeviceID:   deviceID,
		Slot:       slot,
		Generation: w.generation,
		TokenBound: tokenBound,
	}
	w.sessions[session.SessionID] = session
	return session
}

func deriveSalt(slot int) []byte {
	h := sha256.New()
	h.Write([]byte("luks-keyslot-salt\x00"))
	h.Write([]byte(strconv.Itoa(slot)))
	return h.Sum(nil)
}

func slotVerifier(salt []byte, passphrase string) []byte {
	h := sha256.New()
	h.Write([]byte("luks-slot-credential\x00"))
	h.Write(salt)
	h.Write([]byte{0})
	h.Write([]byte(passphrase))
	return h.Sum(nil)
}

func tokenVerifier(tokenID, credential string) []byte {
	h := sha256.New()
	h.Write([]byte("luks-token-credential\x00"))
	h.Write([]byte(tokenID))
	h.Write([]byte{0})
	h.Write([]byte(credential))
	return h.Sum(nil)
}

func verifierMatches(stored, offered []byte) bool {
	if len(stored) == 0 || len(stored) != len(offered) {
		return false
	}
	return subtle.ConstantTimeCompare(stored, offered) == 1
}

func cloneBytes(in []byte) []byte {
	if len(in) == 0 {
		return nil
	}
	return append([]byte(nil), in...)
}

type snapshotSlot struct {
	Index    int    `json:"index"`
	State    string `json:"state"`
	Salt     []byte `json:"salt,omitempty"`
	Verifier []byte `json:"verifier,omitempty"`
}

type snapshotToken struct {
	TokenID  string `json:"token_id"`
	Slot     int    `json:"slot"`
	Active   bool   `json:"active"`
	Verifier []byte `json:"verifier,omitempty"`
}

type snapshotState struct {
	Version          int             `json:"version"`
	Generation       int             `json:"generation"`
	BackupGeneration int             `json:"backup_generation"`
	Slots            []snapshotSlot  `json:"slots"`
	Tokens           []snapshotToken `json:"tokens"`
	Failures         map[string]int  `json:"failures,omitempty"`
}

func (w *LuksKeyslotWarden) snapshotLocked() snapshotState {
	out := snapshotState{
		Version:          snapshotVersion,
		Generation:       w.generation,
		BackupGeneration: w.backupGeneration,
		Slots:            make([]snapshotSlot, len(w.slots)),
	}
	for i := range w.slots {
		st := &w.slots[i]
		out.Slots[i] = snapshotSlot{
			Index:    i,
			State:    st.state,
			Salt:     cloneBytes(st.salt),
			Verifier: cloneBytes(st.verifier),
		}
	}

	ids := make([]string, 0, len(w.tokens))
	for id := range w.tokens {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out.Tokens = make([]snapshotToken, 0, len(ids))
	for _, id := range ids {
		tok := w.tokens[id]
		out.Tokens = append(out.Tokens, snapshotToken{
			TokenID:  tok.token.TokenID,
			Slot:     tok.token.Slot,
			Active:   tok.token.Active,
			Verifier: cloneBytes(tok.verifier),
		})
	}

	if len(w.failures) > 0 {
		out.Failures = make(map[string]int, len(w.failures))
		for device, count := range w.failures {
			out.Failures[device] = count
		}
	}
	return out
}

func encodeSnapshot(state snapshotState) ([]byte, error) {
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	buf := bytes.NewBuffer(make([]byte, 0, snapshotHeaderSize+len(payload)))
	buf.WriteString(snapshotMagic)
	if err := binary.Write(buf, binary.LittleEndian, uint32(snapshotVersion)); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.LittleEndian, uint64(len(payload))); err != nil {
		return nil, err
	}
	buf.Write(sum[:])
	buf.Write(payload)
	return buf.Bytes(), nil
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var state snapshotState
	if len(data) < snapshotHeaderSize {
		return state, ErrBadSnapshot
	}
	if string(data[:8]) != snapshotMagic {
		return state, ErrBadSnapshot
	}
	version := binary.LittleEndian.Uint32(data[8:12])
	if version != snapshotVersion {
		return state, ErrBadSnapshot
	}
	length := binary.LittleEndian.Uint64(data[12:20])
	if length != uint64(len(data)-snapshotHeaderSize) {
		return state, ErrBadSnapshot
	}
	payload := data[snapshotHeaderSize:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(sum[:], data[20:52]) {
		return state, ErrBadSnapshot
	}
	if err := json.Unmarshal(payload, &state); err != nil {
		return snapshotState{}, ErrBadSnapshot
	}
	return state, nil
}

func (w *LuksKeyslotWarden) validateSnapshot(state snapshotState) error {
	if state.Version != snapshotVersion || state.Generation < initialGeneration {
		return ErrBadSnapshot
	}
	if state.BackupGeneration < 0 {
		return ErrBadSnapshot
	}
	if len(state.Slots) != len(w.slots) {
		return ErrBadSnapshot
	}
	for i := range state.Slots {
		ss := &state.Slots[i]
		if ss.Index != i {
			return ErrBadSnapshot
		}
		switch ss.State {
		case slotActive:
			if len(ss.Salt) == 0 || len(ss.Verifier) == 0 {
				return ErrBadSnapshot
			}
		case slotInactive:
			if len(ss.Salt) != 0 || len(ss.Verifier) != 0 {
				return ErrBadSnapshot
			}
		case slotErased:
			if len(ss.Salt) != 0 || len(ss.Verifier) != 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}

	seen := make(map[string]struct{}, len(state.Tokens))
	for _, ts := range state.Tokens {
		if ts.TokenID == "" {
			return ErrBadSnapshot
		}
		if _, dup := seen[ts.TokenID]; dup {
			return ErrBadSnapshot
		}
		seen[ts.TokenID] = struct{}{}
		if ts.Slot < 0 || ts.Slot >= len(state.Slots) {
			return ErrBadSnapshot
		}
		slot := state.Slots[ts.Slot]
		if ts.Active {
			if slot.State != slotActive || len(ts.Verifier) == 0 {
				return ErrBadSnapshot
			}
		} else if len(ts.Verifier) != 0 {
			return ErrBadSnapshot
		}
	}

	for device, count := range state.Failures {
		if device == "" || count < 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}
