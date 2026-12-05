package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"strings"
	"sync"
)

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

// blobRecord is the guarded internal state of one credential blob.
type blobRecord struct {
	CredentialID     string
	DeviceID         string
	State            BlobState
	Sequence         uint64
	StoredBytes      int
	CompactedThrough uint64
	Entries          []BlobEntry
}

func (r *blobRecord) snapshotView() BlobRecord {
	return BlobRecord{
		CredentialID:     r.CredentialID,
		DeviceID:         r.DeviceID,
		State:            r.State,
		Sequence:         r.Sequence,
		StoredBytes:      r.StoredBytes,
		CompactedThrough: r.CompactedThrough,
	}
}

// LargeBlobSequenceGuard binds each credential to one device and keeps an
// append-only largeBlob write sequence per credential.
type LargeBlobSequenceGuard struct {
	cfg      BlobConfig
	mu       sync.Mutex
	records  map[string]*blobRecord
	accepted int
	rejected int
}

// NewLargeBlobSequenceGuard builds an empty guard with the given byte budget.
func NewLargeBlobSequenceGuard(cfg BlobConfig) *LargeBlobSequenceGuard {
	return &LargeBlobSequenceGuard{
		cfg:     cfg,
		records: make(map[string]*blobRecord),
	}
}

// Config returns the byte budget the guard was built with.
func (g *LargeBlobSequenceGuard) Config() BlobConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterCredential binds a credential identifier to one device. Registering
// the same credential and device again is accepted.
func (g *LargeBlobSequenceGuard) RegisterCredential(credentialID, deviceID string) error {
	if strings.TrimSpace(credentialID) == "" || strings.TrimSpace(deviceID) == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if existing, ok := g.records[credentialID]; ok {
		if existing.DeviceID != deviceID {
			return ErrDeviceMismatch
		}
		return nil
	}
	g.records[credentialID] = &blobRecord{
		CredentialID: credentialID,
		DeviceID:     deviceID,
		State:        BlobUnwritten,
	}
	return nil
}

// WriteBlob appends one payload at the given sequence for a credential.
func (g *LargeBlobSequenceGuard) WriteBlob(credentialID, deviceID string, sequence uint64, payload []byte) (WriteVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.records[credentialID]
	if !ok {
		g.rejected++
		return WriteVerdict{}, ErrCredentialUnknown
	}
	if record.DeviceID != deviceID {
		g.rejected++
		return WriteVerdict{}, ErrDeviceMismatch
	}
	if record.State == BlobCompacted {
		g.rejected++
		return WriteVerdict{}, ErrCompacted
	}
	if sequence == 0 {
		g.rejected++
		return WriteVerdict{}, ErrInvalidRequest
	}

	// An exact-sequence retry is either an idempotent duplicate or a
	// conflicting reuse of the sequence with different content.
	if sequence == record.Sequence && record.Sequence > 0 {
		existing := record.Entries[len(record.Entries)-1]
		if bytes.Equal(existing.Payload, payload) {
			return WriteVerdict{
				CredentialID: credentialID,
				DeviceID:     deviceID,
				Sequence:     record.Sequence,
				Accepted:     false,
				Duplicate:    true,
				StoredBytes:  record.StoredBytes,
				State:        record.State,
			}, nil
		}
		g.rejected++
		return WriteVerdict{}, ErrSequenceConflict
	}

	if sequence < record.Sequence {
		g.rejected++
		return WriteVerdict{}, ErrSequenceStale
	}
	if sequence != record.Sequence+1 {
		g.rejected++
		return WriteVerdict{}, ErrSequenceGap
	}

	payloadSize := len(payload)
	if g.cfg.MaxBlobBytes > 0 && record.StoredBytes+payloadSize > g.cfg.MaxBlobBytes {
		g.rejected++
		return WriteVerdict{}, ErrBlobBudget
	}

	stored := make([]byte, payloadSize)
	copy(stored, payload)
	record.Entries = append(record.Entries, BlobEntry{Sequence: sequence, Payload: stored})
	record.Sequence = sequence
	record.StoredBytes += payloadSize
	record.State = BlobWritten
	g.accepted++

	return WriteVerdict{
		CredentialID: credentialID,
		DeviceID:     deviceID,
		Sequence:     record.Sequence,
		Accepted:     true,
		Duplicate:    false,
		StoredBytes:  record.StoredBytes,
		State:        record.State,
	}, nil
}

// Compact discards payloads up to and including throughSequence and seals the
// credential against further writes.
func (g *LargeBlobSequenceGuard) Compact(credentialID, deviceID string, throughSequence uint64) (BlobRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.records[credentialID]
	if !ok {
		return BlobRecord{}, ErrCredentialUnknown
	}
	if record.DeviceID != deviceID {
		return BlobRecord{}, ErrDeviceMismatch
	}
	if record.State == BlobCompacted {
		return BlobRecord{}, ErrCompacted
	}
	if throughSequence == 0 {
		return BlobRecord{}, ErrInvalidRequest
	}
	if throughSequence > record.Sequence {
		return BlobRecord{}, ErrSequenceGap
	}

	record.CompactedThrough = throughSequence
	record.Entries = nil
	record.StoredBytes = 0
	record.State = BlobCompacted
	return record.snapshotView(), nil
}

