package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while registering targets, launching projectiles and
// resolving per-tick sweeps.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidConfig     = errors.New("invalid projectile config")
	ErrTargetExists      = errors.New("target already exists")
	ErrTargetUnknown     = errors.New("target unknown")
	ErrProjectileExists  = errors.New("projectile already launched")
	ErrProjectileUnknown = errors.New("projectile unknown")
	ErrProjectileBudget  = errors.New("projectile budget exhausted")
	ErrBadSnapshot       = errors.New("malformed projectile snapshot")
)

// ProjectileConfig carries the flight speed, the per-tick turn bound, the hit
// radius and the pierce, lifetime and in-flight bounds.
type ProjectileConfig struct {
	Speed            float64
	MaxTurnPerTick   float64
	HitRadius        float64
	MaxPierce        int
	MaxLifetimeTicks int
	MaxProjectiles   int
}

// TargetState is one registered target with a current position and alive flag.
type TargetState struct {
	ID    string
	X     float64
	Y     float64
	Alive bool
}

// ProjectileSpec is one launch request.
type ProjectileSpec struct {
	ID       string
	X        float64
	Y        float64
	Angle    float64
	TargetID string
}

// HomingProjectile is one in-flight or retired projectile.
type HomingProjectile struct {
	ID          string
	X           float64
	Y           float64
	Angle       float64
	Speed       float64
	TargetID    string
	PiercesLeft int
	LaunchTick  int
	State       string
}

// ProjectileHit is one resolved hit.
type ProjectileHit struct {
	ProjectileID    string
	TargetID        string
	Tick            int
	RemainingPierce int
}

// ProjectileTickReport lists the hits and retirements of one tick.
type ProjectileTickReport struct {
	Tick    int
	Hits    []ProjectileHit
	Retired []string
}

// ProjectileStats reports launch, hit and retirement counters.
type ProjectileStats struct {
	Launched int
	Active   int
	Retired  int
	Hits     int
	Kills    int
	Rejected int
}

// HomingProjectileArbiter owns targets, in-flight projectiles and the per-tick
// turn and sweep resolution.
type HomingProjectileArbiter struct {
	cfg         ProjectileConfig
	targets     map[string]TargetState
	projectiles map[string]*projectileState
	tick        int
	nextSeq     int
	stats       ProjectileStats
	mu          sync.Mutex
}

type projectileState struct {
	HomingProjectile
	seq int
}

const (
	projectileStateHoming   = "homing"
	projectileStateInertial = "inertial"
	projectileStateRetired  = "retired"
)

const projectileSnapshotVersion = "homing-projectile-arbiter-v1"

