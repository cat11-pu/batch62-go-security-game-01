package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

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

const originMarker = "$ORIGIN"

const snapshotFormatVersion = 1

// ElfInterpPolicy owns the interpreter trust list, mount properties and load
// plans.
type ElfInterpPolicy struct {
	cfg        ElfPolicyConfig
	mu         sync.Mutex
	generation int
	planSeq    int64
	trusted    map[string]struct{}
	mounts     map[string]bool
	plans      map[string]LoadPlan
}

// NewElfInterpPolicy builds an empty policy with the given bounds.
func NewElfInterpPolicy(cfg ElfPolicyConfig) *ElfInterpPolicy {
	cfg.OriginSubdirs = append([]string(nil), cfg.OriginSubdirs...)
	return &ElfInterpPolicy{
		cfg:        cfg,
		generation: 1,
		trusted:    make(map[string]struct{}),
		mounts:     make(map[string]bool),
		plans:      make(map[string]LoadPlan),
	}
}

// Config returns the bounds the policy was built with.
func (p *ElfInterpPolicy) Config() ElfPolicyConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	cfg := p.cfg
	cfg.OriginSubdirs = append([]string(nil), p.cfg.OriginSubdirs...)
	return cfg
}

// AddTrustedInterp adds one interpreter to the trust list and returns the new
// trust generation.
func (p *ElfInterpPolicy) AddTrustedInterp(path string) (int, error) {
	cleaned, err := normalizeAbsolute(path)
	if err != nil {
		return 0, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()
	if _, exists := p.trusted[cleaned]; exists {
		return p.generation, nil
	}
	p.trusted[cleaned] = struct{}{}
	p.generation++
	return p.generation, nil
}

// RemoveTrustedInterp retires one interpreter from the trust list.
func (p *ElfInterpPolicy) RemoveTrustedInterp(path string) (int, error) {
	cleaned, err := normalizeAbsolute(path)
	if err != nil {
		return 0, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()
	if _, exists := p.trusted[cleaned]; !exists {
		return 0, fmt.Errorf("%w: %q", ErrInterpUntrusted, cleaned)
	}
	delete(p.trusted, cleaned)
	p.generation++
	return p.generation, nil
}

// TrustGeneration returns the current trust generation.
func (p *ElfInterpPolicy) TrustGeneration() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.generation
}

// Mount registers or updates one mount property.
func (p *ElfInterpPolicy) Mount(path string, writable bool) error {
	cleaned, err := normalizeAbsolute(path)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()
	p.mounts[cleaned] = writable
	return nil
}

// Plan resolves the interpreter and search paths for one executable.
func (p *ElfInterpPolicy) Plan(info ExecutableInfo, env map[string]string) (LoadPlan, error) {
	executable, err := normalizeAbsolute(info.Path)
	if err != nil {
		return LoadPlan{}, err
	}
	interpreter, err := normalizeAbsolute(info.Interp)
	if err != nil {
		return LoadPlan{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()

	if _, trusted := p.trusted[interpreter]; !trusted {
		return LoadPlan{}, fmt.Errorf("%w: %q", ErrInterpUntrusted, interpreter)
	}

	mountPath, mountWritable, covered := longestMountPrefix(p.mounts, interpreter)
	if !covered {
		return LoadPlan{}, fmt.Errorf("%w: interpreter %q", ErrMountUnknown, interpreter)
	}
	if mountWritable {
		return LoadPlan{}, fmt.Errorf("%w: %q is on writable mount %q", ErrInterpOnWritableMount, interpreter, mountPath)
	}

	executableDir := filepath.Dir(executable)
	allowedRoots := originAllowedRoots(p.cfg.OriginSubdirs, executableDir)

	// Order: RUNPATH (runtime path), then RPATH (legacy search path), then
	// the environment variable; environment entries are dropped for
	// privileged executions.
	sources := make([][]string, 0, 3)
	sources = append(sources, info.RUNPATH, info.RPATH)
	if !info.Privileged {
		if libraryPath := env["LD_LIBRARY_PATH"]; libraryPath != "" {
			sources = append(sources, strings.Split(libraryPath, string(os.PathListSeparator)))
		}
	}

	searchPaths := make([]string, 0)
	dropped := make([]string, 0)
	seen := make(map[string]struct{})
	appendSearch := func(candidate string) {
		candidate = filepath.Clean(candidate)
		if _, duplicate := seen[candidate]; duplicate {
			return
		}
		seen[candidate] = struct{}{}
		searchPaths = append(searchPaths, candidate)
	}

	for _, source := range sources {
		for _, entry := range source {
			if entry == "" {
				continue
			}
			if expanded, isOrigin := expandOriginMarker(entry, executableDir); isOrigin {
				if !pathWithinAny(expanded, allowedRoots) {
					dropped = append(dropped, expanded)
					continue
				}
				appendSearch(expanded)
				continue
			}
			if filepath.IsAbs(entry) {
				appendSearch(entry)
			} else {
				appendSearch(filepath.Join(executableDir, entry))
			}
		}
	}

	if len(searchPaths) > p.cfg.MaxSearchPaths {
		return LoadPlan{}, fmt.Errorf("%w: resolved %d paths, bound is %d", ErrSearchLimit, len(searchPaths), p.cfg.MaxSearchPaths)
	}

	p.planSeq++
	planID := fmt.Sprintf("elf-plan-%d", p.planSeq)
	plan := LoadPlan{
		PlanID:          planID,
		Executable:      executable,
		Interp:          interpreter,
		SearchPaths:     searchPaths,
		Dropped:         dropped,
		Privileged:      info.Privileged,
		TrustGeneration: p.generation,
	}
	p.plans[planID] = plan
	return cloneLoadPlan(plan), nil
}

// Execute runs one previously planned load without re-reading the
// environment or mounts.
func (p *ElfInterpPolicy) Execute(planID string) error {
	if planID == "" {
		return fmt.Errorf("%w: empty plan id", ErrPlanUnknown)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()

	plan, found := p.plans[planID]
	if !found {
		return fmt.Errorf("%w: %q", ErrPlanUnknown, planID)
	}
	if plan.TrustGeneration != p.generation {
		return fmt.Errorf("%w: plan %q frozen at generation %d, current generation %d", ErrPlanStale, planID, plan.TrustGeneration, p.generation)
	}
	return nil
}

// Stats reports trust, mount and plan counts.
func (p *ElfInterpPolicy) Stats() ElfStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()
	return ElfStats{
		Trusted:         len(p.trusted),
		Mounts:          len(p.mounts),
		Plans:           len(p.plans),
		TrustGeneration: p.generation,
	}
}

// Snapshot exports the trust list, mounts, generation and plans.
func (p *ElfInterpPolicy) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureInitializedLocked()

	snapshot := policySnapshot{
		Version:    snapshotFormatVersion,
		Generation: p.generation,
		PlanSeq:    p.planSeq,
		Trusted:    make([]string, 0, len(p.trusted)),
		Mounts:     make([]snapshotMount, 0, len(p.mounts)),
		Plans:      make([]LoadPlan, 0, len(p.plans)),
	}
	for trustedPath := range p.trusted {
		snapshot.Trusted = append(snapshot.Trusted, trustedPath)
	}
	sort.Strings(snapshot.Trusted)

	for mountPath, writable := range p.mounts {
		snapshot.Mounts = append(snapshot.Mounts, snapshotMount{Path: mountPath, Writable: writable})
	}
	sort.Slice(snapshot.Mounts, func(i, j int) bool {
		return snapshot.Mounts[i].Path < snapshot.Mounts[j].Path
	})

	planIDs := make([]string, 0, len(p.plans))
	for planID := range p.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)
	for _, planID := range planIDs {
		snapshot.Plans = append(snapshot.Plans, cloneLoadPlan(p.plans[planID]))
	}

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode policy snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the policy state from a snapshot.
func (p *ElfInterpPolicy) Restore(data []byte) error {
	snapshot, err := decodePolicySnapshot(data)
	if err != nil {
		return err
	}

	trusted := make(map[string]struct{}, len(snapshot.Trusted))
	for _, rawPath := range snapshot.Trusted {
		cleaned, pathErr := normalizeAbsolute(rawPath)
		if pathErr != nil {
			return fmt.Errorf("%w: trusted entry: %v", ErrBadSnapshot, pathErr)
		}
		if _, duplicate := trusted[cleaned]; duplicate {
			return fmt.Errorf("%w: duplicate trusted entry %q", ErrBadSnapshot, cleaned)
		}
		trusted[cleaned] = struct{}{}
	}

	mounts := make(map[string]bool, len(snapshot.Mounts))
	for _, mount := range snapshot.Mounts {
		cleaned, pathErr := normalizeAbsolute(mount.Path)
		if pathErr != nil {
			return fmt.Errorf("%w: mount entry: %v", ErrBadSnapshot, pathErr)
		}
		if _, exists := mounts[cleaned]; exists {
			return fmt.Errorf("%w: duplicate mount entry %q", ErrBadSnapshot, cleaned)
		}
		mounts[cleaned] = mount.Writable
	}

	plans := make(map[string]LoadPlan, len(snapshot.Plans))
	for _, plan := range snapshot.Plans {
		if plan.PlanID == "" {
			return fmt.Errorf("%w: plan without id", ErrBadSnapshot)
		}
		if _, duplicate := plans[plan.PlanID]; duplicate {
			return fmt.Errorf("%w: duplicate plan id %q", ErrBadSnapshot, plan.PlanID)
		}
		executable, pathErr := normalizeAbsolute(plan.Executable)
		if pathErr != nil {
			return fmt.Errorf("%w: plan executable: %v", ErrBadSnapshot, pathErr)
		}
		interpreter, pathErr := normalizeAbsolute(plan.Interp)
		if pathErr != nil {
			return fmt.Errorf("%w: plan interpreter: %v", ErrBadSnapshot, pathErr)
		}
		if plan.TrustGeneration < 1 {
			return fmt.Errorf("%w: plan %q has invalid generation", ErrBadSnapshot, plan.PlanID)
		}
		plan.Executable = executable
		plan.Interp = interpreter
		if plan.SearchPaths == nil {
			plan.SearchPaths = []string{}
		}
		if plan.Dropped == nil {
			plan.Dropped = []string{}
		}
		plans[plan.PlanID] = plan
	}

	if snapshot.Generation < 1 {
		return fmt.Errorf("%w: snapshot generation is invalid", ErrBadSnapshot)
	}
	if snapshot.PlanSeq < 0 {
		return fmt.Errorf("%w: snapshot plan sequence is invalid", ErrBadSnapshot)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation = snapshot.Generation
	p.planSeq = snapshot.PlanSeq
	p.trusted = trusted
	p.mounts = mounts
	p.plans = plans
	return nil
}

type snapshotMount struct {
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

type policySnapshot struct {
	Version    int             `json:"version"`
	Generation int             `json:"generation"`
	PlanSeq    int64           `json:"planSeq"`
	Trusted    []string        `json:"trusted"`
	Mounts     []snapshotMount `json:"mounts"`
	Plans      []LoadPlan      `json:"plans"`
}

func decodePolicySnapshot(data []byte) (policySnapshot, error) {
	var snapshot policySnapshot
	if len(data) == 0 {
		return snapshot, fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotFormatVersion {
		return snapshot, fmt.Errorf("%w: unsupported format version %d", ErrBadSnapshot, snapshot.Version)
	}
	return snapshot, nil
}

func (p *ElfInterpPolicy) ensureInitializedLocked() {
	if p.trusted == nil {
		p.trusted = make(map[string]struct{})
	}
	if p.mounts == nil {
		p.mounts = make(map[string]bool)
	}
	if p.plans == nil {
		p.plans = make(map[string]LoadPlan)
	}
	if p.generation == 0 {
		p.generation = 1
	}
}

func normalizeAbsolute(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrBadPath)
	}
	cleaned := filepath.Clean(raw)
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("%w: %q is not an absolute path", ErrBadPath, raw)
	}
	return cleaned, nil
}

func longestMountPrefix(mounts map[string]bool, interpreter string) (string, bool, bool) {
	bestPath := ""
	bestWritable := false
	for mountPath, writable := range mounts {
		if !pathWithin(interpreter, mountPath) {
			continue
		}
		if bestPath == "" || len(mountPath) > len(bestPath) {
			bestPath = mountPath
			bestWritable = writable
		}
	}
	if bestPath == "" {
		return "", false, false
	}
	return bestPath, bestWritable, true
}

func pathWithin(child, parent string) bool {
	if child == parent {
		return true
	}
	if parent == string(filepath.Separator) {
		return true
	}
	return strings.HasPrefix(child, parent+string(filepath.Separator))
}

func pathWithinAny(path string, roots []string) bool {
	for _, root := range roots {
		if pathWithin(path, root) {
			return true
		}
	}
	return false
}

func originAllowedRoots(subdirs []string, executableDir string) []string {
	roots := []string{executableDir}
	for _, subdir := range subdirs {
		cleanedSubdir := filepath.Clean(subdir)
		if cleanedSubdir == "." || cleanedSubdir == string(filepath.Separator) {
			continue
		}
		roots = append(roots, filepath.Join(executableDir, cleanedSubdir))
	}
	return roots
}

func expandOriginMarker(entry, executableDir string) (string, bool) {
	if entry == originMarker {
		return filepath.Clean(executableDir), true
	}
	if strings.HasPrefix(entry, originMarker+string(filepath.Separator)) {
		return filepath.Clean(filepath.Join(executableDir, entry[len(originMarker):])), true
	}
	return "", false
}

func cloneLoadPlan(plan LoadPlan) LoadPlan {
	cloned := plan
	cloned.SearchPaths = append([]string(nil), plan.SearchPaths...)
	cloned.Dropped = append([]string(nil), plan.Dropped...)
	return cloned
}
