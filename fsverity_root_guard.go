package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

const (
	// algorithmSHA256 is the only digest algorithm a descriptor may fix.
	algorithmSHA256 = "sha256"

	// snapshotMagic and snapshotVersion frame the portable state blob.
	snapshotMagic   = "gsb/batch62-go-safety-sys-03/fsverity-root-guard"
	snapshotVersion = 1

	// Domain separation keeps leaf digests, internal nodes and signatures
	// from being interpreted as one another.
	blockLeafDomain = "fsverity-root-guard:block-leaf:v1"
	internalNodeTag = byte(0x01)
	signatureDomain = "fsverity-root-guard:root-signature:v1"
)

// errBlobNotFound is returned by MemoryBlobStore when a file is absent.
var errBlobNotFound = errors.New("blob not found")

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

// Put stores a fresh file payload, keeping a private copy.
func (s *MemoryBlobStore) Put(fileID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[fileID] = cloneBytes(data)
	return nil
}

// Patch overwrites bytes at an offset without touching the integrity
// descriptor.
func (s *MemoryBlobStore) Patch(fileID string, offset int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data[fileID]
	if !ok {
		return fmt.Errorf("%w: %q", errBlobNotFound, fileID)
	}
	if offset < 0 || offset > len(current) || len(data) > len(current)-offset {
		return fmt.Errorf("patch range [%d,%d) out of bounds for %q size %d",
			offset, offset+len(data), fileID, len(current))
	}
	copy(current[offset:], data)
	return nil
}

// Bytes returns a copy of the stored payload.
func (s *MemoryBlobStore) Bytes(fileID string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data[fileID]
	if !ok {
		return nil, false
	}
	return cloneBytes(current), true
}

// Size returns the stored payload length.
func (s *MemoryBlobStore) Size(fileID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data[fileID]
	if !ok {
		return 0, fmt.Errorf("%w: %q", errBlobNotFound, fileID)
	}
	return len(current), nil
}

// ReadAt copies stored bytes into p.
func (s *MemoryBlobStore) ReadAt(fileID string, offset int, p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data[fileID]
	if !ok {
		return 0, fmt.Errorf("%w: %q", errBlobNotFound, fileID)
	}
	if offset < 0 || offset > len(current) {
		return 0, fmt.Errorf("read offset %d out of bounds for %q size %d", offset, fileID, len(current))
	}
	return copy(p, current[offset:]), nil
}

