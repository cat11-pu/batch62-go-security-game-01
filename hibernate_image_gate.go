package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// HibernateConfig carries the image size bound. A non-positive bound means no
// bound.
type HibernateConfig struct {
	MaxImageBytes int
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
	cfg HibernateConfig
	mu  sync.Mutex
}

// NewHibernateImageGate builds an empty gate with the given bound.
func NewHibernateImageGate(cfg HibernateConfig) *HibernateImageGate {
	return &HibernateImageGate{cfg: cfg}
}

// Config returns the bound the gate was built with.
func (g *HibernateImageGate) Config() HibernateConfig {
	return g.cfg
}

// RegisterKey registers the next trust key generation.
func (g *HibernateImageGate) RegisterKey(key TrustKey) error {
	return errNotImplemented
}

// KeyGeneration returns the current trust key generation.
func (g *HibernateImageGate) KeyGeneration() int {
	return 0
}

// Submit records one image header for a later restore attempt.
func (g *HibernateImageGate) Submit(header ImageHeader) (PendingImage, error) {
	return PendingImage{}, errNotImplemented
}

// Lookup returns one pending image.
func (g *HibernateImageGate) Lookup(imageID string) (PendingImage, bool) {
	return PendingImage{}, false
}

// Restore verifies and restores one pending image on one device.
func (g *HibernateImageGate) Restore(imageID string, payload []byte, device DeviceInfo) (RestoreDecision, error) {
	return RestoreDecision{}, errNotImplemented
}

// Tombstone returns the tombstone of one discarded image.
func (g *HibernateImageGate) Tombstone(imageID string) (TombstoneRecord, bool) {
	return TombstoneRecord{}, false
}

// Stats reports key, pending image and restore counters.
func (g *HibernateImageGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports keys, pending images, tombstones and counters.
func (g *HibernateImageGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole gate state from a snapshot.
func (g *HibernateImageGate) RestoreState(data []byte) error {
	return errNotImplemented
}
