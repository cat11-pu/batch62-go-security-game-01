package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Errors reported while sealing, collecting and assembling session cookie
// fragments.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrFragmentBudget    = errors.New("fragment budget exhausted")
	ErrFragmentIntegrity = errors.New("fragment integrity failure")
	ErrFragmentIndex     = errors.New("fragment index out of range")
	ErrTotalMismatch     = errors.New("total fragment count mismatch")
	ErrFragmentDuplicate = errors.New("fragment index duplicated")
	ErrFragmentsMissing  = errors.New("fragments missing")
	ErrAssemblyExpired   = errors.New("session assembly expired")
	ErrSessionUnknown    = errors.New("session unknown")
	ErrSessionActive     = errors.New("session already active")
	ErrBadSnapshot       = errors.New("malformed cookie snapshot")
)

const snapshotMagic = "session-cookie-snapshot-v1\n"

// CookieConfig carries the fragment size bound, the fragment count budget,
// the assembly lifetime and the integrity secret.
type CookieConfig struct {
	MaxFragmentBytes int
	MaxFragments     int
	AssemblyTTL      time.Duration
	Secret           []byte
}

// CookieFragment is one sealed piece of an oversized session state.
type CookieFragment struct {
	SessionID string
	Index     int
	Total     int
	Payload   []byte
	MAC       []byte
}

// SessionState is one fully assembled and active session.
type SessionState struct {
	SessionID string
	Payload   []byte
	Fragments int
	CreatedAt time.Time
	Active    bool
}

// CookieStats reports pending assemblies and active sessions.
type CookieStats struct {
	Sessions  int
	Pending   int
	Fragments int
	Rejected  int
	Expired   int
}

type storedFragment struct {
	payload []byte
	mac     []byte
}

type pendingAssembly struct {
	total     int
	createdAt time.Time
	fragments map[int]storedFragment
}

// SessionCookieAssembler owns fragment sealing, collection and assembly.
type SessionCookieAssembler struct {
	cfg      CookieConfig
	now      time.Time
	mu       sync.Mutex
	pending  map[string]*pendingAssembly
	active   map[string]SessionState
	rejected int
	expired  int
}

// NewSessionCookieAssembler builds an empty assembler with the given limits.
func NewSessionCookieAssembler(cfg CookieConfig) *SessionCookieAssembler {
	return &SessionCookieAssembler{
		cfg:     cfg,
		pending: make(map[string]*pendingAssembly),
		active:  make(map[string]SessionState),
	}
}

// Config returns the limits the assembler was built with.
func (a *SessionCookieAssembler) Config() CookieConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for assembly expiry.
func (a *SessionCookieAssembler) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

func (a *SessionCookieAssembler) clock() time.Time {
	if a.now.IsZero() {
		return time.Now()
	}
	return a.now
}

// computeMAC binds one integrity mark to the session id, the index, the
// declared total and the fragment payload. It is stateless and computed per
// session per fragment, so no global shared state is involved.
func computeMAC(secret []byte, sessionID string, index, total int, payload []byte) []byte {
	h := hmac.New(sha256.New, secret)
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], uint32(len(sessionID)))
	h.Write(buf[:])
	h.Write([]byte(sessionID))
	binary.BigEndian.PutUint32(buf[:], uint32(index))
	h.Write(buf[:])
	binary.BigEndian.PutUint32(buf[:], uint32(total))
	h.Write(buf[:])
	h.Write(payload)
	return h.Sum(nil)
}