// Append extends the stored payload.
func (s *MemoryBlobStore) Append(fileID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.data[fileID]
	merged := make([]byte, 0, len(current)+len(data))
	merged = append(merged, current...)
	merged = append(merged, data...)
	s.data[fileID] = merged
	return nil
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

// fileState is the guard-owned record of a file that has been enabled at
// least once. The isolated flag is sticky: once set it never clears, even
// when the underlying blob is repaired.
type fileState struct {
	desc     IntegrityDescriptor
	isolated bool
}

// FsVerityRootGuard enables one-time file integrity descriptors, verifies
// reads block by block and isolates files after a mismatch.
type FsVerityRootGuard struct {
	cfg   GuardConfig
	store BlobStore
	mu    sync.Mutex

	keys  map[string]struct{}
	files map[string]*fileState
}

// NewFsVerityRootGuard builds a guard over the given block source.
func NewFsVerityRootGuard(cfg GuardConfig, store BlobStore) *FsVerityRootGuard {
	return &FsVerityRootGuard{
		cfg:   cfg,
		store: store,
		keys:  make(map[string]struct{}),
		files: make(map[string]*fileState),
	}
}

// Config returns the bounds the guard was built with.
func (g *FsVerityRootGuard) Config() GuardConfig {
	return g.cfg
}

// AddTrustedKey registers one signing key. A blank identifier is rejected as
// unknown so it can never sign an integrity root.
func (g *FsVerityRootGuard) AddTrustedKey(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if keyID == "" {
		return ErrKeyUnknown
	}
	if _, exists := g.keys[keyID]; exists {
		return ErrKeyExists
	}
	g.keys[keyID] = struct{}{}
	return nil
}

// RemoveTrustedKey retires one signing key.
func (g *FsVerityRootGuard) RemoveTrustedKey(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if keyID == "" {
		return ErrKeyUnknown
	}
	if _, exists := g.keys[keyID]; !exists {
		return ErrKeyUnknown
	}
	delete(g.keys, keyID)
	return nil
}

// Enable fixes the descriptor of one file and signs its Merkle root. Every
// check, root computation and signature is completed before the descriptor
// is published, so any failure leaves the file in the not-enabled state.
func (g *FsVerityRootGuard) Enable(fileID, signerKeyID string, blockSize int, salt []byte) (IntegrityDescriptor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, already := g.files[fileID]; already {
		return IntegrityDescriptor{}, ErrAlreadyEnabled
	}
	if _, trusted := g.keys[signerKeyID]; !trusted {
		return IntegrityDescriptor{}, ErrUntrustedSigner
	}
	if !isPowerOfTwo(blockSize) || blockSize > g.cfg.MaxBlockBytes {
		return IntegrityDescriptor{}, ErrBadBlockSize
	}
	if len(salt) > g.cfg.MaxSaltBytes {
		return IntegrityDescriptor{}, ErrSaltTooLong
	}
	size, err := g.store.Size(fileID)
	if err != nil || size < 0 {
		return IntegrityDescriptor{}, fmt.Errorf("%w: %q", ErrFileNotFound, fileID)
	}
	if size > g.cfg.MaxFileBytes {
		return IntegrityDescriptor{}, fmt.Errorf("%w: file %q size %d exceeds MaxFileBytes %d",
			ErrFileTooLarge, fileID, size, g.cfg.MaxFileBytes)
	}

	_, root, _, err := g.loadBlocksAndRoot(fileID, size, blockSize, salt)
	if err != nil {
		return IntegrityDescriptor{}, fmt.Errorf("compute integrity root for %q: %w", fileID, err)
	}

	descriptor := IntegrityDescriptor{
		FileID:    fileID,
		Algorithm: algorithmSHA256,
		BlockSize: blockSize,
		Salt:      cloneBytes(salt),
		Root:      root,
		SignerKey: signerKeyID,
		Signature: signRoot(signerKeyID, root),
		Size:      size,
	}
	// Atomic publication: root and signature become visible together.
	g.files[fileID] = &fileState{desc: descriptor}
	return cloneDescriptor(descriptor), nil
}

// Descriptor returns a copy of the descriptor of one enabled file.
func (g *FsVerityRootGuard) Descriptor(fileID string) (IntegrityDescriptor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.files[fileID]
	if !ok {
		return IntegrityDescriptor{}, false
	}
	return cloneDescriptor(state.desc), true
}

// ReadFile verifies the complete fixed block chain against the descriptor
// root and only then returns the requested byte range. Any mismatch isolates
// the file permanently and returns no bytes.
func (g *FsVerityRootGuard) ReadFile(fileID string, offset, length int) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state, tracked := g.files[fileID]
	if tracked && state.isolated {
		return nil, ErrFileIsolated
	}
	if !tracked {
		size, err := g.store.Size(fileID)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("%w: %q", ErrFileNotFound, fileID)
		}
		return nil, fmt.Errorf("%w: %q", ErrNotEnabled, fileID)
	}

	descriptor := state.desc
	if offset < 0 || length < 0 || offset > descriptor.Size || length > descriptor.Size-offset {
		return nil, fmt.Errorf("%w: file %q offset=%d length=%d size=%d",
			ErrBadRange, fileID, offset, length, descriptor.Size)
	}

	payload, root, _, err := g.loadBlocksAndRoot(fileID, descriptor.Size, descriptor.BlockSize, descriptor.Salt)
	if err != nil || subtle.ConstantTimeCompare(root, descriptor.Root) != 1 {
		state.isolated = true
		return nil, fmt.Errorf("%w: file %q failed block verification", ErrIntegrityMismatch, fileID)
	}

	out := make([]byte, length)
	copy(out, payload[offset:offset+length])
	return out, nil
}

// AppendFile extends a file before integrity is enabled. Once a descriptor is
// fixed (including for an isolated file) the payload is read only.
func (g *FsVerityRootGuard) AppendFile(fileID string, data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, sealed := g.files[fileID]; sealed {
		return fmt.Errorf("%w: %q has a fixed integrity descriptor", ErrReadOnly, fileID)
	}
	if err := g.store.Append(fileID, data); err != nil {
		return fmt.Errorf("append to blob %q: %w", fileID, err)
	}
	return nil
}

