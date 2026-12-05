package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while binding TACACS+ sessions to one connection.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrConnectionExists     = errors.New("connection already exists")
	ErrConnectionNotFound   = errors.New("connection not found")
	ErrConnectionClosed     = errors.New("connection closed")
	ErrConnectionTerminated = errors.New("connection terminated")
	ErrSessionExists        = errors.New("session already exists")
	ErrSessionNotFound      = errors.New("session not found")
	ErrSessionClosed        = errors.New("session closed")
	ErrSessionKindConflict  = errors.New("session identifier reused across kinds")
	ErrSessionBudget        = errors.New("session budget exhausted")
	ErrSequenceGap          = errors.New("session sequence gap")
	ErrBadObfuscation       = errors.New("body obfuscation mismatch")
	ErrPacketBudget         = errors.New("packet budget exhausted")
	ErrBadSnapshot          = errors.New("malformed TACACS snapshot")
)

// FlagObfuscated marks a packet whose body is obfuscated with the shared key.
const FlagObfuscated uint8 = 0x01

// TacacsConfig carries the shared key, session budget and packet budget of one
// connection.
type TacacsConfig struct {
	SharedKey   string
	MaxSessions int
	MaxPackets  int
}

// SessionKind is the TACACS+ session category.
type SessionKind int

// Session categories carried in the TACACS+ header.
const (
	KindAuthentication SessionKind = iota + 1
	KindAuthorization
	KindAccounting
)

// TacacsPacket is one TACACS+ packet on a bound connection.
type TacacsPacket struct {
	SessionID uint32
	Kind      SessionKind
	Sequence  uint8
	Flags     uint8
	Body      []byte
}

// SessionInfo describes one registered session.
type SessionInfo struct {
	SessionID    uint32
	Kind         SessionKind
	NextSequence uint8
	Packets      int
	Closed       bool
}

// ConnectionInfo describes one bound connection.
type ConnectionInfo struct {
	ID         string
	Sessions   int
	Packets    int
	Terminated bool
	Closed     bool
}

// TacacsStats reports connection, session and packet counters.
type TacacsStats struct {
	Connections     int
	OpenConnections int
	Sessions        int
	Packets         int
	Terminated      int
	RetiredSessions int
}

// TacacsSessionBinder owns single-connection sessions, their per-kind sequence
// counters and the shared-key body obfuscation.
type TacacsSessionBinder struct {
	cfg TacacsConfig
	mu  sync.Mutex
}

// NewTacacsSessionBinder builds an empty binder with the given configuration.
func NewTacacsSessionBinder(cfg TacacsConfig) *TacacsSessionBinder {
	return &TacacsSessionBinder{cfg: cfg}
}

// Config returns the limits the binder was built with.
func (b *TacacsSessionBinder) Config() TacacsConfig {
	return b.cfg
}

// OpenConnection registers one connection.
func (b *TacacsSessionBinder) OpenConnection(connectionID string) error {
	return errNotImplemented
}

// CloseConnection closes one connection. Closing twice is accepted.
func (b *TacacsSessionBinder) CloseConnection(connectionID string) error {
	return errNotImplemented
}

// OpenSession registers one session on a connection.
func (b *TacacsSessionBinder) OpenSession(connectionID string, sessionID uint32, kind SessionKind) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// CloseSession closes one session. Closing twice is accepted.
func (b *TacacsSessionBinder) CloseSession(connectionID string, sessionID uint32) error {
	return errNotImplemented
}

// Seal obfuscates a body for the given header fields and shared key.
func (b *TacacsSessionBinder) Seal(connectionID string, sessionID uint32, kind SessionKind, sequence uint8, body []byte) ([]byte, error) {
	return nil, errNotImplemented
}

// NextOutbound builds the next outbound packet of one session.
func (b *TacacsSessionBinder) NextOutbound(connectionID string, sessionID uint32, body []byte) (TacacsPacket, error) {
	return TacacsPacket{}, errNotImplemented
}

// AcceptInbound validates one inbound packet and returns its clear body.
func (b *TacacsSessionBinder) AcceptInbound(connectionID string, packet TacacsPacket) ([]byte, error) {
	return nil, errNotImplemented
}

// LookupSession returns one registered session.
func (b *TacacsSessionBinder) LookupSession(connectionID string, sessionID uint32) (SessionInfo, bool) {
	return SessionInfo{}, false
}

// Connection returns one bound connection.
func (b *TacacsSessionBinder) Connection(connectionID string) (ConnectionInfo, bool) {
	return ConnectionInfo{}, false
}

// Stats reports connection, session and packet counters.
func (b *TacacsSessionBinder) Stats() TacacsStats {
	return TacacsStats{}
}

// Snapshot exports connections, per-kind counters, sessions and tombstones.
func (b *TacacsSessionBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *TacacsSessionBinder) Restore(data []byte) error {
	return errNotImplemented
}
