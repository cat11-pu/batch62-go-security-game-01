package task

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
)

// Errors reported while seeding, marking and updating the probe grid.
var (
	ErrInvalidRequest  = errors.New("invalid probe grid request")
	ErrProbeOutOfRange = errors.New("probe coordinate out of range")
	ErrBadSnapshot     = errors.New("malformed probe grid snapshot")
)

// ProbeState is the state of one probe cell.
type ProbeState string

// Probe cell states.
const (
	ProbeClean   ProbeState = "clean"
	ProbeDirty   ProbeState = "dirty"
	ProbeUpdated ProbeState = "updated"
)

// GridCoord is one cell coordinate in the probe grid.
type GridCoord struct {
	X, Y, Z int
}

// ProbeCell is the exported view of one probe cell.
type ProbeCell struct {
	Coord   GridCoord
	Value   float64
	State   ProbeState
	Version uint64
}

// ProbeGridConfig carries the grid size and the per-frame update bound. A
// non-positive budget means no bound.
type ProbeGridConfig struct {
	SizeX, SizeY, SizeZ int
	BudgetPerFrame      int
}

// ProbeUpdateResult reports what one frame updated.
type ProbeUpdateResult struct {
	Frame          uint32
	Updated        int
	RemainingDirty int
	FirstUpdated   GridCoord
	LastUpdated    GridCoord
	Complete       bool
}

// ProbeStats reports grid occupancy.
type ProbeStats struct {
	Cells   int
	Dirty   int
	Updated int
	Frames  uint32
}

type probeCell struct {
	value   float64
	state   ProbeState
	version uint64
}

// LightProbeGridUpdater owns probe values, dirty marks and frame counters.
type LightProbeGridUpdater struct {
	cfg     ProbeGridConfig
	cells   []probeCell
	dirty   int
	updated int
	frame   uint32
	mu      sync.Mutex
}

// NewLightProbeGridUpdater builds an empty grid with the given size.
func NewLightProbeGridUpdater(cfg ProbeGridConfig) *LightProbeGridUpdater {
	if cfg.SizeX < 1 {
		cfg.SizeX = 1
	}
	if cfg.SizeY < 1 {
		cfg.SizeY = 1
	}
	if cfg.SizeZ < 1 {
		cfg.SizeZ = 1
	}
	u := &LightProbeGridUpdater{cfg: cfg}
	u.cells = make([]probeCell, cfg.SizeX*cfg.SizeY*cfg.SizeZ)
	for i := range u.cells {
		u.cells[i].state = ProbeClean
	}
	return u
}

// Config returns the grid configuration.
func (u *LightProbeGridUpdater) Config() ProbeGridConfig {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cfg
}

func (u *LightProbeGridUpdater) inRange(x, y, z int) bool {
	return x >= 0 && x < u.cfg.SizeX && y >= 0 && y < u.cfg.SizeY && z >= 0 && z < u.cfg.SizeZ
}

func (u *LightProbeGridUpdater) index(x, y, z int) int {
	return (z*u.cfg.SizeY+y)*u.cfg.SizeX + x
}

var orthogonalOffsets = [6]GridCoord{
	{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1},
}

// Seed writes one probe value and resets the cell to clean without changing
// the frame counter or the cell version.
func (u *LightProbeGridUpdater) Seed(x, y, z int, value float64) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.inRange(x, y, z) {
		return ErrProbeOutOfRange
	}
	cell := &u.cells[u.index(x, y, z)]
	switch cell.state {
	case ProbeDirty:
		u.dirty--
	case ProbeUpdated:
		u.updated--
	}
	cell.value = value
	cell.state = ProbeClean
	return nil
}

// markCellLocked transitions one cell to dirty, bumping its version unless it
// is already dirty.
func (u *LightProbeGridUpdater) markCellLocked(x, y, z int) {
	cell := &u.cells[u.index(x, y, z)]
	if cell.state == ProbeDirty {
		return
	}
	if cell.state == ProbeUpdated {
		u.updated--
	}
	cell.state = ProbeDirty
	cell.version++
	u.dirty++
}

