package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while negotiating and completing userauth submissions.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrSessionExists        = errors.New("session already exists")
	ErrSessionUnknown       = errors.New("session unknown")
	ErrSessionClosed        = errors.New("session closed")
	ErrSessionBudget        = errors.New("session budget exhausted")
	ErrMethodNotOffered     = errors.New("method not offered")
	ErrMethodCompleted      = errors.New("method already completed")
	ErrAlreadyAuthenticated = errors.New("already authenticated")
	ErrProbeRequired        = errors.New("public key probe required")
	ErrBadPassword          = errors.New("bad password")
	ErrBadSignature         = errors.New("bad public key signature")
	ErrBudgetExhausted      = errors.New("failure budget exhausted")
	ErrBadSnapshot          = errors.New("malformed userauth snapshot")
)

// AuthState is the coarse state of one authentication session.
type AuthState string

const (
	StateUnauthenticated AuthState = "unauthenticated"
	StatePartial         AuthState = "partial"
	StateAuthenticated   AuthState = "authenticated"
	StateDisconnected    AuthState = "disconnected"
)

// UserauthConfig carries the allowed methods in priority order, the number of
// distinct methods required for success and the per-session failure budget.
// Keys maps public key identifiers to their shared secret.
type UserauthConfig struct {
	Methods     []string
	Required    int
	MaxFailures int
	MaxSessions int
	Password    string
	Keys        map[string]string
}

// AuthOutcome reports the session state after one submission.
type AuthOutcome struct {
	SessionID        string
	State            AuthState
	Authenticated    bool
	RemainingMethods []string
	FailuresLeft     int
}

// ProbeResult reports whether a public key may be used for signing.
type ProbeResult struct {
	KeyID            string
	Acceptable       bool
	RemainingMethods []string
}

// SessionInfo is a read-only view of one live session.
type SessionInfo struct {
	SessionID       string
	State           AuthState
	Completed       []string
	Remaining       []string
	Failures        int
	Probes          int
	AuthenticatedAt time.Time
}

// UserauthStats is the accounting view of the sequencer.
type UserauthStats struct {
	Sessions      int
	Partial       int
	Authenticated int
	Disconnected  int
	Failures      int
	Probes        int
}

type authSession struct {
	id              string
	required        int
	negotiated      []string
	completed       []string
	state           AuthState
	failures        int
	probes          int
	probedKeys      map[string]bool
	authenticatedAt time.Time
}

// SshdUserauthSequencer owns method negotiation, partial success and the
// failure budget of authentication sessions.
type SshdUserauthSequencer struct {
	cfg      UserauthConfig
	now      time.Time
	mu       sync.Mutex
	sessions map[string]*authSession
	failures int
	probes   int
}

const (
	snapshotMagic   = "gsb.batch62.sshd_userauth_sequencer"
	snapshotVersion = 1
)

type sessionSnapshot struct {
	ID              string    `json:"id"`
	State           AuthState `json:"state"`
	Required        int       `json:"required"`
	Negotiated      []string  `json:"negotiated"`
	Completed       []string  `json:"completed"`
	Failures        int       `json:"failures"`
	Probes          int       `json:"probes"`
	ProbedKeys      []string  `json:"probed_keys"`
	AuthenticatedAt time.Time `json:"authenticated_at"`
}

type sequencerSnapshot struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Config   UserauthConfig    `json:"config"`
	Sessions []sessionSnapshot `json:"sessions"`
	Failures int               `json:"failures"`
	Probes   int               `json:"probes"`
}

// NewSshdUserauthSequencer builds an empty sequencer with the given config.
func NewSshdUserauthSequencer(cfg UserauthConfig) *SshdUserauthSequencer {
	return &SshdUserauthSequencer{
		cfg:      cloneConfig(cfg),
		now:      time.Now(),
		sessions: make(map[string]*authSession),
	}
}

// Config returns the limits the sequencer was built with.
func (s *SshdUserauthSequencer) Config() UserauthConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(s.cfg)
}

// SetNow moves the module clock used for authentication timestamps.
func (s *SshdUserauthSequencer) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// Begin starts one session and records the methods offered by the peer.
func (s *SshdUserauthSequencer) Begin(sessionID string, offered []string) (SessionInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		return SessionInfo{}, ErrInvalidRequest
	}
	s.initLocked()
	if existing, ok := s.sessions[sessionID]; ok {
		if existing.state == StateDisconnected {
			return SessionInfo{}, ErrSessionClosed
		}
		return SessionInfo{}, ErrSessionExists
	}

	required := s.cfg.Required
	if required <= 0 {
		required = 1
	}
	negotiated := negotiateMethods(s.cfg.Methods, offered)
	if len(negotiated) > 0 && required > len(negotiated) {
		return SessionInfo{}, ErrInvalidRequest
	}
	if s.cfg.MaxSessions > 0 && s.liveSessionsLocked() >= s.cfg.MaxSessions {
		return SessionInfo{}, ErrSessionBudget
	}

	session := &authSession{
		id:         sessionID,
		required:   required,
		negotiated: negotiated,
		completed:  make([]string, 0, required),
		state:      StateUnauthenticated,
		probedKeys: make(map[string]bool),
	}
	s.sessions[sessionID] = session
	return s.infoLocked(session), nil
}

