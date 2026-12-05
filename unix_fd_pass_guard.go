package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// UnixFdPassGuard owns peer credentials, connections, admitted descriptors and
// the per-process descriptor budget.
type UnixFdPassGuard struct {
	cfg FdPassConfig
	mu  sync.Mutex
}

// NewUnixFdPassGuard builds an empty guard with the given policy.
func NewUnixFdPassGuard(cfg FdPassConfig) *UnixFdPassGuard {
	return &UnixFdPassGuard{cfg: cfg}
}

// Config returns the policy the guard was built with.
func (g *UnixFdPassGuard) Config() FdPassConfig {
	return g.cfg
}

// Connect establishes one local connection and fixes the peer credentials.
func (g *UnixFdPassGuard) Connect(socketPath string, peer PeerCred) (string, error) {
	return "", errNotImplemented
}

// Refresh replaces the peer credentials of one connection after the peer
// executes a new image.
func (g *UnixFdPassGuard) Refresh(connID string, peer PeerCred) error {
	return errNotImplemented
}

// Receive adjudicates all descriptors of one message.
func (g *UnixFdPassGuard) Receive(connID string, descriptors []DescriptorSpec) (PassResult, error) {
	return PassResult{}, errNotImplemented
}

// Received returns the descriptors retained for one connection.
func (g *UnixFdPassGuard) Received(connID string) ([]ReceivedFd, error) {
	return nil, errNotImplemented
}

// LookupConnection returns one connection record.
func (g *UnixFdPassGuard) LookupConnection(connID string) (ConnectionInfo, bool) {
	return ConnectionInfo{}, false
}

// CloseDescriptor releases one retained descriptor.
func (g *UnixFdPassGuard) CloseDescriptor(fdID int) error {
	return errNotImplemented
}

// CloseConnection closes one connection and releases all of its descriptors.
func (g *UnixFdPassGuard) CloseConnection(connID string) error {
	return errNotImplemented
}

// Stats reports connection, message and descriptor counters.
func (g *UnixFdPassGuard) Stats() FdPassStats {
	return FdPassStats{}
}

// Snapshot exports connections, peer credentials, retained descriptors and
// counters.
func (g *UnixFdPassGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *UnixFdPassGuard) Restore(data []byte) error {
	return errNotImplemented
}
