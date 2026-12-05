package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// Config returns the configuration the indexer was built with.
func (s *StatusBitstringIndexer) Config() BitstringConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetSigningKey installs the key used to sign published chunk views.
func (s *StatusBitstringIndexer) SetSigningKey(key []byte) error {
	return errNotImplemented
}

// Allocate assigns the next bit to a credential; repeating the same credential
// returns its existing record.
func (s *StatusBitstringIndexer) Allocate(credential string) (IndexRecord, error) {
	return IndexRecord{}, errNotImplemented
}

// Revoke sets the credential's bit without moving any other allocation.
func (s *StatusBitstringIndexer) Revoke(credential string) error {
	return errNotImplemented
}

// IsRevoked reports whether a credential's bit is set.
func (s *StatusBitstringIndexer) IsRevoked(credential string) (bool, error) {
	return false, errNotImplemented
}

// Lookup returns the index record of an allocated credential.
func (s *StatusBitstringIndexer) Lookup(credential string) (IndexRecord, bool) {
	return IndexRecord{}, false
}

// Publish signs the chunk with the next global version and returns the view.
func (s *StatusBitstringIndexer) Publish(chunk int) (BitstringView, error) {
	return BitstringView{}, errNotImplemented
}

// View returns the last published view of a chunk.
func (s *StatusBitstringIndexer) View(chunk int) (BitstringView, error) {
	return BitstringView{}, errNotImplemented
}

// VerifyView checks the signature of a chunk view.
func (s *StatusBitstringIndexer) VerifyView(view BitstringView) error {
	return errNotImplemented
}

// Stats returns chunk, allocation, revocation and version counters.
func (s *StatusBitstringIndexer) Stats() BitstringStats {
	return BitstringStats{}
}

// Reset clears chunks, records and the version but keeps config and key.
func (s *StatusBitstringIndexer) Reset() {
}

// Snapshot exports configuration, chunks, records and the global version.
func (s *StatusBitstringIndexer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces chunks, records and the global version from a snapshot.
func (s *StatusBitstringIndexer) Restore(data []byte) error {
	return errNotImplemented
}
