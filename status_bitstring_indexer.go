package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Hard budgets bound chunk width, chunk count and bitmap/snapshot size so an
// extreme configuration can never drive an unbounded allocation.
const (
	maxChunkBits   = 1 << 20
	maxChunkCount  = 1 << 16
	maxBitmapBytes = maxChunkBits / 8

	snapshotMagic  = "gsb/batch62-go-safety-auth-08/bitstring-snapshot"
	snapshotFormat = 1
	viewSignDomain = "gsb/batch62-go-safety-auth-08/bitstring-view-v1"
)

// Errors reported while allocating bit indexes, revoking credentials and
// publishing signed bitstring views.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidConfig     = errors.New("invalid bitstring configuration")
	ErrKeysNotSet        = errors.New("signing key not set")
	ErrUnknownCredential = errors.New("credential not allocated")
	ErrChunkNotFound     = errors.New("bitstring chunk not found")
	ErrNotPublished      = errors.New("bitstring chunk not published")
	ErrBadSignature      = errors.New("bitstring signature mismatch")
	ErrInvalidView       = errors.New("invalid bitstring view")
	ErrStaleVersion      = errors.New("stale bitstring version")
	ErrBadSnapshot       = errors.New("malformed bitstring snapshot")
)

// BitstringConfig carries the number of bits per chunk and the issuer name.
type BitstringConfig struct {
	ChunkBits int
	SignerID  string
}

// IndexRecord is one credential's assigned bit inside one chunk.
type IndexRecord struct {
	Credential string `json:"credential"`
	Chunk      int    `json:"chunk"`
	Bit        int    `json:"bit"`
	Revoked    bool   `json:"revoked"`
}

// BitstringView is one signed chunk revision.
type BitstringView struct {
	Chunk     int    `json:"chunk"`
	Version   int    `json:"version"`
	Bits      []byte `json:"bits"`
	Signature []byte `json:"signature"`
}

// BitstringStats reports chunk, allocation, revocation and version counters.
type BitstringStats struct {
	Chunks    int `json:"chunks"`
	Allocated int `json:"allocated"`
	Revoked   int `json:"revoked"`
	Version   int `json:"version"`
}

type bitChunk struct {
	Bits             []byte `json:"bits"`
	Used             int    `json:"used"`
	PublishedVersion int    `json:"publishedVersion"`
	PublishedBits    []byte `json:"publishedBits,omitempty"`
	Signature        []byte `json:"signature"`
}

// StatusBitstringIndexer owns bit allocations, revocation bits, chunk views
// and the monotonic published version.
type StatusBitstringIndexer struct {
	cfg     BitstringConfig
	key     []byte
	chunks  []bitChunk
	records map[string]IndexRecord
	revoked int
	version int
	mu      sync.Mutex
}

// NewStatusBitstringIndexer builds an empty indexer with the given config.
func NewStatusBitstringIndexer(cfg BitstringConfig) *StatusBitstringIndexer {
	return &StatusBitstringIndexer{
		cfg:     cfg,
		records: make(map[string]IndexRecord),
	}
}

func validChunkBits(chunkBits int) bool {
	return chunkBits > 0 && chunkBits <= maxChunkBits
}

func bitmapByteLen(chunkBits int) int {
	return (chunkBits + 7) / 8
}

