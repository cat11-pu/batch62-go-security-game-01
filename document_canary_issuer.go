package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering documents, issuing canaries and revoking
// distributions.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrKeysNotSet      = errors.New("signing key not set")
	ErrDocumentExists  = errors.New("document already registered")
	ErrDocumentUnknown = errors.New("document not registered")
	ErrDocumentBudget  = errors.New("document budget exhausted")
	ErrCanaryBudget    = errors.New("canary budget exhausted")
	ErrCanaryCollision = errors.New("canary collision")
	ErrUnknownCanary   = errors.New("canary unknown")
	ErrInvalidState    = errors.New("invalid distribution state")
	ErrAlreadyRevoked  = errors.New("distribution already revoked")
	ErrBadSnapshot     = errors.New("malformed canary snapshot")
)

// Distribution states.
const (
	StateIssued      = "issued"
	StateDistributed = "distributed"
	StateRevoked     = "revoked"
	StateSuperseded  = "superseded"
)

// Verification statuses.
const (
	StatusHit        = "hit"
	StatusMiss       = "miss"
	StatusRevoked    = "revoked"
	StatusSuperseded = "superseded"
)

const (
	// canarySigBytes is the truncated HMAC tag appended to every canary.
	canarySigBytes = 8
	// canaryDomain separates canary derivation from other HMAC uses.
	canaryDomain = "gsb/batch62-go-safety-other-02:document-canary:v1"
	// snapshotMagic tags the on-disk snapshot envelope.
	snapshotMagic   = "gsb/batch62-go-safety-other-02/canary-issuer-snapshot"
	snapshotVersion = 1
)

// CanaryConfig carries the canary width and registry bounds.
type CanaryConfig struct {
	CanaryBytes  int
	MaxDocuments int
	MaxCanaries  int
}

// valid reports whether the configuration satisfies every hard bound.
func (c CanaryConfig) valid() bool {
	return c.CanaryBytes >= 8 && c.CanaryBytes <= 32 &&
		c.MaxDocuments > 0 && c.MaxCanaries > 0
}

// DocumentRecord reports one registered document.
type DocumentRecord struct {
	Digest   string
	Canaries int
}

// Distribution is one canary handed to one recipient for one document.
type Distribution struct {
	DocumentDigest string
	Recipient      string
	Canary         string
	IssuedTick     int64
	State          string
	SupersededBy   string
}

// VerifyResult reports one canary verification decision.
type VerifyResult struct {
	Status       string
	Distribution Distribution
}

// CanaryStats reports document, canary and verification totals.
type CanaryStats struct {
	Documents   int
	Issued      int
	Distributed int
	Revoked     int
	Superseded  int
	Verified    int
	Hits        int
	Misses      int
}

// canaryRecord is the internal registry entry: the exported distribution
// copy plus the monotonic sequence that derived its canary.
type canaryRecord struct {
	dist Distribution
	seq  int64
}

// DocumentCanaryIssuer owns registered documents, signed canaries and their
// distribution states. All mutable state is guarded by mu; every public
// method takes the lock so state transitions and counters stay atomic.
type DocumentCanaryIssuer struct {
	cfg      CanaryConfig
	mu       sync.Mutex
	key      []byte
	docs     map[string]*DocumentRecord
	canaries map[string]*canaryRecord
	// latest maps a (document digest, recipient) slot to its newest canary.
	latest map[string]string
	seq    int64
	stats  CanaryStats
}

// NewDocumentCanaryIssuer builds an empty issuer with the given bounds.
func NewDocumentCanaryIssuer(cfg CanaryConfig) *DocumentCanaryIssuer {
	return &DocumentCanaryIssuer{
		cfg:      cfg,
		docs:     make(map[string]*DocumentRecord),
		canaries: make(map[string]*canaryRecord),
		latest:   make(map[string]string),
	}
}

// Config returns the bounds the issuer was built with.
func (i *DocumentCanaryIssuer) Config() CanaryConfig {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.cfg
}

// SetSigningKey installs the key used to derive and verify canaries.
func (i *DocumentCanaryIssuer) SetSigningKey(key []byte) error {
	if len(key) == 0 {
		return ErrInvalidRequest
	}
	copiedKey := append([]byte(nil), key...)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.key = copiedKey
	return nil
}

