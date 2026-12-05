package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while discovering authoritative engines, localizing user
// credentials and authorizing authenticated requests.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrEngineUnknown   = errors.New("engine unknown")
	ErrEngineClock     = errors.New("engine clock outside window")
	ErrResyncRequired  = errors.New("engine resync required")
	ErrResyncExhausted = errors.New("engine resync already used")
	ErrPeerMismatch    = errors.New("peer address mismatch")
	ErrUserUnknown     = errors.New("user unknown")
	ErrUserRevoked     = errors.New("user revoked")
	ErrUserBudget      = errors.New("user budget exhausted")
	ErrAuthFailed      = errors.New("authentication digest mismatch")
	ErrCredentialClash = errors.New("credential conflicts with localized user")
	ErrReadOnly        = errors.New("write operation requires authentication")
	ErrBadSnapshot     = errors.New("malformed usm snapshot")
)

const (
	snapshotMagic   = "gsb/batch62-go-safety-net-11/snmp-usm-authorizer"
	snapshotVersion = 1

	reasonReplay        = "replay"
	reasonOutsideWindow = "outside-window"
	reasonReadOnly      = "read-only"
)

// UsmConfig carries the replay window width, the allowed engine clock skew and
// the per-engine user bound. Non-positive values select the documented
// defaults.
type UsmConfig struct {
	ReplayWindow      int
	MaxClockSkew      int
	MaxUsersPerEngine int
}

// UsmDiscoveryRequest is one authoritative engine discovery probe.
type UsmDiscoveryRequest struct {
	EngineID   string
	Address    string
	Boots      int
	EngineTime int
}

// UsmEngineSnapshot describes the confirmed state of one authoritative engine.
type UsmEngineSnapshot struct {
	EngineID   string
	Address    string
	Boots      int
	EngineTime int
	Resynced   bool
	Users      int
}

// UsmUserInfo describes one localized user of one engine.
type UsmUserInfo struct {
	EngineID  string
	UserName  string
	Localized string
	Watermark int
	Active    bool
}

// UsmMessage is one inbound security-model message.
type UsmMessage struct {
	EngineID      string
	Address       string
	UserName      string
	Boots         int
	EngineTime    int
	RequestID     int
	Authenticated bool
	Private       bool
	Write         bool
	Digest        string
}

// UsmOutcome reports the decision taken for one inbound message.
type UsmOutcome struct {
	Accepted  bool
	ReadOnly  bool
	Reason    string
	Watermark int
}

// UsmStats reports discovery, localization and authorization totals.
type UsmStats struct {
	Discoveries   int
	Localizations int
	Accepted      int
	Dropped       int
	Rejected      int
	Revocations   int
}

type engineState struct {
	EngineID   string
	Address    string
	Boots      int
	EngineTime int
	Resynced   bool
}

type userState struct {
	EngineID  string
	UserName  string
	Localized string
	Active    bool
	Watermark int
	Seen      map[int]struct{}
}

type snapshotDocument struct {
	Magic   string           `json:"magic"`
	Version int              `json:"version"`
	Config  UsmConfig        `json:"config"`
	Engines []snapshotEngine `json:"engines"`
	Users   []snapshotUser   `json:"users"`
	Stats   UsmStats         `json:"stats"`
}

type snapshotEngine struct {
	EngineID   string `json:"engine_id"`
	Address    string `json:"address"`
	Boots      int    `json:"boots"`
	EngineTime int    `json:"engine_time"`
	Resynced   bool   `json:"resynced"`
}

type snapshotUser struct {
	EngineID  string `json:"engine_id"`
	UserName  string `json:"user_name"`
	Localized string `json:"localized"`
	Active    bool   `json:"active"`
	Watermark int    `json:"watermark"`
	Seen      []int  `json:"seen,omitempty"`
}

// SnmpUsmAuthorizer owns the authoritative engine snapshots, the localized
// user table and the per-user request identifier watermarks.
type SnmpUsmAuthorizer struct {
	cfg     UsmConfig
	mu      sync.Mutex
	engines map[string]*engineState
	users   map[string]*userState
	stats   UsmStats
}

// NewSnmpUsmAuthorizer builds an empty authorizer with the given limits.
func NewSnmpUsmAuthorizer(cfg UsmConfig) *SnmpUsmAuthorizer {
	return &SnmpUsmAuthorizer{
		cfg:     cfg,
		engines: make(map[string]*engineState),
		users:   make(map[string]*userState),
	}
}