func cloneBytes(src []byte) []byte {
	if src == nil {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

// bitMask returns the MSB-first mask for a bit position inside a chunk:
// bit 0 is the highest bit of the first byte (0x80).
func bitMask(bitInChunk int) byte {
	return byte(0x80) >> (bitInChunk % 8)
}

type signedViewPayload struct {
	Domain  string `json:"domain"`
	Chunk   int    `json:"chunk"`
	Version int    `json:"version"`
	Bits    []byte `json:"bits"`
}

// signView produces a deterministic HMAC-SHA256 over the canonical view
// content. Both Publish and VerifyView use the same encoding.
func signView(key []byte, chunk, version int, bits []byte) ([]byte, error) {
	payload, err := json.Marshal(signedViewPayload{
		Domain:  viewSignDomain,
		Chunk:   chunk,
		Version: version,
		Bits:    bits,
	})
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil), nil
}

// Config returns the configuration the indexer was built with.
func (s *StatusBitstringIndexer) Config() BitstringConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetSigningKey installs the key used to sign published chunk views.
func (s *StatusBitstringIndexer) SetSigningKey(key []byte) error {
	if len(key) == 0 {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = cloneBytes(key)
	return nil
}

// Allocate assigns the next bit to a credential; repeating the same credential
// returns its existing record without creating another allocation.
func (s *StatusBitstringIndexer) Allocate(credential string) (IndexRecord, error) {
	if strings.TrimSpace(credential) == "" {
		return IndexRecord{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if !validChunkBits(s.cfg.ChunkBits) {
		return IndexRecord{}, ErrInvalidConfig
	}
	if record, exists := s.records[credential]; exists {
		return record, nil
	}

	chunkIndex := len(s.chunks) - 1
	if len(s.chunks) == 0 || s.chunks[chunkIndex].Used >= s.cfg.ChunkBits {
		if len(s.chunks) >= maxChunkCount {
			return IndexRecord{}, ErrInvalidConfig
		}
		s.chunks = append(s.chunks, bitChunk{Bits: make([]byte, bitmapByteLen(s.cfg.ChunkBits))})
		chunkIndex = len(s.chunks) - 1
	}

	current := &s.chunks[chunkIndex]
	record := IndexRecord{
		Credential: credential,
		Chunk:      chunkIndex,
		Bit:        current.Used,
		Revoked:    false,
	}
	current.Used++
	s.records[credential] = record
	return record, nil
}

// Revoke sets the credential's bit without moving any other allocation.
// Revoking an already revoked credential is a no-op: the bitmap and every
// version counter stay untouched.
func (s *StatusBitstringIndexer) Revoke(credential string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, exists := s.records[credential]
	if !exists {
		return ErrUnknownCredential
	}
	if record.Revoked {
		return nil
	}

	chunk := &s.chunks[record.Chunk]
	chunk.Bits[record.Bit/8] |= bitMask(record.Bit)
	record.Revoked = true
	s.records[credential] = record
	s.revoked++
	return nil
}

// IsRevoked reports whether a credential's revocation bit is set.
func (s *StatusBitstringIndexer) IsRevoked(credential string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, exists := s.records[credential]
	if !exists {
		return false, ErrUnknownCredential
	}
	return record.Revoked, nil
}

// Lookup returns a copy of the index record of an allocated credential.
func (s *StatusBitstringIndexer) Lookup(credential string) (IndexRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[credential]
	return record, ok
}

// Publish advances the global version exactly once and signs an immutable
// snapshot of the chunk's current bitmap.
func (s *StatusBitstringIndexer) Publish(chunk int) (BitstringView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validChunkBits(s.cfg.ChunkBits) {
		return BitstringView{}, ErrInvalidConfig
	}
	if len(s.key) == 0 {
		return BitstringView{}, ErrKeysNotSet
	}
	if chunk < 0 || chunk >= len(s.chunks) {
		return BitstringView{}, ErrChunkNotFound
	}

	s.version++
	current := &s.chunks[chunk]
	bits := cloneBytes(current.Bits)
	signature, err := signView(s.key, chunk, s.version, bits)
	if err != nil {
		s.version--
		return BitstringView{}, err
	}

	current.PublishedVersion = s.version
	current.PublishedBits = cloneBytes(bits)
	current.Signature = cloneBytes(signature)

	return BitstringView{
		Chunk:     chunk,
		Version:   s.version,
		Bits:      bits,
		Signature: signature,
	}, nil
}

// View returns an independent copy of the most recently published view of
// a chunk.
func (s *StatusBitstringIndexer) View(chunk int) (BitstringView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if chunk < 0 || chunk >= len(s.chunks) {
		return BitstringView{}, ErrChunkNotFound
	}
	current := &s.chunks[chunk]
	if current.PublishedVersion <= 0 || len(current.Signature) == 0 {
		return BitstringView{}, ErrNotPublished
	}
	return BitstringView{
		Chunk:     chunk,
		Version:   current.PublishedVersion,
		Bits:      cloneBytes(current.PublishedBits),
		Signature: cloneBytes(current.Signature),
	}, nil
}

// VerifyView validates the structural shape of a view and recomputes its
// signature over the exact bytes carried by the view.
func (s *StatusBitstringIndexer) VerifyView(view BitstringView) error {
	if view.Chunk < 0 {
		return ErrInvalidView
	}
	if view.Version <= 0 {
		return ErrInvalidView
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if validChunkBits(s.cfg.ChunkBits) {
		if len(view.Bits) != bitmapByteLen(s.cfg.ChunkBits) {
			return ErrInvalidView
		}
	} else if len(view.Bits) > maxBitmapBytes {
		return ErrInvalidView
	}
	if len(s.key) == 0 {
		return ErrKeysNotSet
	}

	expected, err := signView(s.key, view.Chunk, view.Version, view.Bits)
	if err != nil {
		return ErrInvalidView
	}
	if !hmac.Equal(expected, view.Signature) {
		return ErrBadSignature
	}
	return nil
}

// Stats returns chunk, allocation, revocation and version counters.
func (s *StatusBitstringIndexer) Stats() BitstringStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return BitstringStats{
		Chunks:    len(s.chunks),
		Allocated: len(s.records),
		Revoked:   s.revoked,
		Version:   s.version,
	}
}

// Reset clears chunks, records and the version while retaining the config and
// the signing key.
func (s *StatusBitstringIndexer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks = nil
	s.records = make(map[string]IndexRecord)
	s.revoked = 0
	s.version = 0
}

// snapshotChunk is the persisted form of one bitChunk.
type snapshotChunk struct {
	Bits             []byte `json:"bits"`
	Used             int    `json:"used"`
	PublishedVersion int    `json:"publishedVersion"`
	PublishedBits    []byte `json:"publishedBits"`
	Signature        []byte `json:"signature"`
}

// snapshotEnvelope is the versioned, self-describing snapshot payload. The
// fixed field order and sorted map keys make snapshots deterministic.
type snapshotEnvelope struct {
	Magic   string                 `json:"magic"`
	Format  int                    `json:"format"`
	Config  BitstringConfig        `json:"config"`
	Key     []byte                 `json:"key,omitempty"`
	Version int                    `json:"version"`
	Revoked int                    `json:"revoked"`
	Chunks  []snapshotChunk        `json:"chunks"`
	Records map[string]IndexRecord `json:"records"`
}

// Snapshot exports configuration, all chunk bitmaps, allocation records,
// revocation marks, per-chunk published revisions/signatures, the signing key
// and the global version.
func (s *StatusBitstringIndexer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	env := snapshotEnvelope{
		Magic:   snapshotMagic,
		Format:  snapshotFormat,
		Config:  s.cfg,
		Key:     cloneBytes(s.key),
		Version: s.version,
		Revoked: s.revoked,
		Chunks:  make([]snapshotChunk, 0, len(s.chunks)),
		Records: make(map[string]IndexRecord, len(s.records)),
	}
	for _, chunk := range s.chunks {
		env.Chunks = append(env.Chunks, snapshotChunk{
			Bits:             cloneBytes(chunk.Bits),
			Used:             chunk.Used,
			PublishedVersion: chunk.PublishedVersion,
			PublishedBits:    cloneBytes(chunk.PublishedBits),
			Signature:        cloneBytes(chunk.Signature),
		})
	}
	for credential, record := range s.records {
		env.Records[credential] = record
	}
	return json.Marshal(env)
}

// decodeSnapshot parses and fully validates a snapshot without touching the
// live indexer, so any malformed payload leaves existing state intact.
func decodeSnapshot(data []byte) (*snapshotEnvelope, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, ErrBadSnapshot
	}
	if env.Magic != snapshotMagic || env.Format != snapshotFormat {
		return nil, ErrBadSnapshot
	}
	if !validChunkBits(env.Config.ChunkBits) {
		return nil, ErrBadSnapshot
	}
	if env.Version < 0 || env.Revoked < 0 || len(env.Chunks) > maxChunkCount {
		return nil, ErrBadSnapshot
	}

	byteLen := bitmapByteLen(env.Config.ChunkBits)
	var tailMask byte
	if remainder := env.Config.ChunkBits % 8; remainder != 0 {
		tailMask = byte(0xff) >> remainder
	}

	for i := range env.Chunks {
		chunk := &env.Chunks[i]
		if len(chunk.Bits) != byteLen {
			return nil, ErrBadSnapshot
		}
		if chunk.Used < 0 || chunk.Used > env.Config.ChunkBits {
			return nil, ErrBadSnapshot
		}
		if tailMask != 0 && chunk.Bits[byteLen-1]&tailMask != 0 {
			return nil, ErrBadSnapshot
		}
		if chunk.PublishedVersion < 0 || chunk.PublishedVersion > env.Version {
			return nil, ErrBadSnapshot
		}
		switch {
		case chunk.PublishedVersion > 0:
			if len(chunk.PublishedBits) != byteLen || len(chunk.Signature) != sha256.Size {
				return nil, ErrBadSnapshot
			}
		case len(chunk.PublishedBits) != 0 || len(chunk.Signature) != 0:
			return nil, ErrBadSnapshot
		}
	}

	revokedCount := 0
	for credential, record := range env.Records {
		if strings.TrimSpace(credential) == "" {
			return nil, ErrBadSnapshot
		}
		if record.Chunk < 0 || record.Chunk >= len(env.Chunks) {
			return nil, ErrBadSnapshot
		}
		if record.Bit < 0 || record.Bit >= env.Config.ChunkBits {
			return nil, ErrBadSnapshot
		}
		chunk := &env.Chunks[record.Chunk]
		if record.Bit >= chunk.Used {
			return nil, ErrBadSnapshot
		}
		bitSet := chunk.Bits[record.Bit/8]&bitMask(record.Bit) != 0
		if record.Revoked != bitSet {
			return nil, ErrBadSnapshot
		}
		if record.Revoked {
			revokedCount++
		}
	}
	if revokedCount != env.Revoked {
		return nil, ErrBadSnapshot
	}

	return &env, nil
}

// Restore atomically replaces the indexer state from a snapshot. A snapshot
// whose global version is older than the current one is rejected with
// ErrStaleVersion and the live state is left untouched.
func (s *StatusBitstringIndexer) Restore(data []byte) error {
	env, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if env.Version < s.version {
		return ErrStaleVersion
	}

	s.cfg = env.Config
	if len(env.Key) > 0 {
		s.key = cloneBytes(env.Key)
	}
	s.version = env.Version
	s.revoked = env.Revoked
	s.chunks = make([]bitChunk, len(env.Chunks))
	for i, chunk := range env.Chunks {
		s.chunks[i] = bitChunk{
			Bits:             cloneBytes(chunk.Bits),
			Used:             chunk.Used,
			PublishedVersion: chunk.PublishedVersion,
			PublishedBits:    cloneBytes(chunk.PublishedBits),
			Signature:        cloneBytes(chunk.Signature),
		}
	}
	s.records = make(map[string]IndexRecord, len(env.Records))
	for credential, record := range env.Records {
		record.Credential = credential
		s.records[credential] = record
	}
	return nil
}
