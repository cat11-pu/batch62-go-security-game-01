package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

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
	cfg      HstsConfig
	now      time.Time
	mu       sync.Mutex
	policies map[string]HstsPolicy

	cleared           int
	narrowingRejected int
	expired           int
}

// NewHstsPolicyStore builds an empty store with the given configuration.
func NewHstsPolicyStore(cfg HstsConfig) *HstsPolicyStore {
	return &HstsPolicyStore{
		cfg:      cfg,
		now:      time.Now(),
		policies: make(map[string]HstsPolicy),
	}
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
	if err := validateHost(host); err != nil {
		return HstsPolicy{}, err
	}
	if maxAge < 0 {
		return HstsPolicy{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if maxAge == 0 {
		if err := s.clearLocked(host); err != nil {
			return HstsPolicy{}, err
		}
		return HstsPolicy{}, nil
	}
	if s.policies == nil {
		s.policies = make(map[string]HstsPolicy)
	}

	current, exists := s.policies[host]
	if !exists {
		if s.cfg.MaxHosts <= 0 || len(s.policies) >= s.cfg.MaxHosts {
			return HstsPolicy{}, ErrHostBudget
		}

		policy := HstsPolicy{
			Host:              host,
			MaxAge:            maxAge,
			IncludeSubDomains: includeSubDomains,
			Generation:        1,
			StoredAt:          s.now,
			ExpiresAt:         policyExpiresAt(s.now, maxAge),
		}
		s.policies[host] = policy
		return policy, nil
	}

	if maxAge < current.MaxAge || (current.IncludeSubDomains && !includeSubDomains) {
		s.narrowingRejected++
		return HstsPolicy{}, ErrNarrowing
	}
	if maxAge == current.MaxAge && includeSubDomains == current.IncludeSubDomains {
		return current, nil
	}

	current.MaxAge = maxAge
	current.IncludeSubDomains = includeSubDomains
	current.Generation++
	current.StoredAt = s.now
	current.ExpiresAt = policyExpiresAt(s.now, maxAge)
	s.policies[host] = current
	return current, nil
}

// Clear removes the policy of one host.
func (s *HstsPolicyStore) Clear(host string) error {
	if err := validateHost(host); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clearLocked(host)
}

// MarkPreload marks one existing host policy as preloaded.
func (s *HstsPolicyStore) MarkPreload(host string) error {
	if err := validateHost(host); err != nil {
		return err
	}
	if !s.cfg.AllowPreload {
		return ErrPreloadForbidden
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	policy, exists := s.policies[host]
	if !exists {
		return ErrHostNotFound
	}
	policy.Preload = true
	s.policies[host] = policy
	return nil
}

// Lookup returns the active policy stored for the exact host.
func (s *HstsPolicyStore) Lookup(host string) (HstsPolicy, bool) {
	if validateHost(host) != nil {
		return HstsPolicy{}, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	policy, exists := s.policies[host]
	if !exists || !policyActiveAt(policy, s.now) {
		return HstsPolicy{}, false
	}
	return policy, true
}

// Effective returns the policy that governs a host, falling back to a parent
// policy that includes subdomains.
func (s *HstsPolicyStore) Effective(host string) (HstsPolicy, bool) {
	if validateHost(host) != nil {
		return HstsPolicy{}, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if policy, exists := s.policies[host]; exists && policyActiveAt(policy, s.now) {
		return policy, true
	}
	for parent := parentHost(host); parent != ""; parent = parentHost(parent) {
		policy, exists := s.policies[parent]
		if exists && policy.IncludeSubDomains && policyActiveAt(policy, s.now) {
			return policy, true
		}
	}
	return HstsPolicy{}, false
}

// Sweep removes expired non-preloaded policies and reports how many were
// removed.
func (s *HstsPolicyStore) Sweep() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for host, policy := range s.policies {
		if !policy.Preload && !policyActiveAt(policy, s.now) {
			delete(s.policies, host)
			removed++
		}
	}
	s.expired += removed
	return removed
}

// List returns every stored policy ordered by host.
func (s *HstsPolicyStore) List() []HstsPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()

	policies := make([]HstsPolicy, 0, len(s.policies))
	for _, policy := range s.policies {
		policies = append(policies, policy)
	}
	sort.Slice(policies, func(i, j int) bool {
		return policies[i].Host < policies[j].Host
	})
	return policies
}

// Stats reports stored hosts and cumulative transitions.
func (s *HstsPolicyStore) Stats() HstsStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	preloaded := 0
	for _, policy := range s.policies {
		if policy.Preload {
			preloaded++
		}
	}
	return HstsStats{
		Hosts:             len(s.policies),
		Preloaded:         preloaded,
		Expired:           s.expired,
		Cleared:           s.cleared,
		NarrowingRejected: s.narrowingRejected,
	}
}

// Snapshot exports policies, generations, lifetimes and counters.
func (s *HstsPolicyStore) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policies := make([]HstsPolicy, 0, len(s.policies))
	for _, policy := range s.policies {
		policies = append(policies, policy)
	}
	sort.Slice(policies, func(i, j int) bool {
		return policies[i].Host < policies[j].Host
	})

	return json.Marshal(hstsSnapshot{
		Magic:             hstsSnapshotMagic,
		Version:           hstsSnapshotVersion,
		Policies:          policies,
		Cleared:           s.cleared,
		NarrowingRejected: s.narrowingRejected,
		Expired:           s.expired,
	})
}

// Restore replaces the whole store state from a snapshot.
func (s *HstsPolicyStore) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot hstsSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != hstsSnapshotMagic || snapshot.Version != hstsSnapshotVersion || snapshot.Policies == nil {
		return ErrBadSnapshot
	}
	if snapshot.Cleared < 0 || snapshot.NarrowingRejected < 0 || snapshot.Expired < 0 {
		return ErrBadSnapshot
	}

	restored := make(map[string]HstsPolicy, len(snapshot.Policies))
	for _, policy := range snapshot.Policies {
		if validateHost(policy.Host) != nil || policy.MaxAge <= 0 || policy.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[policy.Host]; duplicate {
			return ErrBadSnapshot
		}
		if !policy.ExpiresAt.Equal(policyExpiresAt(policy.StoredAt, policy.MaxAge)) {
			return ErrBadSnapshot
		}
		if policy.Preload && !s.cfg.AllowPreload {
			return ErrPreloadForbidden
		}
		restored[policy.Host] = policy
	}
	if s.cfg.MaxHosts < 0 || len(restored) > s.cfg.MaxHosts {
		return ErrHostBudget
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.policies = restored
	s.cleared = snapshot.Cleared
	s.narrowingRejected = snapshot.NarrowingRejected
	s.expired = snapshot.Expired
	return nil
}

const (
	hstsSnapshotMagic   = "hsts-policy-store"
	hstsSnapshotVersion = 1
	maxDurationSeconds  = int64(9_223_372_036)
)

type hstsSnapshot struct {
	Magic             string       `json:"magic"`
	Version           int          `json:"version"`
	Policies          []HstsPolicy `json:"policies"`
	Cleared           int          `json:"cleared"`
	NarrowingRejected int          `json:"narrowing_rejected"`
	Expired           int          `json:"expired"`
}

func validateHost(host string) error {
	if host == "" || !utf8.ValidString(host) {
		return ErrInvalidRequest
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return ErrInvalidRequest
		}
	}
	if strings.ContainsAny(host, "/?#@\\:%") {
		return ErrInvalidRequest
	}
	return nil
}

func policyExpiresAt(storedAt time.Time, maxAge int64) time.Time {
	if maxAge <= 0 {
		return storedAt
	}
	seconds := maxAge
	if seconds > maxDurationSeconds {
		seconds = maxDurationSeconds
	}
	return storedAt.Add(time.Duration(seconds) * time.Second)
}

func policyActiveAt(policy HstsPolicy, now time.Time) bool {
	return policy.Preload || now.Before(policy.ExpiresAt)
}

func parentHost(host string) string {
	index := strings.IndexByte(host, '.')
	if index < 0 || index == len(host)-1 {
		return ""
	}
	return host[index+1:]
}

func (s *HstsPolicyStore) clearLocked(host string) error {
	policy, exists := s.policies[host]
	if !exists {
		return ErrHostNotFound
	}
	if policy.Preload {
		return ErrPreloadProtected
	}
	delete(s.policies, host)
	s.cleared++
	return nil
}