// FileStatus reports the current integrity state of one file. The boolean is
// false when the guard has no record of the file (never enabled).
func (g *FsVerityRootGuard) FileStatus(fileID string) (FileStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.files[fileID]
	if !ok {
		return FileStatus{}, false
	}
	return FileStatus{
		FileID:   fileID,
		Enabled:  !state.isolated,
		Isolated: state.isolated,
		Blocks:   blockCount(state.desc.Size, state.desc.BlockSize),
		Size:     state.desc.Size,
	}, true
}

// Stats reports file and key counts.
func (g *FsVerityRootGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := GuardStats{Files: len(g.files), TrustedKeys: len(g.keys)}
	for _, state := range g.files {
		if state.isolated {
			stats.Isolated++
		} else {
			stats.Enabled++
		}
	}
	return stats
}

// Snapshot exports descriptors, isolated states and the trust set as one
// versioned, checksummed blob.
func (g *FsVerityRootGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	keys := make([]string, 0, len(g.keys))
	for keyID := range g.keys {
		keys = append(keys, keyID)
	}
	sort.Strings(keys)

	fileIDs := make([]string, 0, len(g.files))
	for fileID := range g.files {
		fileIDs = append(fileIDs, fileID)
	}
	sort.Strings(fileIDs)

	payload := snapshotPayload{
		Format:  snapshotMagic,
		Version: snapshotVersion,
		Keys:    keys,
		Files:   make([]snapshotFileRecord, 0, len(fileIDs)),
	}
	for _, fileID := range fileIDs {
		state := g.files[fileID]
		payload.Files = append(payload.Files, snapshotFileRecord{
			Descriptor: cloneDescriptor(state.desc),
			Isolated:   state.isolated,
		})
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot payload: %w", err)
	}
	digest := sha256.Sum256(raw)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(digest[:]),
		Payload:  raw,
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot envelope: %w", err)
	}
	return encoded, nil
}

// Restore replaces the guard state from a snapshot. The payload is fully
// decoded and validated before the live state is touched, so a corrupt
// snapshot leaves the current guard unchanged. Descriptor roots are taken
// verbatim from the snapshot and never recomputed.
func (g *FsVerityRootGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: decode envelope: %v", ErrBadSnapshot, err)
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot header", ErrBadSnapshot)
	}
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(checksum) != sha256.Size {
		return fmt.Errorf("%w: invalid payload checksum", ErrBadSnapshot)
	}
	digest := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(checksum, digest[:]) != 1 {
		return fmt.Errorf("%w: payload checksum mismatch", ErrBadSnapshot)
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return fmt.Errorf("%w: decode payload: %v", ErrBadSnapshot, err)
	}
	if payload.Format != snapshotMagic || payload.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot payload", ErrBadSnapshot)
	}

	restoredKeys := make(map[string]struct{}, len(payload.Keys))
	for _, keyID := range payload.Keys {
		restoredKeys[keyID] = struct{}{}
	}

	restoredFiles := make(map[string]*fileState, len(payload.Files))
	for _, record := range payload.Files {
		descriptor := record.Descriptor
		if descriptor.FileID == "" {
			return fmt.Errorf("%w: descriptor with empty file id", ErrBadSnapshot)
		}
		if descriptor.Algorithm != algorithmSHA256 || len(descriptor.Root) != sha256.Size {
			return fmt.Errorf("%w: descriptor %q has an unsupported root", ErrBadSnapshot, descriptor.FileID)
		}
		if len(descriptor.Signature) != sha256.Size {
			return fmt.Errorf("%w: descriptor %q has a malformed signature", ErrBadSnapshot, descriptor.FileID)
		}
		if descriptor.BlockSize <= 0 || !isPowerOfTwo(descriptor.BlockSize) {
			return fmt.Errorf("%w: descriptor %q has invalid block size", ErrBadSnapshot, descriptor.FileID)
		}
		if descriptor.Size < 0 {
			return fmt.Errorf("%w: descriptor %q has negative size", ErrBadSnapshot, descriptor.FileID)
		}
		if _, duplicate := restoredFiles[descriptor.FileID]; duplicate {
			return fmt.Errorf("%w: duplicate descriptor for %q", ErrBadSnapshot, descriptor.FileID)
		}
		descriptor.Salt = cloneBytes(descriptor.Salt)
		descriptor.Root = cloneBytes(descriptor.Root)
		descriptor.Signature = cloneBytes(descriptor.Signature)
		restoredFiles[descriptor.FileID] = &fileState{desc: descriptor, isolated: record.Isolated}
	}

	g.mu.Lock()
	g.keys = restoredKeys
	g.files = restoredFiles
	g.mu.Unlock()
	return nil
}