// markWithNeighborsLocked marks one cell and its in-grid orthogonal
// neighbors. Out-of-range neighbors are skipped, never wrapped or clamped.
func (u *LightProbeGridUpdater) markWithNeighborsLocked(x, y, z int) {
	u.markCellLocked(x, y, z)
	for _, off := range orthogonalOffsets {
		nx, ny, nz := x+off.X, y+off.Y, z+off.Z
		if u.inRange(nx, ny, nz) {
			u.markCellLocked(nx, ny, nz)
		}
	}
}

// MarkDirty marks one cell and its in-grid orthogonal neighbors dirty.
func (u *LightProbeGridUpdater) MarkDirty(x, y, z int) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.inRange(x, y, z) {
		return ErrProbeOutOfRange
	}
	u.markWithNeighborsLocked(x, y, z)
	return nil
}

// MarkRegion marks a closed box of cells dirty, propagating to neighbors for
// every cell in the box.
func (u *LightProbeGridUpdater) MarkRegion(lo, hi GridCoord) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if lo.X > hi.X || lo.Y > hi.Y || lo.Z > hi.Z {
		return ErrInvalidRequest
	}
	if !u.inRange(lo.X, lo.Y, lo.Z) || !u.inRange(hi.X, hi.Y, hi.Z) {
		return ErrProbeOutOfRange
	}
	for z := lo.Z; z <= hi.Z; z++ {
		for y := lo.Y; y <= hi.Y; y++ {
			for x := lo.X; x <= hi.X; x++ {
				u.markWithNeighborsLocked(x, y, z)
			}
		}
	}
	return nil
}

// UpdateFrame processes dirty cells in ascending Z, Y, X order up to the
// frame budget. Cells left over keep their dirty state and version.
func (u *LightProbeGridUpdater) UpdateFrame() (ProbeUpdateResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cfg.BudgetPerFrame < 0 {
		return ProbeUpdateResult{}, ErrInvalidRequest
	}
	result := ProbeUpdateResult{}
	processed := 0
	for z := 0; z < u.cfg.SizeZ; z++ {
		for y := 0; y < u.cfg.SizeY; y++ {
			for x := 0; x < u.cfg.SizeX; x++ {
				if u.cfg.BudgetPerFrame > 0 && processed >= u.cfg.BudgetPerFrame {
					break
				}
				idx := u.index(x, y, z)
				if u.cells[idx].state != ProbeDirty {
					continue
				}
				u.cells[idx].value = u.averageNeighborsLocked(x, y, z)
				u.cells[idx].state = ProbeUpdated
				u.dirty--
				u.updated++
				processed++
				coord := GridCoord{X: x, Y: y, Z: z}
				if processed == 1 {
					result.FirstUpdated = coord
				}
				result.LastUpdated = coord
			}
		}
	}
	u.frame++
	result.Frame = u.frame
	result.Updated = processed
	result.RemainingDirty = u.dirty
	result.Complete = u.dirty == 0
	return result, nil
}

// averageNeighborsLocked averages the current values of the in-grid
// orthogonal neighbors, keeping the cell value when it has none.
func (u *LightProbeGridUpdater) averageNeighborsLocked(x, y, z int) float64 {
	sum := 0.0
	count := 0
	for _, off := range orthogonalOffsets {
		nx, ny, nz := x+off.X, y+off.Y, z+off.Z
		if u.inRange(nx, ny, nz) {
			sum += u.cells[u.index(nx, ny, nz)].value
			count++
		}
	}
	if count == 0 {
		return u.cells[u.index(x, y, z)].value
	}
	return sum / float64(count)
}

// CellAt returns one probe cell.
func (u *LightProbeGridUpdater) CellAt(x, y, z int) (ProbeCell, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.inRange(x, y, z) {
		return ProbeCell{}, ErrProbeOutOfRange
	}
	cell := u.cells[u.index(x, y, z)]
	return ProbeCell{
		Coord:   GridCoord{X: x, Y: y, Z: z},
		Value:   cell.value,
		State:   cell.state,
		Version: cell.version,
	}, nil
}

