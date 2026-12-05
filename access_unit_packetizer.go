package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while slicing access units into packet fragments.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrUnitExists     = errors.New("access unit already submitted")
	ErrFragmentBudget = errors.New("fragment budget exceeded")
	ErrBadSnapshot    = errors.New("malformed packetizer snapshot")
)

// PacketizerConfig carries the fragment block limit and the per-unit fragment
// budget. A non-positive fragment budget means every unit is rejected.
type PacketizerConfig struct {
	MaxBlockBytes       int
	MaxFragmentsPerUnit int
}

// Packet is one fragment of an access unit.
type Packet struct {
	UnitID    string
	Index     int
	Sequence  int
	Data      []byte
	Start     bool
	End       bool
	Timestamp int64
}

// PacketizerStats reports the committed packet inventory.
type PacketizerStats struct {
	Units          int
	Packets        int
	CommittedBytes int
	NextSequence   int
}

// AccessUnitPacketizer owns the access unit registry and the global fragment
// sequence water mark.
type AccessUnitPacketizer struct {
	cfg PacketizerConfig
	mu  sync.Mutex
}

// NewAccessUnitPacketizer builds an empty packetizer with the given limits.
func NewAccessUnitPacketizer(cfg PacketizerConfig) *AccessUnitPacketizer {
	return &AccessUnitPacketizer{cfg: cfg}
}

// Config returns the limits the packetizer was built with.
func (p *AccessUnitPacketizer) Config() PacketizerConfig {
	return p.cfg
}

// SubmitUnit slices one access unit into fragments and commits all of them.
func (p *AccessUnitPacketizer) SubmitUnit(unitID string, timestamp int64, data []byte) ([]Packet, error) {
	return nil, errNotImplemented
}

// UnitPackets returns the fragments of one committed access unit.
func (p *AccessUnitPacketizer) UnitPackets(unitID string) []Packet {
	return nil
}

// PacketAt returns the packet at a zero based commit position.
func (p *AccessUnitPacketizer) PacketAt(index int) (Packet, bool) {
	return Packet{}, false
}

// NextSequence returns the sequence number the next committed fragment gets.
func (p *AccessUnitPacketizer) NextSequence() int {
	return 0
}

// PacketCount returns the number of committed fragments.
func (p *AccessUnitPacketizer) PacketCount() int {
	return 0
}

// UnitCount returns the number of committed access units.
func (p *AccessUnitPacketizer) UnitCount() int {
	return 0
}

// CommittedBytes returns the total payload bytes of committed fragments.
func (p *AccessUnitPacketizer) CommittedBytes() int {
	return 0
}

// Stats reports units, packets, committed bytes and the next sequence.
func (p *AccessUnitPacketizer) Stats() PacketizerStats {
	return PacketizerStats{}
}

// Snapshot exports the sequence water mark and every committed fragment.
func (p *AccessUnitPacketizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole packetizer state from a snapshot.
func (p *AccessUnitPacketizer) Restore(data []byte) error {
	return errNotImplemented
}