type snapshotProjectile struct {
	ID          string  `json:"id"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Angle       float64 `json:"angle"`
	Speed       float64 `json:"speed"`
	TargetID    string  `json:"targetId"`
	PiercesLeft int     `json:"piercesLeft"`
	LaunchTick  int     `json:"launchTick"`
	State       string  `json:"state"`
	Seq         int     `json:"seq"`
}

type arbiterSnapshot struct {
	Version     string               `json:"version"`
	Config      ProjectileConfig     `json:"config"`
	Tick        int                  `json:"tick"`
	NextSeq     int                  `json:"nextSeq"`
	Targets     []TargetState        `json:"targets"`
	Projectiles []snapshotProjectile `json:"projectiles"`
	Stats       ProjectileStats      `json:"stats"`
}

// NewHomingProjectileArbiter builds an empty arbiter with the given limits.
func NewHomingProjectileArbiter(cfg ProjectileConfig) *HomingProjectileArbiter {
	return &HomingProjectileArbiter{
		cfg:         cfg,
		targets:     make(map[string]TargetState),
		projectiles: make(map[string]*projectileState),
	}
}

// Config returns the limits the arbiter was built with.
func (a *HomingProjectileArbiter) Config() ProjectileConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterTarget adds one target with an initial position and alive flag.
func (a *HomingProjectileArbiter) RegisterTarget(id string, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if id == "" || !finite(x) || !finite(y) {
		return ErrInvalidRequest
	}
	if _, ok := a.targets[id]; ok {
		return ErrTargetExists
	}
	a.targets[id] = TargetState{ID: id, X: x, Y: y, Alive: true}
	return nil
}

// SetTargetPosition moves one registered target.
func (a *HomingProjectileArbiter) SetTargetPosition(id string, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return ErrTargetUnknown
	}
	if !finite(x) || !finite(y) {
		return ErrInvalidRequest
	}
	target.X = x
	target.Y = y
	a.targets[id] = target
	return nil
}

// SetTargetAlive switches the alive flag of one registered target.
func (a *HomingProjectileArbiter) SetTargetAlive(id string, alive bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	if !ok {
		return ErrTargetUnknown
	}
	target.Alive = alive
	a.targets[id] = target
	return nil
}

// RemoveTarget removes one registered target.
func (a *HomingProjectileArbiter) RemoveTarget(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.targets[id]; !ok {
		return ErrTargetUnknown
	}
	delete(a.targets, id)
	return nil
}

// Launch adds one projectile, keeping the first launch of each identifier.
func (a *HomingProjectileArbiter) Launch(spec ProjectileSpec) (HomingProjectile, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if spec.ID == "" || spec.TargetID == "" ||
		!finite(spec.X) || !finite(spec.Y) || !finite(spec.Angle) {
		a.stats.Rejected++
		return HomingProjectile{}, ErrInvalidRequest
	}
	if _, ok := a.projectiles[spec.ID]; ok {
		a.stats.Rejected++
		return HomingProjectile{}, ErrProjectileExists
	}
	if !validConfig(a.cfg) {
		a.stats.Rejected++
		return HomingProjectile{}, ErrInvalidConfig
	}

	target, ok := a.targets[spec.TargetID]
	if !ok {
		a.stats.Rejected++
		return HomingProjectile{}, ErrTargetUnknown
	}
	if a.stats.Active >= a.cfg.MaxProjectiles {
		a.stats.Rejected++
		return HomingProjectile{}, ErrProjectileBudget
	}

	state := projectileStateHoming
	if !target.Alive {
		state = projectileStateInertial
	}
	p := &projectileState{
		HomingProjectile: HomingProjectile{
			ID:          spec.ID,
			X:           spec.X,
			Y:           spec.Y,
			Angle:       spec.Angle,
			Speed:       a.cfg.Speed,
			TargetID:    spec.TargetID,
			PiercesLeft: a.cfg.MaxPierce,
			LaunchTick:  a.tick,
			State:       state,
		},
		seq: a.nextSeq,
	}
	a.nextSeq++
	a.projectiles[spec.ID] = p
	a.stats.Launched++
	a.stats.Active++
	return p.HomingProjectile, nil
}

// Step advances one logical tick, turns, sweeps and retires projectiles.
func (a *HomingProjectileArbiter) Step() (ProjectileTickReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return ProjectileTickReport{}, ErrInvalidConfig
	}

	a.tick++
	report := ProjectileTickReport{Tick: a.tick}

	startTargets := make(map[string]TargetState, len(a.targets))
	for id, target := range a.targets {
		startTargets[id] = target
	}

	ordered := make([]*projectileState, 0, len(a.projectiles))
	for _, p := range a.projectiles {
		ordered = append(ordered, p)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].seq != ordered[j].seq {
			return ordered[i].seq < ordered[j].seq
		}
		return ordered[i].ID < ordered[j].ID
	})

	for _, p := range ordered {
		if p.State == projectileStateRetired {
			continue
		}

		if p.State == projectileStateHoming {
			targetAtStart, okAtStart := startTargets[p.TargetID]
			currentTarget, okNow := a.targets[p.TargetID]
			if !okAtStart || !okNow || !targetAtStart.Alive || !currentTarget.Alive {
				p.State = projectileStateInertial
			} else {
				p.Angle = turnToward(p.Angle, targetAtStart.X-p.X, targetAtStart.Y-p.Y, a.cfg.MaxTurnPerTick)
			}
		}

		startX, startY := p.X, p.Y
		p.X += p.Speed * math.Cos(p.Angle)
		p.Y += p.Speed * math.Sin(p.Angle)

		type candidate struct {
			id       string
			distance float64
		}
		candidates := make([]candidate, 0)
		for id, target := range a.targets {
			if !target.Alive {
				continue
			}
			if distancePointToSegment(target.X, target.Y, startX, startY, p.X, p.Y) <= a.cfg.HitRadius {
				candidates = append(candidates, candidate{
					id:       id,
					distance: math.Hypot(target.X-startX, target.Y-startY),
				})
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].distance != candidates[j].distance {
				return candidates[i].distance < candidates[j].distance
			}
			return candidates[i].id < candidates[j].id
		})

		for _, candidate := range candidates {
			target, ok := a.targets[candidate.id]
			if !ok || !target.Alive {
				continue
			}

			lastHit := p.PiercesLeft == 0
			if p.PiercesLeft > 0 {
				p.PiercesLeft--
			}
			report.Hits = append(report.Hits, ProjectileHit{
				ProjectileID:    p.ID,
				TargetID:        candidate.id,
				Tick:            a.tick,
				RemainingPierce: p.PiercesLeft,
			})

			target.Alive = false
			a.targets[candidate.id] = target
			a.stats.Hits++
			a.stats.Kills++

			if lastHit {
				a.retire(p, &report)
				break
			}
		}
	}

	for _, p := range ordered {
		if p.State == projectileStateRetired {
			continue
		}
		if a.tick-p.LaunchTick >= a.cfg.MaxLifetimeTicks {
			a.retire(p, &report)
		}
	}

	return report, nil
}

// Tick reports the current logical tick.
func (a *HomingProjectileArbiter) Tick() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// Projectile returns one projectile by identifier.
func (a *HomingProjectileArbiter) Projectile(id string) (HomingProjectile, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	p, ok := a.projectiles[id]
	if !ok {
		return HomingProjectile{}, false
	}
	return p.HomingProjectile, true
}

// Target returns one target by identifier.
func (a *HomingProjectileArbiter) Target(id string) (TargetState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	target, ok := a.targets[id]
	return target, ok
}

// Stats reports the accumulated counters.
func (a *HomingProjectileArbiter) Stats() ProjectileStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Export serialises targets, projectiles, tick and counters.
func (a *HomingProjectileArbiter) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	targetIDs := make([]string, 0, len(a.targets))
	for id := range a.targets {
		targetIDs = append(targetIDs, id)
	}
	sort.Strings(targetIDs)

	targets := make([]TargetState, 0, len(targetIDs))
	for _, id := range targetIDs {
		targets = append(targets, a.targets[id])
	}

	projectiles := make([]*projectileState, 0, len(a.projectiles))
	for _, p := range a.projectiles {
		projectiles = append(projectiles, p)
	}
	sort.Slice(projectiles, func(i, j int) bool {
		if projectiles[i].seq != projectiles[j].seq {
			return projectiles[i].seq < projectiles[j].seq
		}
		return projectiles[i].ID < projectiles[j].ID
	})

	records := make([]snapshotProjectile, 0, len(projectiles))
	for _, p := range projectiles {
		records = append(records, snapshotProjectile{
			ID:          p.ID,
			X:           p.X,
			Y:           p.Y,
			Angle:       p.Angle,
			Speed:       p.Speed,
			TargetID:    p.TargetID,
			PiercesLeft: p.PiercesLeft,
			LaunchTick:  p.LaunchTick,
			State:       p.State,
			Seq:         p.seq,
		})
	}

	data, err := json.Marshal(arbiterSnapshot{
		Version:     projectileSnapshotVersion,
		Config:      a.cfg,
		Tick:        a.tick,
		NextSeq:     a.nextSeq,
		Targets:     targets,
		Projectiles: records,
		Stats:       a.stats,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *HomingProjectileArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot arbiterSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != projectileSnapshotVersion || !validConfig(snapshot.Config) ||
		snapshot.Tick < 0 || snapshot.NextSeq < 0 {
		return ErrBadSnapshot
	}

	restoredTargets := make(map[string]TargetState, len(snapshot.Targets))
	for _, target := range snapshot.Targets {
		if target.ID == "" || !finite(target.X) || !finite(target.Y) {
			return ErrBadSnapshot
		}
		if _, ok := restoredTargets[target.ID]; ok {
			return ErrBadSnapshot
		}
		restoredTargets[target.ID] = target
	}

	restoredProjectiles := make(map[string]*projectileState, len(snapshot.Projectiles))
	seenSeq := make(map[int]struct{}, len(snapshot.Projectiles))
	maxSeq := -1
	active := 0
	retired := 0
	for _, record := range snapshot.Projectiles {
		if record.ID == "" || record.TargetID == "" ||
			!finite(record.X) || !finite(record.Y) || !finite(record.Angle) ||
			!finite(record.Speed) || record.Speed < 0 ||
			record.PiercesLeft < 0 || record.PiercesLeft > snapshot.Config.MaxPierce ||
			record.LaunchTick < 0 || record.LaunchTick > snapshot.Tick ||
			record.Seq < 0 {
			return ErrBadSnapshot
		}
		switch record.State {
		case projectileStateHoming, projectileStateInertial, projectileStateRetired:
		default:
			return ErrBadSnapshot
		}
		if _, ok := restoredProjectiles[record.ID]; ok {
			return ErrBadSnapshot
		}
		if _, ok := seenSeq[record.Seq]; ok {
			return ErrBadSnapshot
		}

		seenSeq[record.Seq] = struct{}{}
		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
		if record.State == projectileStateRetired {
			retired++
		} else {
			active++
		}
		restoredProjectiles[record.ID] = &projectileState{
			HomingProjectile: HomingProjectile{
				ID:          record.ID,
				X:           record.X,
				Y:           record.Y,
				Angle:       record.Angle,
				Speed:       record.Speed,
				TargetID:    record.TargetID,
				PiercesLeft: record.PiercesLeft,
				LaunchTick:  record.LaunchTick,
				State:       record.State,
			},
			seq: record.Seq,
		}
	}

	if snapshot.NextSeq <= maxSeq || active > snapshot.Config.MaxProjectiles {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Launched != len(restoredProjectiles) ||
		snapshot.Stats.Active != active ||
		snapshot.Stats.Retired != retired ||
		snapshot.Stats.Hits < 0 || snapshot.Stats.Kills < 0 || snapshot.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snapshot.Config
	a.targets = restoredTargets
	a.projectiles = restoredProjectiles
	a.tick = snapshot.Tick
	a.nextSeq = snapshot.NextSeq
	a.stats = snapshot.Stats
	return nil
}

func (a *HomingProjectileArbiter) retire(p *projectileState, report *ProjectileTickReport) {
	if p.State == projectileStateRetired {
		return
	}
	p.State = projectileStateRetired
	if a.stats.Active > 0 {
		a.stats.Active--
	}
	a.stats.Retired++
	report.Retired = append(report.Retired, p.ID)
}

func turnToward(angle, deltaX, deltaY, maxTurn float64) float64 {
	desired := math.Atan2(deltaY, deltaX)
	delta := wrapAngle(desired - angle)
	if math.Abs(delta) <= maxTurn {
		return angle + delta
	}
	if delta < 0 {
		return angle - maxTurn
	}
	return angle + maxTurn
}

func wrapAngle(angle float64) float64 {
	const twoPi = 2 * math.Pi
	angle = math.Mod(angle, twoPi)
	if angle > math.Pi {
		angle -= twoPi
	} else if angle < -math.Pi {
		angle += twoPi
	}
	return angle
}

func distancePointToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx := bx - ax
	dy := by - ay
	length := math.Hypot(dx, dy)
	if length == 0 {
		return math.Hypot(px-ax, py-ay)
	}

	ux := dx / length
	uy := dy / length
	projection := (px-ax)*ux + (py-ay)*uy
	if projection <= 0 {
		return math.Hypot(px-ax, py-ay)
	}
	if projection >= length {
		return math.Hypot(px-bx, py-by)
	}
	closestX := ax + projection*ux
	closestY := ay + projection*uy
	return math.Hypot(px-closestX, py-closestY)
}

func validConfig(cfg ProjectileConfig) bool {
	return finite(cfg.Speed) && cfg.Speed >= 0 &&
		finite(cfg.MaxTurnPerTick) && cfg.MaxTurnPerTick >= 0 &&
		finite(cfg.HitRadius) && cfg.HitRadius >= 0 &&
		cfg.MaxPierce >= 0 && cfg.MaxLifetimeTicks >= 0 && cfg.MaxProjectiles >= 0
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