// DirtyCount returns the number of dirty cells.
func (u *LightProbeGridUpdater) DirtyCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.dirty
}

// Frame returns the number of completed update frames.
func (u *LightProbeGridUpdater) Frame() uint32 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.frame
}

// Stats reports cell counts and frame count.
func (u *LightProbeGridUpdater) Stats() ProbeStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return ProbeStats{
		Cells:   len(u.cells),
		Dirty:   u.dirty,
		Updated: u.updated,
		Frames:  u.frame,
	}
}

const (
	snapshotMagic   = "LPG1"
	snapshotHeader  = 4 + 3*4 + 4 // magic + sizes + frame
	snapshotCellLen = 8 + 1 + 8   // value + state + version
)

func encodeProbeState(state ProbeState) byte {
	switch state {
	case ProbeDirty:
		return 1
	case ProbeUpdated:
		return 2
	default:
		return 0
	}
}

func decodeProbeState(b byte) (ProbeState, bool) {
	switch b {
	case 0:
		return ProbeClean, true
	case 1:
		return ProbeDirty, true
	case 2:
		return ProbeUpdated, true
	}
	return ProbeClean, false
}

// Snapshot exports sizes, values, states, versions and frame count.
func (u *LightProbeGridUpdater) Snapshot() ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	buf := make([]byte, snapshotHeader+len(u.cells)*snapshotCellLen)
	copy(buf[0:4], snapshotMagic)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(u.cfg.SizeX))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(u.cfg.SizeY))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(u.cfg.SizeZ))
	binary.LittleEndian.PutUint32(buf[16:20], u.frame)
	off := snapshotHeader
	for _, cell := range u.cells {
		binary.LittleEndian.PutUint64(buf[off:off+8], math.Float64bits(cell.value))
		buf[off+8] = encodeProbeState(cell.state)
		binary.LittleEndian.PutUint64(buf[off+9:off+17], cell.version)
		off += snapshotCellLen
	}
	return buf, nil
}

// Restore replaces the grid state from a snapshot. A malformed payload
// leaves the current state untouched. The frame counter never moves back.
func (u *LightProbeGridUpdater) Restore(data []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(data) < snapshotHeader || string(data[0:4]) != snapshotMagic {
		return ErrBadSnapshot
	}
	sizeX := int(binary.LittleEndian.Uint32(data[4:8]))
	sizeY := int(binary.LittleEndian.Uint32(data[8:12]))
	sizeZ := int(binary.LittleEndian.Uint32(data[12:16]))
	frame := binary.LittleEndian.Uint32(data[16:20])
	if sizeX < 1 || sizeY < 1 || sizeZ < 1 {
		return ErrBadSnapshot
	}
	count := sizeX * sizeY * sizeZ
	if len(data) != snapshotHeader+count*snapshotCellLen {
		return ErrBadSnapshot
	}
	cells := make([]probeCell, count)
	dirty := 0
	updated := 0
	off := snapshotHeader
	for i := range cells {
		state, ok := decodeProbeState(data[off+8])
		if !ok {
			return ErrBadSnapshot
		}
		cells[i] = probeCell{
			value:   math.Float64frombits(binary.LittleEndian.Uint64(data[off : off+8])),
			state:   state,
			version: binary.LittleEndian.Uint64(data[off+9 : off+17]),
		}
		switch state {
		case ProbeDirty:
			dirty++
		case ProbeUpdated:
			updated++
		}
		off += snapshotCellLen
	}
	u.cfg.SizeX = sizeX
	u.cfg.SizeY = sizeY
	u.cfg.SizeZ = sizeZ
	u.cells = cells
	u.dirty = dirty
	u.updated = updated
	if frame > u.frame {
		u.frame = frame
	}
	return nil
}
