package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while authenticating credentials and opening tunnels.
var (
	ErrInvalidCredential = errors.New("invalid credential")
	ErrCredentialExists  = errors.New("credential already exists")
	ErrCredentialUnknown = errors.New("credential unknown")
	ErrInvalidTarget     = errors.New("invalid target")
	ErrTargetUnknown     = errors.New("target unknown")
	ErrChallengeStale    = errors.New("challenge stale")
	ErrBadProof          = errors.New("proof mismatch")
	ErrNotAuthenticated  = errors.New("credential not authenticated")
	ErrTargetDenied      = errors.New("target not allowed")
	ErrTunnelBudget      = errors.New("tunnel budget exhausted")
	ErrTunnelUnknown     = errors.New("tunnel unknown")
	ErrBadSnapshot       = errors.New("malformed tunnel snapshot")
)

// TunnelConfig carries the bound on parallel tunnels per credential. A
// non-positive value means no bound.
type TunnelConfig struct {
	MaxParallelTunnels int
}

// CredentialInfo reports one credential's authentication and tunnel state.
type CredentialInfo struct {
	CredentialID  string
	Authenticated bool
	OpenTunnels   int
}

// Challenge is one outstanding authentication challenge.
type Challenge struct {
	ChallengeID  string
	CredentialID string
	Nonce        string
}

// Tunnel is one forward proxy tunnel.
type Tunnel struct {
	TunnelID     string
	CredentialID string
	Target       string
	Open         bool
}

// TunnelStats reports credentials, targets and tunnels.
type TunnelStats struct {
	Credentials   int
	Authenticated int
	Targets       int
	OpenTunnels   int
	ClosedTunnels int
}

// ConnectTunnelAuth owns credential secrets, challenges, the target allow
// list and the open tunnels.
type ConnectTunnelAuth struct {
	cfg TunnelConfig
	mu  sync.Mutex
}

// NewConnectTunnelAuth builds an empty tunnel guard with the given bound.
func NewConnectTunnelAuth(cfg TunnelConfig) *ConnectTunnelAuth {
	return &ConnectTunnelAuth{cfg: cfg}
}

// Config returns the tunnel bound the guard was built with.
func (a *ConnectTunnelAuth) Config() TunnelConfig {
	return a.cfg
}

// AddCredential registers one credential and its secret.
func (a *ConnectTunnelAuth) AddCredential(credentialID, secret string) error {
	return errNotImplemented
}

// AddTarget admits one tunnel target.
func (a *ConnectTunnelAuth) AddTarget(target string) error {
	return errNotImplemented
}

// RemoveTarget drops one tunnel target.
func (a *ConnectTunnelAuth) RemoveTarget(target string) error {
	return errNotImplemented
}

// Challenge issues the current authentication challenge for a credential.
func (a *ConnectTunnelAuth) Challenge(credentialID string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// Authenticate answers the current challenge with the credential proof.
func (a *ConnectTunnelAuth) Authenticate(credentialID, challengeID, proof string) error {
	return errNotImplemented
}

// OpenTunnel establishes a tunnel to an admitted target.
func (a *ConnectTunnelAuth) OpenTunnel(credentialID, target string) (Tunnel, error) {
	return Tunnel{}, errNotImplemented
}

// CloseTunnel closes one tunnel.
func (a *ConnectTunnelAuth) CloseTunnel(tunnelID string) error {
	return errNotImplemented
}

// TunnelByID returns one tunnel state.
func (a *ConnectTunnelAuth) TunnelByID(tunnelID string) (Tunnel, bool) {
	return Tunnel{}, false
}

// CredentialState returns one credential's state.
func (a *ConnectTunnelAuth) CredentialState(credentialID string) (CredentialInfo, bool) {
	return CredentialInfo{}, false
}

// RevokeCredential closes all tunnels of a credential and clears its
// authentication.
func (a *ConnectTunnelAuth) RevokeCredential(credentialID string) error {
	return errNotImplemented
}

// Stats reports credentials, targets and tunnels.
func (a *ConnectTunnelAuth) Stats() TunnelStats {
	return TunnelStats{}
}

// Snapshot exports credentials, targets, open tunnels and counters.
func (a *ConnectTunnelAuth) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tunnel guard state from a snapshot.
func (a *ConnectTunnelAuth) Restore(data []byte) error {
	return errNotImplemented
}
