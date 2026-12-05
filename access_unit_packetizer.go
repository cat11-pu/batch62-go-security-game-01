package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"strings"
	"sync"
)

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

// unitRecord keeps every fragment of one registered access unit in slice
// order. A unit registered with an empty payload owns no fragments.
type unitRecord struct {
	unitID    string
	timestamp int64
	packets   []Packet
}

// snapshotUnit is the gob-exported view of one registered unit.
type snapshotUnit struct {
	UnitID    string
	Timestamp int64
	Packets   []Packet
}

// packetizerSnapshot is the gob-exported view of the whole packetizer.
type packetizerSnapshot struct {
	NextSequence int
	Units        []snapshotUnit
}

// AccessUnitPacketizer owns the access unit registry and the global fragment
// sequence water mark.
type AccessUnitPacketizer struct {
	cfg       PacketizerConfig
	mu        sync.Mutex
	units     []unitRecord
	unitIndex map[string]int
	packets   []Packet
	nextSeq   int
	committed int
}

// NewAccessUnitPacketizer builds an empty packetizer with the given limits.
func NewAccessUnitPacketizer(cfg PacketizerConfig) *AccessUnitPacketizer {
	return &AccessUnitPacketizer{
		cfg:       cfg,
		unitIndex: make(map[string]int),
		nextSeq:   1,
	}
}

// Config returns the limits the packetizer was built with.
func (p *AccessUnitPacketizer) Config() PacketizerConfig {
	return p.cfg
}

// SubmitUnit slices one access unit into fragments and commits all of them.
func (p *AccessUnitPacketizer) SubmitUnit(unitID string, timestamp int64, data []byte) ([]Packet, error) {
	if strings.TrimSpace(unitID) == "" || timestamp < 0 {
		return nil, ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.unitIndex[unitID]; exists {
		return nil, ErrUnitExists
	}

	required := 0
	if len(data) > 0 {
		if p.cfg.MaxBlockBytes <= 0 {
			return nil, ErrFragmentBudget
		}
		required = (len(data) + p.cfg.MaxBlockBytes - 1) / p.cfg.MaxBlockBytes
	}
	if required > p.cfg.MaxFragmentsPerUnit {
		return nil, ErrFragmentBudget
	}

	record := unitRecord{unitID: unitID, timestamp: timestamp}
	seq := p.nextSeq
	if required > 0 {
		record.packets = make([]Packet, 0, required)
		for offset, index := 0, 1; offset < len(data); offset, index = offset+p.cfg.MaxBlockBytes, index+1 {
			end := offset + p.cfg.MaxBlockBytes
			if end > len(data) {
				end = len(data)
			}
			fragment := make([]byte, end-offset)
			copy(fragment, data[offset:end])
			record.packets = append(record.packets, Packet{
				UnitID:    unitID,
				Index:     index,
				Sequence:  seq,
				Data:      fragment,
				Start:     index == 1,
				End:       end == len(data),
				Timestamp: timestamp,
			})
			seq++
		}
	}

	p.unitIndex[unitID] = len(p.units)
	p.units = append(p.units, record)
	p.packets = append(p.packets, record.packets...)
	for _, packet := range record.packets {
		p.committed += len(packet.Data)
	}
	p.nextSeq = seq

	return clonePackets(record.packets), nil
}

// UnitPackets returns the fragments of one committed access unit.
func (p *AccessUnitPacketizer) UnitPackets(unitID string) []Packet {
	p.mu.Lock()
	defer p.mu.Unlock()
	position, ok := p.unitIndex[unitID]
	if !ok {
		return []Packet{}
	}
	return clonePackets(p.units[position].packets)
}

// PacketAt returns the packet at a zero based commit position.
func (p *AccessUnitPacketizer) PacketAt(index int) (Packet, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if index < 0 || index >= len(p.packets) {
		return Packet{}, false
	}
	packet := p.packets[index]
	packet.Data = append([]byte(nil), packet.Data...)
	return packet, true
}

// NextSequence returns the sequence number the next committed fragment gets.
func (p *AccessUnitPacketizer) NextSequence() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nextSeq
}

// PacketCount returns the number of committed fragments.
func (p *AccessUnitPacketizer) PacketCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.packets)
}

// UnitCount returns the number of committed access units.
func (p *AccessUnitPacketizer) UnitCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.units)
}

// CommittedBytes returns the total payload bytes of committed fragments.
func (p *AccessUnitPacketizer) CommittedBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.committed
}

// Stats reports units, packets, committed bytes and the next sequence.
func (p *AccessUnitPacketizer) Stats() PacketizerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PacketizerStats{
		Units:          len(p.units),
		Packets:        len(p.packets),
		CommittedBytes: p.committed,
		NextSequence:   p.nextSeq,
	}
}

// Snapshot exports the sequence water mark and every committed fragment.
func (p *AccessUnitPacketizer) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap := packetizerSnapshot{
		NextSequence: p.nextSeq,
		Units:        make([]snapshotUnit, 0, len(p.units)),
	}
	for _, record := range p.units {
		snap.Units = append(snap.Units, snapshotUnit{
			UnitID:    record.unitID,
			Timestamp: record.timestamp,
			Packets:   clonePackets(record.packets),
		})
	}

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(&snap); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Restore replaces the whole packetizer state from a snapshot.
func (p *AccessUnitPacketizer) Restore(data []byte) error {
	var snap packetizerSnapshot
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.NextSequence < 1 {
		return ErrBadSnapshot
	}

	units := make([]unitRecord, 0, len(snap.Units))
	unitIndex := make(map[string]int, len(snap.Units))
	packets := make([]Packet, 0)
	committed := 0
	seq := 1
	for _, entry := range snap.Units {
		if _, duplicate := unitIndex[entry.UnitID]; duplicate {
			return ErrBadSnapshot
		}
		record := unitRecord{
			unitID:    entry.UnitID,
			timestamp: entry.Timestamp,
			packets:   clonePackets(entry.Packets),
		}
		for _, packet := range record.packets {
			if packet.Sequence != seq {
				return ErrBadSnapshot
			}
			committed += len(packet.Data)
			seq++
		}
		unitIndex[entry.UnitID] = len(units)
		units = append(units, record)
		packets = append(packets, record.packets...)
	}
	if seq != snap.NextSequence {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	p.units = units
	p.unitIndex = unitIndex
	p.packets = packets
	p.nextSeq = snap.NextSequence
	p.committed = committed
	p.mu.Unlock()

	return nil
}

// clonePackets returns a deep copy so callers cannot mutate internal payloads.
func clonePackets(packets []Packet) []Packet {
	if len(packets) == 0 {
		return []Packet{}
	}
	cloned := make([]Packet, len(packets))
	for i, packet := range packets {
		cloned[i] = packet
		if packet.Data != nil {
			cloned[i].Data = append([]byte(nil), packet.Data...)
		}
	}
	return cloned
}
