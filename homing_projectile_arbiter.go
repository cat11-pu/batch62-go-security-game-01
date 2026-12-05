package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg ProjectileConfig
	mu  sync.Mutex
}

// NewHomingProjectileArbiter builds an empty arbiter with the given limits.
func NewHomingProjectileArbiter(cfg ProjectileConfig) *HomingProjectileArbiter {
	return &HomingProjectileArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *HomingProjectileArbiter) Config() ProjectileConfig {
	return a.cfg
}

// RegisterTarget adds one target with an initial position and alive flag.
func (a *HomingProjectileArbiter) RegisterTarget(id string, x, y float64) error {
	return errNotImplemented
}

// SetTargetPosition moves one registered target.
func (a *HomingProjectileArbiter) SetTargetPosition(id string, x, y float64) error {
	return errNotImplemented
}

// SetTargetAlive switches the alive flag of one registered target.
func (a *HomingProjectileArbiter) SetTargetAlive(id string, alive bool) error {
	return errNotImplemented
}

// RemoveTarget removes one registered target.
func (a *HomingProjectileArbiter) RemoveTarget(id string) error {
	return errNotImplemented
}

// Launch adds one projectile, keeping the first launch of each identifier.
func (a *HomingProjectileArbiter) Launch(spec ProjectileSpec) (HomingProjectile, error) {
	return HomingProjectile{}, errNotImplemented
}

// Step advances one logical tick, turns, sweeps and retires projectiles.
func (a *HomingProjectileArbiter) Step() (ProjectileTickReport, error) {
	return ProjectileTickReport{}, errNotImplemented
}

// Tick reports the current logical tick.
func (a *HomingProjectileArbiter) Tick() int {
	return 0
}

// Projectile returns one projectile by identifier.
func (a *HomingProjectileArbiter) Projectile(id string) (HomingProjectile, bool) {
	return HomingProjectile{}, false
}

// Target returns one target by identifier.
func (a *HomingProjectileArbiter) Target(id string) (TargetState, bool) {
	return TargetState{}, false
}

// Stats reports the accumulated counters.
func (a *HomingProjectileArbiter) Stats() ProjectileStats {
	return ProjectileStats{}
}

// Export serialises targets, projectiles, tick and counters.
func (a *HomingProjectileArbiter) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *HomingProjectileArbiter) Restore(data []byte) error {
	return errNotImplemented
}
