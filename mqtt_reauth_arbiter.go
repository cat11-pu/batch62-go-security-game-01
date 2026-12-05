package task

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported while establishing, reauthenticating and publishing on MQTT
// sessions.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSessionExists   = errors.New("session already exists")
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionNotReady = errors.New("session not ready")
	ErrSessionClosed   = errors.New("session closed")
	ErrSessionBudget   = errors.New("session budget exhausted")
	ErrAuthMismatch    = errors.New("authentication data mismatch")
	ErrMethodMismatch  = errors.New("authentication method mismatch")
	ErrReauthInFlight  = errors.New("reauthentication already in progress")
	ErrReauthBudget    = errors.New("reauthentication budget exhausted")
	ErrBadSnapshot     = errors.New("malformed MQTT snapshot")
)

// MqttConfig carries the session budget and the reauthentication budget per
// session.
type MqttConfig struct {
	MaxSessions int
	MaxReauths  int
}

// AuthChallenge is one server challenge of an enhanced authentication
// exchange.
type AuthChallenge struct {
	Method     string
	ReasonCode string
	Payload    []byte
	Step       int
}

// SessionState is the lifecycle state of one MQTT session.
type SessionState int

// Session states reported by SessionInfo.
const (
	StateAuthenticating SessionState = iota + 1
	StateReady
	StateReauthenticating
	StateDisconnected
)

// SessionInfo describes one MQTT session.
type SessionInfo struct {
	PeerID    string
	Method    string
	State     SessionState
	Reauths   int
	Publishes int
	Pending   bool
	Reason    string
}

// MqttStats reports session and authentication counters.
type MqttStats struct {
	Sessions      int
	Ready         int
	Disconnected  int
	ReauthSuccess int
	ReauthFailure int
	Publishes     int
}

type mqttSession struct {
	PeerID    string        `json:"peer_id"`
	Method    string        `json:"method"`
	State     SessionState  `json:"state"`
	Reauths   int           `json:"reauths"`
	Publishes int           `json:"publishes"`
	Pending   bool          `json:"pending"`
	Reason    string        `json:"reason"`
	Challenge AuthChallenge `json:"challenge"`
}

func (s *mqttSession) info() SessionInfo {
	return SessionInfo{
		PeerID:    s.PeerID,
		Method:    s.Method,
		State:     s.State,
		Reauths:   s.Reauths,
		Publishes: s.Publishes,
		Pending:   s.Pending,
		Reason:    s.Reason,
	}
}

// MqttReauthArbiter owns MQTT sessions, the fixed enhanced authentication
// method of each session and the reauthentication exchanges.
type MqttReauthArbiter struct {
	cfg      MqttConfig
	mu       sync.Mutex
	sessions map[string]*mqttSession
	stats    MqttStats
}

// NewMqttReauthArbiter builds an empty arbiter with the given configuration.
func NewMqttReauthArbiter(cfg MqttConfig) *MqttReauthArbiter {
	return &MqttReauthArbiter{cfg: cfg, sessions: make(map[string]*mqttSession)}
}

// Config returns the limits the arbiter was built with.
func (a *MqttReauthArbiter) Config() MqttConfig {
	return a.cfg
}

