package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while binding object metadata to bed channels.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrObjectUnknown  = errors.New("object unknown")
	ErrObjectReleased = errors.New("object already released")
	ErrChannelUnknown = errors.New("channel unknown")
	ErrBindingBudget  = errors.New("binding budget exhausted")
	ErrBadSnapshot    = errors.New("malformed binder snapshot")
)

const snapshotVersion = 1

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

// snapshotEnvelope is the versioned persisted state of the binder.
type snapshotEnvelope struct {
	Version      int       `json:"version"`
	Config       BedConfig `json:"config"`
	NextSequence int       `json:"nextSequence"`
	Clamped      int       `json:"clamped"`
	Rejected     int       `json:"rejected"`
	Bindings     []Binding `json:"bindings"`
	Released     []string  `json:"released"`
}

// AudioObjectMetadataBinder owns object metadata, channel bindings and the
// released set.
type AudioObjectMetadataBinder struct {
	cfg      BedConfig
	mu       sync.Mutex
	bindings map[string]Binding
	released map[string]struct{}
	nextSeq  int
	clamped  int
	rejected int
}

// NewAudioObjectMetadataBinder builds an empty binder from the given config.
func NewAudioObjectMetadataBinder(cfg BedConfig) (*AudioObjectMetadataBinder, error) {
	if cfg.Channels <= 0 || cfg.MinPosition >= cfg.MaxPosition {
		return nil, ErrInvalidRequest
	}
	return &AudioObjectMetadataBinder{
		cfg:      cfg,
		bindings: make(map[string]Binding),
		released: make(map[string]struct{}),
		nextSeq:  1,
	}, nil
}

// Config returns the configuration the binder was built with.
func (b *AudioObjectMetadataBinder) Config() BedConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func validGain(gain int) bool {
	return gain >= 0 && gain <= 1000
}

// clampCoordinate bounds one position coordinate to the configured range.
func clampCoordinate(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

// channelForX linearly maps a clamped X position onto a channel index in
// [0, channels-1]. The position span is mapped onto the channel index
// lattice so the two range boundaries land on the first and last channel.
func channelForX(x int, cfg BedConfig) int {
	span := int64(cfg.MaxPosition - cfg.MinPosition)
	offset := int64(x - cfg.MinPosition)
	channels := int64(cfg.Channels)
	channel := offset * (channels - 1) / span
	if channel < 0 {
		channel = 0
	}
	if channel >= channels {
		channel = channels - 1
	}
	return int(channel)
}

// newBindingLocked builds a fresh binding with the next monotonic sequence.
// The caller must hold b.mu.
func (b *AudioObjectMetadataBinder) newBindingLocked(meta ObjectMetadata) Binding {
	x := clampCoordinate(meta.X, b.cfg.MinPosition, b.cfg.MaxPosition)
	y := clampCoordinate(meta.Y, b.cfg.MinPosition, b.cfg.MaxPosition)
	if x != meta.X {
		b.clamped++
	}
	if y != meta.Y {
		b.clamped++
	}
	sequence := b.nextSeq
	b.nextSeq++
	return Binding{
		ObjectID: meta.ObjectID,
		Channel:  channelForX(x, b.cfg),
		X:        x,
		Y:        y,
		Priority: meta.Priority,
		Gain:     meta.Gain,
		Sequence: sequence,
	}
}

// orderedBindingsLocked returns every binding sorted by channel ascending,
// then priority descending, object id ascending and sequence ascending.
// The caller must hold b.mu.
func (b *AudioObjectMetadataBinder) orderedBindingsLocked() []Binding {
	ordered := make([]Binding, 0, len(b.bindings))
	for _, binding := range b.bindings {
		ordered = append(ordered, binding)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i], ordered[j]
		if left.Channel != right.Channel {
			return left.Channel < right.Channel
		}
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		if left.ObjectID != right.ObjectID {
			return left.ObjectID < right.ObjectID
		}
		return left.Sequence < right.Sequence
	})
	return ordered
}

// Bind places one object on a bed channel. Rebinding the same object is
// idempotent and keeps the first binding. A released object is bound as a
// new binding with a fresh sequence.
func (b *AudioObjectMetadataBinder) Bind(meta ObjectMetadata) (Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if meta.ObjectID == "" || !validGain(meta.Gain) {
		b.rejected++
		return Binding{}, ErrInvalidRequest
	}
	if existing, ok := b.bindings[meta.ObjectID]; ok {
		return existing, nil
	}
	if b.cfg.MaxObjects > 0 && len(b.bindings) >= b.cfg.MaxObjects {
		b.rejected++
		return Binding{}, ErrBindingBudget
	}

	binding := b.newBindingLocked(meta)
	b.bindings[meta.ObjectID] = binding
	delete(b.released, meta.ObjectID)
	return binding, nil
}

// Update replaces the metadata of an already bound object. The sequence is
// preserved and the channel is recomputed from the clamped position.
func (b *AudioObjectMetadataBinder) Update(meta ObjectMetadata) (Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	current, ok := b.bindings[meta.ObjectID]
	if !ok {
		return Binding{}, ErrObjectUnknown
	}
	if !validGain(meta.Gain) {
		return Binding{}, ErrInvalidRequest
	}

	x := clampCoordinate(meta.X, b.cfg.MinPosition, b.cfg.MaxPosition)
	y := clampCoordinate(meta.Y, b.cfg.MinPosition, b.cfg.MaxPosition)
	if x != meta.X {
		b.clamped++
	}
	if y != meta.Y {
		b.clamped++
	}

	current.X = x
	current.Y = y
	current.Channel = channelForX(x, b.cfg)
	current.Priority = meta.Priority
	current.Gain = meta.Gain
	b.bindings[meta.ObjectID] = current
	return current, nil
}

