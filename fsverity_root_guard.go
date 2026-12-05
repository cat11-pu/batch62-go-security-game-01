package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering keys, enabling integrity, reading blocks
// and restoring state.
var (
	ErrKeyExists         = errors.New("key already trusted")
	ErrKeyUnknown        = errors.New("key not trusted")
	ErrUntrustedSigner   = errors.New("signer key not trusted")
	ErrFileNotFound      = errors.New("file not found")
	ErrAlreadyEnabled    = errors.New("integrity already enabled")
	ErrNotEnabled        = errors.New("integrity not enabled")
	ErrBadBlockSize      = errors.New("invalid block size")
	ErrSaltTooLong       = errors.New("salt exceeds limit")
	ErrFileTooLarge      = errors.New("file exceeds size limit")
	ErrIntegrityMismatch = errors.New("block integrity mismatch")
	ErrFileIsolated      = errors.New("file isolated after integrity failure")
	ErrBadRange          = errors.New("read range out of bounds")
	ErrReadOnly          = errors.New("file is read only")
	ErrBadSnapshot       = errors.New("malformed integrity snapshot")
)

// GuardConfig carries the bounds applied when integrity is enabled.
type GuardConfig struct {
	MaxBlockBytes int
	MaxFileBytes  int
	MaxSaltBytes  int
}

// BlobStore is the block source verified by the guard. Implementations are
// external to the guard so that on-disk changes are visible to verification.
type BlobStore interface {
	Size(fileID string) (int, error)
	ReadAt(fileID string, offset int, p []byte) (int, error)
	Append(fileID string, data []byte) error
}

// MemoryBlobStore is an in-memory block source used by callers and tests.
type MemoryBlobStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

// NewMemoryBlobStore builds an empty in-memory block source.
func NewMemoryBlobStore() *MemoryBlobStore {
	return &MemoryBlobStore{data: make(map[string][]byte)}
}

// Put stores a fresh file payload.
func (s *MemoryBlobStore) Put(fileID string, data []byte) error {
	return errNotImplemented
}

// Patch overwrites bytes at an offset without touching the integrity
// descriptor.
func (s *MemoryBlobStore) Patch(fileID string, offset int, data []byte) error {
	return errNotImplemented
}

// Bytes returns a copy of the stored payload.
func (s *MemoryBlobStore) Bytes(fileID string) ([]byte, bool) {
	return nil, false
}

// Size returns the stored payload length.
func (s *MemoryBlobStore) Size(fileID string) (int, error) {
	return 0, errNotImplemented
}

// ReadAt copies stored bytes into p.
func (s *MemoryBlobStore) ReadAt(fileID string, offset int, p []byte) (int, error) {
	return 0, errNotImplemented
}

// Append extends the stored payload.
func (s *MemoryBlobStore) Append(fileID string, data []byte) error {
	return errNotImplemented
}

// IntegrityDescriptor is the immutable description fixed when integrity is
// enabled for one file.
type IntegrityDescriptor struct {
	FileID    string
	Algorithm string
	BlockSize int
	Salt      []byte
	Root      []byte
	SignerKey string
	Signature []byte
	Size      int
}

// FileStatus reports the current integrity state of one file.
type FileStatus struct {
	FileID   string
	Enabled  bool
	Isolated bool
	Blocks   int
	Size     int
}

// GuardStats reports the registered keys and file states.
type GuardStats struct {
	Files       int
	Enabled     int
	Isolated    int
	TrustedKeys int
}

// FsVerityRootGuard enables one-time file integrity descriptors, verifies
// reads block by block and isolates files after a mismatch.
type FsVerityRootGuard struct {
	cfg   GuardConfig
	store BlobStore
	mu    sync.Mutex
}

// NewFsVerityRootGuard builds a guard over the given block source.
func NewFsVerityRootGuard(cfg GuardConfig, store BlobStore) *FsVerityRootGuard {
	return &FsVerityRootGuard{cfg: cfg, store: store}
}

// Config returns the bounds the guard was built with.
func (g *FsVerityRootGuard) Config() GuardConfig {
	return g.cfg
}

// AddTrustedKey registers one signing key.
func (g *FsVerityRootGuard) AddTrustedKey(keyID string) error {
	return errNotImplemented
}

// RemoveTrustedKey retires one signing key.
func (g *FsVerityRootGuard) RemoveTrustedKey(keyID string) error {
	return errNotImplemented
}

// Enable fixes the descriptor of one file and signs its Merkle root.
func (g *FsVerityRootGuard) Enable(fileID, signerKeyID string, blockSize int, salt []byte) (IntegrityDescriptor, error) {
	return IntegrityDescriptor{}, errNotImplemented
}

// Descriptor returns the descriptor of one enabled file.
func (g *FsVerityRootGuard) Descriptor(fileID string) (IntegrityDescriptor, bool) {
	return IntegrityDescriptor{}, false
}

// ReadFile returns a verified byte range.
func (g *FsVerityRootGuard) ReadFile(fileID string, offset, length int) ([]byte, error) {
	return nil, errNotImplemented
}

// AppendFile extends a file before integrity is enabled.
func (g *FsVerityRootGuard) AppendFile(fileID string, data []byte) error {
	return errNotImplemented
}

// FileStatus reports whether one file is enabled and isolated.
func (g *FsVerityRootGuard) FileStatus(fileID string) (FileStatus, bool) {
	return FileStatus{}, false
}

// Stats reports file and key counts.
func (g *FsVerityRootGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports descriptors, isolated states and the trust set.
func (g *FsVerityRootGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state from a snapshot.
func (g *FsVerityRootGuard) Restore(data []byte) error {
	return errNotImplemented
}
