package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while granting tenant access and switching sessions between
// tenants.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrAccessExists      = errors.New("tenant access already exists")
	ErrAccessUnknown     = errors.New("tenant access unknown")
	ErrAccessMissing     = errors.New("tenant access missing")
	ErrAssuranceTooLow   = errors.New("assurance too low")
	ErrSessionBudget     = errors.New("session budget exhausted")
	ErrSessionInvalid    = errors.New("session invalid")
	ErrSessionRestricted = errors.New("session restricted")
	ErrBadSnapshot       = errors.New("malformed tenant snapshot")
)

const (
	snapshotFormat  = "tenant-session-switcher-snapshot"
	snapshotVersion = 1
	sessionIDFormat = "tenant-session-%012d"
)

// TenantConfig carries the per-subject active session bound and the switch
// history bound. A non-positive value means unlimited.
type TenantConfig struct {
	MaxSessionsPerSubject int
	MaxSwitchHistory      int
}

// TenantAccess is one subject-to-tenant access relation.
type TenantAccess struct {
	TenantID          string
	SubjectID         string
	RequiredAssurance int
}

// TenantSession is one authenticated session bound to one tenant.
type TenantSession struct {
	SessionID  string
	TenantID   string
	SubjectID  string
	Assurance  int
	IssuedAt   time.Time
	Restricted bool
}

// SwitchResult carries the new session and the retired session identifier.
type SwitchResult struct {
	Session           TenantSession
	PreviousSessionID string
}

// TenantStats reports access relations and session accounting.
type TenantStats struct {
	Accesses       int
	ActiveSessions int
	Restricted     int
	Invalidated    int
	Switches       int
	History        int
}

type accessKey struct {
	tenantID  string
	subjectID string
}

type switchHistoryEntry struct {
	Number          int           `json:"number"`
	SourceSessionID string        `json:"sourceSessionId"`
	NewSession      TenantSession `json:"newSession"`
	TargetTenantID  string        `json:"targetTenantId"`
	SwitchedAt      time.Time     `json:"switchedAt"`
}

type sessionTombstone struct {
	Session   TenantSession `json:"session"`
	Reason    string        `json:"reason"`
	RetiredAt time.Time     `json:"retiredAt"`
}

type snapshotData struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Config      TenantConfig         `json:"config"`
	SessionSeq  uint64               `json:"sessionSeq"`
	SwitchCount int                  `json:"switchCount"`
	Accesses    []TenantAccess       `json:"accesses"`
	Sessions    []TenantSession      `json:"sessions"`
	ActiveOrder []string             `json:"activeOrder"`
	Tombstones  []sessionTombstone   `json:"tombstones"`
	History     []switchHistoryEntry `json:"history"`
}

// TenantSessionSwitcher owns access relations, active sessions, invalidated
// session tombstones and switch history.
type TenantSessionSwitcher struct {
	cfg TenantConfig
	now time.Time
	mu  sync.Mutex

	accesses    map[accessKey]TenantAccess
	active      map[string]TenantSession
	activeOrder []string
	tombstones  map[string]sessionTombstone
	history     []switchHistoryEntry

	sessionSeq  uint64
	switchCount int
}

// NewTenantSessionSwitcher builds an empty switcher with the given config.
func NewTenantSessionSwitcher(cfg TenantConfig) *TenantSessionSwitcher {
	return &TenantSessionSwitcher{
		cfg:        cfg,
		accesses:   make(map[accessKey]TenantAccess),
		active:     make(map[string]TenantSession),
		tombstones: make(map[string]sessionTombstone),
	}
}