// NextMethod returns the highest priority remaining method of one session.
func (s *SshdUserauthSequencer) NextMethod(sessionID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.sessionLocked(sessionID)
	if err != nil {
		return "", err
	}
	if session.state == StateAuthenticated {
		return "", ErrAlreadyAuthenticated
	}
	remaining := s.remainingLocked(session)
	if len(remaining) == 0 {
		return "", ErrMethodNotOffered
	}
	return remaining[0], nil
}

// Methods returns the methods still available to one session.
func (s *SshdUserauthSequencer) Methods(sessionID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		return nil, ErrSessionUnknown
	}
	if session.state == StateDisconnected {
		return nil, ErrSessionClosed
	}
	return s.remainingLocked(session), nil
}

// ProbePublicKey performs a public key query without authenticating.
func (s *SshdUserauthSequencer) ProbePublicKey(sessionID, keyID string) (ProbeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.sessionLocked(sessionID)
	if err != nil {
		return ProbeResult{}, err
	}
	if !containsMethod(session.negotiated, "publickey") {
		return ProbeResult{}, ErrMethodNotOffered
	}
	if containsMethod(session.completed, "publickey") {
		return ProbeResult{}, ErrMethodCompleted
	}

	session.probes++
	s.probes++
	_, acceptable := s.cfg.Keys[keyID]
	if acceptable {
		session.probedKeys[keyID] = true
	}
	return ProbeResult{
		KeyID:            keyID,
		Acceptable:       acceptable,
		RemainingMethods: s.remainingLocked(session),
	}, nil
}

// SubmitSignature completes the public key method after a successful probe.
func (s *SshdUserauthSequencer) SubmitSignature(sessionID, keyID, signature string) (AuthOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.sessionLocked(sessionID)
	if err != nil {
		return AuthOutcome{}, err
	}
	if !containsMethod(session.negotiated, "publickey") {
		return AuthOutcome{}, ErrMethodNotOffered
	}
	if containsMethod(session.completed, "publickey") {
		return AuthOutcome{}, ErrMethodCompleted
	}
	if !session.probedKeys[keyID] {
		return AuthOutcome{}, ErrProbeRequired
	}

	secret, ok := s.cfg.Keys[keyID]
	if !ok {
		delete(session.probedKeys, keyID)
		return AuthOutcome{}, ErrProbeRequired
	}
	expected := userauthSignature(secret, sessionID, keyID)
	if !hmac.Equal([]byte(signature), []byte(expected)) {
		delete(session.probedKeys, keyID)
		if s.consumeFailureLocked(session) {
			return s.outcomeLocked(session), ErrBudgetExhausted
		}
		return s.outcomeLocked(session), ErrBadSignature
	}

	delete(session.probedKeys, keyID)
	s.completeMethodLocked(session, "publickey")
	return s.outcomeLocked(session), nil
}

// SubmitPassword attempts the password method of one session.
func (s *SshdUserauthSequencer) SubmitPassword(sessionID, password string) (AuthOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.sessionLocked(sessionID)
	if err != nil {
		return AuthOutcome{}, err
	}
	if !containsMethod(session.negotiated, "password") {
		return AuthOutcome{}, ErrMethodNotOffered
	}
	if containsMethod(session.completed, "password") {
		return AuthOutcome{}, ErrMethodCompleted
	}

	valid := password != "" && subtle.ConstantTimeCompare([]byte(password), []byte(s.cfg.Password)) == 1
	if !valid {
		if s.consumeFailureLocked(session) {
			return s.outcomeLocked(session), ErrBudgetExhausted
		}
		return s.outcomeLocked(session), ErrBadPassword
	}

	s.completeMethodLocked(session, "password")
	return s.outcomeLocked(session), nil
}

// SubmitNone performs the empty method query, which never authenticates.
func (s *SshdUserauthSequencer) SubmitNone(sessionID string) (AuthOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.sessionLocked(sessionID)
	if err != nil {
		return AuthOutcome{}, err
	}
	session.probes++
	s.probes++
	return s.outcomeLocked(session), nil
}

