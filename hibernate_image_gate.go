package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while registering trust keys, submitting images and
// restoring a hibernation image.
var (
	ErrInvalidRequest  = errors.New("invalid image request")
	ErrKeyGeneration   = errors.New("unexpected trust key generation")
	ErrNoTrustKey      = errors.New("no trust key registered")
	ErrImageTooLarge   = errors.New("image exceeds the size bound")
	ErrImageExists     = errors.New("image already pending")
	ErrDeviceBusy      = errors.New("device already has a pending image")
	ErrImageNotFound   = errors.New("image not found")
	ErrImageTombstoned = errors.New("image is an unrecoverable tombstone")
	ErrImageRejected   = errors.New("image verification failed")
	ErrBadSnapshot     = errors.New("malformed image gate snapshot")
)

const (
	restoreStatusRestored  = "restored"
	restoreStatusDiscarded = "discarded"
	snapshotFormat         = "gsb/batch62-go-safety-sys-10/hibernate-image-gate"
	snapshotVersion        = 1

	reasonInvalidHeader         = "invalid image header"
	reasonSignatureMismatch     = "signature mismatch"
	reasonStaleKeyGeneration    = "signature was created by a non-current key generation"
	reasonPayloadLength         = "payload length does not match header length"
	reasonDigestMismatch        = "payload memory digest does not match header digest"
	reasonDeviceIDMismatch      = "restore device identifier does not match image header"
	reasonBuildIDMismatch       = "restore build identifier does not match image header"
	reasonKernelCmdlineMismatch = "restore kernel command line does not match image header"
	reasonRemovableMedia        = "restore device is removable media"
)

// HibernateConfig carries the image size bound. A non-positive bound means no
// bound.
type HibernateConfig struct {
	MaxImageBytes int
}

type pendingImage struct {
	Header        ImageHeader `json:"header"`
	Sequence      uint64      `json:"sequence"`
	KeyGeneration int         `json:"key_generation"`
}

type gateState struct {
	CurrentGeneration int                        `json:"current_generation"`
	Keys              map[int][]byte             `json:"keys"`
	Pending           map[string]*pendingImage   `json:"pending"`
	Tombstones        map[string]TombstoneRecord `json:"tombstones"`
	Restored          int                        `json:"restored"`
	Discarded         int                        `json:"discarded"`
	NextSequence      uint64                     `json:"next_sequence"`
}

type snapshotDocument struct {
	Format            string            `json:"format"`
	Version           int               `json:"version"`
	CurrentGeneration int               `json:"current_generation"`
	Keys              []TrustKey        `json:"keys"`
	Pending           []pendingSnapshot `json:"pending"`
	Tombstones        []TombstoneRecord `json:"tombstones"`
	Restored          int               `json:"restored"`
	Discarded         int               `json:"discarded"`
	NextSequence      uint64            `json:"next_sequence"`
}

type pendingSnapshot struct {
	ImageID       string      `json:"image_id"`
	Sequence      uint64      `json:"sequence"`
	KeyGeneration int         `json:"key_generation"`
	Header        ImageHeader `json:"header"`
}

func newGateState() gateState {
	return gateState{
		Keys:       make(map[int][]byte),
		Pending:    make(map[string]*pendingImage),
		Tombstones: make(map[string]TombstoneRecord),
	}
}

func cloneHeader(header ImageHeader) ImageHeader {
	header.Signature = append([]byte(nil), header.Signature...)
	return header
}

func signingBytes(header ImageHeader) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%d\n%s",
		header.ImageID,
		header.BuildID,
		header.KernelCmdline,
		header.DeviceID,
		header.PayloadLength,
		header.MemoryDigest,
	))
}

func verifySignature(header ImageHeader, material []byte) bool {
	mac := hmac.New(sha256.New, material)
	mac.Write(signingBytes(header))
	expected := mac.Sum(nil)
	return hmac.Equal(expected, header.Signature)
}

func payloadDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func validateImageHeader(header ImageHeader) error {
	if header.ImageID == "" ||
		header.BuildID == "" ||
		header.KernelCmdline == "" ||
		header.DeviceID == "" ||
		header.MemoryDigest == "" ||
		len(header.Signature) == 0 {
		return fmt.Errorf("%w: %s", ErrInvalidRequest, reasonInvalidHeader)
	}
	if header.PayloadLength < 0 {
		return fmt.Errorf("%w: payload length is negative", ErrInvalidRequest)
	}
	return nil
}

// TrustKey is one signing key generation.
type TrustKey struct {
	Generation int
	Material   []byte
}

// ImageHeader is the metadata written when a hibernation image is sealed.
type ImageHeader struct {
	ImageID       string
	BuildID       string
	KernelCmdline string
	DeviceID      string
	PayloadLength int
	MemoryDigest  string
	Signature     []byte
}

// PendingImage is one submitted image waiting for a restore attempt.
type PendingImage struct {
	ImageID       string
	BuildID       string
	DeviceID      string
	PayloadLength int
	KeyGeneration int
}

// DeviceInfo describes the device that asks to restore an image.
type DeviceInfo struct {
	DeviceID      string
	BuildID       string
	KernelCmdline string
	Removable     bool
}

// RestoreDecision is the outcome of one restore attempt.
type RestoreDecision struct {
	ImageID       string
	Status        string
	KeyGeneration int
	Discarded     bool
}

// TombstoneRecord records one discarded image.
type TombstoneRecord struct {
	ImageID       string
	BuildID       string
	DeviceID      string
	KeyGeneration int
	Reason        string
}

// GateStats reports key, image and restore counters.
type GateStats struct {
	Keys       int
	Pending    int
	Restored   int
	Discarded  int
	Tombstones int
}

// HibernateImageGate owns trust key generations, pending images, tombstones
// and restore counters.
type HibernateImageGate struct {
	cfg   HibernateConfig
	mu    sync.Mutex
	state gateState
}

// NewHibernateImageGate builds an empty gate with the given bound.
func NewHibernateImageGate(cfg HibernateConfig) *HibernateImageGate {
	return &HibernateImageGate{cfg: cfg, state: newGateState()}
}

// Config returns the bound the gate was built with.
func (g *HibernateImageGate) Config() HibernateConfig {
	return g.cfg
}

// RegisterKey registers the next trust key generation.
func (g *HibernateImageGate) RegisterKey(key TrustKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	expectedGeneration := g.state.CurrentGeneration + 1
	if key.Generation <= 0 {
		return fmt.Errorf("%w: generation must be positive, received %d",
			ErrInvalidRequest, key.Generation)
	}
	if key.Generation != expectedGeneration {
		return fmt.Errorf("%w: expected generation %d, received %d",
			ErrKeyGeneration, expectedGeneration, key.Generation)
	}
	if len(key.Material) == 0 {
		return fmt.Errorf("%w: trust key material is empty for generation %d",
			ErrInvalidRequest, key.Generation)
	}

	g.state.Keys[key.Generation] = append([]byte(nil), key.Material...)
	g.state.CurrentGeneration = key.Generation
	return nil
}

// KeyGeneration returns the current trust key generation.
func (g *HibernateImageGate) KeyGeneration() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state.CurrentGeneration
}

