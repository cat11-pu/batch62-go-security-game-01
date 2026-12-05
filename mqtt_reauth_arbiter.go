package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MqttReauthArbiter owns MQTT sessions, the fixed enhanced authentication
// method of each session and the reauthentication exchanges.
type MqttReauthArbiter struct {
	cfg MqttConfig
	mu  sync.Mutex
}

// NewMqttReauthArbiter builds an empty arbiter with the given configuration.
func NewMqttReauthArbiter(cfg MqttConfig) *MqttReauthArbiter {
	return &MqttReauthArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *MqttReauthArbiter) Config() MqttConfig {
	return a.cfg
}

// BeginConnect starts the enhanced authentication exchange of a new session.
func (a *MqttReauthArbiter) BeginConnect(peerID, method string) (AuthChallenge, error) {
	return AuthChallenge{}, errNotImplemented
}

// ContinueAuth finishes the authentication exchange with the peer data.
func (a *MqttReauthArbiter) ContinueAuth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// BeginReauth starts a reauthentication exchange on a ready session.
func (a *MqttReauthArbiter) BeginReauth(peerID, method, reasonCode string) (AuthChallenge, error) {
	return AuthChallenge{}, errNotImplemented
}

// ContinueReauth finishes a reauthentication exchange with the peer data.
func (a *MqttReauthArbiter) ContinueReauth(peerID, method, reasonCode string, payload []byte) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Publish records one application message from a ready session.
func (a *MqttReauthArbiter) Publish(peerID, topic string, payload []byte) error {
	return errNotImplemented
}

// Disconnect closes one session. Disconnecting twice is accepted.
func (a *MqttReauthArbiter) Disconnect(peerID, reason string) error {
	return errNotImplemented
}

// Lookup returns the state summary of one session.
func (a *MqttReauthArbiter) Lookup(peerID string) (SessionInfo, bool) {
	return SessionInfo{}, false
}

// Stats reports session and authentication counters.
func (a *MqttReauthArbiter) Stats() MqttStats {
	return MqttStats{}
}

// Snapshot exports sessions, fixed methods, pending challenges and counters.
func (a *MqttReauthArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MqttReauthArbiter) Restore(data []byte) error {
	return errNotImplemented
}
