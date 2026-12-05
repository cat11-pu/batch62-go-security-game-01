package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while validating mount requests, maintaining the active
// mount table and resolving mount handles.
var (
	ErrInvalidRequest = errors.New("invalid mount request")
	ErrNotOwner       = errors.New("caller does not own the mountpoint")
	ErrParentWritable = errors.New("parent chain is writable by others")
	ErrOptionUnknown  = errors.New("unknown mount option")
	ErrOptionDenied   = errors.New("mount option denied")
	ErrOptionExpand   = errors.New("mount options can only be narrowed")
	ErrMountpointBusy = errors.New("mountpoint already mounted")
	ErrMountNotFound  = errors.New("mount not found")
	ErrStaleHandle    = errors.New("mount handle is stale")
	ErrMountBudget    = errors.New("mount budget exhausted")
	ErrBadSnapshot    = errors.New("malformed mount snapshot")
)

const (
	optionAllowOther = "allow_other"
	optionAllowRoot  = "allow_root"

	snapshotFormat  = "gsb/batch62-go-safety-sys-07/fuse-mount-arbiter"
	snapshotVersion = 1
)

// MountConfig carries the global allow-other switch and the bound on active
// mounts. A non-positive MaxMounts means no bound.
type MountConfig struct {
	UserAllowOther bool
	MaxMounts      int
}

// Identity describes the caller that asks for a mount operation.
type Identity struct {
	Name       string
	Privileged bool
}

// PathNode carries the ownership and sharing properties of one directory in
// the parent chain or of the mountpoint itself.
type PathNode struct {
	Path             string
	Owner            string
	WritableByOthers bool
}

// MountRequest is one request to establish a mount.
type MountRequest struct {
	Caller     Identity
	Mountpoint PathNode
	Parents    []PathNode
	Options    []string
}

// Mount is one active mount record.
type Mount struct {
	ID         string
	Mountpoint string
	Owner      string
	Options    []string
	Generation int
}

// MountHandle references a mount by the mountpoint key and the generation
// observed when the handle was opened.
type MountHandle struct {
	Mountpoint string
	Generation int
}

// MountStats reports the active mount, tombstone and rejection counts.
type MountStats struct {
	Mounts     int
	Tombstones int
	Rejected   int
}

// knownOptions is the vocabulary of bare mount options the arbiter accepts.
var knownOptions = map[string]struct{}{
	"ro":                  {},
	"rw":                  {},
	"nosuid":              {},
	"suid":                {},
	"nodev":               {},
	"dev":                 {},
	"noexec":              {},
	"exec":                {},
	"sync":                {},
	"async":               {},
	"atime":               {},
	"noatime":             {},
	"relatime":            {},
	"nodiratime":          {},
	"dirsync":             {},
	"default_permissions": {},
	"auto":                {},
	"noauto":              {},
	"user":                {},
	"users":               {},
	"group":               {},
	"mand":                {},
	"nomand":              {},
	optionAllowOther:      {},
	optionAllowRoot:       {},
}

// valuedOptions lists option keys that take a key=value argument.
var valuedOptions = map[string]struct{}{
	"uid":     {},
	"gid":     {},
	"umask":   {},
	"fmask":   {},
	"dmask":   {},
	"mode":    {},
	"dmode":   {},
	"fmode":   {},
	"fsname":  {},
	"subtype": {},
}

// snapshotEnvelope is the versioned, self-contained wire form of the arbiter
// state: active mounts, per-point tombstones, the generation sequence and
// the rejection counter.
type snapshotEnvelope struct {
	Format      string         `json:"format"`
	Version     int            `json:"version"`
	IDSeq       int            `json:"id_seq"`
	Mounts      []Mount        `json:"mounts"`
	Tombstones  map[string]int `json:"tombstones"`
	Generations map[string]int `json:"generations"`
	Rejected    int            `json:"rejected"`
}

// FuseMountArbiter owns the mount table, the tombstone table and the
// per-mountpoint generation sequence. All state is guarded by one mutex so
// that validation, adjudication and table publication happen atomically.
type FuseMountArbiter struct {
	cfg MountConfig
	mu  sync.Mutex

	mounts      map[string]Mount
	tombstones  map[string]int
	generations map[string]int
	idSeq       int
	rejected    int
}

