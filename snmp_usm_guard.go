package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while syncing the authoritative engine (SNMPv3 USM).
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEngineUnknown  = errors.New("engine not discovered")
	ErrEngineMismatch = errors.New("engine identifier mismatch")
	ErrEngineStale    = errors.New("engine state stale")
	ErrBootRegression = errors.New("engine boot count regressed")
	ErrOutsideWindow  = errors.New("engine time outside window")
	ErrUserNotFound   = errors.New("user not found")
	ErrUserExists     = errors.New("user already exists")
	ErrUserBudget     = errors.New("user budget exhausted")
	ErrAuthMismatch   = errors.New("localized key mismatch")
	ErrUserLocked     = errors.New("user locked")
	ErrBadSnapshot    = errors.New("malformed USM snapshot")
)

// UsmConfig carries the permitted engine time skew, user budget and
// consecutive failure budget.
type UsmConfig struct {
	TimeWindow      int64
	MaxUsers        int
	MaxAuthFailures int
}

// EngineState is the authoritative engine known to the guard.
type EngineState struct {
	EngineID   string
	Boots      int
	EngineTime int64
	Discovered bool
	Stale      bool
	UpdatedAt  time.Time
}

// UsmUser is one user of the user security model.
type UsmUser struct {
	UserName     string
	LocalizedKey string
	EngineID     string
	AuthFailures int
	Locked       bool
}

// UsmRequest is one authenticated request presented to the guard.
type UsmRequest struct {
	EngineID   string
	UserName   string
	Boots      int
	EngineTime int64
	Key        string
}

// AuthResult reports the outcome of one authenticated request.
type AuthResult struct {
	Authenticated bool
	EngineID      string
	Boots         int
	EngineTime    int64
	UserName      string
}

// UsmStats reports engine, user and request counters.
type UsmStats struct {
	Users        int
	Accepted     int
	Rejected     int
	Discoveries  int
	AuthFailures int
	LockedUsers  int
}

// usmUserRecord is the stored form of one user, including the credential
// needed to re-derive the localized key when the engine identifier changes.
type usmUserRecord struct {
	UserName     string
	Credential   string
	LocalizedKey string
	EngineID     string
	AuthFailures int
	Locked       bool
}

func (r *usmUserRecord) toPublic() UsmUser {
	return UsmUser{
		UserName:     r.UserName,
		LocalizedKey: r.LocalizedKey,
		EngineID:     r.EngineID,
		AuthFailures: r.AuthFailures,
		Locked:       r.Locked,
	}
}

// localizeKey derives the localized key for one credential under one
// authoritative engine identifier. The derivation is deterministic: the
// same credential and engine identifier always yield the same key, and
// different engine identifiers yield different keys.
func localizeKey(credential, engineID string) string {
	mac := hmac.New(sha256.New, []byte(credential))
	mac.Write([]byte(engineID))
	return hex.EncodeToString(mac.Sum(nil))
}

// SnmpUsmGuard owns the authoritative engine state and the users whose
// localized keys depend on that engine identifier.
type SnmpUsmGuard struct {
	cfg UsmConfig
	now time.Time
	mu  sync.Mutex

	engine    EngineState
	hasEngine bool
	users     map[string]*usmUserRecord

	accepted     int
	rejected     int
	discoveries  int
	authFailures int
}

// NewSnmpUsmGuard builds an empty guard with the given configuration.
func NewSnmpUsmGuard(cfg UsmConfig) *SnmpUsmGuard {
	return &SnmpUsmGuard{cfg: cfg, users: make(map[string]*usmUserRecord)}
}

