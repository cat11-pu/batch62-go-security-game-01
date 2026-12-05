package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering keys and verifying callbacks.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrKeyExists         = errors.New("callback key already registered")
	ErrKeyUnknown        = errors.New("callback key unknown")
	ErrKeyRetired        = errors.New("callback key retired")
	ErrStaleTimestamp    = errors.New("callback timestamp outside the window")
	ErrSignatureMismatch = errors.New("callback signature mismatch")
	ErrReplay            = errors.New("callback signature already consumed")
	ErrReplayBudget      = errors.New("replay set budget exhausted")
	ErrBadSnapshot       = errors.New("malformed callback snapshot")
)

const (
	signatureDomain = "gsb.callback-signature.v1"
	snapshotVersion = 1
	acceptedReason  = "accepted"
)

// SignatureConfig carries the accepted timestamp window and the replay set
// bound. A non-positive replay bound means no bound.
type SignatureConfig struct {
	Window           int64
	MaxReplayEntries int
}

// CallbackKey is one shared key of one generation.
type CallbackKey struct {
	ID         string
	Secret     string
	Generation int
}

// KeyInfo describes one registered key without exposing its secret.
type KeyInfo struct {
	ID         string
	Generation int
	Retired    bool
}

// CallbackRequest is one callback presented for verification.
type CallbackRequest struct {
	KeyID     string
	Method    string
	Path      string
	Body      []byte
	Timestamp int64
	Signature string
}

// CallbackVerdict is the admission decision for one callback.
type CallbackVerdict struct {
	Accepted bool
	KeyID    string
	Path     string
	Reason   string
}

// SignatureStats reports key, verification and replay counters.
type SignatureStats struct {
	Keys          int
	ActiveKeys    int
	Accepted      uint64
	Rejected      uint64
	Replays       uint64
	ReplayEntries int
}

type callbackKeyRecord struct {
	key     CallbackKey
	retired bool
}

type replayRecord struct {
	timestamp int64
	keyID     string
}

// CallbackSignatureGate owns registered key generations, the module clock and
// the replay set.
type CallbackSignatureGate struct {
	cfg SignatureConfig
	mu  sync.Mutex

	now      int64
	keys     map[string]*callbackKeyRecord
	replay   map[string]replayRecord
	accepted uint64
	rejected uint64
	replays  uint64
}

// NewCallbackSignatureGate builds an empty gate with the given limits.
func NewCallbackSignatureGate(cfg SignatureConfig) *CallbackSignatureGate {
	return &CallbackSignatureGate{
		cfg:    cfg,
		keys:   make(map[string]*callbackKeyRecord),
		replay: make(map[string]replayRecord),
	}
}