func newChallenge(method string, step int) AuthChallenge {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	payload := make([]byte, 16)
	if _, err := rand.Read(payload); err != nil {
		panic(err)
	}
	return AuthChallenge{
		Method:     method,
		ReasonCode: fmt.Sprintf("enhanced-auth-%s", hex.EncodeToString(nonce)),
		Payload:    payload,
		Step:       step,
	}
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// revoke disconnects the session and clears any pending challenge. The caller
// must hold the mutex.
func (a *MqttReauthArbiter) revoke(s *mqttSession, reason string) {
	if s.State == StateDisconnected {
		return
	}
	if s.State == StateReady {
		a.stats.Ready--
	}
	s.State = StateDisconnected
	s.Pending = false
	s.Reason = reason
	a.stats.Disconnected++
}

// BeginConnect starts the enhanced authentication exchange of a new session.
func (a *MqttReauthArbiter) BeginConnect(peerID, method string) (AuthChallenge, error) {
	if blank(peerID) || blank(method) {
		return AuthChallenge{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.sessions[peerID]; ok {
		return AuthChallenge{}, ErrSessionExists
	}
	if a.cfg.MaxSessions > 0 && len(a.sessions) >= a.cfg.MaxSessions {
		return AuthChallenge{}, ErrSessionBudget
	}
	challenge := newChallenge(method, 1)
	a.sessions[peerID] = &mqttSession{
		PeerID:    peerID,
		Method:    method,
		State:     StateAuthenticating,
		Pending:   true,
		Challenge: challenge,
	}
	a.stats.Sessions++
	return challenge, nil
}

// ContinueAuth finishes the authentication exchange with the peer data.
func (a *MqttReauthArbiter) ContinueAuth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error) {
	if blank(peerID) || blank(method) || blank(reasonCode) || len(payload) == 0 {
		return SessionInfo{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return SessionInfo{}, ErrSessionNotFound
	}
	if s.State == StateDisconnected {
		return SessionInfo{}, ErrSessionClosed
	}
	if s.State != StateAuthenticating || !s.Pending {
		return SessionInfo{}, ErrSessionNotReady
	}
	if method != s.Method || reasonCode != s.Challenge.ReasonCode || !bytes.Equal(payload, s.Challenge.Payload) {
		a.revoke(s, "authentication data mismatch")
		return SessionInfo{}, ErrAuthMismatch
	}
	s.State = StateReady
	s.Pending = false
	a.stats.Ready++
	return s.info(), nil
}

// BeginReauth starts a reauthentication exchange on a ready session.
func (a *MqttReauthArbiter) BeginReauth(peerID, method, reasonCode string) (AuthChallenge, error) {
	if blank(peerID) || blank(method) || blank(reasonCode) {
		return AuthChallenge{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return AuthChallenge{}, ErrSessionNotFound
	}
	if s.State == StateDisconnected {
		return AuthChallenge{}, ErrSessionClosed
	}
	if method != s.Method {
		a.revoke(s, "authentication method mismatch")
		return AuthChallenge{}, ErrMethodMismatch
	}
	if s.State == StateReauthenticating {
		return AuthChallenge{}, ErrReauthInFlight
	}
	if s.State != StateReady {
		return AuthChallenge{}, ErrSessionNotReady
	}
	if a.cfg.MaxReauths > 0 && s.Reauths >= a.cfg.MaxReauths {
		a.revoke(s, "reauthentication budget exhausted")
		return AuthChallenge{}, ErrReauthBudget
	}
	challenge := newChallenge(s.Method, s.Reauths+2)
	s.State = StateReauthenticating
	s.Pending = true
	s.Challenge = challenge
	a.stats.Ready--
	return challenge, nil
}

// ContinueReauth finishes a reauthentication exchange with the peer data.
func (a *MqttReauthArbiter) ContinueReauth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error) {
	if blank(peerID) || blank(method) || blank(reasonCode) || len(payload) == 0 {
		return SessionInfo{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return SessionInfo{}, ErrSessionNotFound
	}
	if s.State == StateDisconnected {
		return SessionInfo{}, ErrSessionClosed
	}
	if s.State != StateReauthenticating || !s.Pending {
		return SessionInfo{}, ErrSessionNotReady
	}
	if method != s.Method {
		a.revoke(s, "authentication method mismatch")
		a.stats.ReauthFailure++
		return SessionInfo{}, ErrMethodMismatch
	}
	if reasonCode != s.Challenge.ReasonCode || !bytes.Equal(payload, s.Challenge.Payload) {
		a.revoke(s, "reauthentication data mismatch")
		a.stats.ReauthFailure++
		return SessionInfo{}, ErrAuthMismatch
	}
	s.State = StateReady
	s.Pending = false
	s.Reauths++
	a.stats.Ready++
	a.stats.ReauthSuccess++
	return s.info(), nil
}

// Publish records one application message from a ready session.
func (a *MqttReauthArbiter) Publish(peerID, topic string, payload []byte) error {
	if blank(peerID) {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return ErrSessionNotFound
	}
	if s.State == StateDisconnected {
		return ErrSessionClosed
	}
	if s.State != StateReady {
		return ErrSessionNotReady
	}
	s.Publishes++
	a.stats.Publishes++
	return nil
}

// Disconnect closes one session. Disconnecting twice is accepted.
func (a *MqttReauthArbiter) Disconnect(peerID, reason string) error {
	if blank(peerID) {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return ErrSessionNotFound
	}
	if s.State == StateDisconnected {
		return nil
	}
	a.revoke(s, reason)
	return nil
}

// Lookup returns the state summary of one session.
func (a *MqttReauthArbiter) Lookup(peerID string) (SessionInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[peerID]
	if !ok {
		return SessionInfo{}, false
	}
	return s.info(), true
}

// Stats reports session and authentication counters.
func (a *MqttReauthArbiter) Stats() MqttStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

type mqttSnapshot struct {
	Config   MqttConfig              `json:"config"`
	Stats    MqttStats               `json:"stats"`
	Sessions map[string]*mqttSession `json:"sessions"`
}

// Snapshot exports sessions, fixed methods, pending challenges and counters.
func (a *MqttReauthArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := mqttSnapshot{
		Config:   a.cfg,
		Stats:    a.stats,
		Sessions: make(map[string]*mqttSession, len(a.sessions)),
	}
	for id, s := range a.sessions {
		copied := *s
		copied.Challenge.Payload = append([]byte(nil), s.Challenge.Payload...)
		snap.Sessions[id] = &copied
	}
	return json.Marshal(snap)
}

func validState(state SessionState) bool {
	switch state {
	case StateAuthenticating, StateReady, StateReauthenticating, StateDisconnected:
		return true
	}
	return false
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MqttReauthArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap mqttSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Sessions == nil {
		return ErrBadSnapshot
	}
	for id, s := range snap.Sessions {
		if s == nil || id != s.PeerID || blank(s.PeerID) || blank(s.Method) || !validState(s.State) {
			return ErrBadSnapshot
		}
		if s.Reauths < 0 || s.Publishes < 0 {
			return ErrBadSnapshot
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.stats = snap.Stats
	a.sessions = snap.Sessions
	return nil
}