// Submit records one image header for a later restore attempt.
func (g *HibernateImageGate) Submit(header ImageHeader) (PendingImage, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	if err := validateImageHeader(header); err != nil {
		return PendingImage{}, err
	}
	if g.state.CurrentGeneration == 0 || len(g.state.Keys[g.state.CurrentGeneration]) == 0 {
		return PendingImage{}, fmt.Errorf("%w: register a trust key before submitting an image", ErrNoTrustKey)
	}
	if g.cfg.MaxImageBytes > 0 && header.PayloadLength > g.cfg.MaxImageBytes {
		return PendingImage{}, fmt.Errorf("%w: header length %d exceeds limit %d",
			ErrImageTooLarge, header.PayloadLength, g.cfg.MaxImageBytes)
	}
	if _, tombstoned := g.state.Tombstones[header.ImageID]; tombstoned {
		return PendingImage{}, fmt.Errorf("%w: image %s", ErrImageTombstoned, header.ImageID)
	}
	if _, exists := g.state.Pending[header.ImageID]; exists {
		return PendingImage{}, fmt.Errorf("%w: image %s", ErrImageExists, header.ImageID)
	}
	for _, pending := range g.state.Pending {
		if pending.Header.DeviceID == header.DeviceID {
			return PendingImage{}, fmt.Errorf("%w: device %s", ErrDeviceBusy, header.DeviceID)
		}
	}

	g.state.NextSequence++
	pending := &pendingImage{
		Header:        cloneHeader(header),
		Sequence:      g.state.NextSequence,
		KeyGeneration: g.state.CurrentGeneration,
	}
	g.state.Pending[header.ImageID] = pending

	return PendingImage{
		ImageID:       pending.Header.ImageID,
		BuildID:       pending.Header.BuildID,
		DeviceID:      pending.Header.DeviceID,
		PayloadLength: pending.Header.PayloadLength,
		KeyGeneration: pending.KeyGeneration,
	}, nil
}

// Lookup returns one pending image.
func (g *HibernateImageGate) Lookup(imageID string) (PendingImage, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	pending, ok := g.state.Pending[imageID]
	if !ok {
		return PendingImage{}, false
	}
	return PendingImage{
		ImageID:       pending.Header.ImageID,
		BuildID:       pending.Header.BuildID,
		DeviceID:      pending.Header.DeviceID,
		PayloadLength: pending.Header.PayloadLength,
		KeyGeneration: pending.KeyGeneration,
	}, true
}

// Restore verifies and restores one pending image on one device.
func (g *HibernateImageGate) Restore(imageID string, payload []byte, device DeviceInfo) (RestoreDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	if record, ok := g.state.Tombstones[imageID]; ok {
		return RestoreDecision{
			ImageID:       imageID,
			Status:        restoreStatusDiscarded,
			KeyGeneration: record.KeyGeneration,
			Discarded:     true,
		}, fmt.Errorf("%w: image %s", ErrImageTombstoned, imageID)
	}

	pending, ok := g.state.Pending[imageID]
	if !ok {
		return RestoreDecision{}, fmt.Errorf("%w: image %s", ErrImageNotFound, imageID)
	}

	if reason := g.verifyLocked(pending, payload, device); reason != "" {
		return g.discardLocked(pending, reason)
	}

	delete(g.state.Pending, imageID)
	g.state.Restored++
	return RestoreDecision{
		ImageID:       imageID,
		Status:        restoreStatusRestored,
		KeyGeneration: pending.KeyGeneration,
		Discarded:     false,
	}, nil
}

// Tombstone returns the tombstone of one discarded image.
func (g *HibernateImageGate) Tombstone(imageID string) (TombstoneRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.state.Tombstones[imageID]
	if !ok {
		return TombstoneRecord{}, false
	}
	return record, true
}

// Stats reports key, pending image and restore counters.
func (g *HibernateImageGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	return GateStats{
		Keys:       len(g.state.Keys),
		Pending:    len(g.state.Pending),
		Restored:   g.state.Restored,
		Discarded:  g.state.Discarded,
		Tombstones: len(g.state.Tombstones),
	}
}