// RegisterDocument records one document digest as issuable.
func (i *DocumentCanaryIssuer) RegisterDocument(digest string) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if !i.cfg.valid() {
		return ErrInvalidConfig
	}
	if strings.TrimSpace(digest) == "" {
		return ErrInvalidRequest
	}
	if _, exists := i.docs[digest]; exists {
		return ErrDocumentExists
	}
	if len(i.docs) >= i.cfg.MaxDocuments {
		return ErrDocumentBudget
	}

	i.docs[digest] = &DocumentRecord{Digest: digest}
	i.stats.Documents++
	return nil
}

// Document returns one registered document.
func (i *DocumentCanaryIssuer) Document(digest string) (DocumentRecord, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()

	record, ok := i.docs[digest]
	if !ok {
		return DocumentRecord{}, false
	}
	return *record, true
}

// Issue derives and signs a new canary for one recipient. The sequence
// increment, collision check, supersession of the previous canary for the
// same (document, recipient) slot and the new registry write all happen in
// one critical section.
func (i *DocumentCanaryIssuer) Issue(digest, recipient string, tick int64) (Distribution, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if !i.cfg.valid() {
		return Distribution{}, ErrInvalidConfig
	}
	if len(i.key) == 0 {
		return Distribution{}, ErrKeysNotSet
	}
	if strings.TrimSpace(digest) == "" || strings.TrimSpace(recipient) == "" {
		return Distribution{}, ErrInvalidRequest
	}
	document, ok := i.docs[digest]
	if !ok {
		return Distribution{}, ErrDocumentUnknown
	}
	if len(i.canaries) >= i.cfg.MaxCanaries {
		return Distribution{}, ErrCanaryBudget
	}

	i.seq++
	seq := i.seq
	canary := deriveCanary(i.key, i.cfg.CanaryBytes, digest, recipient, seq)
	if _, collision := i.canaries[canary]; collision {
		// Deterministic derivation must never hand out an existing token.
		return Distribution{}, ErrCanaryCollision
	}

	distribution := Distribution{
		DocumentDigest: digest,
		Recipient:      recipient,
		Canary:         canary,
		IssuedTick:     tick,
		State:          StateIssued,
	}
	i.canaries[canary] = &canaryRecord{dist: distribution, seq: seq}
	document.Canaries++
	i.stats.Issued++

	slot := slotKey(digest, recipient)
	if previousCanary := i.latest[slot]; previousCanary != "" {
		if previousRecord := i.canaries[previousCanary]; previousRecord != nil {
			// Only a live (issued/distributed) predecessor is superseded.
			// A revoked predecessor is terminal and keeps its revoked
			// conclusion; an already superseded one is left untouched.
			switch previousRecord.dist.State {
			case StateIssued, StateDistributed:
				previousRecord.dist.State = StateSuperseded
				previousRecord.dist.SupersededBy = canary
				i.stats.Superseded++
			}
		}
	}
	i.latest[slot] = canary

	return distribution, nil
}

// MarkDistributed moves one issued canary to the distributed state.
func (i *DocumentCanaryIssuer) MarkDistributed(canary string) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	record, ok := i.canaries[canary]
	if !ok {
		return ErrUnknownCanary
	}
	if record.dist.State != StateIssued {
		return ErrInvalidState
	}

	record.dist.State = StateDistributed
	i.stats.Distributed++
	return nil
}

// Revoke permanently revokes one issued or distributed distribution.
// Revocation is terminal: revoked and superseded records are retained.
func (i *DocumentCanaryIssuer) Revoke(canary string) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	record, ok := i.canaries[canary]
	if !ok {
		return ErrUnknownCanary
	}
	switch record.dist.State {
	case StateRevoked:
		return ErrAlreadyRevoked
	case StateIssued, StateDistributed:
		record.dist.State = StateRevoked
		i.stats.Revoked++
		return nil
	default: // StateSuperseded: the replacement history is already final.
		return ErrInvalidState
	}
}

