package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
)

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

// sessionState is one registered session, including its tombstone after close.
type sessionState struct {
	SessionID    uint32
	Kind         SessionKind
	NextSequence uint8
	Packets      int
	Closed       bool
}

// connectionState owns every session bound to one connection.
type connectionState struct {
	ID         string
	Sessions   map[uint32]*sessionState
	Packets    int
	Terminated bool
	Closed     bool
}

func (c *connectionState) info() ConnectionInfo {
	active := 0
	for _, session := range c.Sessions {
		if !session.Closed {
			active++
		}
	}
	return ConnectionInfo{
		ID:         c.ID,
		Sessions:   active,
		Packets:    c.Packets,
		Terminated: c.Terminated,
		Closed:     c.Closed,
	}
}

func (s *sessionState) info() SessionInfo {
	return SessionInfo{
		SessionID:    s.SessionID,
		Kind:         s.Kind,
		NextSequence: s.NextSequence,
		Packets:      s.Packets,
		Closed:       s.Closed,
	}
}

// snapshotDocument is the serialized form of the whole binder state.
type snapshotDocument struct {
	Magic       string                      `json:"magic"`
	Config      TacacsConfig                `json:"config"`
	Connections map[string]*connectionState `json:"connections"`
}

// TacacsSessionBinder owns single-connection sessions, their per-kind sequence
// counters and the shared-key body obfuscation.
type TacacsSessionBinder struct {
	cfg TacacsConfig
	mu  sync.Mutex

	connections map[string]*connectionState
}

const snapshotMagic = "tacacs-session-binder/v1"

// NewTacacsSessionBinder builds an empty binder with the given configuration.
func NewTacacsSessionBinder(cfg TacacsConfig) *TacacsSessionBinder {
	return &TacacsSessionBinder{
		cfg:         cfg,
		connections: make(map[string]*connectionState),
	}
}

// Config returns the limits the binder was built with.
func (b *TacacsSessionBinder) Config() TacacsConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func validKind(kind SessionKind) bool {
	return kind == KindAuthentication || kind == KindAuthorization || kind == KindAccounting
}

// usable reports whether a connection still accepts mutating operations.
func usable(connection *connectionState) error {
	if connection.Terminated {
		return ErrConnectionTerminated
	}
	if connection.Closed {
		return ErrConnectionClosed
	}
	return nil
}