// Release removes an object from the bed and marks it as released.
func (b *AudioObjectMetadataBinder) Release(objectID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.bindings[objectID]; ok {
		delete(b.bindings, objectID)
		b.released[objectID] = struct{}{}
		return nil
	}
	if _, ok := b.released[objectID]; ok {
		return ErrObjectReleased
	}
	return ErrObjectUnknown
}

// Binding returns the binding of one object.
func (b *AudioObjectMetadataBinder) Binding(objectID string) (Binding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	binding, ok := b.bindings[objectID]
	return binding, ok
}

// Channel returns the bindings of one channel in reporting order.
func (b *AudioObjectMetadataBinder) Channel(channel int) ([]Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if channel < 0 || channel >= b.cfg.Channels {
		return nil, ErrChannelUnknown
	}
	result := make([]Binding, 0)
	for _, binding := range b.orderedBindingsLocked() {
		if binding.Channel == channel {
			result = append(result, binding)
		}
	}
	return result, nil
}

// Bindings returns every binding ordered by channel and reporting order.
func (b *AudioObjectMetadataBinder) Bindings() []Binding {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.orderedBindingsLocked()
}

// Stats reports binding, release, clamp and rejection counters.
func (b *AudioObjectMetadataBinder) Stats() BinderStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BinderStats{
		Bound:    len(b.bindings),
		Released: len(b.released),
		Clamped:  b.clamped,
		Rejected: b.rejected,
	}
}

// Reset clears bindings, released marks and counters but keeps the config.
func (b *AudioObjectMetadataBinder) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bindings = make(map[string]Binding)
	b.released = make(map[string]struct{})
	b.nextSeq = 1
	b.clamped = 0
	b.rejected = 0
}

// Snapshot exports bindings, released marks, the sequence counter and stats.
func (b *AudioObjectMetadataBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:      snapshotVersion,
		Config:       b.cfg,
		NextSequence: b.nextSeq,
		Clamped:      b.clamped,
		Rejected:     b.rejected,
		Bindings:     b.orderedBindingsLocked(),
		Released:     make([]string, 0, len(b.released)),
	}
	for objectID := range b.released {
		envelope.Released = append(envelope.Released, objectID)
	}
	sort.Strings(envelope.Released)
	return json.Marshal(envelope)
}

// Restore replaces the binder state from a snapshot. Any unrecognized or
// malformed payload is rejected with ErrBadSnapshot and leaves the current
// state untouched.
func (b *AudioObjectMetadataBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(envelope); err != nil {
		return ErrBadSnapshot
	}

	bindings := make(map[string]Binding, len(envelope.Bindings))
	for _, binding := range envelope.Bindings {
		bindings[binding.ObjectID] = binding
	}
	released := make(map[string]struct{}, len(envelope.Released))
	for _, objectID := range envelope.Released {
		released[objectID] = struct{}{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = envelope.Config
	b.bindings = bindings
	b.released = released
	b.nextSeq = envelope.NextSequence
	b.clamped = envelope.Clamped
	b.rejected = envelope.Rejected
	return nil
}

func validateSnapshot(envelope snapshotEnvelope) error {
	if envelope.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	cfg := envelope.Config
	if cfg.Channels <= 0 || cfg.MinPosition >= cfg.MaxPosition {
		return errors.New("invalid config in snapshot")
	}
	if envelope.NextSequence < 1 || envelope.Clamped < 0 || envelope.Rejected < 0 {
		return errors.New("invalid counters in snapshot")
	}

	active := make(map[string]struct{}, len(envelope.Bindings))
	maxSequence := 0
	for _, binding := range envelope.Bindings {
		if binding.ObjectID == "" {
			return errors.New("empty object id in snapshot")
		}
		if _, duplicated := active[binding.ObjectID]; duplicated {
			return errors.New("duplicate binding in snapshot")
		}
		active[binding.ObjectID] = struct{}{}
		if !validGain(binding.Gain) {
			return errors.New("invalid gain in snapshot")
		}
		if binding.X < cfg.MinPosition || binding.X > cfg.MaxPosition ||
			binding.Y < cfg.MinPosition || binding.Y > cfg.MaxPosition {
			return errors.New("clamped position out of range in snapshot")
		}
		if binding.Channel < 0 || binding.Channel >= cfg.Channels {
			return errors.New("channel out of range in snapshot")
		}
		if binding.Sequence < 1 {
			return errors.New("invalid sequence in snapshot")
		}
		if binding.Sequence > maxSequence {
			maxSequence = binding.Sequence
		}
	}

	released := make(map[string]struct{}, len(envelope.Released))
	for _, objectID := range envelope.Released {
		if objectID == "" {
			return errors.New("empty released id in snapshot")
		}
		if _, duplicated := released[objectID]; duplicated {
			return errors.New("duplicate released id in snapshot")
		}
		released[objectID] = struct{}{}
		if _, bound := active[objectID]; bound {
			return errors.New("object is both bound and released in snapshot")
		}
	}

	if envelope.NextSequence <= maxSequence {
		return errors.New("sequence counter does not follow bindings in snapshot")
	}
	return nil
}