// Verify authenticates the canary structure and signature before consulting
// the registry. Any malformed, truncated, rewritten or unsigned token is a
// miss with no fuzzy attribution.
func (i *DocumentCanaryIssuer) Verify(canary string) (VerifyResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.stats.Verified++

	reportMiss := func() VerifyResult {
		i.stats.Misses++
		return VerifyResult{Status: StatusMiss}
	}

	payload, signature, structuralOK := parseCanary(canary, i.cfg.CanaryBytes)
	if !structuralOK || len(i.key) == 0 ||
		!canarySignatureValid(i.key, payload, signature) {
		return reportMiss(), nil
	}

	record, known := i.canaries[canary]
	if !known {
		return reportMiss(), nil
	}

	switch record.dist.State {
	case StateRevoked:
		return VerifyResult{Status: StatusRevoked, Distribution: record.dist}, nil
	case StateSuperseded:
		return VerifyResult{Status: StatusSuperseded, Distribution: record.dist}, nil
	case StateIssued, StateDistributed:
		i.stats.Hits++
		return VerifyResult{Status: StatusHit, Distribution: record.dist}, nil
	default:
		return reportMiss(), nil
	}
}

// Lookup returns a copy of one distribution by canary.
func (i *DocumentCanaryIssuer) Lookup(canary string) (Distribution, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()

	record, ok := i.canaries[canary]
	if !ok {
		return Distribution{}, false
	}
	return record.dist, true
}

// Stats reports document, canary and verification totals.
func (i *DocumentCanaryIssuer) Stats() CanaryStats {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.stats
}

// Reset clears documents, canaries and counters while keeping the config and
// signing key.
func (i *DocumentCanaryIssuer) Reset() {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.docs = make(map[string]*DocumentRecord)
	i.canaries = make(map[string]*canaryRecord)
	i.latest = make(map[string]string)
	i.seq = 0
	i.stats = CanaryStats{}
}

// snapshotFile is the versioned, self-describing snapshot envelope.
type snapshotFile struct {
	Magic     string            `json:"magic"`
	Version   int               `json:"version"`
	Config    CanaryConfig      `json:"config"`
	Key       []byte            `json:"key"`
	Seq       int64             `json:"seq"`
	Stats     CanaryStats       `json:"stats"`
	Documents []DocumentRecord  `json:"documents"`
	Canaries  []snapshotCanary  `json:"canaries"`
	Latest    map[string]string `json:"latest"`
}

type snapshotCanary struct {
	Record Distribution `json:"record"`
	Seq    int64        `json:"seq"`
}

// Snapshot exports config, key, documents, every canary with its state and
// sequence, the recipient slots and the counters.
func (i *DocumentCanaryIssuer) Snapshot() ([]byte, error) {
	i.mu.Lock()
	snapshot := snapshotFile{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Config:    i.cfg,
		Key:       append([]byte(nil), i.key...),
		Seq:       i.seq,
		Stats:     i.stats,
		Documents: make([]DocumentRecord, 0, len(i.docs)),
		Canaries:  make([]snapshotCanary, 0, len(i.canaries)),
		Latest:    make(map[string]string, len(i.latest)),
	}
	for _, document := range i.docs {
		snapshot.Documents = append(snapshot.Documents, *document)
	}
	for _, record := range i.canaries {
		snapshot.Canaries = append(snapshot.Canaries, snapshotCanary{
			Record: record.dist,
			Seq:    record.seq,
		})
	}
	for slot, canary := range i.latest {
		snapshot.Latest[slot] = canary
	}
	i.mu.Unlock()

	return json.Marshal(snapshot)
}

