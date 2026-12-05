package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while admitting peers, descriptors and messages.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrSocketPathDenied  = errors.New("socket path not permitted")
	ErrPeerDenied        = errors.New("peer credentials not permitted")
	ErrPeerMismatch      = errors.New("peer process mismatch")
	ErrConnectionUnknown = errors.New("connection unknown")
	ErrConnectionClosed  = errors.New("connection closed")
	ErrEmptyMessage      = errors.New("message carries no descriptors")
	ErrDescriptorDenied  = errors.New("descriptor type or flags not permitted")
	ErrDescriptorBudget  = errors.New("descriptor budget exhausted")
	ErrDescriptorUnknown = errors.New("descriptor unknown")
	ErrBadSnapshot       = errors.New("malformed descriptor passing snapshot")
)

// FdPassConfig carries the peer, path, descriptor and budget policy.
type FdPassConfig struct {
	AllowedUsers             []string
	AllowedGroups            []string
	AllowedSocketPaths       []string
	AllowedTypes             []string
	AllowedOpenFlags         []string
	MaxDescriptorsPerMessage int
	MaxOpenDescriptors       int
}

// PeerCred is the credential presented for one local peer.
type PeerCred struct {
	User      string
	Groups    []string
	ProcessID int
	Image     string
}

// DescriptorSpec is one descriptor offered in a message.
type DescriptorSpec struct {
	Type      string
	OpenFlags []string
	Node      string
}

// ReceivedFd is one descriptor retained by the receiver.
type ReceivedFd struct {
	ID           int
	ConnectionID string
	Type         string
	Node         string
}

// ConnectionInfo describes one established connection.
type ConnectionInfo struct {
	ID         string
	SocketPath string
	Peer       PeerCred
	Closed     bool
	Received   int
}

// PassResult is the outcome of one message admission.
type PassResult struct {
	Accepted bool
	Received []ReceivedFd
	Closed   int
}

// FdPassStats reports connection, message and descriptor counters.
type FdPassStats struct {
	Connections       int
	ActiveConnections int
	Messages          int
	Accepted          int
	Rejected          int
	OpenDescriptors   int
	ClosedDescriptors int
}

type retainedFd struct {
	ID           int
	ConnectionID string
	Type         string
	OpenFlags    []string
	Node         string
}

type connectionState struct {
	ID         string
	SocketPath string
	Peer       PeerCred
	Closed     bool
	fds        []*retainedFd
}

// UnixFdPassGuard owns peer credentials, connections, admitted descriptors and
// the per-process descriptor budget.
type UnixFdPassGuard struct {
	cfg FdPassConfig
	mu  sync.Mutex

	conns  map[string]*connectionState
	fdByID map[int]*retainedFd

	nextConnectionID int
	nextDescriptorID int

	messages          int
	accepted          int
	rejected          int
	closedDescriptors int
}

// NewUnixFdPassGuard builds an empty guard with the given policy.
func NewUnixFdPassGuard(cfg FdPassConfig) *UnixFdPassGuard {
	return &UnixFdPassGuard{
		cfg:              cloneConfig(cfg),
		conns:            make(map[string]*connectionState),
		fdByID:           make(map[int]*retainedFd),
		nextConnectionID: 1,
		nextDescriptorID: 1,
	}
}

// Config returns the policy the guard was built with.
func (g *UnixFdPassGuard) Config() FdPassConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneConfig(g.cfg)
}

// Connect establishes one local connection and fixes the peer credentials.
func (g *UnixFdPassGuard) Connect(socketPath string, peer PeerCred) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(socketPath) == "" {
		return "", ErrInvalidRequest
	}
	if !containsString(g.cfg.AllowedSocketPaths, socketPath) {
		return "", ErrSocketPathDenied
	}
	if !validPeer(peer) {
		return "", ErrInvalidRequest
	}

	g.ensureStateLocked()
	for {
		id := "conn-" + strconv.Itoa(g.nextConnectionID)
		g.nextConnectionID++
		if _, exists := g.conns[id]; !exists {
			g.conns[id] = &connectionState{
				ID:         id,
				SocketPath: socketPath,
				Peer:       clonePeer(peer),
			}
			return id, nil
		}
	}
}