// Config returns the limits currently configured on the gate.
func (g *CallbackSignatureGate) Config() SignatureConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the module clock used for timestamp and replay decisions.
func (g *CallbackSignatureGate) SetNow(now int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterKey registers one key generation.
func (g *CallbackSignatureGate) RegisterKey(key CallbackKey) error {
	if strings.TrimSpace(key.ID) == "" || strings.TrimSpace(key.Secret) == "" || key.Generation <= 0 {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()
	if _, exists := g.keys[key.ID]; exists {
		return ErrKeyExists
	}
	g.keys[key.ID] = &callbackKeyRecord{key: key}
	return nil
}

// RetireKey retires one key generation. Retirement is terminal.
func (g *CallbackSignatureGate) RetireKey(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	key, ok := g.keys[keyID]
	if !ok {
		return ErrKeyUnknown
	}
	if key.retired {
		return ErrKeyRetired
	}
	key.retired = true
	return nil
}

// KeyInfo returns one registered key without its secret.
func (g *CallbackSignatureGate) KeyInfo(keyID string) (KeyInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key, ok := g.keys[keyID]
	if !ok {
		return KeyInfo{}, false
	}
	return KeyInfo{
		ID:         key.key.ID,
		Generation: key.key.Generation,
		Retired:    key.retired,
	}, true
}

// Compute produces the signature a callback with these fields must carry.
func (g *CallbackSignatureGate) Compute(method, path string, body []byte, timestamp int64, keyID string) (string, error) {
	if strings.TrimSpace(method) == "" || strings.TrimSpace(path) == "" || strings.TrimSpace(keyID) == "" {
		return "", ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	key, ok := g.keys[keyID]
	if !ok {
		return "", ErrKeyUnknown
	}
	if key.retired {
		return "", ErrKeyRetired
	}
	return computeSignature(key.key.Secret, method, path, body, timestamp, keyID), nil
}

// Verify adjudicates one callback. Signature verification and replay
// registration happen under one lock, so a signature can be accepted exactly
// once even when submitted concurrently.
func (g *CallbackSignatureGate) Verify(req CallbackRequest) (CallbackVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()
	g.pruneReplayLocked()

	if strings.TrimSpace(req.KeyID) == "" ||
		strings.TrimSpace(req.Method) == "" ||
		strings.TrimSpace(req.Path) == "" ||
		strings.TrimSpace(req.Signature) == "" {
		return g.rejectLocked(req, ErrInvalidRequest)
	}

	key, ok := g.keys[req.KeyID]
	if !ok {
		return g.rejectLocked(req, ErrKeyUnknown)
	}
	if key.retired {
		return g.rejectLocked(req, ErrKeyRetired)
	}
	if !timestampInWindow(req.Timestamp, g.now, g.cfg.Window) {
		return g.rejectLocked(req, ErrStaleTimestamp)
	}

	consumed, alreadyConsumed := g.replay[req.Signature]
	if alreadyConsumed && consumed.keyID != req.KeyID {
		return g.rejectLocked(req, ErrReplay)
	}

	expected := computeSignature(key.key.Secret, req.Method, req.Path, req.Body, req.Timestamp, req.KeyID)
	if !hmac.Equal([]byte(expected), []byte(req.Signature)) {
		return g.rejectLocked(req, ErrSignatureMismatch)
	}

	if alreadyConsumed {
		return g.rejectLocked(req, ErrReplay)
	}
	if g.cfg.MaxReplayEntries > 0 && len(g.replay) >= g.cfg.MaxReplayEntries {
		return g.rejectLocked(req, ErrReplayBudget)
	}

	g.replay[req.Signature] = replayRecord{timestamp: req.Timestamp, keyID: req.KeyID}
	g.accepted++
	return CallbackVerdict{
		Accepted: true,
		KeyID:    req.KeyID,
		Path:     req.Path,
		Reason:   acceptedReason,
	}, nil
}

// Stats reports key, verification and replay counters.
func (g *CallbackSignatureGate) Stats() SignatureStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := SignatureStats{
		Keys:          len(g.keys),
		Accepted:      g.accepted,
		Rejected:      g.rejected,
		Replays:       g.replays,
		ReplayEntries: len(g.replay),
	}
	for _, key := range g.keys {
		if !key.retired {
			stats.ActiveKeys++
		}
	}
	return stats
}

type snapshotConfig struct {
	Window           *int64 `json:"window"`
	MaxReplayEntries *int   `json:"max_replay_entries"`
}

type snapshotKey struct {
	ID         *string `json:"id"`
	Secret     *string `json:"secret"`
	Generation *int    `json:"generation"`
	Retired    *bool   `json:"retired"`
}

type snapshotReplay struct {
	Signature *string `json:"signature"`
	Timestamp *int64  `json:"timestamp"`
	KeyID     *string `json:"key_id"`
}

type snapshotStats struct {
	Accepted *uint64 `json:"accepted"`
	Rejected *uint64 `json:"rejected"`
	Replays  *uint64 `json:"replays"`
}

type snapshotDoc struct {
	Version *int              `json:"version"`
	Config  *snapshotConfig   `json:"config"`
	Now     *int64            `json:"now"`
	Keys    *[]snapshotKey    `json:"keys"`
	Replay  *[]snapshotReplay `json:"replay"`
	Stats   *snapshotStats    `json:"stats"`
}

func valuePtr[T any](value T) *T {
	return &value
}

// Snapshot exports keys, clock, replay set, counters and limits.
func (g *CallbackSignatureGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	keys := make([]snapshotKey, 0, len(g.keys))
	keyIDs := make([]string, 0, len(g.keys))
	for id := range g.keys {
		keyIDs = append(keyIDs, id)
	}
	sort.Strings(keyIDs)
	for _, id := range keyIDs {
		record := g.keys[id]
		keys = append(keys, snapshotKey{
			ID:         valuePtr(record.key.ID),
			Secret:     valuePtr(record.key.Secret),
			Generation: valuePtr(record.key.Generation),
			Retired:    valuePtr(record.retired),
		})
	}

	replayEntries := make([]snapshotReplay, 0, len(g.replay))
	signatures := make([]string, 0, len(g.replay))
	for signature := range g.replay {
		signatures = append(signatures, signature)
	}
	sort.Strings(signatures)
	for _, signature := range signatures {
		replayEntries = append(replayEntries, snapshotReplay{
			Signature: valuePtr(signature),
			Timestamp: valuePtr(g.replay[signature].timestamp),
			KeyID:     valuePtr(g.replay[signature].keyID),
		})
	}

	doc := snapshotDoc{
		Version: valuePtr(snapshotVersion),
		Config: &snapshotConfig{
			Window:           valuePtr(g.cfg.Window),
			MaxReplayEntries: valuePtr(g.cfg.MaxReplayEntries),
		},
		Now:    valuePtr(g.now),
		Keys:   valuePtr(keys),
		Replay: valuePtr(replayEntries),
		Stats: &snapshotStats{
			Accepted: valuePtr(g.accepted),
			Rejected: valuePtr(g.rejected),
			Replays:  valuePtr(g.replays),
		},
	}
	g.mu.Unlock()

	return json.Marshal(doc)
}

// Restore replaces the whole gate state from a snapshot. The existing state is
// only replaced after the payload has been fully decoded and validated.
func (g *CallbackSignatureGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDoc
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&doc); err != nil {
		return ErrBadSnapshot
	}

	keys := make(map[string]*callbackKeyRecord, len(*doc.Keys))
	for _, exported := range *doc.Keys {
		keys[*exported.ID] = &callbackKeyRecord{
			key: CallbackKey{
				ID:         *exported.ID,
				Secret:     *exported.Secret,
				Generation: *exported.Generation,
			},
			retired: *exported.Retired,
		}
	}
	replay := make(map[string]replayRecord, len(*doc.Replay))
	for _, exported := range *doc.Replay {
		replay[*exported.Signature] = replayRecord{
			timestamp: *exported.Timestamp,
			keyID:     *exported.KeyID,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = SignatureConfig{
		Window:           *doc.Config.Window,
		MaxReplayEntries: *doc.Config.MaxReplayEntries,
	}
	g.now = *doc.Now
	g.keys = keys
	g.replay = replay
	g.accepted = *doc.Stats.Accepted
	g.rejected = *doc.Stats.Rejected
	g.replays = *doc.Stats.Replays
	return nil
}

func validateSnapshot(doc *snapshotDoc) error {
	if doc == nil ||
		doc.Version == nil || *doc.Version != snapshotVersion ||
		doc.Config == nil || doc.Config.Window == nil || doc.Config.MaxReplayEntries == nil ||
		doc.Now == nil || doc.Keys == nil || doc.Replay == nil || doc.Stats == nil ||
		doc.Stats.Accepted == nil || doc.Stats.Rejected == nil || doc.Stats.Replays == nil {
		return ErrBadSnapshot
	}
	if *doc.Stats.Replays > *doc.Stats.Rejected {
		return ErrBadSnapshot
	}

	seenKeys := make(map[string]struct{}, len(*doc.Keys))
	for _, key := range *doc.Keys {
		if key.ID == nil || key.Secret == nil || key.Generation == nil || key.Retired == nil ||
			strings.TrimSpace(*key.ID) == "" || strings.TrimSpace(*key.Secret) == "" || *key.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := seenKeys[*key.ID]; exists {
			return ErrBadSnapshot
		}
		seenKeys[*key.ID] = struct{}{}
	}

	if *doc.Config.MaxReplayEntries > 0 && len(*doc.Replay) > *doc.Config.MaxReplayEntries {
		return ErrBadSnapshot
	}
	seenSignatures := make(map[string]struct{}, len(*doc.Replay))
	for _, entry := range *doc.Replay {
		if entry.Signature == nil || entry.Timestamp == nil || entry.KeyID == nil ||
			strings.TrimSpace(*entry.Signature) == "" || strings.TrimSpace(*entry.KeyID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := seenKeys[*entry.KeyID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := seenSignatures[*entry.Signature]; exists {
			return ErrBadSnapshot
		}
		seenSignatures[*entry.Signature] = struct{}{}
	}
	return nil
}

func (g *CallbackSignatureGate) ensureMapsLocked() {
	if g.keys == nil {
		g.keys = make(map[string]*callbackKeyRecord)
	}
	if g.replay == nil {
		g.replay = make(map[string]replayRecord)
	}
}

func (g *CallbackSignatureGate) rejectLocked(req CallbackRequest, err error) (CallbackVerdict, error) {
	g.rejected++
	if err == ErrReplay {
		g.replays++
	}
	return CallbackVerdict{
		Accepted: false,
		KeyID:    req.KeyID,
		Path:     req.Path,
		Reason:   err.Error(),
	}, err
}

func (g *CallbackSignatureGate) pruneReplayLocked() {
	for signature, record := range g.replay {
		if replayEntryExpired(record.timestamp, g.now, g.cfg.Window) {
			delete(g.replay, signature)
		}
	}
}

func timestampInWindow(timestamp, now, window int64) bool {
	if window <= 0 {
		return timestamp == now
	}
	return timestampDistance(timestamp, now) <= uint64(window)
}

func replayEntryExpired(timestamp, now, window int64) bool {
	if timestamp >= now {
		return false
	}
	distance := timestampDistance(timestamp, now)
	if window <= 0 {
		return distance > 0
	}
	return distance > uint64(window)
}

func timestampDistance(a, b int64) uint64 {
	if a >= b {
		return uint64(a) - uint64(b)
	}
	return uint64(b) - uint64(a)
}

func computeSignature(secret, method, path string, body []byte, timestamp int64, keyID string) string {
	bodyDigest := sha256.Sum256(body)
	payload := canonicalSigningPayload(method, path, hex.EncodeToString(bodyDigest[:]), timestamp, keyID)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func canonicalSigningPayload(method, path, bodyDigest string, timestamp int64, keyID string) []byte {
	var payload strings.Builder
	payload.WriteString(signatureDomain)
	payload.WriteByte('\n')
	writeCanonicalField(&payload, "method", method)
	writeCanonicalField(&payload, "path", path)
	writeCanonicalField(&payload, "body_sha256", bodyDigest)
	writeCanonicalField(&payload, "timestamp", strconv.FormatInt(timestamp, 10))
	writeCanonicalField(&payload, "key_id", keyID)
	return []byte(payload.String())
}

func writeCanonicalField(payload *strings.Builder, name, value string) {
	payload.WriteString(name)
	payload.WriteByte(':')
	payload.WriteString(strconv.Itoa(len(value)))
	payload.WriteByte(':')
	payload.WriteString(value)
	payload.WriteByte('\n')
}