// Config returns the limits the authorizer was built with.
func (a *SnmpUsmAuthorizer) Config() UsmConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Discover registers or refreshes one authoritative engine read-only snapshot.
func (a *SnmpUsmAuthorizer) Discover(req UsmDiscoveryRequest) (UsmEngineSnapshot, error) {
	if req.EngineID == "" || req.Address == "" || req.Boots < 0 || req.EngineTime < 0 {
		return UsmEngineSnapshot{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	engine, exists := a.engines[req.EngineID]
	if !exists {
		engine = &engineState{
			EngineID:   req.EngineID,
			Address:    req.Address,
			Boots:      req.Boots,
			EngineTime: req.EngineTime,
		}
		a.engines[req.EngineID] = engine
		a.stats.Discoveries++
		return a.engineSnapshotLocked(engine), nil
	}

	if req.Boots < engine.Boots {
		return UsmEngineSnapshot{}, ErrEngineClock
	}
	if req.Boots == engine.Boots && req.EngineTime < engine.EngineTime {
		return UsmEngineSnapshot{}, ErrEngineClock
	}

	restartClockRollback := req.Boots > engine.Boots && req.EngineTime < engine.EngineTime
	if restartClockRollback && engine.Resynced {
		return UsmEngineSnapshot{}, ErrResyncExhausted
	}

	engine.Address = req.Address
	engine.Boots = req.Boots
	engine.EngineTime = req.EngineTime
	if restartClockRollback {
		engine.Resynced = true
	}
	a.stats.Discoveries++

	return a.engineSnapshotLocked(engine), nil
}

// EngineSnapshot returns the confirmed snapshot of one engine.
func (a *SnmpUsmAuthorizer) EngineSnapshot(engineID string) (UsmEngineSnapshot, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	engine, ok := a.engines[engineID]
	if !ok {
		return UsmEngineSnapshot{}, false
	}
	return a.engineSnapshotLocked(engine), true
}

// LocalizeUser derives the engine-localized credential of one user.
func (a *SnmpUsmAuthorizer) LocalizeUser(engineID, userName, credential string) (UsmUserInfo, error) {
	if engineID == "" || userName == "" || credential == "" {
		return UsmUserInfo{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	_, ok := a.engines[engineID]
	if !ok {
		return UsmUserInfo{}, ErrEngineUnknown
	}

	key := userKey(engineID, userName)
	localized := deriveLocalized(engineID, userName, credential)
	user, exists := a.users[key]
	if exists {
		if user.Localized != localized {
			return UsmUserInfo{}, ErrCredentialClash
		}
		if !user.Active {
			if a.userBudgetExhaustedLocked(engineID) {
				return UsmUserInfo{}, ErrUserBudget
			}
			user.Active = true
			a.stats.Localizations++
		}
		return a.userInfoLocked(user), nil
	}

	if a.userBudgetExhaustedLocked(engineID) {
		return UsmUserInfo{}, ErrUserBudget
	}

	user = &userState{
		EngineID:  engineID,
		UserName:  userName,
		Localized: localized,
		Active:    true,
		Seen:      make(map[int]struct{}),
	}
	a.users[key] = user
	a.stats.Localizations++

	return a.userInfoLocked(user), nil
}

// RevokeUser removes one localized user from the accepting set.
func (a *SnmpUsmAuthorizer) RevokeUser(engineID, userName string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.engines[engineID]; !ok {
		return ErrEngineUnknown
	}

	user, ok := a.users[userKey(engineID, userName)]
	if !ok {
		return ErrUserUnknown
	}
	if !user.Active {
		return ErrUserRevoked
	}

	user.Active = false
	a.stats.Revocations++
	return nil
}

// UserInfo returns the localized record of one user.
func (a *SnmpUsmAuthorizer) UserInfo(engineID, userName string) (UsmUserInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	user, ok := a.users[userKey(engineID, userName)]
	if !ok {
		return UsmUserInfo{}, false
	}
	return a.userInfoLocked(user), true
}

// Authorize decides one inbound message against the engine snapshot, the user
// table and the replay window.
func (a *SnmpUsmAuthorizer) Authorize(msg UsmMessage) (UsmOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !msg.Authenticated && !msg.Private {
		if msg.Write {
			a.stats.Rejected++
			return UsmOutcome{ReadOnly: true}, ErrReadOnly
		}
		a.stats.Accepted++
		return UsmOutcome{Accepted: true, ReadOnly: true, Reason: reasonReadOnly}, nil
	}

	if msg.EngineID == "" || msg.UserName == "" || msg.Boots < 0 || msg.EngineTime < 0 || msg.RequestID < 0 {
		return a.rejectLocked(UsmOutcome{}, ErrInvalidRequest)
	}

	engine, ok := a.engines[msg.EngineID]
	if !ok {
		return a.rejectLocked(UsmOutcome{}, ErrEngineUnknown)
	}
	if msg.Address != engine.Address {
		return a.rejectLocked(UsmOutcome{}, ErrPeerMismatch)
	}
	if msg.Boots != engine.Boots {
		return a.rejectLocked(UsmOutcome{}, ErrEngineClock)
	}
	if absInt(msg.EngineTime-engine.EngineTime) > effectiveClockSkew(a.cfg.MaxClockSkew) {
		return a.rejectLocked(UsmOutcome{}, ErrEngineClock)
	}

	user, ok := a.users[userKey(msg.EngineID, msg.UserName)]
	if !ok {
		return a.rejectLocked(UsmOutcome{}, ErrUserUnknown)
	}
	if !user.Active {
		return a.rejectLocked(UsmOutcome{Watermark: user.Watermark}, ErrUserRevoked)
	}
	if !hmac.Equal([]byte(msg.Digest), []byte(user.Localized)) {
		return a.rejectLocked(UsmOutcome{Watermark: user.Watermark}, ErrAuthFailed)
	}

	return a.decideRequestLocked(user, msg), nil
}

// Stats reports the accumulated counters.
func (a *SnmpUsmAuthorizer) Stats() UsmStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports engines, users, watermarks and counters.
func (a *SnmpUsmAuthorizer) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	document := a.buildSnapshotLocked()
	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode USM snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole authorizer state from a snapshot.
func (a *SnmpUsmAuthorizer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrBadSnapshot
	}
	if document.Magic != snapshotMagic || document.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if document.Stats.Discoveries < 0 || document.Stats.Localizations < 0 ||
		document.Stats.Accepted < 0 || document.Stats.Dropped < 0 ||
		document.Stats.Rejected < 0 || document.Stats.Revocations < 0 {
		return ErrBadSnapshot
	}

	engines := make(map[string]*engineState, len(document.Engines))
	for _, entry := range document.Engines {
		if entry.EngineID == "" || entry.Address == "" || entry.Boots < 0 || entry.EngineTime < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := engines[entry.EngineID]; duplicate {
			return ErrBadSnapshot
		}
		engines[entry.EngineID] = &engineState{
			EngineID:   entry.EngineID,
			Address:    entry.Address,
			Boots:      entry.Boots,
			EngineTime: entry.EngineTime,
			Resynced:   entry.Resynced,
		}
	}

	users := make(map[string]*userState, len(document.Users))
	for _, entry := range document.Users {
		if entry.EngineID == "" || entry.UserName == "" || entry.Localized == "" || entry.Watermark < 0 {
			return ErrBadSnapshot
		}
		if _, exists := engines[entry.EngineID]; !exists {
			return ErrBadSnapshot
		}
		key := userKey(entry.EngineID, entry.UserName)
		if _, duplicate := users[key]; duplicate {
			return ErrBadSnapshot
		}

		seen := make(map[int]struct{}, len(entry.Seen))
		for _, requestID := range entry.Seen {
			if requestID < 0 {
				return ErrBadSnapshot
			}
			seen[requestID] = struct{}{}
		}
		users[key] = &userState{
			EngineID:  entry.EngineID,
			UserName:  entry.UserName,
			Localized: entry.Localized,
			Active:    entry.Active,
			Watermark: entry.Watermark,
			Seen:      seen,
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = document.Config
	a.engines = engines
	a.users = users
	a.stats = document.Stats
	return nil
}

func (a *SnmpUsmAuthorizer) rejectLocked(outcome UsmOutcome, err error) (UsmOutcome, error) {
	a.stats.Rejected++
	return outcome, err
}

func (a *SnmpUsmAuthorizer) decideRequestLocked(user *userState, msg UsmMessage) UsmOutcome {
	width := effectiveReplayWindow(a.cfg.ReplayWindow)
	watermark := user.Watermark
	requestID := msg.RequestID

	if requestID > watermark {
		user.Watermark = requestID
		if user.Seen == nil {
			user.Seen = make(map[int]struct{})
		}
		user.Seen[requestID] = struct{}{}
		a.pruneSeenLocked(user, width)
		a.stats.Accepted++
		return UsmOutcome{Accepted: true, Watermark: requestID}
	}

	if requestID == watermark {
		if _, seen := user.Seen[requestID]; seen {
			a.stats.Dropped++
			return UsmOutcome{Watermark: watermark, Reason: reasonReplay}
		}
	}

	lowerCutoff := watermark - width + 1
	if requestID < watermark && requestID <= lowerCutoff {
		a.stats.Dropped++
		return UsmOutcome{Watermark: watermark, Reason: reasonOutsideWindow}
	}

	if _, seen := user.Seen[requestID]; seen {
		a.stats.Dropped++
		return UsmOutcome{Watermark: watermark, Reason: reasonReplay}
	}

	if user.Seen == nil {
		user.Seen = make(map[int]struct{})
	}
	user.Seen[requestID] = struct{}{}
	a.stats.Accepted++
	return UsmOutcome{Accepted: true, Watermark: watermark}
}

func (a *SnmpUsmAuthorizer) pruneSeenLocked(user *userState, width int) {
	cutoff := user.Watermark - width + 1
	for requestID := range user.Seen {
		if requestID != user.Watermark && requestID <= cutoff {
			delete(user.Seen, requestID)
		}
	}
}

func (a *SnmpUsmAuthorizer) buildSnapshotLocked() snapshotDocument {
	engineIDs := make([]string, 0, len(a.engines))
	for engineID := range a.engines {
		engineIDs = append(engineIDs, engineID)
	}
	sort.Strings(engineIDs)

	engines := make([]snapshotEngine, 0, len(engineIDs))
	for _, engineID := range engineIDs {
		engine := a.engines[engineID]
		engines = append(engines, snapshotEngine{
			EngineID:   engine.EngineID,
			Address:    engine.Address,
			Boots:      engine.Boots,
			EngineTime: engine.EngineTime,
			Resynced:   engine.Resynced,
		})
	}

	type userIdentity struct {
		engineID string
		userName string
	}
	identities := make([]userIdentity, 0, len(a.users))
	for _, user := range a.users {
		identities = append(identities, userIdentity{engineID: user.EngineID, userName: user.UserName})
	}
	sort.Slice(identities, func(i, j int) bool {
		if identities[i].engineID != identities[j].engineID {
			return identities[i].engineID < identities[j].engineID
		}
		return identities[i].userName < identities[j].userName
	})

	users := make([]snapshotUser, 0, len(identities))
	for _, identity := range identities {
		user := a.users[userKey(identity.engineID, identity.userName)]
		seen := make([]int, 0, len(user.Seen))
		for requestID := range user.Seen {
			seen = append(seen, requestID)
		}
		sort.Ints(seen)
		users = append(users, snapshotUser{
			EngineID:  user.EngineID,
			UserName:  user.UserName,
			Localized: user.Localized,
			Active:    user.Active,
			Watermark: user.Watermark,
			Seen:      seen,
		})
	}

	return snapshotDocument{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  a.cfg,
		Engines: engines,
		Users:   users,
		Stats:   a.stats,
	}
}

func (a *SnmpUsmAuthorizer) engineSnapshotLocked(engine *engineState) UsmEngineSnapshot {
	return UsmEngineSnapshot{
		EngineID:   engine.EngineID,
		Address:    engine.Address,
		Boots:      engine.Boots,
		EngineTime: engine.EngineTime,
		Resynced:   engine.Resynced,
		Users:      a.activeUserCountLocked(engine.EngineID),
	}
}

func (a *SnmpUsmAuthorizer) userInfoLocked(user *userState) UsmUserInfo {
	return UsmUserInfo{
		EngineID:  user.EngineID,
		UserName:  user.UserName,
		Localized: user.Localized,
		Watermark: user.Watermark,
		Active:    user.Active,
	}
}

func (a *SnmpUsmAuthorizer) activeUserCountLocked(engineID string) int {
	count := 0
	for _, user := range a.users {
		if user.EngineID == engineID && user.Active {
			count++
		}
	}
	return count
}

func (a *SnmpUsmAuthorizer) userBudgetExhaustedLocked(engineID string) bool {
	limit := a.cfg.MaxUsersPerEngine
	return limit > 0 && a.activeUserCountLocked(engineID) >= limit
}

func userKey(engineID, userName string) string {
	return engineID + "\x00" + userName
}

func effectiveReplayWindow(configured int) int {
	if configured < 1 {
		return 1
	}
	return configured
}

func effectiveClockSkew(configured int) int {
	if configured < 0 {
		return 0
	}
	return configured
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func deriveLocalized(engineID, userName, credential string) string {
	mac := hmac.New(sha256.New, []byte(snapshotMagic+"/localized-credential-v1"))
	fmt.Fprintf(mac, "%d:%s\n%d:%s\n%d:%s", len(engineID), engineID, len(userName), userName, len(credential), credential)
	return hex.EncodeToString(mac.Sum(nil))
}