// Info returns the current view of one live session.
func (s *SshdUserauthSequencer) Info(sessionID string) (SessionInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		return SessionInfo{}, false
	}
	return s.infoLocked(session), true
}

// Disconnect closes a live session and keeps its identifier tombstoned.
func (s *SshdUserauthSequencer) Disconnect(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		return ErrSessionUnknown
	}
	session.state = StateDisconnected
	return nil
}

// Stats reports session and failure counters.
func (s *SshdUserauthSequencer) Stats() UserauthStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := UserauthStats{Failures: s.failures, Probes: s.probes}
	for _, session := range s.sessions {
		switch session.state {
		case StatePartial:
			stats.Sessions++
			stats.Partial++
		case StateAuthenticated:
			stats.Sessions++
			stats.Authenticated++
		case StateUnauthenticated:
			stats.Sessions++
		case StateDisconnected:
			stats.Disconnected++
		}
	}
	return stats
}

// Snapshot exports sessions, probes and tombstones.
func (s *SshdUserauthSequencer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.sessions))
	for id := range s.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := sequencerSnapshot{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   cloneConfig(s.cfg),
		Sessions: make([]sessionSnapshot, 0, len(ids)),
		Failures: s.failures,
		Probes:   s.probes,
	}
	for _, id := range ids {
		session := s.sessions[id]
		probedKeys := make([]string, 0, len(session.probedKeys))
		for keyID := range session.probedKeys {
			probedKeys = append(probedKeys, keyID)
		}
		sort.Strings(probedKeys)
		snapshot.Sessions = append(snapshot.Sessions, sessionSnapshot{
			ID:              session.id,
			State:           session.state,
			Required:        session.required,
			Negotiated:      cloneStrings(session.negotiated),
			Completed:       cloneStrings(session.completed),
			Failures:        session.failures,
			Probes:          session.probes,
			ProbedKeys:      probedKeys,
			AuthenticatedAt: session.authenticatedAt,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *SshdUserauthSequencer) Restore(data []byte) error {
	if len(data) == 0 || len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot sequencerSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Failures < 0 || snapshot.Probes < 0 {
		return ErrBadSnapshot
	}

	cfg := cloneConfig(snapshot.Config)
	sessions := make(map[string]*authSession, len(snapshot.Sessions))
	for _, saved := range snapshot.Sessions {
		session, err := restoreSession(cfg, saved)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := sessions[session.id]; exists {
			return ErrBadSnapshot
		}
		sessions[session.id] = session
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	s.sessions = sessions
	s.failures = snapshot.Failures
	s.probes = snapshot.Probes
	return nil
}

func restoreSession(cfg UserauthConfig, saved sessionSnapshot) (*authSession, error) {
	if strings.TrimSpace(saved.ID) == "" || !validState(saved.State) || saved.Required <= 0 {
		return nil, ErrBadSnapshot
	}
	if saved.Failures < 0 || saved.Probes < 0 {
		return nil, ErrBadSnapshot
	}
	if cfg.MaxFailures > 0 && saved.Failures > cfg.MaxFailures {
		return nil, ErrBadSnapshot
	}
	if !uniqueStrings(saved.Negotiated) || !uniqueStrings(saved.Completed) {
		return nil, ErrBadSnapshot
	}
	for _, method := range saved.Negotiated {
		if !containsMethod(cfg.Methods, method) {
			return nil, ErrBadSnapshot
		}
	}
	for _, method := range saved.Completed {
		if !containsMethod(saved.Negotiated, method) {
			return nil, ErrBadSnapshot
		}
	}
	switch saved.State {
	case StateUnauthenticated:
		if len(saved.Completed) != 0 || !saved.AuthenticatedAt.IsZero() {
			return nil, ErrBadSnapshot
		}
	case StatePartial:
		if len(saved.Completed) == 0 || len(saved.Completed) >= saved.Required || !saved.AuthenticatedAt.IsZero() {
			return nil, ErrBadSnapshot
		}
	case StateAuthenticated, StateDisconnected:
		if saved.State == StateAuthenticated && (len(saved.Completed) < saved.Required || saved.AuthenticatedAt.IsZero()) {
			return nil, ErrBadSnapshot
		}
	}

	probedKeys := make(map[string]bool, len(saved.ProbedKeys))
	for _, keyID := range saved.ProbedKeys {
		if _, ok := cfg.Keys[keyID]; !ok || !containsMethod(saved.Negotiated, "publickey") {
			return nil, ErrBadSnapshot
		}
		if probedKeys[keyID] {
			return nil, ErrBadSnapshot
		}
		probedKeys[keyID] = true
	}

	return &authSession{
		id:              saved.ID,
		required:        saved.Required,
		negotiated:      cloneStrings(saved.Negotiated),
		completed:       cloneStrings(saved.Completed),
		state:           saved.State,
		failures:        saved.Failures,
		probes:          saved.Probes,
		probedKeys:      probedKeys,
		authenticatedAt: saved.AuthenticatedAt,
	}, nil
}

func (s *SshdUserauthSequencer) initLocked() {
	if s.sessions == nil {
		s.sessions = make(map[string]*authSession)
	}
}

func (s *SshdUserauthSequencer) sessionLocked(sessionID string) (*authSession, error) {
	s.initLocked()
	session, ok := s.sessions[sessionID]
	if !ok {
		return nil, ErrSessionUnknown
	}
	switch session.state {
	case StateDisconnected:
		return nil, ErrSessionClosed
	case StateAuthenticated:
		return nil, ErrAlreadyAuthenticated
	default:
		return session, nil
	}
}

func (s *SshdUserauthSequencer) liveSessionsLocked() int {
	count := 0
	for _, session := range s.sessions {
		if session.state != StateDisconnected {
			count++
		}
	}
	return count
}

func (s *SshdUserauthSequencer) remainingLocked(session *authSession) []string {
	remaining := make([]string, 0, len(session.negotiated))
	if session.state == StateAuthenticated || session.state == StateDisconnected {
		return remaining
	}
	for _, method := range session.negotiated {
		if !containsMethod(session.completed, method) {
			remaining = append(remaining, method)
		}
	}
	return remaining
}

func (s *SshdUserauthSequencer) failuresLeftLocked() int {
	if s.cfg.MaxFailures <= 0 {
		return -1
	}
	return s.cfg.MaxFailures
}

func (s *SshdUserauthSequencer) consumeFailureLocked(session *authSession) bool {
	session.failures++
	s.failures++
	if s.cfg.MaxFailures <= 0 {
		return false
	}
	if session.failures >= s.cfg.MaxFailures {
		session.failures = s.cfg.MaxFailures
		session.state = StateDisconnected
		return true
	}
	return false
}

func (s *SshdUserauthSequencer) completeMethodLocked(session *authSession, method string) {
	session.completed = append(session.completed, method)
	session.failures = 0
	if len(session.completed) >= session.required {
		session.state = StateAuthenticated
		session.authenticatedAt = s.now
		if session.authenticatedAt.IsZero() {
			session.authenticatedAt = time.Now()
		}
		return
	}
	session.state = StatePartial
}

func (s *SshdUserauthSequencer) outcomeLocked(session *authSession) AuthOutcome {
	failuresLeft := s.failuresLeftLocked()
	if s.cfg.MaxFailures > 0 {
		failuresLeft = s.cfg.MaxFailures - session.failures
		if failuresLeft < 0 {
			failuresLeft = 0
		}
	}
	return AuthOutcome{
		SessionID:        session.id,
		State:            session.state,
		Authenticated:    session.state == StateAuthenticated,
		RemainingMethods: s.remainingLocked(session),
		FailuresLeft:     failuresLeft,
	}
}

func (s *SshdUserauthSequencer) infoLocked(session *authSession) SessionInfo {
	return SessionInfo{
		SessionID:       session.id,
		State:           session.state,
		Completed:       cloneStrings(session.completed),
		Remaining:       s.remainingLocked(session),
		Failures:        session.failures,
		Probes:          session.probes,
		AuthenticatedAt: session.authenticatedAt,
	}
}

func negotiateMethods(allowed, offered []string) []string {
	offeredSet := make(map[string]bool, len(offered))
	for _, method := range offered {
		offeredSet[method] = true
	}
	negotiated := make([]string, 0, len(allowed))
	seen := make(map[string]bool, len(allowed))
	for _, method := range allowed {
		if offeredSet[method] && !seen[method] {
			negotiated = append(negotiated, method)
			seen[method] = true
		}
	}
	return negotiated
}

func userauthSignature(secret, sessionID, keyID string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(sessionID + "\n" + keyID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func containsMethod(methods []string, target string) bool {
	for _, method := range methods {
		if method == target {
			return true
		}
	}
	return false
}

func uniqueStrings(values []string) bool {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func validState(state AuthState) bool {
	switch state {
	case StateUnauthenticated, StatePartial, StateAuthenticated, StateDisconnected:
		return true
	default:
		return false
	}
}

func cloneConfig(cfg UserauthConfig) UserauthConfig {
	return UserauthConfig{
		Methods:     cloneStrings(cfg.Methods),
		Required:    cfg.Required,
		MaxFailures: cfg.MaxFailures,
		MaxSessions: cfg.MaxSessions,
		Password:    cfg.Password,
		Keys:        cloneStringMap(cfg.Keys),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
