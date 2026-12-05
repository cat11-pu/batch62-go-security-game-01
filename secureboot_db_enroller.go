package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while enrolling PK, KEK, allowed and forbidden entries and
// while judging boot entries.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrAlreadyInitialized    = errors.New("platform key already enrolled")
	ErrNotInitialized        = errors.New("platform key not enrolled")
	ErrUnknownVariable       = errors.New("unknown secure boot variable")
	ErrSignatureMismatch     = errors.New("self signature mismatch")
	ErrUnauthorizedSigner    = errors.New("unauthorized signer")
	ErrDualSignatureRequired = errors.New("dual signature required")
	ErrRemovalForbidden      = errors.New("entry removal forbidden")
	ErrStaleUpdate           = errors.New("update timestamp not newer")
	ErrEntryBudget           = errors.New("entry budget exhausted")
	ErrBadSnapshot           = errors.New("malformed secure boot snapshot")
)

// SecureBootConfig carries the bounds on the allowed and forbidden entry sets.
// Non-positive values mean no bound.
type SecureBootConfig struct {
	MaxAllowedEntries   int
	MaxForbiddenEntries int
}

// EfiEntry is one certificate or hash entry of a secure boot variable.
type EfiEntry struct {
	Owner       string
	Fingerprint string
	Kind        string
}

// SecureBootUpdate is one signed append package for one variable.
type SecureBootUpdate struct {
	Variable   string
	Signer     string
	Timestamp  int64
	Entries    []EfiEntry
	Signatures []string
	Remove     []string
}

// SecureBootVersion describes one variable after a successful update.
type SecureBootVersion struct {
	Variable  string
	Timestamp int64
	Entries   int
}

// SecureBootVerdict is the boot decision for one entry.
type SecureBootVerdict struct {
	Allowed     bool
	Reason      string
	Fingerprint string
}

// SecureBootStats reports update, rejection and entry totals.
type SecureBootStats struct {
	Updates          int
	Rejections       int
	PkUpdates        int
	KekUpdates       int
	DbUpdates        int
	DbxUpdates       int
	AllowedEntries   int
	ForbiddenEntries int
}

const (
	variablePK  = "PK"
	variableKEK = "KEK"
	variableDB  = "DB"
	variableDBX = "DBX"

	snapshotMagic   = "gsb/batch62-go-safety-sys-01:secureboot-db-enroller"
	snapshotVersion = 1

	verdictAllowed = "allowed"
	verdictUnknown = "unknown"
	verdictRevoked = "revoked"
)

// variableState is the registered content and monotonic moment of one variable.
type variableState struct {
	entries   []EfiEntry
	timestamp int64
}

// snapshotVariable is the on-wire representation of one variable.
type snapshotVariable struct {
	Timestamp int64      `json:"timestamp"`
	Entries   []EfiEntry `json:"entries"`
}

// snapshotPayload is the versioned, self-describing snapshot envelope.
type snapshotPayload struct {
	Magic       string           `json:"magic"`
	Version     int              `json:"version"`
	Config      SecureBootConfig `json:"config"`
	Initialized bool             `json:"initialized"`
	Epoch       int64            `json:"epoch"`
	PK          snapshotVariable `json:"pk"`
	KEK         snapshotVariable `json:"kek"`
	DB          snapshotVariable `json:"db"`
	DBX         snapshotVariable `json:"dbx"`
	Stats       SecureBootStats  `json:"stats"`
}

// SecureBootDbEnroller owns the PK, KEK, allowed and forbidden variable states.
type SecureBootDbEnroller struct {
	cfg         SecureBootConfig
	mu          sync.Mutex
	initialized bool
	epoch       int64
	variables   map[string]*variableState
	stats       SecureBootStats
}

// NewSecureBootDbEnroller builds an empty enroller with the given limits.
func NewSecureBootDbEnroller(cfg SecureBootConfig) *SecureBootDbEnroller {
	return &SecureBootDbEnroller{cfg: cfg}
}