// Refresh replaces the peer credentials of one connection after the peer
// executes a new image.
func (g *UnixFdPassGuard) Refresh(connID string, peer PeerCred) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return ErrConnectionUnknown
	}
	if conn.Closed {
		return ErrConnectionClosed
	}
	if !validPeer(peer) {
		return ErrInvalidRequest
	}
	if peer.ProcessID != conn.Peer.ProcessID {
		return ErrPeerMismatch
	}
	conn.Peer = clonePeer(peer)
	return nil
}

// Receive adjudicates all descriptors of one message.
func (g *UnixFdPassGuard) Receive(connID string, descriptors []DescriptorSpec) (PassResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return PassResult{}, ErrConnectionUnknown
	}
	if conn.Closed {
		return PassResult{}, ErrConnectionClosed
	}

	g.messages++
	if len(descriptors) == 0 {
		g.rejected++
		return PassResult{}, ErrEmptyMessage
	}

	// Peer admission is all-or-nothing for the message. A denied peer never
	// gets to retain part of a message.
	if !g.peerAllowed(conn.Peer) {
		return g.rejectMessage(len(descriptors), ErrPeerDenied)
	}

	// Per-message budgets fail closed: every descriptor in the message is
	// closed, and no part of the message is retained.
	if g.cfg.MaxDescriptorsPerMessage > 0 && len(descriptors) > g.cfg.MaxDescriptorsPerMessage {
		return g.rejectMessage(len(descriptors), ErrDescriptorBudget)
	}

	// Every descriptor is adjudicated before any of them is retained. One
	// forbidden type or flag rejects the whole message.
	for _, descriptor := range descriptors {
		if !g.descriptorAllowed(descriptor) {
			return g.rejectMessage(len(descriptors), ErrDescriptorDenied)
		}
	}

	// The process-wide open-handle budget is checked while holding the lock,
	// so concurrent receives cannot oversubscribe it.
	if g.cfg.MaxOpenDescriptors > 0 && len(g.fdByID)+len(descriptors) > g.cfg.MaxOpenDescriptors {
		return g.rejectMessage(len(descriptors), ErrDescriptorBudget)
	}

	g.ensureStateLocked()
	received := make([]ReceivedFd, 0, len(descriptors))
	for _, descriptor := range descriptors {
		id := g.nextDescriptorID
		g.nextDescriptorID++
		for {
			if _, exists := g.fdByID[id]; !exists {
				break
			}
			id = g.nextDescriptorID
			g.nextDescriptorID++
		}

		fd := &retainedFd{
			ID:           id,
			ConnectionID: conn.ID,
			Type:         descriptor.Type,
			OpenFlags:    cloneStrings(descriptor.OpenFlags),
			Node:         descriptor.Node,
		}
		g.fdByID[id] = fd
		conn.fds = append(conn.fds, fd)
		received = append(received, ReceivedFd{
			ID:           fd.ID,
			ConnectionID: fd.ConnectionID,
			Type:         fd.Type,
			Node:         fd.Node,
		})
	}

	g.accepted++
	return PassResult{Accepted: true, Received: received}, nil
}

func (g *UnixFdPassGuard) rejectMessage(count int, err error) (PassResult, error) {
	g.rejected++
	g.closedDescriptors += count
	return PassResult{Closed: count}, err
}

func (g *UnixFdPassGuard) peerAllowed(peer PeerCred) bool {
	for _, user := range g.cfg.AllowedUsers {
		if user == peer.User {
			return true
		}
	}
	for _, group := range peer.Groups {
		for _, allowed := range g.cfg.AllowedGroups {
			if group == allowed {
				return true
			}
		}
	}
	return false
}