// Snapshot exports keys, pending images, tombstones and counters.
func (g *HibernateImageGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	document := snapshotDocument{
		Format:            snapshotFormat,
		Version:           snapshotVersion,
		CurrentGeneration: g.state.CurrentGeneration,
		Keys:              make([]TrustKey, 0, len(g.state.Keys)),
		Pending:           make([]pendingSnapshot, 0, len(g.state.Pending)),
		Tombstones:        make([]TombstoneRecord, 0, len(g.state.Tombstones)),
		Restored:          g.state.Restored,
		Discarded:         g.state.Discarded,
		NextSequence:      g.state.NextSequence,
	}

	for generation, material := range g.state.Keys {
		document.Keys = append(document.Keys, TrustKey{
			Generation: generation,
			Material:   append([]byte(nil), material...),
		})
	}
	sort.Slice(document.Keys, func(i, j int) bool {
		return document.Keys[i].Generation < document.Keys[j].Generation
	})

	for _, pending := range g.state.Pending {
		document.Pending = append(document.Pending, pendingSnapshot{
			ImageID:       pending.Header.ImageID,
			Sequence:      pending.Sequence,
			KeyGeneration: pending.KeyGeneration,
			Header:        cloneHeader(pending.Header),
		})
	}
	sort.Slice(document.Pending, func(i, j int) bool {
		return document.Pending[i].Sequence < document.Pending[j].Sequence
	})

	for _, record := range g.state.Tombstones {
		document.Tombstones = append(document.Tombstones, record)
	}
	sort.Slice(document.Tombstones, func(i, j int) bool {
		return document.Tombstones[i].ImageID < document.Tombstones[j].ImageID
	})

	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return append(data, '\n'), nil
}

// RestoreState replaces the whole gate state from a snapshot.
func (g *HibernateImageGate) RestoreState(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if document.Format != snapshotFormat || document.Version != snapshotVersion {
		return fmt.Errorf("%w: unrecognized snapshot format", ErrBadSnapshot)
	}

	restoredState, err := stateFromSnapshot(document)
	if err != nil {
		return err
	}
	g.state = restoredState
	return nil
}

func (g *HibernateImageGate) ensureStateLocked() {
	if g.state.Keys == nil {
		g.state = newGateState()
	}
}

func (g *HibernateImageGate) verifyLocked(pending *pendingImage, payload []byte, device DeviceInfo) string {
	header := pending.Header

	if device.Removable {
		return reasonRemovableMedia
	}
	if device.DeviceID != header.DeviceID {
		return reasonDeviceIDMismatch
	}
	if device.BuildID != header.BuildID {
		return reasonBuildIDMismatch
	}
	if device.KernelCmdline != header.KernelCmdline {
		return reasonKernelCmdlineMismatch
	}

	if len(payload) != header.PayloadLength {
		return reasonPayloadLength
	}
	if !hmac.Equal([]byte(payloadDigest(payload)), []byte(header.MemoryDigest)) {
		return reasonDigestMismatch
	}

	material := g.state.Keys[g.state.CurrentGeneration]
	if len(material) == 0 || !verifySignature(header, material) {
		if pending.KeyGeneration != g.state.CurrentGeneration {
			return fmt.Sprintf("%s: image generation %d, current generation %d",
				reasonStaleKeyGeneration, pending.KeyGeneration, g.state.CurrentGeneration)
		}
		return reasonSignatureMismatch
	}

	return ""
}

func (g *HibernateImageGate) discardLocked(pending *pendingImage, reason string) (RestoreDecision, error) {
	imageID := pending.Header.ImageID
	record := TombstoneRecord{
		ImageID:       imageID,
		BuildID:       pending.Header.BuildID,
		DeviceID:      pending.Header.DeviceID,
		KeyGeneration: pending.KeyGeneration,
		Reason:        reason,
	}
	g.state.Tombstones[imageID] = record
	delete(g.state.Pending, imageID)
	g.state.Discarded++

	decision := RestoreDecision{
		ImageID:       imageID,
		Status:        restoreStatusDiscarded,
		KeyGeneration: pending.KeyGeneration,
		Discarded:     true,
	}
	return decision, fmt.Errorf("%w: %s", ErrImageRejected, reason)
}