// Record returns the durable view of one credential blob.
func (g *LargeBlobSequenceGuard) Record(credentialID string) (BlobRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.records[credentialID]
	if !ok {
		return BlobRecord{}, false
	}
	return record.snapshotView(), true
}

// DeviceOf returns the device a credential is bound to.
func (g *LargeBlobSequenceGuard) DeviceOf(credentialID string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.records[credentialID]
	if !ok {
		return "", false
	}
	return record.DeviceID, true
}

// Replay returns the stored payloads with a sequence greater than fromSequence
// in ascending sequence order.
func (g *LargeBlobSequenceGuard) Replay(credentialID, deviceID string, fromSequence uint64) ([]BlobEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.records[credentialID]
	if !ok {
		return nil, ErrCredentialUnknown
	}
	if record.DeviceID != deviceID {
		return nil, ErrDeviceMismatch
	}
	if record.State == BlobCompacted {
		return nil, ErrCompacted
	}

	entries := make([]BlobEntry, 0, len(record.Entries))
	for _, entry := range record.Entries {
		if entry.Sequence > fromSequence {
			payload := make([]byte, len(entry.Payload))
			copy(payload, entry.Payload)
			entries = append(entries, BlobEntry{Sequence: entry.Sequence, Payload: payload})
		}
	}
	return entries, nil
}

// Stats reports registered credentials, states, stored bytes and write
// counters.
func (g *LargeBlobSequenceGuard) Stats() BlobStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := BlobStats{
		Credentials: len(g.records),
		Accepted:    g.accepted,
		Rejected:    g.rejected,
	}
	for _, record := range g.records {
		switch record.State {
		case BlobWritten:
			stats.Written++
		case BlobCompacted:
			stats.Compacted++
		}
		stats.StoredBytes += record.StoredBytes
	}
	return stats
}

const blobSnapshotVersion = 1

type blobSnapshot struct {
	Version  int
	Config   BlobConfig
	Accepted int
	Rejected int
	Records  []blobRecord
}

// Snapshot exports device bindings, sequences, payloads, compaction markers and
// counters.
func (g *LargeBlobSequenceGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := blobSnapshot{
		Version:  blobSnapshotVersion,
		Config:   g.cfg,
		Accepted: g.accepted,
		Rejected: g.rejected,
		Records:  make([]blobRecord, 0, len(g.records)),
	}
	for _, record := range g.records {
		copied := blobRecord{
			CredentialID:     record.CredentialID,
			DeviceID:         record.DeviceID,
			State:            record.State,
			Sequence:         record.Sequence,
			StoredBytes:      record.StoredBytes,
			CompactedThrough: record.CompactedThrough,
			Entries:          make([]BlobEntry, 0, len(record.Entries)),
		}
		for _, entry := range record.Entries {
			payload := make([]byte, len(entry.Payload))
			copy(payload, entry.Payload)
			copied.Entries = append(copied.Entries, BlobEntry{Sequence: entry.Sequence, Payload: payload})
		}
		snapshot.Records = append(snapshot.Records, copied)
	}

	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(&snapshot); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *LargeBlobSequenceGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot blobSnapshot
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != blobSnapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*blobRecord, len(snapshot.Records))
	for _, record := range snapshot.Records {
		if strings.TrimSpace(record.CredentialID) == "" || strings.TrimSpace(record.DeviceID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := restored[record.CredentialID]; exists {
			return ErrBadSnapshot
		}
		switch record.State {
		case BlobUnwritten:
			if record.Sequence != 0 || record.CompactedThrough != 0 || len(record.Entries) != 0 || record.StoredBytes != 0 {
				return ErrBadSnapshot
			}
		case BlobWritten:
			if record.Sequence == 0 || record.CompactedThrough != 0 {
				return ErrBadSnapshot
			}
			if uint64(len(record.Entries)) != record.Sequence {
				return ErrBadSnapshot
			}
			storedBytes := 0
			for index, entry := range record.Entries {
				if entry.Sequence != uint64(index)+1 {
					return ErrBadSnapshot
				}
				storedBytes += len(entry.Payload)
			}
			if storedBytes != record.StoredBytes {
				return ErrBadSnapshot
			}
		case BlobCompacted:
			if record.Sequence == 0 || record.CompactedThrough == 0 ||
				record.CompactedThrough > record.Sequence || len(record.Entries) != 0 || record.StoredBytes != 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
		copied := record
		restored[record.CredentialID] = &copied
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.records = restored
	g.accepted = snapshot.Accepted
	g.rejected = snapshot.Rejected
	return nil
}