// Config returns the limits the guard was built with.
func (g *SnmpUsmGuard) Config() UsmConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the module clock used for engine update records.
func (g *SnmpUsmGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// Discover records one unauthenticated announcement of the authoritative
// engine.
func (g *SnmpUsmGuard) Discover(engineID string, boots int, engineTime int64) (EngineState, error) {
	if strings.TrimSpace(engineID) == "" || boots < 0 || engineTime < 0 {
		return EngineState{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.engine = EngineState{
		EngineID:   engineID,
		Boots:      boots,
		EngineTime: engineTime,
		Discovered: true,
		Stale:      false,
		UpdatedAt:  g.now,
	}
	g.hasEngine = true
	g.discoveries++
	for _, rec := range g.users {
		if rec.EngineID != engineID {
			rec.EngineID = engineID
			rec.LocalizedKey = localizeKey(rec.Credential, engineID)
		}
	}
	return g.engine, nil
}

// AddUser registers one user and localizes its credential against the current
// engine identifier.
func (g *SnmpUsmGuard) AddUser(userName, credential string) (UsmUser, error) {
	if strings.TrimSpace(userName) == "" || strings.TrimSpace(credential) == "" {
		return UsmUser{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.hasEngine {
		return UsmUser{}, ErrEngineUnknown
	}
	if _, exists := g.users[userName]; exists {
		return UsmUser{}, ErrUserExists
	}
	if g.cfg.MaxUsers > 0 && len(g.users) >= g.cfg.MaxUsers {
		return UsmUser{}, ErrUserBudget
	}
	rec := &usmUserRecord{
		UserName:     userName,
		Credential:   credential,
		LocalizedKey: localizeKey(credential, g.engine.EngineID),
		EngineID:     g.engine.EngineID,
	}
	g.users[userName] = rec
	return rec.toPublic(), nil
}

// RemoveUser removes one user.
func (g *SnmpUsmGuard) RemoveUser(userName string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.users[userName]; !ok {
		return ErrUserNotFound
	}
	delete(g.users, userName)
	return nil
}

// LocalizeKey returns the localized key of one user for the current engine.
func (g *SnmpUsmGuard) LocalizeKey(userName string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec, ok := g.users[userName]
	if !ok {
		return "", ErrUserNotFound
	}
	if !g.hasEngine {
		return "", ErrEngineUnknown
	}
	key := localizeKey(rec.Credential, g.engine.EngineID)
	if rec.LocalizedKey != key {
		rec.LocalizedKey = key
		rec.EngineID = g.engine.EngineID
	}
	return key, nil
}

// Authenticate validates one authenticated request.
func (g *SnmpUsmGuard) Authenticate(req UsmRequest) (AuthResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.hasEngine {
		return AuthResult{}, ErrEngineUnknown
	}
	if g.engine.Stale {
		return AuthResult{}, ErrEngineStale
	}
	if req.EngineID != g.engine.EngineID {
		return AuthResult{}, ErrEngineMismatch
	}
	rec, ok := g.users[req.UserName]
	if !ok {
		return AuthResult{}, ErrUserNotFound
	}
	if req.Boots < g.engine.Boots {
		g.engine.Stale = true
		g.engine.UpdatedAt = g.now
		return AuthResult{}, ErrBootRegression
	}
	if req.Boots > g.engine.Boots {
		g.engine.Boots = req.Boots
		g.engine.EngineTime = req.EngineTime
		g.engine.UpdatedAt = g.now
	}
	if rec.Locked {
		g.rejected++
		return AuthResult{}, ErrUserLocked
	}
	if delta := req.EngineTime - g.engine.EngineTime; delta > g.cfg.TimeWindow || delta < -g.cfg.TimeWindow {
		g.registerFailure(rec)
		return AuthResult{}, ErrOutsideWindow
	}
	if req.Key != localizeKey(rec.Credential, g.engine.EngineID) {
		g.registerFailure(rec)
		if rec.Locked {
			return AuthResult{}, ErrUserLocked
		}
		return AuthResult{}, ErrAuthMismatch
	}
	rec.AuthFailures = 0
	g.accepted++
	return AuthResult{
		Authenticated: true,
		EngineID:      req.EngineID,
		Boots:         g.engine.Boots,
		EngineTime:    req.EngineTime,
		UserName:      req.UserName,
	}, nil
}

// registerFailure counts one failed authentication against the user and the
// guard, locking the user once the consecutive failure budget is exhausted.
// It must be called with g.mu held.
func (g *SnmpUsmGuard) registerFailure(rec *usmUserRecord) {
	rec.AuthFailures++
	g.authFailures++
	g.rejected++
	if g.cfg.MaxAuthFailures > 0 && rec.AuthFailures >= g.cfg.MaxAuthFailures {
		rec.Locked = true
	}
}

// LookupEngine returns the authoritative engine state.
func (g *SnmpUsmGuard) LookupEngine() (EngineState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.hasEngine {
		return EngineState{}, false
	}
	return g.engine, true
}

// LookupUser returns one registered user.
func (g *SnmpUsmGuard) LookupUser(userName string) (UsmUser, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec, ok := g.users[userName]
	if !ok {
		return UsmUser{}, false
	}
	return rec.toPublic(), true
}

// Stats reports engine, user and request counters.
func (g *SnmpUsmGuard) Stats() UsmStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := UsmStats{
		Users:        len(g.users),
		Accepted:     g.accepted,
		Rejected:     g.rejected,
		Discoveries:  g.discoveries,
		AuthFailures: g.authFailures,
	}
	for _, rec := range g.users {
		if rec.Locked {
			stats.LockedUsers++
		}
	}
	return stats
}

const (
	usmSnapshotMagic   = "gsb-usm-snapshot"
	usmSnapshotVersion = 1
)

type usmSnapshotUser struct {
	UserName     string `json:"userName"`
	Credential   string `json:"credential"`
	LocalizedKey string `json:"localizedKey"`
	EngineID     string `json:"engineId"`
	AuthFailures int    `json:"authFailures"`
	Locked       bool   `json:"locked"`
}

type usmSnapshot struct {
	Magic        string            `json:"magic"`
	Version      int               `json:"version"`
	Config       UsmConfig         `json:"config"`
	Now          time.Time         `json:"now"`
	HasEngine    bool              `json:"hasEngine"`
	Engine       EngineState       `json:"engine"`
	Users        []usmSnapshotUser `json:"users"`
	Accepted     int               `json:"accepted"`
	Rejected     int               `json:"rejected"`
	Discoveries  int               `json:"discoveries"`
	AuthFailures int               `json:"authFailures"`
}

// Snapshot exports the engine state, users, localized keys and counters.
func (g *SnmpUsmGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := usmSnapshot{
		Magic:        usmSnapshotMagic,
		Version:      usmSnapshotVersion,
		Config:       g.cfg,
		Now:          g.now,
		HasEngine:    g.hasEngine,
		Engine:       g.engine,
		Accepted:     g.accepted,
		Rejected:     g.rejected,
		Discoveries:  g.discoveries,
		AuthFailures: g.authFailures,
	}
	names := make([]string, 0, len(g.users))
	for name := range g.users {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rec := g.users[name]
		snap.Users = append(snap.Users, usmSnapshotUser{
			UserName:     rec.UserName,
			Credential:   rec.Credential,
			LocalizedKey: rec.LocalizedKey,
			EngineID:     rec.EngineID,
			AuthFailures: rec.AuthFailures,
			Locked:       rec.Locked,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *SnmpUsmGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap usmSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != usmSnapshotMagic || snap.Version != usmSnapshotVersion {
		return ErrBadSnapshot
	}
	if snap.HasEngine {
		eng := snap.Engine
		if strings.TrimSpace(eng.EngineID) == "" || eng.Boots < 0 || eng.EngineTime < 0 {
			return ErrBadSnapshot
		}
	}
	users := make(map[string]*usmUserRecord, len(snap.Users))
	for _, su := range snap.Users {
		if strings.TrimSpace(su.UserName) == "" || su.AuthFailures < 0 {
			return ErrBadSnapshot
		}
		if _, dup := users[su.UserName]; dup {
			return ErrBadSnapshot
		}
		users[su.UserName] = &usmUserRecord{
			UserName:     su.UserName,
			Credential:   su.Credential,
			LocalizedKey: su.LocalizedKey,
			EngineID:     su.EngineID,
			AuthFailures: su.AuthFailures,
			Locked:       su.Locked,
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.now = snap.Now
	g.engine = snap.Engine
	g.hasEngine = snap.HasEngine
	g.users = users
	g.accepted = snap.Accepted
	g.rejected = snap.Rejected
	g.discoveries = snap.Discoveries
	g.authFailures = snap.AuthFailures
	return nil
}