// NewFuseMountArbiter builds an empty arbiter with the given configuration.
func NewFuseMountArbiter(cfg MountConfig) *FuseMountArbiter {
	return &FuseMountArbiter{
		cfg:         cfg,
		mounts:      make(map[string]Mount),
		tombstones:  make(map[string]int),
		generations: make(map[string]int),
	}
}

// Config returns the configuration the arbiter was built with.
func (a *FuseMountArbiter) Config() MountConfig {
	return a.cfg
}

func (a *FuseMountArbiter) ensureLocked() {
	if a.mounts == nil {
		a.mounts = make(map[string]Mount)
	}
	if a.tombstones == nil {
		a.tombstones = make(map[string]int)
	}
	if a.generations == nil {
		a.generations = make(map[string]int)
	}
}

func cloneMount(mount Mount) Mount {
	if mount.Options != nil {
		options := make([]string, len(mount.Options))
		copy(options, mount.Options)
		mount.Options = options
	}
	return mount
}

func isKnownOption(option string) bool {
	if option == "" {
		return false
	}
	if _, ok := knownOptions[option]; ok {
		return true
	}
	key, value, foundValue := strings.Cut(option, "=")
	if !foundValue || value == "" {
		return false
	}
	_, ok := valuedOptions[key]
	return ok
}

// normalizeOptions rejects unknown options and removes repeats, keeping the
// first occurrence order.
func normalizeOptions(options []string) ([]string, error) {
	seen := make(map[string]struct{}, len(options))
	normalized := make([]string, 0, len(options))
	for _, option := range options {
		if !isKnownOption(option) {
			return nil, ErrOptionUnknown
		}
		if _, duplicate := seen[option]; duplicate {
			continue
		}
		seen[option] = struct{}{}
		normalized = append(normalized, option)
	}
	return normalized, nil
}

func containsOption(options []string, wanted string) bool {
	for _, option := range options {
		if option == wanted {
			return true
		}
	}
	return false
}

// validateMountRequest enforces the non-empty caller and path fields.
func validateMountRequest(req MountRequest) error {
	if req.Caller.Name == "" || req.Mountpoint.Path == "" {
		return ErrInvalidRequest
	}
	for _, parent := range req.Parents {
		if parent.Path == "" {
			return ErrInvalidRequest
		}
	}
	return nil
}

// parentChainSharedByOthers reports whether any directory in the parent chain
// belongs to someone else and is writable by others. The mountpoint owner is
// deliberately not consulted here: owning the mountpoint never exempts the
// chain.
func parentChainSharedByOthers(callerName string, parents []PathNode) bool {
	for _, node := range parents {
		if node.Owner != callerName && node.WritableByOthers {
			return true
		}
	}
	return false
}

// adjudicateOptions applies the global sensitive-option switch, the caller
// permission requirements and the allow_other/allow_root collapse rule.
func adjudicateOptions(cfg MountConfig, caller Identity, options []string) ([]string, error) {
	hasAllowOther := containsOption(options, optionAllowOther)
	hasAllowRoot := containsOption(options, optionAllowRoot)

	if (hasAllowOther || hasAllowRoot) && !cfg.UserAllowOther {
		return nil, ErrOptionDenied
	}
	if hasAllowRoot && !caller.Privileged {
		return nil, ErrOptionDenied
	}
	if hasAllowOther && !hasAllowRoot && !caller.Privileged {
		return nil, ErrOptionDenied
	}
	if hasAllowRoot && hasAllowOther {
		collapsed := make([]string, 0, len(options))
		for _, option := range options {
			if option == optionAllowOther {
				continue
			}
			collapsed = append(collapsed, option)
		}
		return collapsed, nil
	}
	return options, nil
}

// nextGenerationLocked returns the next monotonic generation for a mountpoint
// path, advancing from both the recorded sequence and the latest tombstone.
func (a *FuseMountArbiter) nextGenerationLocked(mountpoint string) int {
	base := a.generations[mountpoint]
	if tombstoneGeneration := a.tombstones[mountpoint]; tombstoneGeneration > base {
		base = tombstoneGeneration
	}
	generation := base + 1
	a.generations[mountpoint] = generation
	return generation
}