// Restore replaces the issuer state from a snapshot. Every byte is parsed
// and validated before the live state is touched, so a bad payload leaves
// the existing issuer untouched and reports ErrBadSnapshot.
func (i *DocumentCanaryIssuer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !snapshot.Config.valid() ||
		len(snapshot.Documents) > snapshot.Config.MaxDocuments ||
		len(snapshot.Canaries) > snapshot.Config.MaxCanaries {
		return ErrBadSnapshot
	}

	documents := make(map[string]*DocumentRecord, len(snapshot.Documents))
	for index := range snapshot.Documents {
		document := snapshot.Documents[index]
		if strings.TrimSpace(document.Digest) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := documents[document.Digest]; duplicate {
			return ErrBadSnapshot
		}
		documents[document.Digest] = &DocumentRecord{
			Digest:   document.Digest,
			Canaries: document.Canaries,
		}
	}

	canaries := make(map[string]*canaryRecord, len(snapshot.Canaries))
	nextSeq := snapshot.Seq
	for _, item := range snapshot.Canaries {
		distribution := item.Record
		if distribution.Canary == "" ||
			distribution.DocumentDigest == "" ||
			distribution.Recipient == "" {
			return ErrBadSnapshot
		}
		switch distribution.State {
		case StateIssued, StateDistributed, StateRevoked, StateSuperseded:
		default:
			return ErrBadSnapshot
		}
		if _, duplicate := canaries[distribution.Canary]; duplicate {
			return ErrBadSnapshot
		}
		canaries[distribution.Canary] = &canaryRecord{
			dist: distribution,
			seq:  item.Seq,
		}
		if item.Seq > nextSeq {
			nextSeq = item.Seq
		}
	}

	latest := make(map[string]string, len(snapshot.Latest))
	for slot, canary := range snapshot.Latest {
		if slot == "" {
			return ErrBadSnapshot
		}
		if canary == "" {
			latest[slot] = ""
			continue
		}
		record, ok := canaries[canary]
		if !ok || slot != slotKey(record.dist.DocumentDigest, record.dist.Recipient) {
			return ErrBadSnapshot
		}
		latest[slot] = canary
	}

	restoredKey := append([]byte(nil), snapshot.Key...)

	i.mu.Lock()
	i.cfg = snapshot.Config
	i.key = restoredKey
	i.docs = documents
	i.canaries = canaries
	i.latest = latest
	i.seq = nextSeq
	restoredStats := snapshot.Stats
	restoredStats.Documents = len(documents)
	i.stats = restoredStats
	i.mu.Unlock()

	return nil
}

// slotKey identifies the recipient slot of one document.
func slotKey(digest, recipient string) string {
	return digest + "\x00" + recipient
}

// hmacDigest returns the HMAC-SHA256 of message under key.
func hmacDigest(key, message []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	return mac.Sum(nil)
}

// writeLengthField appends an unambiguous length-prefixed string field.
func writeLengthField(builder *strings.Builder, value string) {
	builder.WriteString(strconv.Itoa(len(value)))
	builder.WriteByte(':')
	builder.WriteString(value)
}

// deriveCanary deterministically derives the token for one monotonic
// sequence. The result depends only on the key, configured width, document
// digest, recipient and sequence number; there is no randomness or clock.
func deriveCanary(key []byte, canaryBytes int, digest, recipient string, seq int64) string {
	var message strings.Builder
	message.WriteString(canaryDomain)
	message.WriteByte('|')
	writeLengthField(&message, digest)
	message.WriteByte('|')
	writeLengthField(&message, recipient)
	message.WriteByte('|')
	message.WriteString(strconv.FormatInt(seq, 10))

	payload := hmacDigest(key, []byte(message.String()))[:canaryBytes]
	signature := hmacDigest(key, payload)[:canarySigBytes]
	return hex.EncodeToString(payload) + "." + hex.EncodeToString(signature)
}

// parseCanary splits and decodes the strict
// "<hex payload of CanaryBytes>.<hex 8-byte tag>" structure.
func parseCanary(canary string, canaryBytes int) (payload, signature []byte, ok bool) {
	dot := strings.IndexByte(canary, '.')
	if dot <= 0 || dot != strings.LastIndexByte(canary, '.') {
		return nil, nil, false
	}
	payloadHex := canary[:dot]
	signatureHex := canary[dot+1:]
	if len(payloadHex) != canaryBytes*2 || len(signatureHex) != canarySigBytes*2 {
		return nil, nil, false
	}

	payload, err := hex.DecodeString(payloadHex)
	if err != nil || len(payload) != canaryBytes {
		return nil, nil, false
	}
	signature, err = hex.DecodeString(signatureHex)
	if err != nil || len(signature) != canarySigBytes {
		return nil, nil, false
	}
	return payload, signature, true
}

// canarySignatureValid checks the truncated tag in constant time.
func canarySignatureValid(key, payload, signature []byte) bool {
	expected := hmacDigest(key, payload)[:canarySigBytes]
	return hmac.Equal(expected, signature)
}
