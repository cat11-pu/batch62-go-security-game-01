package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while registering clients, verifying assertions and caching
// one-time identifiers.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrClientExists   = errors.New("client already registered")
	ErrUnknownClient  = errors.New("client not found")
	ErrKeyExists      = errors.New("client key already registered")
	ErrUnknownKey     = errors.New("client key not found")
	ErrRetiredKey     = errors.New("client key retired")
	ErrSignature      = errors.New("assertion signature mismatch")
	ErrAudience       = errors.New("assertion audience mismatch")
	ErrNotYetValid    = errors.New("assertion not yet valid")
	ErrExpired        = errors.New("assertion expired")
	ErrLifetime       = errors.New("assertion lifetime exceeded")
	ErrReplay         = errors.New("assertion replayed")
	ErrCacheFull      = errors.New("assertion cache full")
	ErrBadSnapshot    = errors.New("malformed assertion cache snapshot")
)

const (
	hs256Alg = "HS256"

	snapshotMagic   = "gsb/batch62-go-safety-auth-10/jwt-client-auth-cache"
	snapshotVersion = 1
)

// AssertionConfig carries the token endpoint, cache bound, lifetime bound and
// clock skew.
type AssertionConfig struct {
	TokenEndpoint   string `json:"tokenEndpoint"`
	MaxCacheEntries int    `json:"maxCacheEntries"`
	MaxLifetime     int64  `json:"maxLifetime"`
	ClockSkew       int64  `json:"clockSkew"`
}

// ClientKey is one registered assertion signing key.
type ClientKey struct {
	KID    string `json:"kid"`
	Secret []byte `json:"secret"`
	Alg    string `json:"alg"`
}

// ClientAssertion is one private-key JWT assertion presented by a caller.
type ClientAssertion struct {
	ClientID  string `json:"clientId"`
	KID       string `json:"kid"`
	JTI       string `json:"jti"`
	Audience  string `json:"audience"`
	IssuedAt  int64  `json:"issuedAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Signature []byte `json:"signature"`
}

// AssertionResult is the accepted assertion identity.
type AssertionResult struct {
	ClientID  string `json:"clientId"`
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"expiresAt"`
}

// CacheStats reports cached entry, acceptance, rejection and eviction counters.
type CacheStats struct {
	Cached   int `json:"cached"`
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
	Evicted  int `json:"evicted"`
}

type clientKeyRecord struct {
	KID     string `json:"kid"`
	Secret  []byte `json:"secret"`
	Alg     string `json:"alg"`
	Retired bool   `json:"retired"`
}

// cacheKey isolates one-time identifiers per caller.
type cacheKey struct {
	ClientID string
	JTI      string
}

// cacheEntry keeps the absolute logical expiry of the accepted assertion so
// the identifier is retained only for the assertion's allowed time range.
type cacheEntry struct {
	ExpiresAt int64
}

// snapshotEnvelope is the versioned, self-describing on-disk/export format.
type snapshotEnvelope struct {
	Magic   string           `json:"magic"`
	Version int              `json:"version"`
	Config  AssertionConfig  `json:"config"`
	Now     int64            `json:"now"`
	Stats   CacheStats       `json:"stats"`
	Clients []snapshotClient `json:"clients"`
	Entries []snapshotEntry  `json:"entries"`
}

type snapshotClient struct {
	ClientID string            `json:"clientId"`
	Keys     []clientKeyRecord `json:"keys"`
}