// Config returns the bounds the switcher was built with.
func (s *TenantSessionSwitcher) Config() TenantConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the module clock used for session creation timestamps.
func (s *TenantSessionSwitcher) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func (s *TenantSessionSwitcher) currentTimeLocked() time.Time {
	if !s.now.IsZero() {
		return s.now
	}
	return time.Now().UTC()
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func validAssuranceLevel(assurance int) bool {
	return assurance >= 0 && assurance <= 3
}

func validateAccessRequest(tenantID, subjectID string, assurance int) error {
	if !validIdentifier(tenantID) || !validIdentifier(subjectID) || !validAssuranceLevel(assurance) {
		return ErrInvalidRequest
	}
	return nil
}

func makeAccessKey(tenantID, subjectID string) accessKey {
	return accessKey{tenantID: tenantID, subjectID: subjectID}
}

func removeSessionID(order []string, sessionID string) []string {
	for index, candidate := range order {
		if candidate == sessionID {
			return append(order[:index], order[index+1:]...)
		}
	}
	return order
}

// GrantAccess registers one subject-to-tenant access relation.
func (s *TenantSessionSwitcher) GrantAccess(tenantID, subjectID string, requiredAssurance int) error {
	if err := validateAccessRequest(tenantID, subjectID, requiredAssurance); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := makeAccessKey(tenantID, subjectID)
	if _, exists := s.accesses[key]; exists {
		return ErrAccessExists
	}
	s.accesses[key] = TenantAccess{
		TenantID:          tenantID,
		SubjectID:         subjectID,
		RequiredAssurance: requiredAssurance,
	}
	return nil
}

// RevokeAccess retires one access relation.
func (s *TenantSessionSwitcher) RevokeAccess(tenantID, subjectID string) error {
	if !validIdentifier(tenantID) || !validIdentifier(subjectID) {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := makeAccessKey(tenantID, subjectID)
	if _, exists := s.accesses[key]; !exists {
		return ErrAccessUnknown
	}
	delete(s.accesses, key)
	return nil
}

// AccessFor returns one access relation as a value copy.
func (s *TenantSessionSwitcher) AccessFor(tenantID, subjectID string) (TenantAccess, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	access, ok := s.accesses[makeAccessKey(tenantID, subjectID)]
	return access, ok
}

func (s *TenantSessionSwitcher) activeSubjectSessionCountLocked(subjectID string) int {
	count := 0
	for _, session := range s.active {
		if session.SubjectID == subjectID {
			count++
		}
	}
	return count
}

func (s *TenantSessionSwitcher) createSessionLocked(tenantID, subjectID string, assurance int, issuedAt time.Time) TenantSession {
	s.sessionSeq++
	session := TenantSession{
		SessionID:  fmt.Sprintf(sessionIDFormat, s.sessionSeq),
		TenantID:   tenantID,
		SubjectID:  subjectID,
		Assurance:  assurance,
		IssuedAt:   issuedAt,
		Restricted: false,
	}
	s.active[session.SessionID] = session
	s.activeOrder = append(s.activeOrder, session.SessionID)
	return session
}

// OpenSession creates one session in the given tenant.
func (s *TenantSessionSwitcher) OpenSession(tenantID, subjectID string, assurance int) (TenantSession, error) {
	if err := validateAccessRequest(tenantID, subjectID, assurance); err != nil {
		return TenantSession{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	access, ok := s.accesses[makeAccessKey(tenantID, subjectID)]
	if !ok {
		return TenantSession{}, ErrAccessMissing
	}
	if assurance < access.RequiredAssurance {
		return TenantSession{}, ErrAssuranceTooLow
	}
	if s.cfg.MaxSessionsPerSubject > 0 &&
		s.activeSubjectSessionCountLocked(subjectID) >= s.cfg.MaxSessionsPerSubject {
		return TenantSession{}, ErrSessionBudget
	}

	session := s.createSessionLocked(tenantID, subjectID, assurance, s.currentTimeLocked())
	return session, nil
}

// Validate returns one active session. Restricted sessions are returned with
// their restricted marker intact.
func (s *TenantSessionSwitcher) Validate(sessionID string) (TenantSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.active[sessionID]
	if !ok {
		return TenantSession{}, ErrSessionInvalid
	}
	return session, nil
}

func (s *TenantSessionSwitcher) markRestrictedLocked(sessionID string, source TenantSession) {
	source.Restricted = true
	s.active[sessionID] = source
}

// Switch retires the source session and creates a session in the target
// tenant. All checks and commits happen under one lock.
func (s *TenantSessionSwitcher) Switch(sessionID, targetTenantID string) (SwitchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	source, ok := s.active[sessionID]
	if !ok {
		return SwitchResult{}, ErrSessionInvalid
	}
	if source.Restricted {
		return SwitchResult{}, ErrSessionRestricted
	}

	targetAccess, ok := s.accesses[makeAccessKey(targetTenantID, source.SubjectID)]
	if !ok {
		s.markRestrictedLocked(sessionID, source)
		return SwitchResult{}, ErrAccessMissing
	}
	if targetAccess.RequiredAssurance > source.Assurance {
		s.markRestrictedLocked(sessionID, source)
		return SwitchResult{}, ErrAssuranceTooLow
	}

	issuedAt := s.currentTimeLocked()
	newSession := s.createSessionLocked(targetTenantID, source.SubjectID, source.Assurance, issuedAt)

	delete(s.active, source.SessionID)
	s.activeOrder = removeSessionID(s.activeOrder, source.SessionID)
	s.tombstones[source.SessionID] = sessionTombstone{
		Session:   source,
		Reason:    "switch",
		RetiredAt: issuedAt,
	}

	s.switchCount++
	entry := switchHistoryEntry{
		Number:          s.switchCount,
		SourceSessionID: source.SessionID,
		NewSession:      newSession,
		TargetTenantID:  targetTenantID,
		SwitchedAt:      issuedAt,
	}
	s.history = append(s.history, entry)
	if s.cfg.MaxSwitchHistory > 0 && len(s.history) > s.cfg.MaxSwitchHistory {
		keptHistory := make([]switchHistoryEntry, s.cfg.MaxSwitchHistory)
		copy(keptHistory, s.history[len(s.history)-s.cfg.MaxSwitchHistory:])
		s.history = keptHistory
	}

	return SwitchResult{
		Session:           newSession,
		PreviousSessionID: source.SessionID,
	}, nil
}

// RevokeSession retires one active session and keeps its identifier tombstone.
func (s *TenantSessionSwitcher) RevokeSession(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.active[sessionID]
	if !ok {
		return ErrSessionInvalid
	}

	delete(s.active, sessionID)
	s.activeOrder = removeSessionID(s.activeOrder, sessionID)
	s.tombstones[sessionID] = sessionTombstone{
		Session:   session,
		Reason:    "revoke",
		RetiredAt: s.currentTimeLocked(),
	}
	return nil
}

// Sessions returns the active sessions of one subject in creation order.
func (s *TenantSessionSwitcher) Sessions(subjectID string) []TenantSession {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessions := make([]TenantSession, 0)
	for _, sessionID := range s.activeOrder {
		session, ok := s.active[sessionID]
		if !ok || session.SubjectID != subjectID {
			continue
		}
		sessions = append(sessions, session)
	}
	return sessions
}

// Stats reports access, session and switch counters.
func (s *TenantSessionSwitcher) Stats() TenantStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	restricted := 0
	for _, session := range s.active {
		if session.Restricted {
			restricted++
		}
	}

	return TenantStats{
		Accesses:       len(s.accesses),
		ActiveSessions: len(s.active),
		Restricted:     restricted,
		Invalidated:    len(s.tombstones),
		Switches:       s.switchCount,
		History:        len(s.history),
	}
}

// Snapshot exports access relations, sessions, tombstones, history and
// monotonic counters.
func (s *TenantSessionSwitcher) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	accesses := make([]TenantAccess, 0, len(s.accesses))
	for _, access := range s.accesses {
		accesses = append(accesses, access)
	}
	sort.Slice(accesses, func(i, j int) bool {
		if accesses[i].TenantID != accesses[j].TenantID {
			return accesses[i].TenantID < accesses[j].TenantID
		}
		return accesses[i].SubjectID < accesses[j].SubjectID
	})

	sessions := make([]TenantSession, 0, len(s.active))
	for _, sessionID := range s.activeOrder {
		if session, ok := s.active[sessionID]; ok {
			sessions = append(sessions, session)
		}
	}

	tombstones := make([]sessionTombstone, 0, len(s.tombstones))
	for _, tombstone := range s.tombstones {
		tombstones = append(tombstones, tombstone)
	}
	sort.Slice(tombstones, func(i, j int) bool {
		return tombstones[i].Session.SessionID < tombstones[j].Session.SessionID
	})

	snapshot := snapshotData{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      s.cfg,
		SessionSeq:  s.sessionSeq,
		SwitchCount: s.switchCount,
		Accesses:    accesses,
		Sessions:    sessions,
		ActiveOrder: append([]string(nil), s.activeOrder...),
		Tombstones:  tombstones,
		History:     append([]switchHistoryEntry(nil), s.history...),
	}
	return json.Marshal(snapshot)
}

func validateSnapshot(snapshot *snapshotData) bool {
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return false
	}
	if snapshot.SwitchCount < 0 || len(snapshot.History) > snapshot.SwitchCount {
		return false
	}
	if snapshot.Config.MaxSwitchHistory > 0 &&
		len(snapshot.History) > snapshot.Config.MaxSwitchHistory {
		return false
	}

	accessKeys := make(map[accessKey]struct{}, len(snapshot.Accesses))
	for _, access := range snapshot.Accesses {
		if !validIdentifier(access.TenantID) || !validIdentifier(access.SubjectID) ||
			!validAssuranceLevel(access.RequiredAssurance) {
			return false
		}
		key := makeAccessKey(access.TenantID, access.SubjectID)
		if _, exists := accessKeys[key]; exists {
			return false
		}
		accessKeys[key] = struct{}{}
	}

	activeIDs := make(map[string]struct{}, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		if session.SessionID == "" || !validIdentifier(session.TenantID) ||
			!validIdentifier(session.SubjectID) || !validAssuranceLevel(session.Assurance) {
			return false
		}
		if _, exists := activeIDs[session.SessionID]; exists {
			return false
		}
		activeIDs[session.SessionID] = struct{}{}
	}

	if len(snapshot.ActiveOrder) != len(snapshot.Sessions) {
		return false
	}
	orderedIDs := make(map[string]struct{}, len(snapshot.ActiveOrder))
	for _, sessionID := range snapshot.ActiveOrder {
		if sessionID == "" {
			return false
		}
		if _, exists := orderedIDs[sessionID]; exists {
			return false
		}
		if _, exists := activeIDs[sessionID]; !exists {
			return false
		}
		orderedIDs[sessionID] = struct{}{}
	}

	tombstoneIDs := make(map[string]sessionTombstone, len(snapshot.Tombstones))
	for _, tombstone := range snapshot.Tombstones {
		session := tombstone.Session
		if session.SessionID == "" || !validIdentifier(session.TenantID) ||
			!validIdentifier(session.SubjectID) || !validAssuranceLevel(session.Assurance) ||
			tombstone.Reason == "" {
			return false
		}
		if _, exists := tombstoneIDs[session.SessionID]; exists {
			return false
		}
		if _, exists := activeIDs[session.SessionID]; exists {
			return false
		}
		tombstoneIDs[session.SessionID] = tombstone
	}

	if snapshot.SessionSeq != uint64(len(snapshot.Sessions)+len(snapshot.Tombstones)) {
		return false
	}
	if len(snapshot.History) == 0 && snapshot.SwitchCount != 0 {
		return false
	}

	previousNumber := 0
	for _, entry := range snapshot.History {
		if entry.Number <= previousNumber || entry.SourceSessionID == "" ||
			entry.NewSession.SessionID == "" || entry.TargetTenantID == "" {
			return false
		}
		previousNumber = entry.Number

		source, sourceRetired := tombstoneIDs[entry.SourceSessionID]
		if !sourceRetired {
			return false
		}
		if entry.NewSession.TenantID != entry.TargetTenantID ||
			entry.NewSession.SubjectID != source.Session.SubjectID ||
			entry.NewSession.Assurance < source.Session.Assurance {
			return false
		}
	}
	if len(snapshot.History) > 0 && previousNumber != snapshot.SwitchCount {
		return false
	}

	return true
}

// Restore replaces the whole switcher state from a snapshot. Invalid payloads
// are rejected before the current state is touched.
func (s *TenantSessionSwitcher) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validateSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	accesses := make(map[accessKey]TenantAccess, len(snapshot.Accesses))
	for _, access := range snapshot.Accesses {
		accesses[makeAccessKey(access.TenantID, access.SubjectID)] = access
	}

	active := make(map[string]TenantSession, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		active[session.SessionID] = session
	}

	tombstones := make(map[string]sessionTombstone, len(snapshot.Tombstones))
	for _, tombstone := range snapshot.Tombstones {
		tombstones[tombstone.Session.SessionID] = tombstone
	}

	activeOrder := append([]string(nil), snapshot.ActiveOrder...)
	history := append([]switchHistoryEntry(nil), snapshot.History...)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfg = snapshot.Config
	s.accesses = accesses
	s.active = active
	s.activeOrder = activeOrder
	s.tombstones = tombstones
	s.history = history
	s.sessionSeq = snapshot.SessionSeq
	s.switchCount = snapshot.SwitchCount
	return nil
}