// Config returns the limits the enroller was built with.
func (e *SecureBootDbEnroller) Config() SecureBootConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Initialize enrolls the self-signed platform key.
func (e *SecureBootDbEnroller) Initialize(pk EfiEntry, signature string, timestamp int64) (SecureBootVersion, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.initialized {
		return SecureBootVersion{}, ErrAlreadyInitialized
	}
	if pk.Owner == "" || pk.Fingerprint == "" || pk.Kind != "cert" || timestamp < 0 {
		return SecureBootVersion{}, ErrInvalidRequest
	}
	if signature != pk.Fingerprint {
		return SecureBootVersion{}, ErrSignatureMismatch
	}

	e.initialized = true
	e.epoch = timestamp
	e.variables = map[string]*variableState{
		variablePK:  {entries: []EfiEntry{pk}, timestamp: timestamp},
		variableKEK: {entries: []EfiEntry{}, timestamp: 0},
		variableDB:  {entries: []EfiEntry{}, timestamp: 0},
		variableDBX: {entries: []EfiEntry{}, timestamp: 0},
	}
	e.stats.Updates++
	e.stats.PkUpdates++

	return SecureBootVersion{Variable: variablePK, Timestamp: timestamp, Entries: 1}, nil
}

// Apply enrolls one signed package into one variable, atomically.
func (e *SecureBootDbEnroller) Apply(update SecureBootUpdate) (SecureBootVersion, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	version, err := e.applyLocked(update)
	if err != nil {
		e.stats.Rejections++
	}
	return version, err
}

func (e *SecureBootDbEnroller) applyLocked(update SecureBootUpdate) (SecureBootVersion, error) {
	if !e.initialized {
		return SecureBootVersion{}, ErrNotInitialized
	}
	key, known := normalizeVariable(update.Variable)
	if !known {
		return SecureBootVersion{}, ErrUnknownVariable
	}
	if update.Signer == "" || !containsString(update.Signatures, update.Signer) {
		return SecureBootVersion{}, ErrInvalidRequest
	}
	cleaned, err := prepareEntries(update.Entries)
	if err != nil {
		return SecureBootVersion{}, err
	}
	if key == variableKEK && len(cleaned) != 1 {
		return SecureBootVersion{}, ErrInvalidRequest
	}
	if (key == variableDB || key == variableDBX) && len(update.Remove) > 0 {
		return SecureBootVersion{}, ErrRemovalForbidden
	}
	if !e.timestampFreshLocked(key, update.Timestamp) {
		return SecureBootVersion{}, ErrStaleUpdate
	}

	switch key {
	case variablePK:
		if !containsString(update.Signatures, e.pkFingerprintLocked()) {
			return SecureBootVersion{}, ErrUnauthorizedSigner
		}
		state := e.variables[variablePK]
		state.entries = cleaned
		state.timestamp = update.Timestamp
		e.stats.Updates++
		e.stats.PkUpdates++
		return SecureBootVersion{Variable: variablePK, Timestamp: update.Timestamp, Entries: len(cleaned)}, nil

	case variableKEK:
		newFingerprint := cleaned[0].Fingerprint
		currentKEK := e.kekFingerprintLocked()
		if currentKEK == "" {
			if !containsString(update.Signatures, e.pkFingerprintLocked()) ||
				!containsString(update.Signatures, newFingerprint) {
				return SecureBootVersion{}, ErrDualSignatureRequired
			}
		} else {
			if !containsString(update.Signatures, currentKEK) ||
				!containsString(update.Signatures, newFingerprint) {
				return SecureBootVersion{}, ErrDualSignatureRequired
			}
		}
		state := e.variables[variableKEK]
		state.entries = []EfiEntry{cleaned[0]}
		state.timestamp = update.Timestamp
		e.stats.Updates++
		e.stats.KekUpdates++
		return SecureBootVersion{Variable: variableKEK, Timestamp: update.Timestamp, Entries: 1}, nil

	case variableDB, variableDBX:
		if !e.librarySignerAuthorizedLocked(update.Signatures) {
			return SecureBootVersion{}, ErrUnauthorizedSigner
		}
		state := e.variables[key]
		merged := mergeFingerprintUnique(state.entries, cleaned)
		limit := e.cfg.MaxAllowedEntries
		if key == variableDBX {
			limit = e.cfg.MaxForbiddenEntries
		}
		if limit > 0 && len(merged) > limit {
			return SecureBootVersion{}, ErrEntryBudget
		}
		state.entries = merged
		state.timestamp = update.Timestamp
		e.stats.Updates++
		if key == variableDB {
			e.stats.DbUpdates++
			e.stats.AllowedEntries = len(merged)
		} else {
			e.stats.DbxUpdates++
			e.stats.ForbiddenEntries = len(merged)
		}
		return SecureBootVersion{Variable: key, Timestamp: update.Timestamp, Entries: len(merged)}, nil
	}

	return SecureBootVersion{}, ErrUnknownVariable
}