func (a *FuseMountArbiter) rejectMountLocked(err error) (Mount, error) {
	a.rejected++
	return Mount{}, err
}

// Mount validates one request and establishes an active mount. Every failed
// adjudication counts as one rejection and leaves no table or tombstone
// state behind.
func (a *FuseMountArbiter) Mount(req MountRequest) (Mount, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if err := validateMountRequest(req); err != nil {
		return a.rejectMountLocked(err)
	}
	options, err := normalizeOptions(req.Options)
	if err != nil {
		return a.rejectMountLocked(err)
	}
	if !req.Caller.Privileged && req.Mountpoint.Owner != req.Caller.Name {
		return a.rejectMountLocked(ErrNotOwner)
	}
	if parentChainSharedByOthers(req.Caller.Name, req.Parents) {
		return a.rejectMountLocked(ErrParentWritable)
	}
	options, err = adjudicateOptions(a.cfg, req.Caller, options)
	if err != nil {
		return a.rejectMountLocked(err)
	}

	mountpoint := req.Mountpoint.Path
	if _, exists := a.mounts[mountpoint]; exists {
		return a.rejectMountLocked(ErrMountpointBusy)
	}
	if a.cfg.MaxMounts > 0 && len(a.mounts) >= a.cfg.MaxMounts {
		return a.rejectMountLocked(ErrMountBudget)
	}

	generation := a.nextGenerationLocked(mountpoint)
	a.idSeq++
	mount := Mount{
		ID:         fmt.Sprintf("mount-%06d", a.idSeq),
		Mountpoint: mountpoint,
		Owner:      req.Mountpoint.Owner,
		Options:    options,
		Generation: generation,
	}
	a.mounts[mountpoint] = mount
	return cloneMount(mount), nil
}

// Unmount removes the active mount of one mountpoint and leaves a tombstone
// carrying the last generation for that path.
func (a *FuseMountArbiter) Unmount(mountpoint string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if mountpoint == "" {
		return ErrInvalidRequest
	}
	mount, ok := a.mounts[mountpoint]
	if !ok {
		return ErrMountNotFound
	}
	delete(a.mounts, mountpoint)
	a.tombstones[mountpoint] = mount.Generation
	if a.generations[mountpoint] < mount.Generation {
		a.generations[mountpoint] = mount.Generation
	}
	return nil
}

// Lookup returns the active mount of one mountpoint.
func (a *FuseMountArbiter) Lookup(mountpoint string) (Mount, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	mount, ok := a.mounts[mountpoint]
	if !ok {
		return Mount{}, false
	}
	return cloneMount(mount), true
}

// NarrowOptions removes options from an existing mount. It never adds one and
// keeps the original relative order of the surviving options.
func (a *FuseMountArbiter) NarrowOptions(caller Identity, mountpoint string, options []string) (Mount, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if caller.Name == "" || mountpoint == "" {
		return Mount{}, ErrInvalidRequest
	}
	current, ok := a.mounts[mountpoint]
	if !ok {
		return Mount{}, ErrMountNotFound
	}
	if !caller.Privileged && current.Owner != caller.Name {
		return Mount{}, ErrNotOwner
	}
	requested, err := normalizeOptions(options)
	if err != nil {
		return Mount{}, err
	}
	wanted := make(map[string]struct{}, len(requested))
	for _, option := range requested {
		wanted[option] = struct{}{}
	}
	for _, option := range requested {
		if !containsOption(current.Options, option) {
			return Mount{}, ErrOptionExpand
		}
	}

	narrowed := make([]string, 0, len(current.Options))
	for _, option := range current.Options {
		if _, keep := wanted[option]; keep {
			narrowed = append(narrowed, option)
		}
	}
	current.Options = narrowed
	a.mounts[mountpoint] = current
	return cloneMount(current), nil
}

// OpenHandle opens a generation-bound handle for the active mount.
func (a *FuseMountArbiter) OpenHandle(mountpoint string) (MountHandle, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if mountpoint == "" {
		return MountHandle{}, ErrInvalidRequest
	}
	mount, ok := a.mounts[mountpoint]
	if !ok {
		return MountHandle{}, ErrMountNotFound
	}
	return MountHandle{Mountpoint: mountpoint, Generation: mount.Generation}, nil
}

