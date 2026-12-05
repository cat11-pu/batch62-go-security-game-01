package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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

type credentialState struct {
	secret        string
	authenticated bool
	challenge     *Challenge
}

// ConnectTunnelAuth owns credential secrets, challenges, the target allow
// list and the open tunnels.
type ConnectTunnelAuth struct {
	cfg TunnelConfig
	mu  sync.Mutex

	credentials map[string]*credentialState
	targets     map[string]struct{}
	tunnels     map[string]*Tunnel
	// openByCred maps credentialID -> target -> tunnelID for open tunnels.
	openByCred    map[string]map[string]string
	closedCount   int
	nextChallenge int
	nextTunnel    int
}

// NewConnectTunnelAuth builds an empty tunnel guard with the given bound.
func NewConnectTunnelAuth(cfg TunnelConfig) *ConnectTunnelAuth {
	return &ConnectTunnelAuth{
		cfg:         cfg,
		credentials: make(map[string]*credentialState),
		targets:     make(map[string]struct{}),
		tunnels:     make(map[string]*Tunnel),
		openByCred:  make(map[string]map[string]string),
	}
}

// Config returns the tunnel bound the guard was built with.
func (a *ConnectTunnelAuth) Config() TunnelConfig {
	return a.cfg
}

// AddCredential registers one credential and its secret.
func (a *ConnectTunnelAuth) AddCredential(credentialID, secret string) error {
	if strings.TrimSpace(credentialID) == "" || strings.TrimSpace(secret) == "" {
		return ErrInvalidCredential
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.credentials[credentialID]; ok {
		return ErrCredentialExists
	}
	a.credentials[credentialID] = &credentialState{secret: secret}
	return nil
}

// AddTarget admits one tunnel target.
func (a *ConnectTunnelAuth) AddTarget(target string) error {
	if strings.TrimSpace(target) == "" {
		return ErrInvalidTarget
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.targets[target] = struct{}{}
	return nil
}

// RemoveTarget drops one tunnel target.
func (a *ConnectTunnelAuth) RemoveTarget(target string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.targets[target]; !ok {
		return ErrTargetUnknown
	}
	delete(a.targets, target)
	return nil
}

// Challenge issues the current authentication challenge for a credential.
func (a *ConnectTunnelAuth) Challenge(credentialID string) (Challenge, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.credentials[credentialID]
	if !ok {
		return Challenge{}, ErrCredentialUnknown
	}
	a.nextChallenge++
	challenge := Challenge{
		ChallengeID:  fmt.Sprintf("challenge-%d", a.nextChallenge),
		CredentialID: credentialID,
		Nonce:        newNonce(),
	}
	cred.challenge = &challenge
	cred.authenticated = false
	return challenge, nil
}

// Authenticate answers the current challenge with the credential proof.
func (a *ConnectTunnelAuth) Authenticate(credentialID, challengeID, proof string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.credentials[credentialID]
	if !ok {
		return ErrCredentialUnknown
	}
	if cred.challenge == nil || cred.challenge.ChallengeID != challengeID {
		return ErrChallengeStale
	}
	if proof != cred.secret {
		return ErrBadProof
	}
	cred.challenge = nil
	cred.authenticated = true
	return nil
}

// OpenTunnel establishes a tunnel to an admitted target.
func (a *ConnectTunnelAuth) OpenTunnel(credentialID, target string) (Tunnel, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.credentials[credentialID]
	if !ok || !cred.authenticated {
		return Tunnel{}, ErrNotAuthenticated
	}
	if _, ok := a.targets[target]; !ok {
		return Tunnel{}, ErrTargetDenied
	}
	if byTarget, ok := a.openByCred[credentialID]; ok {
		if tunnelID, ok := byTarget[target]; ok {
			if tunnel, ok := a.tunnels[tunnelID]; ok && tunnel.Open {
				return *tunnel, nil
			}
		}
	}
	if a.cfg.MaxParallelTunnels > 0 && a.openCountLocked(credentialID) >= a.cfg.MaxParallelTunnels {
		return Tunnel{}, ErrTunnelBudget
	}
	a.nextTunnel++
	tunnel := &Tunnel{
		TunnelID:     fmt.Sprintf("tunnel-%d", a.nextTunnel),
		CredentialID: credentialID,
		Target:       target,
		Open:         true,
	}
	a.tunnels[tunnel.TunnelID] = tunnel
	if a.openByCred[credentialID] == nil {
		a.openByCred[credentialID] = make(map[string]string)
	}
	a.openByCred[credentialID][target] = tunnel.TunnelID
	return *tunnel, nil
}

// CloseTunnel closes one tunnel.
func (a *ConnectTunnelAuth) CloseTunnel(tunnelID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	tunnel, ok := a.tunnels[tunnelID]
	if !ok {
		return ErrTunnelUnknown
	}
	if !tunnel.Open {
		return nil
	}
	tunnel.Open = false
	a.closedCount++
	if byTarget, ok := a.openByCred[tunnel.CredentialID]; ok {
		delete(byTarget, tunnel.Target)
		if len(byTarget) == 0 {
			delete(a.openByCred, tunnel.CredentialID)
		}
	}
	return nil
}

// TunnelByID returns one tunnel state.
func (a *ConnectTunnelAuth) TunnelByID(tunnelID string) (Tunnel, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tunnel, ok := a.tunnels[tunnelID]
	if !ok {
		return Tunnel{}, false
	}
	return *tunnel, true
}

// CredentialState returns one credential's state.
func (a *ConnectTunnelAuth) CredentialState(credentialID string) (CredentialInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.credentials[credentialID]
	if !ok {
		return CredentialInfo{}, false
	}
	return CredentialInfo{
		CredentialID:  credentialID,
		Authenticated: cred.authenticated,
		OpenTunnels:   a.openCountLocked(credentialID),
	}, true
}

// RevokeCredential closes all tunnels of a credential and clears its
// authentication.
func (a *ConnectTunnelAuth) RevokeCredential(credentialID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.credentials[credentialID]
	if !ok {
		return ErrCredentialUnknown
	}
	cred.authenticated = false
	cred.challenge = nil
	for target, tunnelID := range a.openByCred[credentialID] {
		if tunnel, ok := a.tunnels[tunnelID]; ok && tunnel.Open {
			tunnel.Open = false
			a.closedCount++
		}
		_ = target
	}
	delete(a.openByCred, credentialID)
	return nil
}

// Stats reports credentials, targets and tunnels.
func (a *ConnectTunnelAuth) Stats() TunnelStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

func (a *ConnectTunnelAuth) statsLocked() TunnelStats {
	stats := TunnelStats{
		Credentials:   len(a.credentials),
		Targets:       len(a.targets),
		ClosedTunnels: a.closedCount,
	}
	for _, cred := range a.credentials {
		if cred.authenticated {
			stats.Authenticated++
		}
	}
	for _, tunnel := range a.tunnels {
		if tunnel.Open {
			stats.OpenTunnels++
		}
	}
	return stats
}

func (a *ConnectTunnelAuth) openCountLocked(credentialID string) int {
	return len(a.openByCred[credentialID])
}

func newNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "nonce"
	}
	return hex.EncodeToString(buf)
}