func (g *UnixFdPassGuard) descriptorAllowed(descriptor DescriptorSpec) bool {
	if !containsString(g.cfg.AllowedTypes, descriptor.Type) {
		return false
	}
	for _, flag := range descriptor.OpenFlags {
		if !containsString(g.cfg.AllowedOpenFlags, flag) {
			return false
		}
	}
	// Write-only descriptors would hand out an exclusive mutation capability;
	// write access is only admitted together with read access.
	if containsString(descriptor.OpenFlags, "write") && !containsString(descriptor.OpenFlags, "read") {
		return false
	}
	return true
}

// Received returns the descriptors retained for one connection.
func (g *UnixFdPassGuard) Received(connID string) ([]ReceivedFd, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return nil, ErrConnectionUnknown
	}
	if conn.Closed {
		return []ReceivedFd{}, nil
	}

	received := make([]ReceivedFd, 0, len(conn.fds))
	for _, fd := range conn.fds {
		received = append(received, ReceivedFd{
			ID:           fd.ID,
			ConnectionID: fd.ConnectionID,
			Type:         fd.Type,
			Node:         fd.Node,
		})
	}
	return received, nil
}

// LookupConnection returns one connection record.
func (g *UnixFdPassGuard) LookupConnection(connID string) (ConnectionInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return ConnectionInfo{}, false
	}
	return ConnectionInfo{
		ID:         conn.ID,
		SocketPath: conn.SocketPath,
		Peer:       clonePeer(conn.Peer),
		Closed:     conn.Closed,
		Received:   len(conn.fds),
	}, true
}

// CloseDescriptor releases one retained descriptor.
func (g *UnixFdPassGuard) CloseDescriptor(fdID int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	fd, ok := g.fdByID[fdID]
	if !ok {
		return ErrDescriptorUnknown
	}

	delete(g.fdByID, fdID)
	if conn, exists := g.conns[fd.ConnectionID]; exists {
		for i, connFd := range conn.fds {
			if connFd.ID == fdID {
				conn.fds = append(conn.fds[:i], conn.fds[i+1:]...)
				break
			}
		}
	}
	g.closedDescriptors++
	return nil
}

// CloseConnection closes one connection and releases all of its descriptors.
func (g *UnixFdPassGuard) CloseConnection(connID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return ErrConnectionUnknown
	}
	if conn.Closed {
		return ErrConnectionClosed
	}

	conn.Closed = true
	for _, fd := range conn.fds {
		if _, exists := g.fdByID[fd.ID]; exists {
			delete(g.fdByID, fd.ID)
			g.closedDescriptors++
		}
	}
	conn.fds = nil
	return nil
}

// Stats reports connection, message and descriptor counters.
func (g *UnixFdPassGuard) Stats() FdPassStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

func (g *UnixFdPassGuard) statsLocked() FdPassStats {
	active := 0
	for _, conn := range g.conns {
		if !conn.Closed {
			active++
		}
	}
	return FdPassStats{
		Connections:       len(g.conns),
		ActiveConnections: active,
		Messages:          g.messages,
		Accepted:          g.accepted,
		Rejected:          g.rejected,
		OpenDescriptors:   len(g.fdByID),
		ClosedDescriptors: g.closedDescriptors,
	}
}

const (
	snapshotMagic   = "gsb/fd-pass-guard"
	snapshotVersion = 1
)

type snapshotConnection struct {
	ID         string   `json:"id"`
	SocketPath string   `json:"socket_path"`
	Peer       PeerCred `json:"peer"`
	Closed     bool     `json:"closed"`
}

type snapshotDescriptor struct {
	ID           int      `json:"id"`
	ConnectionID string   `json:"connection_id"`
	Type         string   `json:"type"`
	OpenFlags    []string `json:"open_flags"`
	Node         string   `json:"node"`
}

