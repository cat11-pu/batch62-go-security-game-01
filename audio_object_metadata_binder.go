package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while binding object metadata to bed channels.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrObjectUnknown  = errors.New("object unknown")
	ErrObjectReleased = errors.New("object already released")
	ErrChannelUnknown = errors.New("channel unknown")
	ErrBindingBudget  = errors.New("binding budget exhausted")
	ErrBadSnapshot    = errors.New("malformed binder snapshot")
)

// BedConfig carries the channel count, binding budget and position range.
type BedConfig struct {
	Channels    int
	MaxObjects  int
	MinPosition int
	MaxPosition int
}

// ObjectMetadata is one object audio entry submitted for binding.
type ObjectMetadata struct {
	ObjectID string
	X        int
	Y        int
	Priority int
	Gain     int
}

// Binding records one object placed on a bed channel.
type Binding struct {
	ObjectID string
	Channel  int
	X        int
	Y        int
	Priority int
	Gain     int
	Sequence int
}

// BinderStats reports binding, release, clamp and rejection counters.
type BinderStats struct {
	Bound    int
	Released int
	Clamped  int
	Rejected int
}

// AudioObjectMetadataBinder owns object metadata, channel bindings and the
// released set.
type AudioObjectMetadataBinder struct {
	cfg BedConfig
	mu  sync.Mutex
}

// NewAudioObjectMetadataBinder builds an empty binder from the given config.
func NewAudioObjectMetadataBinder(cfg BedConfig) (*AudioObjectMetadataBinder, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the binder was built with.
func (b *AudioObjectMetadataBinder) Config() BedConfig {
	return BedConfig{}
}

// Bind places one object on a bed channel. Rebinding the same object is
// idempotent and keeps the first binding.
func (b *AudioObjectMetadataBinder) Bind(meta ObjectMetadata) (Binding, error) {
	return Binding{}, errNotImplemented
}

// Update replaces the metadata of an already bound object.
func (b *AudioObjectMetadataBinder) Update(meta ObjectMetadata) (Binding, error) {
	return Binding{}, errNotImplemented
}

// Release removes an object from the bed and marks it as released.
func (b *AudioObjectMetadataBinder) Release(objectID string) error {
	return errNotImplemented
}

// Binding returns the binding of one object.
func (b *AudioObjectMetadataBinder) Binding(objectID string) (Binding, bool) {
	return Binding{}, false
}

// Channel returns the bindings of one channel in reporting order.
func (b *AudioObjectMetadataBinder) Channel(channel int) ([]Binding, error) {
	return nil, errNotImplemented
}

// Bindings returns every binding ordered by channel and reporting order.
func (b *AudioObjectMetadataBinder) Bindings() []Binding {
	return nil
}

// Stats reports binding, release, clamp and rejection counters.
func (b *AudioObjectMetadataBinder) Stats() BinderStats {
	return BinderStats{}
}

// Reset clears bindings, released marks and counters but keeps the config.
func (b *AudioObjectMetadataBinder) Reset() {}

// Snapshot exports bindings, released marks, the sequence counter and stats.
func (b *AudioObjectMetadataBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the binder state from a snapshot.
func (b *AudioObjectMetadataBinder) Restore(data []byte) error {
	return errNotImplemented
}
