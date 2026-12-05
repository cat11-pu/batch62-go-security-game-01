package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while maintaining trust, expanding search paths and
// executing a load plan.
var (
	ErrBadPath               = errors.New("invalid path")
	ErrInterpUntrusted       = errors.New("interpreter not trusted")
	ErrMountUnknown          = errors.New("no mount covers interpreter")
	ErrInterpOnWritableMount = errors.New("interpreter mount is writable")
	ErrSearchLimit           = errors.New("search path limit exceeded")
	ErrPlanUnknown           = errors.New("load plan not found")
	ErrPlanStale             = errors.New("load plan trust generation is stale")
	ErrBadSnapshot           = errors.New("malformed policy snapshot")
)

// ElfPolicyConfig carries the search path bound and the subdirectories that
// origin-marker expansion may reach below the executable directory.
type ElfPolicyConfig struct {
	MaxSearchPaths int
	OriginSubdirs  []string
}

// ExecutableInfo is the parsed description of one executable.
type ExecutableInfo struct {
	Path       string
	Interp     string
	RPATH      []string
	RUNPATH    []string
	Privileged bool
}

// MountInfo is one registered mount property.
type MountInfo struct {
	Path     string
	Writable bool
}

// LoadPlan is one frozen interpreter and search path decision.
type LoadPlan struct {
	PlanID          string
	Executable      string
	Interp          string
	SearchPaths     []string
	Dropped         []string
	Privileged      bool
	TrustGeneration int
}

// ElfStats reports trust, mount and plan counts.
type ElfStats struct {
	Trusted         int
	Mounts          int
	Plans           int
	TrustGeneration int
}

// ElfInterpPolicy owns the interpreter trust list, mount properties and load
// plans.
type ElfInterpPolicy struct {
	cfg ElfPolicyConfig
	mu  sync.Mutex
}

// NewElfInterpPolicy builds an empty policy with the given bounds.
func NewElfInterpPolicy(cfg ElfPolicyConfig) *ElfInterpPolicy {
	return &ElfInterpPolicy{cfg: cfg}
}

// Config returns the bounds the policy was built with.
func (p *ElfInterpPolicy) Config() ElfPolicyConfig {
	return p.cfg
}

// AddTrustedInterp adds one interpreter to the trust list and returns the new
// trust generation.
func (p *ElfInterpPolicy) AddTrustedInterp(path string) (int, error) {
	return 0, errNotImplemented
}

// RemoveTrustedInterp retires one interpreter from the trust list.
func (p *ElfInterpPolicy) RemoveTrustedInterp(path string) (int, error) {
	return 0, errNotImplemented
}

// TrustGeneration returns the current trust generation.
func (p *ElfInterpPolicy) TrustGeneration() int {
	return 0
}

// Mount registers or updates one mount property.
func (p *ElfInterpPolicy) Mount(path string, writable bool) error {
	return errNotImplemented
}

// Plan resolves the interpreter and search paths for one executable.
func (p *ElfInterpPolicy) Plan(info ExecutableInfo, env map[string]string) (LoadPlan, error) {
	return LoadPlan{}, errNotImplemented
}

// Execute runs one previously planned load without re-reading the
// environment.
func (p *ElfInterpPolicy) Execute(planID string) error {
	return errNotImplemented
}

// Stats reports trust, mount and plan counts.
func (p *ElfInterpPolicy) Stats() ElfStats {
	return ElfStats{}
}

// Snapshot exports the trust list, mounts, generation and plans.
func (p *ElfInterpPolicy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the policy state from a snapshot.
func (p *ElfInterpPolicy) Restore(data []byte) error {
	return errNotImplemented
}