// Entries returns a copy of the entries registered for one variable.
func (e *SecureBootDbEnroller) Entries(variable string) ([]EfiEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.initialized {
		return nil, false
	}
	key, ok := normalizeVariable(variable)
	if !ok {
		return nil, false
	}
	state := e.variables[key]
	entries := make([]EfiEntry, len(state.entries))
	copy(entries, state.entries)
	return entries, true
}

// Version returns the monotonic timestamp of one variable.
func (e *SecureBootDbEnroller) Version(variable string) (int64, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.initialized {
		return 0, false
	}
	key, ok := normalizeVariable(variable)
	if !ok {
		return 0, false
	}
	return e.variables[key].timestamp, true
}

// Judge decides whether one entry may boot, checking the revocation library
// before the allowed library so an overlapping fingerprint is revoked.
func (e *SecureBootDbEnroller) Judge(entry EfiEntry) (SecureBootVerdict, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.initialized {
		return SecureBootVerdict{}, ErrNotInitialized
	}
	fingerprint := entry.Fingerprint
	if containsFingerprint(e.variables[variableDBX].entries, fingerprint) {
		return SecureBootVerdict{Allowed: false, Reason: verdictRevoked, Fingerprint: fingerprint}, nil
	}
	if containsFingerprint(e.variables[variableDB].entries, fingerprint) {
		return SecureBootVerdict{Allowed: true, Reason: verdictAllowed, Fingerprint: fingerprint}, nil
	}
	return SecureBootVerdict{Allowed: false, Reason: verdictUnknown, Fingerprint: fingerprint}, nil
}

// AuthorizedSigners returns the master key first and the current key exchange
// key second; absent keys are omitted.
func (e *SecureBootDbEnroller) AuthorizedSigners() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	signers := make([]string, 0, 2)
	if !e.initialized {
		return signers
	}
	if pk := e.pkFingerprintLocked(); pk != "" {
		signers = append(signers, pk)
	}
	if kek := e.kekFingerprintLocked(); kek != "" {
		signers = append(signers, kek)
	}
	return signers
}

// Stats reports the accumulated counters and entry gauges.
func (e *SecureBootDbEnroller) Stats() SecureBootStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