type guardSnapshot struct {
	Magic             string               `json:"magic"`
	Version           int                  `json:"version"`
	Config            FdPassConfig         `json:"config"`
	NextConnectionID  int                  `json:"next_connection_id"`
	NextDescriptorID  int                  `json:"next_descriptor_id"`
	Connections       int                  `json:"connections"`
	ActiveConnections int                  `json:"active_connections"`
	Messages          int                  `json:"messages"`
	Accepted          int                  `json:"accepted"`
	Rejected          int                  `json:"rejected"`
	OpenDescriptors   int                  `json:"open_descriptors"`
	ClosedDescriptors int                  `json:"closed_descriptors"`
	ConnectionRecords []snapshotConnection `json:"connection_records"`
	DescriptorRecords []snapshotDescriptor `json:"descriptor_records"`
}

// Snapshot exports connections, peer credentials, retained descriptors and
// counters.
func (g *UnixFdPassGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.ensureStateLocked()
	stats := g.statsLocked()

	snap := guardSnapshot{
		Magic:             snapshotMagic,
		Version:           snapshotVersion,
		Config:            cloneConfig(g.cfg),
		NextConnectionID:  g.nextConnectionID,
		NextDescriptorID:  g.nextDescriptorID,
		Connections:       stats.Connections,
		ActiveConnections: stats.ActiveConnections,
		Messages:          stats.Messages,
		Accepted:          stats.Accepted,
		Rejected:          stats.Rejected,
		OpenDescriptors:   stats.OpenDescriptors,
		ClosedDescriptors: stats.ClosedDescriptors,
		ConnectionRecords: make([]snapshotConnection, 0, len(g.conns)),
		DescriptorRecords: make([]snapshotDescriptor, 0, len(g.fdByID)),
	}

	for _, conn := range g.conns {
		snap.ConnectionRecords = append(snap.ConnectionRecords, snapshotConnection{
			ID:         conn.ID,
			SocketPath: conn.SocketPath,
			Peer:       clonePeer(conn.Peer),
			Closed:     conn.Closed,
		})
	}
	for _, fd := range g.fdByID {
		snap.DescriptorRecords = append(snap.DescriptorRecords, snapshotDescriptor{
			ID:           fd.ID,
			ConnectionID: fd.ConnectionID,
			Type:         fd.Type,
			OpenFlags:    cloneStrings(fd.OpenFlags),
			Node:         fd.Node,
		})
	}
	sort.Slice(snap.ConnectionRecords, func(i, j int) bool {
		return connectionIDLess(snap.ConnectionRecords[i].ID, snap.ConnectionRecords[j].ID)
	})
	sort.Slice(snap.DescriptorRecords, func(i, j int) bool {
		return snap.DescriptorRecords[i].ID < snap.DescriptorRecords[j].ID
	})

	return json.Marshal(&snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *UnixFdPassGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap guardSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	// Build and validate the complete replacement state before touching the
	// live guard, so malformed or contradictory snapshots leave it unchanged.
	conns := make(map[string]*connectionState, len(snap.ConnectionRecords))
	maxConnNumber := 0
	for _, record := range snap.ConnectionRecords {
		number, ok := parseConnectionID(record.ID)
		if !ok {
			return ErrBadSnapshot
		}
		if _, exists := conns[record.ID]; exists {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(record.SocketPath) == "" || !validPeer(record.Peer) {
			return ErrBadSnapshot
		}
		if number > maxConnNumber {
			maxConnNumber = number
		}
		conns[record.ID] = &connectionState{
			ID:         record.ID,
			SocketPath: record.SocketPath,
			Peer:       clonePeer(record.Peer),
			Closed:     record.Closed,
		}
	}

	fdByID := make(map[int]*retainedFd, len(snap.DescriptorRecords))
	maxFdID := 0
	for _, record := range snap.DescriptorRecords {
		if record.ID <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := fdByID[record.ID]; exists {
			return ErrBadSnapshot
		}
		conn, exists := conns[record.ConnectionID]
		if !exists || conn.Closed {
			return ErrBadSnapshot
		}
		fd := &retainedFd{
			ID:           record.ID,
			ConnectionID: record.ConnectionID,
			Type:         record.Type,
			OpenFlags:    cloneStrings(record.OpenFlags),
			Node:         record.Node,
		}
		fdByID[record.ID] = fd
		conn.fds = append(conn.fds, fd)
		if record.ID > maxFdID {
			maxFdID = record.ID
		}
	}

	if snap.NextConnectionID <= maxConnNumber || snap.NextConnectionID <= 0 {
		return ErrBadSnapshot
	}
	if snap.NextDescriptorID <= maxFdID || snap.NextDescriptorID <= 0 {
		return ErrBadSnapshot
	}

	if snap.Connections != len(conns) || snap.ActiveConnections != countActive(conns) {
		return ErrBadSnapshot
	}
	if snap.OpenDescriptors != len(fdByID) {
		return ErrBadSnapshot
	}
	if snap.Messages < 0 || snap.Accepted < 0 || snap.Rejected < 0 || snap.ClosedDescriptors < 0 {
		return ErrBadSnapshot
	}
	if snap.Messages != snap.Accepted+snap.Rejected {
		return ErrBadSnapshot
	}

	g.cfg = cloneConfig(snap.Config)
	g.conns = conns
	g.fdByID = fdByID
	g.nextConnectionID = snap.NextConnectionID
	g.nextDescriptorID = snap.NextDescriptorID
	g.messages = snap.Messages
	g.accepted = snap.Accepted
	g.rejected = snap.Rejected
	g.closedDescriptors = snap.ClosedDescriptors
	return nil
}

func (g *UnixFdPassGuard) ensureStateLocked() {
	if g.conns == nil {
		g.conns = make(map[string]*connectionState)
	}
	if g.fdByID == nil {
		g.fdByID = make(map[int]*retainedFd)
	}
	if g.nextConnectionID <= 0 {
		g.nextConnectionID = 1
	}
	if g.nextDescriptorID <= 0 {
		g.nextDescriptorID = 1
	}
}

func validPeer(peer PeerCred) bool {
	return strings.TrimSpace(peer.User) != "" && peer.ProcessID > 0
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func cloneConfig(cfg FdPassConfig) FdPassConfig {
	return FdPassConfig{
		AllowedUsers:             cloneStrings(cfg.AllowedUsers),
		AllowedGroups:            cloneStrings(cfg.AllowedGroups),
		AllowedSocketPaths:       cloneStrings(cfg.AllowedSocketPaths),
		AllowedTypes:             cloneStrings(cfg.AllowedTypes),
		AllowedOpenFlags:         cloneStrings(cfg.AllowedOpenFlags),
		MaxDescriptorsPerMessage: cfg.MaxDescriptorsPerMessage,
		MaxOpenDescriptors:       cfg.MaxOpenDescriptors,
	}
}

func clonePeer(peer PeerCred) PeerCred {
	return PeerCred{
		User:      peer.User,
		Groups:    cloneStrings(peer.Groups),
		ProcessID: peer.ProcessID,
		Image:     peer.Image,
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func parseConnectionID(id string) (int, bool) {
	if !strings.HasPrefix(id, "conn-") {
		return 0, false
	}
	number, err := strconv.Atoi(strings.TrimPrefix(id, "conn-"))
	if err != nil || number <= 0 {
		return 0, false
	}
	return number, true
}

func connectionIDLess(left, right string) bool {
	leftNumber, leftOK := parseConnectionID(left)
	rightNumber, rightOK := parseConnectionID(right)
	if leftOK && rightOK {
		return leftNumber < rightNumber
	}
	return left < right
}

func countActive(conns map[string]*connectionState) int {
	active := 0
	for _, conn := range conns {
		if !conn.Closed {
			active++
		}
	}
	return active
}