// OpenConnection registers one connection.
func (b *TacacsSessionBinder) OpenConnection(connectionID string) error {
	if connectionID == "" {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if connection, ok := b.connections[connectionID]; ok {
		if err := usable(connection); err != nil {
			return err
		}
		return ErrConnectionExists
	}
	b.connections[connectionID] = &connectionState{
		ID:       connectionID,
		Sessions: make(map[uint32]*sessionState),
	}
	return nil
}

// CloseConnection closes one connection. Closing twice is accepted.
func (b *TacacsSessionBinder) CloseConnection(connectionID string) error {
	if connectionID == "" {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return ErrConnectionNotFound
	}
	if connection.Terminated {
		return ErrConnectionTerminated
	}
	connection.Closed = true
	return nil
}

// OpenSession registers one session on a connection.
func (b *TacacsSessionBinder) OpenSession(connectionID string, sessionID uint32, kind SessionKind) (SessionInfo, error) {
	if connectionID == "" || sessionID == 0 || !validKind(kind) {
		return SessionInfo{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return SessionInfo{}, ErrConnectionNotFound
	}
	if err := usable(connection); err != nil {
		return SessionInfo{}, err
	}
	if existing, ok := connection.Sessions[sessionID]; ok {
		if existing.Kind != kind {
			connection.Terminated = true
			return SessionInfo{}, ErrSessionKindConflict
		}
		return SessionInfo{}, ErrSessionExists
	}
	active := 0
	for _, session := range connection.Sessions {
		if !session.Closed {
			active++
		}
	}
	if b.cfg.MaxSessions > 0 && active >= b.cfg.MaxSessions {
		return SessionInfo{}, ErrSessionBudget
	}
	session := &sessionState{
		SessionID:    sessionID,
		Kind:         kind,
		NextSequence: 1,
	}
	connection.Sessions[sessionID] = session
	return session.info(), nil
}

// CloseSession closes one session. Closing twice is accepted.
func (b *TacacsSessionBinder) CloseSession(connectionID string, sessionID uint32) error {
	if connectionID == "" || sessionID == 0 {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return ErrConnectionNotFound
	}
	if err := usable(connection); err != nil {
		return err
	}
	session, ok := connection.Sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	session.Closed = true
	return nil
}

// obfuscate XORs a body with a deterministic keystream derived from the shared
// key and the packet header fields. The transform is symmetric.
func (b *TacacsSessionBinder) obfuscate(sessionID uint32, kind SessionKind, sequence uint8, body []byte) []byte {
	seed := make([]byte, 0, sha256.Size)
	seed = append(seed, []byte(b.cfg.SharedKey)...)
	var header [9]byte
	binary.BigEndian.PutUint32(header[0:4], sessionID)
	header[4] = byte(kind)
	header[5] = sequence
	seed = append(seed, header[:6]...)

	out := make([]byte, len(body))
	block := sha256.Sum256(seed)
	for index := 0; index < len(body); index++ {
		if index > 0 && index%sha256.Size == 0 {
			block = sha256.Sum256(block[:])
		}
		out[index] = body[index] ^ block[index%sha256.Size]
	}
	return out
}

// Seal obfuscates a body for the given header fields and shared key.
func (b *TacacsSessionBinder) Seal(connectionID string, sessionID uint32, kind SessionKind, sequence uint8, body []byte) ([]byte, error) {
	if connectionID == "" || sessionID == 0 || !validKind(kind) || sequence == 0 {
		return nil, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return nil, ErrConnectionNotFound
	}
	if err := usable(connection); err != nil {
		return nil, err
	}
	return b.obfuscate(sessionID, kind, sequence, body), nil
}

// NextOutbound builds the next outbound packet of one session.
func (b *TacacsSessionBinder) NextOutbound(connectionID string, sessionID uint32, body []byte) (TacacsPacket, error) {
	if connectionID == "" || sessionID == 0 {
		return TacacsPacket{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return TacacsPacket{}, ErrConnectionNotFound
	}
	if err := usable(connection); err != nil {
		return TacacsPacket{}, err
	}
	session, ok := connection.Sessions[sessionID]
	if !ok {
		return TacacsPacket{}, ErrSessionNotFound
	}
	if session.Closed {
		return TacacsPacket{}, ErrSessionClosed
	}
	if b.cfg.MaxPackets > 0 && connection.Packets >= b.cfg.MaxPackets {
		connection.Terminated = true
		return TacacsPacket{}, ErrPacketBudget
	}
	sequence := session.NextSequence
	packet := TacacsPacket{
		SessionID: sessionID,
		Kind:      session.Kind,
		Sequence:  sequence,
		Flags:     FlagObfuscated,
		Body:      b.obfuscate(sessionID, session.Kind, sequence, body),
	}
	session.NextSequence++
	session.Packets++
	connection.Packets++
	return packet, nil
}

// AcceptInbound validates one inbound packet and returns its clear body.
func (b *TacacsSessionBinder) AcceptInbound(connectionID string, packet TacacsPacket) ([]byte, error) {
	if connectionID == "" {
		return nil, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return nil, ErrConnectionNotFound
	}
	if err := usable(connection); err != nil {
		return nil, err
	}
	session, ok := connection.Sessions[packet.SessionID]
	if !ok {
		return nil, ErrSessionNotFound
	}
	if session.Closed {
		return nil, ErrSessionClosed
	}
	if packet.Kind != session.Kind {
		connection.Terminated = true
		return nil, ErrSessionKindConflict
	}
	if packet.Sequence != session.NextSequence {
		connection.Terminated = true
		return nil, ErrSequenceGap
	}
	if packet.Flags&FlagObfuscated == 0 {
		connection.Terminated = true
		return nil, ErrBadObfuscation
	}
	if b.cfg.MaxPackets > 0 && connection.Packets >= b.cfg.MaxPackets {
		connection.Terminated = true
		return nil, ErrPacketBudget
	}
	clearBody := b.obfuscate(packet.SessionID, packet.Kind, packet.Sequence, packet.Body)
	session.NextSequence++
	session.Packets++
	connection.Packets++
	return clearBody, nil
}

// LookupSession returns one registered session.
func (b *TacacsSessionBinder) LookupSession(connectionID string, sessionID uint32) (SessionInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return SessionInfo{}, false
	}
	session, ok := connection.Sessions[sessionID]
	if !ok {
		return SessionInfo{}, false
	}
	return session.info(), true
}

// Connection returns one bound connection.
func (b *TacacsSessionBinder) Connection(connectionID string) (ConnectionInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	connection, ok := b.connections[connectionID]
	if !ok {
		return ConnectionInfo{}, false
	}
	return connection.info(), true
}

// Stats reports connection, session and packet counters.
func (b *TacacsSessionBinder) Stats() TacacsStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := TacacsStats{Connections: len(b.connections)}
	for _, connection := range b.connections {
		if connection.Terminated {
			stats.Terminated++
		}
		if !connection.Closed && !connection.Terminated {
			stats.OpenConnections++
		}
		stats.Packets += connection.Packets
		for _, session := range connection.Sessions {
			stats.Sessions++
			if session.Closed {
				stats.RetiredSessions++
			}
		}
	}
	return stats
}

// Snapshot exports connections, per-kind counters, sessions and tombstones.
func (b *TacacsSessionBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	document := snapshotDocument{
		Magic:       snapshotMagic,
		Config:      b.cfg,
		Connections: b.connections,
	}
	b.mu.Unlock()
	data, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole binder state from a snapshot.
func (b *TacacsSessionBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrBadSnapshot
	}
	if document.Magic != snapshotMagic || document.Connections == nil {
		return ErrBadSnapshot
	}
	for connectionID, connection := range document.Connections {
		if connection == nil || connectionID == "" || connection.ID != connectionID || connection.Sessions == nil {
			return ErrBadSnapshot
		}
		for sessionID, session := range connection.Sessions {
			if session == nil || session.SessionID != sessionID || sessionID == 0 || !validKind(session.Kind) {
				return ErrBadSnapshot
			}
		}
	}
	b.mu.Lock()
	b.cfg = document.Config
	b.connections = document.Connections
	b.mu.Unlock()
	return nil
}
