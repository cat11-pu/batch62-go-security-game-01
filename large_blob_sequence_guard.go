package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrCredentialExists  = errors.New("credential already registered")
	ErrCredentialUnknown = errors.New("credential unknown")
	ErrDeviceMismatch    = errors.New("device does not own the credential")
	ErrSequenceStale     = errors.New("sequence below the current value")
	ErrSequenceGap       = errors.New("sequence skips ahead")
	ErrSequenceConflict  = errors.New("sequence reused with a different payload")
	ErrBlobBudget        = errors.New("large blob budget exhausted")
	ErrCompacted         = errors.New("large blob already compacted")
	ErrBadSnapshot       = errors.New("malformed large blob snapshot")
)

// BlobConfig bounds the bytes kept for one credential. A non-positive byte
// budget means no bound.
type BlobConfig struct {
	MaxBlobBytes int
}

// BlobState is the lifecycle state of one credential blob.
type BlobState string

const (
	BlobUnwritten BlobState = "unwritten"
	BlobWritten   BlobState = "written"
	BlobCompacted BlobState = "compacted"
)

// BlobEntry is one stored payload together with its write sequence.
type BlobEntry struct {
	Sequence uint64
	Payload  []byte
}

// BlobRecord is the durable view of one credential blob.
type BlobRecord struct {
	CredentialID     string
	DeviceID         string
	State            BlobState
	Sequence         uint64
	StoredBytes      int
	CompactedThrough uint64
}

// WriteVerdict reports how one write was classified.
type WriteVerdict struct {
	CredentialID string
	DeviceID     string
	Sequence     uint64
	Accepted     bool
	Duplicate    bool
	StoredBytes  int
	State        BlobState
}

// BlobStats reports registry occupancy and write counters.
type BlobStats struct {
	Credentials int
	Written     int
	Compacted   int
	StoredBytes int
	Accepted    int
	Rejected    int
}

// LargeBlobSequenceGuard binds each credential to one device and keeps an
// append-only largeBlob write sequence per credential.
type LargeBlobSequenceGuard struct {
	cfg BlobConfig
	mu  sync.Mutex
}

// NewLargeBlobSequenceGuard builds an empty guard with the given byte budget.
func NewLargeBlobSequenceGuard(cfg BlobConfig) *LargeBlobSequenceGuard {
	return &LargeBlobSequenceGuard{cfg: cfg}
}

// Config returns the byte budget the guard was built with.
func (g *LargeBlobSequenceGuard) Config() BlobConfig {
	return g.cfg
}

// RegisterCredential binds a credential identifier to one device. Registering
// the same credential and device again is accepted.
func (g *LargeBlobSequenceGuard) RegisterCredential(credentialID, deviceID string) error {
	return errNotImplemented
}

// WriteBlob appends one payload at the given sequence for a credential.
func (g *LargeBlobSequenceGuard) WriteBlob(credentialID, deviceID string, sequence uint64, payload []byte) (WriteVerdict, error) {
	return WriteVerdict{}, errNotImplemented
}

// Compact discards payloads up to and including throughSequence and seals the
// credential against further writes.
func (g *LargeBlobSequenceGuard) Compact(credentialID, deviceID string, throughSequence uint64) (BlobRecord, error) {
	return BlobRecord{}, errNotImplemented
}

// Record returns the durable view of one credential blob.
func (g *LargeBlobSequenceGuard) Record(credentialID string) (BlobRecord, bool) {
	return BlobRecord{}, false
}

// DeviceOf returns the device a credential is bound to.
func (g *LargeBlobSequenceGuard) DeviceOf(credentialID string) (string, bool) {
	return "", false
}

// Replay returns the stored payloads with a sequence greater than fromSequence
// in ascending sequence order.
func (g *LargeBlobSequenceGuard) Replay(credentialID, deviceID string, fromSequence uint64) ([]BlobEntry, error) {
	return nil, errNotImplemented
}

// Stats reports registered credentials, states, stored bytes and write
// counters.
func (g *LargeBlobSequenceGuard) Stats() BlobStats {
	return BlobStats{}
}

// Snapshot exports device bindings, sequences, payloads, compaction markers and
// counters.
func (g *LargeBlobSequenceGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *LargeBlobSequenceGuard) Restore(data []byte) error {
	return errNotImplemented
}
