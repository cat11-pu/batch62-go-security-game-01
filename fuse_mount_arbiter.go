package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// FuseMountArbiter owns the mount table, the tombstone table and the
// per-mountpoint generation sequence.
type FuseMountArbiter struct {
	cfg MountConfig
	mu  sync.Mutex
}

// NewFuseMountArbiter builds an empty arbiter with the given configuration.
func NewFuseMountArbiter(cfg MountConfig) *FuseMountArbiter {
	return &FuseMountArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter was built with.
func (a *FuseMountArbiter) Config() MountConfig {
	return a.cfg
}

// Mount validates one request and establishes an active mount.
func (a *FuseMountArbiter) Mount(req MountRequest) (Mount, error) {
	return Mount{}, errNotImplemented
}

// Unmount removes the active mount of one mountpoint and leaves a tombstone.
func (a *FuseMountArbiter) Unmount(mountpoint string) error {
	return errNotImplemented
}

// Lookup returns the active mount of one mountpoint.
func (a *FuseMountArbiter) Lookup(mountpoint string) (Mount, bool) {
	return Mount{}, false
}

// NarrowOptions removes options from an existing mount. It never adds one.
func (a *FuseMountArbiter) NarrowOptions(caller Identity, mountpoint string, options []string) (Mount, error) {
	return Mount{}, errNotImplemented
}

// OpenHandle opens a handle for the active mount of one mountpoint.
func (a *FuseMountArbiter) OpenHandle(mountpoint string) (MountHandle, error) {
	return MountHandle{}, errNotImplemented
}

// ReadHandle resolves one handle against the active mount generation.
func (a *FuseMountArbiter) ReadHandle(handle MountHandle) (Mount, error) {
	return Mount{}, errNotImplemented
}

// RenameMountpoint moves an active mount to a new path while keeping the
// ownership and generation captured at mount time.
func (a *FuseMountArbiter) RenameMountpoint(oldPath, newPath string) error {
	return errNotImplemented
}

// Stats reports active mounts, tombstones and rejected mount requests.
func (a *FuseMountArbiter) Stats() MountStats {
	return MountStats{}
}

// Snapshot exports the mount table, tombstones, generations and counters.
func (a *FuseMountArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FuseMountArbiter) Restore(data []byte) error {
	return errNotImplemented
}