// ReadHandle resolves one handle against the active mount generation. The
// handle is never re-resolved by path against a newer mount.
func (a *FuseMountArbiter) ReadHandle(handle MountHandle) (Mount, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if handle.Mountpoint == "" {
		return Mount{}, ErrInvalidRequest
	}
	mount, ok := a.mounts[handle.Mountpoint]
	if !ok || mount.Generation != handle.Generation {
		return Mount{}, ErrStaleHandle
	}
	return cloneMount(mount), nil
}

// RenameMountpoint moves an active mount to a new path while keeping the
// ownership and generation captured at mount time. The old path receives a
// tombstone and its generation-bound handles go stale.
func (a *FuseMountArbiter) RenameMountpoint(oldPath, newPath string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if oldPath == "" || newPath == "" {
		return ErrInvalidRequest
	}
	if oldPath == newPath {
		if _, ok := a.mounts[oldPath]; !ok {
			return ErrMountNotFound
		}
		return nil
	}
	mount, ok := a.mounts[oldPath]
	if !ok {
		return ErrMountNotFound
	}
	if _, occupied := a.mounts[newPath]; occupied {
		return ErrMountpointBusy
	}

	delete(a.mounts, oldPath)
	a.tombstones[oldPath] = mount.Generation
	if a.generations[oldPath] < mount.Generation {
		a.generations[oldPath] = mount.Generation
	}

	mount.Mountpoint = newPath
	a.mounts[newPath] = mount
	if a.generations[newPath] < mount.Generation {
		a.generations[newPath] = mount.Generation
	}
	return nil
}

// Stats reports active mounts, tombstones and rejected mount requests.
func (a *FuseMountArbiter) Stats() MountStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return MountStats{
		Mounts:     len(a.mounts),
		Tombstones: len(a.tombstones),
		Rejected:   a.rejected,
	}
}

// Snapshot exports the mount table, tombstones, generations and counters.
func (a *FuseMountArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	envelope := snapshotEnvelope{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		IDSeq:       a.idSeq,
		Mounts:      make([]Mount, 0, len(a.mounts)),
		Tombstones:  make(map[string]int, len(a.tombstones)),
		Generations: make(map[string]int, len(a.generations)),
		Rejected:    a.rejected,
	}
	for path, generation := range a.tombstones {
		envelope.Tombstones[path] = generation
	}
	for path, generation := range a.generations {
		envelope.Generations[path] = generation
	}
	for _, mount := range a.mounts {
		envelope.Mounts = append(envelope.Mounts, cloneMount(mount))
	}
	sort.Slice(envelope.Mounts, func(i, j int) bool {
		return envelope.Mounts[i].Mountpoint < envelope.Mounts[j].Mountpoint
	})
	return json.Marshal(envelope)
}

// Restore replaces the whole arbiter state from a snapshot. Any empty or
// unrecognizable payload is rejected without touching the current state.
func (a *FuseMountArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.Rejected < 0 || envelope.IDSeq < 0 {
		return ErrBadSnapshot
	}

	mounts := make(map[string]Mount, len(envelope.Mounts))
	for _, mount := range envelope.Mounts {
		if mount.Mountpoint == "" || mount.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := mounts[mount.Mountpoint]; duplicate {
			return ErrBadSnapshot
		}
		mounts[mount.Mountpoint] = cloneMount(mount)
	}
	tombstones := make(map[string]int, len(envelope.Tombstones))
	for path, generation := range envelope.Tombstones {
		if path == "" || generation <= 0 {
			return ErrBadSnapshot
		}
		tombstones[path] = generation
	}
	generations := make(map[string]int, len(envelope.Generations))
	for path, generation := range envelope.Generations {
		if path == "" || generation < 0 {
			return ErrBadSnapshot
		}
		generations[path] = generation
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.mounts = mounts
	a.tombstones = tombstones
	a.generations = generations
	a.idSeq = envelope.IDSeq
	a.rejected = envelope.Rejected
	return nil
}