// Snapshot exports variables, moments, keys, configuration and counters.
func (e *SecureBootDbEnroller) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	payload := snapshotPayload{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      e.cfg,
		Initialized: e.initialized,
		Epoch:       e.epoch,
		PK:          e.snapshotVariableLocked(variablePK),
		KEK:         e.snapshotVariableLocked(variableKEK),
		DB:          e.snapshotVariableLocked(variableDB),
		DBX:         e.snapshotVariableLocked(variableDBX),
		Stats:       e.stats,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole enroller state from a versioned snapshot.
func (e *SecureBootDbEnroller) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	for _, variable := range []snapshotVariable{payload.PK, payload.KEK, payload.DB, payload.DBX} {
		if variable.Timestamp < 0 {
			return ErrBadSnapshot
		}
		for _, entry := range variable.Entries {
			if entry.Owner == "" || entry.Fingerprint == "" {
				return ErrBadSnapshot
			}
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = payload.Config
	e.initialized = payload.Initialized
	e.epoch = payload.Epoch
	e.variables = map[string]*variableState{
		variablePK:  {entries: cloneEntries(payload.PK.Entries), timestamp: payload.PK.Timestamp},
		variableKEK: {entries: cloneEntries(payload.KEK.Entries), timestamp: payload.KEK.Timestamp},
		variableDB:  {entries: cloneEntries(payload.DB.Entries), timestamp: payload.DB.Timestamp},
		variableDBX: {entries: cloneEntries(payload.DBX.Entries), timestamp: payload.DBX.Timestamp},
	}
	e.stats = payload.Stats
	return nil
}

func (e *SecureBootDbEnroller) snapshotVariableLocked(key string) snapshotVariable {
	state := e.variables[key]
	if state == nil {
		return snapshotVariable{Entries: []EfiEntry{}}
	}
	return snapshotVariable{Timestamp: state.timestamp, Entries: cloneEntries(state.entries)}
}

func (e *SecureBootDbEnroller) pkFingerprintLocked() string {
	if state := e.variables[variablePK]; state != nil && len(state.entries) > 0 {
		return state.entries[0].Fingerprint
	}
	return ""
}

func (e *SecureBootDbEnroller) kekFingerprintLocked() string {
	if state := e.variables[variableKEK]; state != nil && len(state.entries) > 0 {
		return state.entries[0].Fingerprint
	}
	return ""
}

func (e *SecureBootDbEnroller) librarySignerAuthorizedLocked(signatures []string) bool {
	if pk := e.pkFingerprintLocked(); pk != "" && containsString(signatures, pk) {
		return true
	}
	if kek := e.kekFingerprintLocked(); kek != "" && containsString(signatures, kek) {
		return true
	}
	return false
}

// timestampFreshLocked enforces strictly monotonic moments per variable. Until a
// variable has its own first accepted update, the platform-key enrollment
// epoch is the lower bound, so a package stamped at or before initialization
// cannot advance that variable.
func (e *SecureBootDbEnroller) timestampFreshLocked(key string, timestamp int64) bool {
	floor := e.epoch
	if state := e.variables[key]; state != nil && state.timestamp > floor {
		floor = state.timestamp
	}
	return timestamp > floor
}

func normalizeVariable(name string) (string, bool) {
	normalized := strings.ToUpper(name)
	switch normalized {
	case variablePK, variableKEK, variableDB, variableDBX:
		return normalized, true
	default:
		return "", false
	}
}

func prepareEntries(entries []EfiEntry) ([]EfiEntry, error) {
	if len(entries) == 0 {
		return nil, ErrInvalidRequest
	}
	seen := make(map[string]struct{}, len(entries))
	cleaned := make([]EfiEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Owner == "" || entry.Fingerprint == "" {
			return nil, ErrInvalidRequest
		}
		if _, duplicate := seen[entry.Fingerprint]; duplicate {
			continue
		}
		seen[entry.Fingerprint] = struct{}{}
		cleaned = append(cleaned, entry)
	}
	return cleaned, nil
}

func mergeFingerprintUnique(existing, batch []EfiEntry) []EfiEntry {
	merged := make([]EfiEntry, 0, len(existing)+len(batch))
	seen := make(map[string]struct{}, len(existing)+len(batch))
	appendUnique := func(entry EfiEntry) {
		if _, ok := seen[entry.Fingerprint]; ok {
			return
		}
		seen[entry.Fingerprint] = struct{}{}
		merged = append(merged, entry)
	}
	for _, entry := range existing {
		appendUnique(entry)
	}
	for _, entry := range batch {
		appendUnique(entry)
	}
	return merged
}

func cloneEntries(entries []EfiEntry) []EfiEntry {
	cloned := make([]EfiEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func containsFingerprint(entries []EfiEntry, fingerprint string) bool {
	for i := range entries {
		if entries[i].Fingerprint == fingerprint {
			return true
		}
	}
	return false
}

func containsString(items []string, wanted string) bool {
	for _, item := range items {
		if item == wanted {
			return true
		}
	}
	return false
}