func cloneBytes(in []byte) []byte {
	if len(in) == 0 {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

// Seal splits one payload into numbered fragments and attaches one integrity
// mark per fragment.
func (a *SessionCookieAssembler) Seal(sessionID string, payload []byte) ([]CookieFragment, error) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()

	if len(cfg.Secret) == 0 || sessionID == "" || len(payload) == 0 || cfg.MaxFragmentBytes <= 0 {
		return nil, ErrInvalidRequest
	}

	fragmentCount := (len(payload) + cfg.MaxFragmentBytes - 1) / cfg.MaxFragmentBytes
	if cfg.MaxFragments > 0 && fragmentCount > cfg.MaxFragments {
		return nil, ErrFragmentBudget
	}

	fragments := make([]CookieFragment, 0, fragmentCount)
	for start := 0; start < len(payload); start += cfg.MaxFragmentBytes {
		end := start + cfg.MaxFragmentBytes
		if end > len(payload) {
			end = len(payload)
		}
		chunk := cloneBytes(payload[start:end])
		index := len(fragments)
		fragments = append(fragments, CookieFragment{
			SessionID: sessionID,
			Index:     index,
			Total:     fragmentCount,
			Payload:   chunk,
			MAC:       computeMAC(cfg.Secret, sessionID, index, fragmentCount, chunk),
		})
	}
	return fragments, nil
}

// rejectGroupLocked discards every fragment collected for one pending session
// and counts the group as rejected.
func (a *SessionCookieAssembler) rejectGroupLocked(sessionID string) {
	if _, ok := a.pending[sessionID]; ok {
		delete(a.pending, sessionID)
		a.rejected++
	}
}

// AddCookie accepts one fragment after checking its index range and integrity
// mark.
func (a *SessionCookieAssembler) AddCookie(sessionID string, index, total int, payload, mac []byte) error {
	if sessionID == "" {
		return ErrInvalidRequest
	}
	if total <= 0 || index < 0 || index >= total {
		return ErrFragmentIndex
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	expected := computeMAC(a.cfg.Secret, sessionID, index, total, payload)
	if len(mac) == 0 || !hmac.Equal(expected, mac) {
		return ErrFragmentIntegrity
	}

	if _, ok := a.active[sessionID]; ok {
		return ErrSessionActive
	}

	group, ok := a.pending[sessionID]
	if !ok {
		group = &pendingAssembly{
			total:     total,
			createdAt: a.clock(),
			fragments: make(map[int]storedFragment),
		}
		a.pending[sessionID] = group
	} else {
		if group.total != total {
			a.rejectGroupLocked(sessionID)
			return ErrTotalMismatch
		}
		if _, exists := group.fragments[index]; exists {
			a.rejectGroupLocked(sessionID)
			return ErrFragmentDuplicate
		}
	}

	group.fragments[index] = storedFragment{payload: cloneBytes(payload), mac: cloneBytes(mac)}
	return nil
}

// Assemble joins every fragment of one session in index order.
func (a *SessionCookieAssembler) Assemble(sessionID string) (SessionState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if state, ok := a.active[sessionID]; ok {
		state.Payload = cloneBytes(state.Payload)
		return state, nil
	}

	group, ok := a.pending[sessionID]
	if !ok {
		return SessionState{}, ErrSessionUnknown
	}

	if a.cfg.AssemblyTTL > 0 && a.clock().Sub(group.createdAt) > a.cfg.AssemblyTTL {
		delete(a.pending, sessionID)
		a.expired++
		return SessionState{}, ErrAssemblyExpired
	}

	if len(group.fragments) != group.total {
		return SessionState{}, ErrFragmentsMissing
	}
	joined := make([]byte, 0)
	for index := 0; index < group.total; index++ {
		fragment, ok := group.fragments[index]
		if !ok {
			return SessionState{}, ErrFragmentsMissing
		}
		joined = append(joined, fragment.payload...)
	}

	state := SessionState{
		SessionID: sessionID,
		Payload:   joined,
		Fragments: group.total,
		CreatedAt: group.createdAt,
		Active:    true,
	}
	a.active[sessionID] = state
	delete(a.pending, sessionID)

	state.Payload = cloneBytes(state.Payload)
	return state, nil
}

// Lookup returns one active session.
func (a *SessionCookieAssembler) Lookup(sessionID string) (SessionState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.active[sessionID]
	if !ok {
		return SessionState{}, false
	}
	state.Payload = cloneBytes(state.Payload)
	return state, true
}

// Drop discards the fragments of one pending assembly.
func (a *SessionCookieAssembler) Drop(sessionID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.active[sessionID]; ok {
		return ErrSessionActive
	}
	if _, ok := a.pending[sessionID]; !ok {
		return ErrSessionUnknown
	}
	delete(a.pending, sessionID)
	return nil
}

// Stats reports sessions, pending assemblies, stored fragments, rejected
// groups and expired assemblies.
func (a *SessionCookieAssembler) Stats() CookieStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := CookieStats{
		Sessions: len(a.active),
		Pending:  len(a.pending),
		Rejected: a.rejected,
		Expired:  a.expired,
	}
	for _, group := range a.pending {
		stats.Fragments += len(group.fragments)
	}
	return stats
}

type snapshotFragment struct {
	Index   int
	Total   int
	Payload []byte
	MAC     []byte
}

type snapshotPending struct {
	SessionID string
	Total     int
	CreatedAt time.Time
	Fragments []snapshotFragment
}

type snapshotEnvelope struct {
	Magic    string
	Config   CookieConfig
	Pending  []snapshotPending
	Active   []SessionState
	Rejected int
	Expired  int
}

// Snapshot exports pending fragments and active sessions.
func (a *SessionCookieAssembler) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Config:   a.cfg,
		Pending:  make([]snapshotPending, 0, len(a.pending)),
		Active:   make([]SessionState, 0, len(a.active)),
		Rejected: a.rejected,
		Expired:  a.expired,
	}
	for sessionID, group := range a.pending {
		entry := snapshotPending{
			SessionID: sessionID,
			Total:     group.total,
			CreatedAt: group.createdAt,
			Fragments: make([]snapshotFragment, 0, len(group.fragments)),
		}
		for index, fragment := range group.fragments {
			entry.Fragments = append(entry.Fragments, snapshotFragment{
				Index:   index,
				Total:   group.total,
				Payload: cloneBytes(fragment.payload),
				MAC:     cloneBytes(fragment.mac),
			})
		}
		envelope.Pending = append(envelope.Pending, entry)
	}
	for _, state := range a.active {
		state.Payload = cloneBytes(state.Payload)
		envelope.Active = append(envelope.Active, state)
	}

	data, err := json.Marshal(&envelope)
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotMagic), data...), nil
}