func stateFromSnapshot(document snapshotDocument) (gateState, error) {
	state := newGateState()
	if document.CurrentGeneration < 0 {
		return gateState{}, fmt.Errorf("%w: negative current generation", ErrBadSnapshot)
	}

	for _, key := range document.Keys {
		if key.Generation <= 0 || len(key.Material) == 0 {
			return gateState{}, fmt.Errorf("%w: invalid trust key generation or material", ErrBadSnapshot)
		}
		if key.Generation > document.CurrentGeneration {
			return gateState{}, fmt.Errorf("%w: key generation exceeds current generation", ErrBadSnapshot)
		}
		if _, exists := state.Keys[key.Generation]; exists {
			return gateState{}, fmt.Errorf("%w: duplicate key generation %d", ErrBadSnapshot, key.Generation)
		}
		state.Keys[key.Generation] = append([]byte(nil), key.Material...)
	}
	for generation := 1; generation <= document.CurrentGeneration; generation++ {
		if _, ok := state.Keys[generation]; !ok {
			return gateState{}, fmt.Errorf("%w: missing key generation %d", ErrBadSnapshot, generation)
		}
	}
	state.CurrentGeneration = document.CurrentGeneration

	for _, record := range document.Tombstones {
		if record.ImageID == "" || record.BuildID == "" || record.DeviceID == "" ||
			record.KeyGeneration <= 0 || record.Reason == "" {
			return gateState{}, fmt.Errorf("%w: invalid tombstone record", ErrBadSnapshot)
		}
		if _, ok := state.Keys[record.KeyGeneration]; !ok {
			return gateState{}, fmt.Errorf("%w: tombstone references unknown key generation", ErrBadSnapshot)
		}
		if _, exists := state.Tombstones[record.ImageID]; exists {
			return gateState{}, fmt.Errorf("%w: duplicate tombstone %s", ErrBadSnapshot, record.ImageID)
		}
		state.Tombstones[record.ImageID] = record
	}

	var maximumSequence uint64
	for _, item := range document.Pending {
		if item.ImageID == "" || item.Sequence == 0 || item.KeyGeneration <= 0 {
			return gateState{}, fmt.Errorf("%w: invalid pending image metadata", ErrBadSnapshot)
		}
		if item.Header.ImageID != item.ImageID {
			return gateState{}, fmt.Errorf("%w: pending image identifier mismatch", ErrBadSnapshot)
		}
		if err := validateImageHeader(item.Header); err != nil {
			return gateState{}, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
		}
		if _, ok := state.Keys[item.KeyGeneration]; !ok {
			return gateState{}, fmt.Errorf("%w: pending image references unknown key generation", ErrBadSnapshot)
		}
		if _, exists := state.Pending[item.ImageID]; exists {
			return gateState{}, fmt.Errorf("%w: duplicate pending image %s", ErrBadSnapshot, item.ImageID)
		}
		if _, tombstoned := state.Tombstones[item.ImageID]; tombstoned {
			return gateState{}, fmt.Errorf("%w: pending image is also tombstoned", ErrBadSnapshot)
		}
		for _, pending := range state.Pending {
			if pending.Header.DeviceID == item.Header.DeviceID {
				return gateState{}, fmt.Errorf("%w: duplicate pending device %s", ErrBadSnapshot, item.Header.DeviceID)
			}
		}
		if item.Sequence > maximumSequence {
			maximumSequence = item.Sequence
		}
		state.Pending[item.ImageID] = &pendingImage{
			Header:        cloneHeader(item.Header),
			Sequence:      item.Sequence,
			KeyGeneration: item.KeyGeneration,
		}
	}

	if document.Restored < 0 || document.Discarded < 0 || document.NextSequence < maximumSequence {
		return gateState{}, fmt.Errorf("%w: invalid counters or sequence", ErrBadSnapshot)
	}
	if document.Discarded != len(state.Tombstones) {
		return gateState{}, fmt.Errorf("%w: discard counter does not match tombstones", ErrBadSnapshot)
	}

	state.Restored = document.Restored
	state.Discarded = document.Discarded
	state.NextSequence = document.NextSequence
	return state, nil
}