type snapshotEntry struct {
	ClientID  string `json:"clientId"`
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"expiresAt"`
}

// JwtClientAuthCache owns registered clients, their keys and the one-time
// identifier cache. All state is guarded by mu; the duplicate-check and
// cache-write for an accepted assertion happen in one critical section.
type JwtClientAuthCache struct {
	cfg     AssertionConfig
	now     int64
	clients map[string]map[string]*clientKeyRecord
	cache   map[cacheKey]cacheEntry
	stats   CacheStats
	mu      sync.Mutex
}

// NewJwtClientAuthCache builds an empty assertion cache with the given config.
func NewJwtClientAuthCache(cfg AssertionConfig) *JwtClientAuthCache {
	return &JwtClientAuthCache{
		cfg:     cfg,
		clients: make(map[string]map[string]*clientKeyRecord),
		cache:   make(map[cacheKey]cacheEntry),
	}
}

// Config returns the configuration the cache was built with.
func (c *JwtClientAuthCache) Config() AssertionConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow sets the logical time used for assertion validity checks.
func (c *JwtClientAuthCache) SetNow(now int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func validateClientKey(key ClientKey) error {
	if key.KID == "" || len(key.Secret) == 0 || key.Alg != hs256Alg {
		return ErrInvalidRequest
	}
	return nil
}

func validateAssertionShape(a ClientAssertion) error {
	if a.ClientID == "" || a.KID == "" || a.JTI == "" || a.Audience == "" {
		return ErrInvalidRequest
	}
	return nil
}

// signingPayload is the deterministic canonical bytes covered by the HMAC.
// Signature itself is never part of the payload.
func signingPayload(a ClientAssertion) []byte {
	payload := struct {
		ClientID  string `json:"clientId"`
		KID       string `json:"kid"`
		JTI       string `json:"jti"`
		Audience  string `json:"audience"`
		IssuedAt  int64  `json:"issuedAt"`
		ExpiresAt int64  `json:"expiresAt"`
	}{
		ClientID:  a.ClientID,
		KID:       a.KID,
		JTI:       a.JTI,
		Audience:  a.Audience,
		IssuedAt:  a.IssuedAt,
		ExpiresAt: a.ExpiresAt,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		// The payload only contains JSON-safe strings and integers.
		panic(err)
	}
	return encoded
}

func computeSignature(secret []byte, a ClientAssertion) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write(signingPayload(a))
	return mac.Sum(nil)
}

func cloneSecret(secret []byte) []byte {
	return append(make([]byte, 0, len(secret)), secret...)
}

// RegisterClient registers one caller with its initial key set.
func (c *JwtClientAuthCache) RegisterClient(clientID string, keys []ClientKey) error {
	if clientID == "" {
		return ErrInvalidRequest
	}
	if len(keys) == 0 {
		return ErrInvalidRequest
	}

	prepared := make([]ClientKey, len(keys))
	kidSeen := make(map[string]struct{}, len(keys))
	for i, key := range keys {
		if err := validateClientKey(key); err != nil {
			return err
		}
		if _, duplicate := kidSeen[key.KID]; duplicate {
			return ErrKeyExists
		}
		kidSeen[key.KID] = struct{}{}
		prepared[i] = key
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.clients[clientID]; exists {
		return ErrClientExists
	}

	records := make(map[string]*clientKeyRecord, len(prepared))
	for _, key := range prepared {
		records[key.KID] = &clientKeyRecord{
			KID:    key.KID,
			Secret: cloneSecret(key.Secret),
			Alg:    key.Alg,
		}
	}
	c.clients[clientID] = records
	return nil
}

// AddKey adds one key to an already registered caller.
func (c *JwtClientAuthCache) AddKey(clientID string, key ClientKey) error {
	if clientID == "" {
		return ErrInvalidRequest
	}
	if err := validateClientKey(key); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[clientID]
	if !ok {
		return ErrUnknownClient
	}
	if _, exists := client[key.KID]; exists {
		return ErrKeyExists
	}
	client[key.KID] = &clientKeyRecord{
		KID:    key.KID,
		Secret: cloneSecret(key.Secret),
		Alg:    key.Alg,
	}
	return nil
}

// RetireKey marks one caller key as retired. Retiring an already retired key
// is idempotent.
func (c *JwtClientAuthCache) RetireKey(clientID, kid string) error {
	if clientID == "" || kid == "" {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[clientID]
	if !ok {
		return ErrUnknownClient
	}
	key, ok := client[kid]
	if !ok {
		return ErrUnknownKey
	}
	key.Retired = true
	return nil
}

// SignAssertion computes the signature of one assertion with a registered key.
func (c *JwtClientAuthCache) SignAssertion(clientID, kid string, a ClientAssertion) (ClientAssertion, error) {
	if clientID == "" || kid == "" {
		return ClientAssertion{}, ErrInvalidRequest
	}
	if err := validateAssertionShape(a); err != nil {
		return ClientAssertion{}, err
	}

	// Route and sign under the explicit registry identity.
	a.ClientID = clientID
	a.KID = kid

	c.mu.Lock()
	defer c.mu.Unlock()
	client, ok := c.clients[clientID]
	if !ok {
		return ClientAssertion{}, ErrUnknownClient
	}
	key, ok := client[kid]
	if !ok {
		return ClientAssertion{}, ErrUnknownKey
	}
	if key.Retired {
		return ClientAssertion{}, ErrRetiredKey
	}
	if key.Alg != hs256Alg || len(key.Secret) == 0 {
		return ClientAssertion{}, ErrInvalidRequest
	}
	a.Signature = computeSignature(key.Secret, a)
	return a, nil
}

// pruneExpiredLocked deletes identifiers whose assertion time range has ended
// (ExpiresAt <= now) and returns how many entries were removed. Caller holds
// c.mu.
func (c *JwtClientAuthCache) pruneExpiredLocked(now int64) int {
	removed := 0
	for key, entry := range c.cache {
		if entry.ExpiresAt <= now {
			delete(c.cache, key)
			removed++
		}
	}
	return removed
}

// Authenticate validates one assertion and reserves its one-time identifier
// atomically. Every failed authentication increments the rejection counter.
func (c *JwtClientAuthCache) Authenticate(a ClientAssertion) (AssertionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	reject := func(err error) (AssertionResult, error) {
		c.stats.Rejected++
		return AssertionResult{}, err
	}

	// 1. Structural validation first.
	if err := validateAssertionShape(a); err != nil {
		return reject(err)
	}

	// 2. Resolve caller and signing key.
	client, ok := c.clients[a.ClientID]
	if !ok {
		return reject(ErrUnknownClient)
	}
	key, ok := client[a.KID]
	if !ok {
		return reject(ErrUnknownKey)
	}
	if key.Retired {
		return reject(ErrRetiredKey)
	}

	// 3. Verify the signature before any claim-based rejection so an incorrect
	// audience can never mask a bad signature.
	expected := computeSignature(key.Secret, a)
	if !hmac.Equal(expected, a.Signature) {
		return reject(ErrSignature)
	}

	// 4. Audience must match the configured token endpoint exactly.
	if a.Audience != c.cfg.TokenEndpoint {
		return reject(ErrAudience)
	}

	// 5. Time window and hard lifetime budget.
	now := c.now
	if a.IssuedAt > now+c.cfg.ClockSkew {
		return reject(ErrNotYetValid)
	}
	if a.ExpiresAt <= now {
		return reject(ErrExpired)
	}
	lifetime := a.ExpiresAt - a.IssuedAt
	if lifetime <= 0 || lifetime > c.cfg.MaxLifetime {
		return reject(ErrLifetime)
	}

	// 6. Atomic replay check + reservation in this same critical section.
	jtiKey := cacheKey{ClientID: a.ClientID, JTI: a.JTI}
	if _, exists := c.cache[jtiKey]; exists {
		// Do not touch the stored expiry: a rejection must not extend retention.
		return reject(ErrReplay)
	}

	// 7. Hard cache bound: reclaim expired entries first, then fail closed.
	if len(c.cache) >= c.cfg.MaxCacheEntries {
		removed := c.pruneExpiredLocked(now)
		c.stats.Evicted += removed
		if len(c.cache) >= c.cfg.MaxCacheEntries {
			return reject(ErrCacheFull)
		}
	}

	c.cache[jtiKey] = cacheEntry{ExpiresAt: a.ExpiresAt}
	c.stats.Accepted++
	return AssertionResult{
		ClientID:  a.ClientID,
		JTI:       a.JTI,
		ExpiresAt: a.ExpiresAt,
	}, nil
}

// Seen reports whether a one-time identifier is currently cached. It performs
// a pure lookup and never evicts expired entries.
func (c *JwtClientAuthCache) Seen(clientID, jti string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.cache[cacheKey{ClientID: clientID, JTI: jti}]
	return ok
}

// Prune removes expired one-time identifiers and returns the removed count.
// Removed entries are counted as evictions.
func (c *JwtClientAuthCache) Prune() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := c.pruneExpiredLocked(c.now)
	c.stats.Evicted += removed
	return removed
}

// Stats returns the cached, accepted, rejected and evicted counters.
func (c *JwtClientAuthCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{
		Cached:   len(c.cache),
		Accepted: c.stats.Accepted,
		Rejected: c.stats.Rejected,
		Evicted:  c.stats.Evicted,
	}
}

// Reset clears the cache and counters but keeps registered clients/keys, the
// configuration and the logical clock.
func (c *JwtClientAuthCache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = make(map[cacheKey]cacheEntry)
	c.stats = CacheStats{}
}

// Snapshot exports configuration, clients and keys, cached one-time
// identifiers, counters and the logical clock as versioned JSON.
func (c *JwtClientAuthCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	env := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  c.cfg,
		Now:     c.now,
		Stats: CacheStats{
			Cached:   len(c.cache),
			Accepted: c.stats.Accepted,
			Rejected: c.stats.Rejected,
			Evicted:  c.stats.Evicted,
		},
		Clients: make([]snapshotClient, 0, len(c.clients)),
		Entries: make([]snapshotEntry, 0, len(c.cache)),
	}

	for clientID, keys := range c.clients {
		clientSnapshot := snapshotClient{
			ClientID: clientID,
			Keys:     make([]clientKeyRecord, 0, len(keys)),
		}
		for _, record := range keys {
			keySnapshot := *record
			keySnapshot.Secret = cloneSecret(record.Secret)
			clientSnapshot.Keys = append(clientSnapshot.Keys, keySnapshot)
		}
		env.Clients = append(env.Clients, clientSnapshot)
	}

	for key, entry := range c.cache {
		env.Entries = append(env.Entries, snapshotEntry{
			ClientID:  key.ClientID,
			JTI:       key.JTI,
			ExpiresAt: entry.ExpiresAt,
		})
	}

	return json.Marshal(env)
}

// Restore replaces all state from a snapshot. The payload is fully decoded and
// validated before the live state is touched, so any unrecognized or empty
// payload returns ErrBadSnapshot and leaves the cache unchanged.
func (c *JwtClientAuthCache) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ErrBadSnapshot
	}
	if env.Magic != snapshotMagic || env.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	clients := make(map[string]map[string]*clientKeyRecord, len(env.Clients))
	for _, clientSnapshot := range env.Clients {
		if clientSnapshot.ClientID == "" || len(clientSnapshot.Keys) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := clients[clientSnapshot.ClientID]; exists {
			return ErrBadSnapshot
		}
		keys := make(map[string]*clientKeyRecord, len(clientSnapshot.Keys))
		for _, key := range clientSnapshot.Keys {
			if key.KID == "" || len(key.Secret) == 0 || key.Alg != hs256Alg {
				return ErrBadSnapshot
			}
			if _, duplicate := keys[key.KID]; duplicate {
				return ErrBadSnapshot
			}
			keys[key.KID] = &clientKeyRecord{
				KID:     key.KID,
				Secret:  cloneSecret(key.Secret),
				Alg:     key.Alg,
				Retired: key.Retired,
			}
		}
		clients[clientSnapshot.ClientID] = keys
	}

	cache := make(map[cacheKey]cacheEntry, len(env.Entries))
	for _, entry := range env.Entries {
		if entry.ClientID == "" || entry.JTI == "" {
			return ErrBadSnapshot
		}
		key := cacheKey{ClientID: entry.ClientID, JTI: entry.JTI}
		if _, duplicate := cache[key]; duplicate {
			return ErrBadSnapshot
		}
		cache[key] = cacheEntry{ExpiresAt: entry.ExpiresAt}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = env.Config
	c.now = env.Now
	c.clients = clients
	c.cache = cache
	c.stats = CacheStats{
		Accepted: env.Stats.Accepted,
		Rejected: env.Stats.Rejected,
		Evicted:  env.Stats.Evicted,
	}
	return nil
}