const snapshotVersion = 1

type snapshotCredential struct {
	CredentialID  string `json:"credential_id"`
	Secret        string `json:"secret"`
	Authenticated bool   `json:"authenticated"`
}

type snapshotTunnel struct {
	TunnelID     string `json:"tunnel_id"`
	CredentialID string `json:"credential_id"`
	Target       string `json:"target"`
	Open         bool   `json:"open"`
}

type snapshot struct {
	Version       int                  `json:"version"`
	Credentials   []snapshotCredential `json:"credentials"`
	Targets       []string             `json:"targets"`
	Tunnels       []snapshotTunnel     `json:"tunnels"`
	ClosedTunnels int                  `json:"closed_tunnels"`
	NextChallenge int                  `json:"next_challenge"`
	NextTunnel    int                  `json:"next_tunnel"`
}

// Snapshot exports credentials, targets, open tunnels and counters.
func (a *ConnectTunnelAuth) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := snapshot{
		Version:       snapshotVersion,
		Targets:       make([]string, 0, len(a.targets)),
		ClosedTunnels: a.closedCount,
		NextChallenge: a.nextChallenge,
		NextTunnel:    a.nextTunnel,
	}
	for id, cred := range a.credentials {
		snap.Credentials = append(snap.Credentials, snapshotCredential{
			CredentialID:  id,
			Secret:        cred.secret,
			Authenticated: cred.authenticated,
		})
	}
	for target := range a.targets {
		snap.Targets = append(snap.Targets, target)
	}
	for _, tunnel := range a.tunnels {
		snap.Tunnels = append(snap.Tunnels, snapshotTunnel{
			TunnelID:     tunnel.TunnelID,
			CredentialID: tunnel.CredentialID,
			Target:       tunnel.Target,
			Open:         tunnel.Open,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole tunnel guard state from a snapshot.
func (a *ConnectTunnelAuth) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	credentials := make(map[string]*credentialState, len(snap.Credentials))
	for _, entry := range snap.Credentials {
		if entry.CredentialID == "" {
			return ErrBadSnapshot
		}
		if _, ok := credentials[entry.CredentialID]; ok {
			return ErrBadSnapshot
		}
		credentials[entry.CredentialID] = &credentialState{
			secret:        entry.Secret,
			authenticated: entry.Authenticated,
		}
	}
	targets := make(map[string]struct{}, len(snap.Targets))
	for _, target := range snap.Targets {
		targets[target] = struct{}{}
	}
	tunnels := make(map[string]*Tunnel, len(snap.Tunnels))
	openByCred := make(map[string]map[string]string)
	for _, entry := range snap.Tunnels {
		if entry.TunnelID == "" {
			return ErrBadSnapshot
		}
		if _, ok := tunnels[entry.TunnelID]; ok {
			return ErrBadSnapshot
		}
		if _, ok := credentials[entry.CredentialID]; !ok {
			return ErrBadSnapshot
		}
		tunnel := &Tunnel{
			TunnelID:     entry.TunnelID,
			CredentialID: entry.CredentialID,
			Target:       entry.Target,
			Open:         entry.Open,
		}
		tunnels[tunnel.TunnelID] = tunnel
		if tunnel.Open {
			if openByCred[tunnel.CredentialID] == nil {
				openByCred[tunnel.CredentialID] = make(map[string]string)
			}
			if _, ok := openByCred[tunnel.CredentialID][tunnel.Target]; ok {
				return ErrBadSnapshot
			}
			openByCred[tunnel.CredentialID][tunnel.Target] = tunnel.TunnelID
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.credentials = credentials
	a.targets = targets
	a.tunnels = tunnels
	a.openByCred = openByCred
	a.closedCount = snap.ClosedTunnels
	a.nextChallenge = snap.NextChallenge
	a.nextTunnel = snap.NextTunnel
	return nil
}