// Restore replaces the whole assembler state from a snapshot.
func (a *SessionCookieAssembler) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data[len(snapshotMagic):], &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic {
		return ErrBadSnapshot
	}

	pending := make(map[string]*pendingAssembly, len(envelope.Pending))
	active := make(map[string]SessionState, len(envelope.Active))

	for _, entry := range envelope.Pending {
		if entry.SessionID == "" || entry.Total <= 0 || len(entry.Fragments) == 0 {
			return ErrBadSnapshot
		}
		if _, conflict := active[entry.SessionID]; conflict {
			return ErrBadSnapshot
		}
		if _, exists := pending[entry.SessionID]; exists {
			return ErrBadSnapshot
		}
		group := &pendingAssembly{
			total:     entry.Total,
			createdAt: entry.CreatedAt,
			fragments: make(map[int]storedFragment, len(entry.Fragments)),
		}
		for _, fragment := range entry.Fragments {
			if fragment.Index < 0 || fragment.Index >= entry.Total {
				return ErrBadSnapshot
			}
			if _, duplicate := group.fragments[fragment.Index]; duplicate {
				return ErrBadSnapshot
			}
			group.fragments[fragment.Index] = storedFragment{
				payload: cloneBytes(fragment.Payload),
				mac:     cloneBytes(fragment.MAC),
			}
		}
		pending[entry.SessionID] = group
	}

	for _, state := range envelope.Active {
		if !state.Active || state.SessionID == "" {
			return ErrBadSnapshot
		}
		if _, conflict := pending[state.SessionID]; conflict {
			return ErrBadSnapshot
		}
		if _, exists := active[state.SessionID]; exists {
			return ErrBadSnapshot
		}
		active[state.SessionID] = state
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = envelope.Config
	a.pending = pending
	a.active = active
	a.rejected = envelope.Rejected
	a.expired = envelope.Expired
	return nil
}
