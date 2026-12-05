package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while applying, clearing and protecting HSTS policies.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrNarrowing        = errors.New("policy narrowing rejected")
	ErrHostNotFound     = errors.New("host policy not found")
	ErrPreloadForbidden = errors.New("preload marking not allowed")
	ErrPreloadProtected = errors.New("preloaded policy protected")
	ErrHostBudget       = errors.New("host budget exhausted")
	ErrBadSnapshot      = errors.New("malformed HSTS snapshot")
)

// HstsConfig carries the host budget and whether preload marking is allowed.
type HstsConfig struct {
	MaxHosts     int
	AllowPreload bool
}

// HstsPolicy is one host policy held by the store.
type HstsPolicy struct {
	Host              string
	MaxAge            int64
	IncludeSubDomains bool
	Preload           bool
	Generation        int
	StoredAt          time.Time
	ExpiresAt         time.Time
}

// HstsStats reports stored hosts and cumulative policy transitions.
type HstsStats struct {
	Hosts             int
	Preloaded         int
	Expired           int
	Cleared           int
	NarrowingRejected int
}

// HstsPolicyStore keeps per-host HSTS policies with monotonic max-age and
// subdomain inclusion, explicit clearing and protected preload markers.
type HstsPolicyStore struct {
	cfg HstsConfig
	now time.Time
	mu  sync.Mutex
}

// NewHstsPolicyStore builds an empty store with the given configuration.
func NewHstsPolicyStore(cfg HstsConfig) *HstsPolicyStore {
	return &HstsPolicyStore{cfg: cfg}
}

// Config returns the limits the store was built with.
func (s *HstsPolicyStore) Config() HstsConfig {
	return s.cfg
}

// SetNow moves the module clock used for policy lifetimes.
func (s *HstsPolicyStore) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// Apply records one HSTS response header for a host. A zero max-age clears the
// host policy.
func (s *HstsPolicyStore) Apply(host string, maxAge int64, includeSubDomains bool) (HstsPolicy, error) {
	return HstsPolicy{}, errNotImplemented
}

// Clear removes the policy of one host.
func (s *HstsPolicyStore) Clear(host string) error {
	return errNotImplemented
}

// MarkPreload marks one existing host policy as preloaded.
func (s *HstsPolicyStore) MarkPreload(host string) error {
	return errNotImplemented
}

// Lookup returns the active policy stored for the exact host.
func (s *HstsPolicyStore) Lookup(host string) (HstsPolicy, bool) {
	return HstsPolicy{}, false
}

// Effective returns the policy that governs a host, falling back to a parent
// policy that includes subdomains.
func (s *HstsPolicyStore) Effective(host string) (HstsPolicy, bool) {
	return HstsPolicy{}, false
}

// Sweep removes expired non-preloaded policies and reports how many were
// removed.
func (s *HstsPolicyStore) Sweep() int {
	return 0
}

// List returns every stored policy ordered by host.
func (s *HstsPolicyStore) List() []HstsPolicy {
	return nil
}

// Stats reports stored hosts and cumulative transitions.
func (s *HstsPolicyStore) Stats() HstsStats {
	return HstsStats{}
}

// Snapshot exports policies, generations, lifetimes and counters.
func (s *HstsPolicyStore) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole store state from a snapshot.
func (s *HstsPolicyStore) Restore(data []byte) error {
	return errNotImplemented
}