// snapshotEnvelope is the versioned, checksummed outer container.
type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// snapshotPayload is the portable guard state.
type snapshotPayload struct {
	Format  string               `json:"format"`
	Version int                  `json:"version"`
	Keys    []string             `json:"keys"`
	Files   []snapshotFileRecord `json:"files"`
}

type snapshotFileRecord struct {
	Descriptor IntegrityDescriptor `json:"descriptor"`
	Isolated   bool                `json:"isolated"`
}

// blockCount returns the number of blocks covering size bytes with the given
// block size, rounding up. An empty file has zero blocks.
func blockCount(size, blockSize int) int {
	if size <= 0 {
		return 0
	}
	return (size + blockSize - 1) / blockSize
}

func isPowerOfTwo(value int) bool {
	return value > 0 && value&(value-1) == 0
}

func cloneBytes(in []byte) []byte {
	if in == nil {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

func cloneDescriptor(in IntegrityDescriptor) IntegrityDescriptor {
	return IntegrityDescriptor{
		FileID:    in.FileID,
		Algorithm: in.Algorithm,
		BlockSize: in.BlockSize,
		Salt:      cloneBytes(in.Salt),
		Root:      cloneBytes(in.Root),
		SignerKey: in.SignerKey,
		Signature: cloneBytes(in.Signature),
		Size:      in.Size,
	}
}

// blockDigest computes the salted leaf digest of one block.
func blockDigest(salt, block []byte) []byte {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(blockLeafDomain))
	_, _ = hasher.Write(salt)
	_, _ = hasher.Write(block)
	return hasher.Sum(nil)
}

// nodeDigest combines two child digests into one Merkle node.
func nodeDigest(left, right []byte) []byte {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte{internalNodeTag})
	_, _ = hasher.Write(left)
	_, _ = hasher.Write(right)
	return hasher.Sum(nil)
}

// signRoot produces the deterministic signature over the fixed root using the
// trusted key identifier as the signing key material.
func signRoot(keyID string, root []byte) []byte {
	mac := hmac.New(sha256.New, []byte(keyID))
	_, _ = mac.Write([]byte(signatureDomain))
	_, _ = mac.Write(root)
	return mac.Sum(nil)
}

// loadBlocksAndRoot reads every block of the fixed layout from the store and
// returns the assembled payload together with the recomputed Merkle root. The
// root of an empty file is the conventional SHA-256 of the empty input; a
// single-block file roots at its salted block digest, so the two can never
// collide.
func (g *FsVerityRootGuard) loadBlocksAndRoot(fileID string, size, blockSize int, salt []byte) ([]byte, []byte, int, error) {
	blocks := blockCount(size, blockSize)
	payload := make([]byte, size)
	leaves := make([][]byte, 0, blocks)

	for index := 0; index < blocks; index++ {
		start := index * blockSize
		end := start + blockSize
		if end > size {
			end = size
		}
		block := payload[start:end]
		n, err := g.store.ReadAt(fileID, start, block)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("read block %d of %q: %w", index, fileID, err)
		}
		if n != len(block) {
			return nil, nil, 0, fmt.Errorf("short read of block %d of %q: %d/%d bytes", index, fileID, n, len(block))
		}
		leaves = append(leaves, blockDigest(salt, block))
	}

	if blocks == 0 {
		emptyRoot := sha256.Sum256(nil)
		return payload, emptyRoot[:], 0, nil
	}

	nodes := leaves
	for len(nodes) > 1 {
		combined := make([][]byte, 0, (len(nodes)+1)/2)
		for index := 0; index < len(nodes); index += 2 {
			if index+1 < len(nodes) {
				combined = append(combined, nodeDigest(nodes[index], nodes[index+1]))
			} else {
				// Odd node count: carry the lone node up unchanged.
				combined = append(combined, nodes[index])
			}
		}
		nodes = combined
	}
	return payload, nodes[0], blocks, nil
}
