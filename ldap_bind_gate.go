package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Errors reported while opening connections, binding and following referrals.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidDN          = errors.New("invalid distinguished name")
	ErrPasswordPolicy     = errors.New("password policy violation")
	ErrAccountExists      = errors.New("account already exists")
	ErrConnectionExists   = errors.New("connection already exists")
	ErrConnectionNotFound = errors.New("connection not found")
	ErrConnectionClosed   = errors.New("connection closed")
	ErrTransportRequired  = errors.New("transport protection required")
	ErrAnonymousBind      = errors.New("anonymous bind refused")
	ErrAlreadyBound       = errors.New("connection already bound")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrAttemptBudget      = errors.New("bind attempt budget exhausted")
	ErrReferralMismatch   = errors.New("referral target mismatch")
	ErrReferralNotAllowed = errors.New("referral target not allowed")
	ErrReferralLoop       = errors.New("referral loop")
	ErrReferralLimit      = errors.New("referral limit reached")
	ErrBadSnapshot        = errors.New("malformed bind gate snapshot")
)

const (
	snapshotMagic   = "ldap-bind-gate"
	snapshotVersion = 1
)

// BindConfig carries the password policy, attempt bound, referral hosts and
// the local host name used for loop detection.
type BindConfig struct {
	MinPasswordLen       int
	MaxPasswordLen       int
	MaxBindAttempts      int
	AllowedReferralHosts []string
	LocalHost            string
}

// BindRequest is one simple or SASL bind attempt.
type BindRequest struct {
	DN        string
	Password  string
	Mechanism string
}

// BindResult reports a successful bind or the referral to follow.
type BindResult struct {
	DN           string
	Bound        bool
	ReferralHost string
}

// BindStats reports bind, rejection, referral and close counters.
type BindStats struct {
	Bound     int `json:"bound"`
	Rejected  int `json:"rejected"`
	Referrals int `json:"referrals"`
	Closed    int `json:"closed"`
}

type directoryAccount struct {
	Digest       [32]byte `json:"digest"`
	ReferralHost string   `json:"referralHost"`
}

type bindConn struct {
	Protected        bool   `json:"protected"`
	Closed           bool   `json:"closed"`
	Attempts         int    `json:"attempts"`
	BoundDN          string `json:"boundDN"`
	PendingReferral  string `json:"pendingReferral"`
	PendingDN        string `json:"pendingDN"`
	ReferralFollowed bool   `json:"referralFollowed"`
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum [32]byte        `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotPayload struct {
	Config      BindConfig                  `json:"config"`
	Accounts    map[string]directoryAccount `json:"accounts"`
	Connections map[string]*bindConn        `json:"connections"`
	Stats       BindStats                   `json:"stats"`
}

// LdapBindGate owns directory entries, connection state and bind decisions.
type LdapBindGate struct {
	cfg      BindConfig
	accounts map[string]directoryAccount
	conns    map[string]*bindConn
	stats    BindStats
	mu       sync.Mutex
}

// NewLdapBindGate builds an empty gate with the given configuration.
func NewLdapBindGate(cfg BindConfig) *LdapBindGate {
	return &LdapBindGate{
		cfg:      cloneBindConfig(cfg),
		accounts: make(map[string]directoryAccount),
		conns:    make(map[string]*bindConn),
	}
}

// Config returns the configuration the gate was built with.
func (g *LdapBindGate) Config() BindConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneBindConfig(g.cfg)
}

// NormalizeDN lowercases attribute types and values and collapses whitespace.
func (g *LdapBindGate) NormalizeDN(dn string) (string, error) {
	return normalizeDN(dn)
}

func normalizeDN(dn string) (string, error) {
	parts := strings.Split(dn, ",")
	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.Count(part, "=") != 1 {
			return "", ErrInvalidDN
		}
		attr, value, _ := strings.Cut(part, "=")
		attr = canonicalDNField(attr)
		value = canonicalDNField(value)
		if attr == "" || value == "" {
			return "", ErrInvalidDN
		}
		normalized = append(normalized, attr+"="+value)
	}
	if len(normalized) == 0 {
		return "", ErrInvalidDN
	}
	return strings.Join(normalized, ","), nil
}

func canonicalDNField(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// RegisterAccount stores one account using its normalized DN and a digest of
// the password.
func (g *LdapBindGate) RegisterAccount(dn, password string) error {
	normalized, err := normalizeDN(dn)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.accounts[normalized]; exists {
		return ErrAccountExists
	}
	if len(password) < g.cfg.MinPasswordLen || len(password) > g.cfg.MaxPasswordLen {
		return ErrPasswordPolicy
	}

	g.accounts[normalized] = directoryAccount{Digest: sha256.Sum256([]byte(password))}
	return nil
}

// RegisterReferral stores one DN that refers clients to another host.
func (g *LdapBindGate) RegisterReferral(dn, targetHost string) error {
	normalized, err := normalizeDN(dn)
	if err != nil {
		return err
	}
	targetHost = strings.TrimSpace(targetHost)
	if targetHost == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.accounts[normalized]; exists {
		return ErrAccountExists
	}
	g.accounts[normalized] = directoryAccount{ReferralHost: targetHost}
	return nil
}

// OpenConnection creates one connection in the unprotected state.
func (g *LdapBindGate) OpenConnection(connID string) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.conns[connID]; exists {
		return ErrConnectionExists
	}
	g.conns[connID] = &bindConn{}
	return nil
}

// NegotiateProtection marks one connection as transport protected.
func (g *LdapBindGate) NegotiateProtection(connID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, exists := g.conns[connID]
	if !exists {
		return ErrConnectionNotFound
	}
	if conn.Closed {
		return ErrConnectionClosed
	}
	conn.Protected = true
	return nil
}

// Bind attempts a simple or SASL bind on an existing connection.
func (g *LdapBindGate) Bind(connID string, req BindRequest) (BindResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, exists := g.conns[connID]
	if !exists {
		return BindResult{}, ErrConnectionNotFound
	}
	if conn.Closed {
		return BindResult{}, ErrConnectionClosed
	}
	if !conn.Protected {
		g.stats.Rejected++
		g.closeConnLocked(conn)
		return BindResult{}, ErrTransportRequired
	}

	mechanism := strings.ToLower(strings.TrimSpace(req.Mechanism))
	if mechanism != "simple" && mechanism != "sasl" {
		g.stats.Rejected++
		return BindResult{}, ErrInvalidRequest
	}
	if strings.TrimSpace(req.DN) == "" || strings.TrimSpace(req.Password) == "" {
		g.stats.Rejected++
		return BindResult{}, ErrAnonymousBind
	}

	normalized, err := normalizeDN(req.DN)
	if err != nil {
		g.stats.Rejected++
		return BindResult{}, err
	}

	if conn.BoundDN != "" {
		if conn.BoundDN == normalized {
			return BindResult{DN: normalized, Bound: true}, nil
		}
		g.stats.Rejected++
		return BindResult{}, ErrAlreadyBound
	}

	account, exists := g.accounts[normalized]
	if exists && account.ReferralHost != "" {
		conn.PendingReferral = account.ReferralHost
		conn.PendingDN = normalized
		g.stats.Referrals++
		return BindResult{DN: normalized, ReferralHost: account.ReferralHost}, nil
	}

	if !exists {
		return g.rejectCredentialsLocked(conn)
	}

	digest := sha256.Sum256([]byte(req.Password))
	if subtle.ConstantTimeCompare(digest[:], account.Digest[:]) != 1 {
		return g.rejectCredentialsLocked(conn)
	}

	conn.BoundDN = normalized
	conn.PendingReferral = ""
	conn.PendingDN = ""
	g.stats.Bound++
	return BindResult{DN: normalized, Bound: true}, nil
}

func (g *LdapBindGate) rejectCredentialsLocked(conn *bindConn) (BindResult, error) {
	g.stats.Rejected++
	conn.Attempts++

	maxAttempts := g.cfg.MaxBindAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if conn.Attempts >= maxAttempts {
		g.closeConnLocked(conn)
		return BindResult{}, ErrAttemptBudget
	}
	return BindResult{}, ErrInvalidCredentials
}

// FollowReferral follows the pending referral of one connection at most once.
func (g *LdapBindGate) FollowReferral(connID, targetHost string) (BindResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, exists := g.conns[connID]
	if !exists {
		return BindResult{}, ErrConnectionNotFound
	}
	if conn.Closed {
		return BindResult{}, ErrConnectionClosed
	}
	if conn.ReferralFollowed {
		g.stats.Rejected++
		return BindResult{}, ErrReferralLimit
	}

	pending := strings.TrimSpace(conn.PendingReferral)
	if pending == "" {
		g.stats.Rejected++
		return BindResult{}, ErrReferralMismatch
	}

	target := strings.TrimSpace(targetHost)
	if canonicalHost(target) != canonicalHost(pending) {
		g.stats.Rejected++
		return BindResult{}, ErrReferralMismatch
	}
	if canonicalHost(target) == canonicalHost(g.cfg.LocalHost) {
		g.stats.Rejected++
		return BindResult{}, ErrReferralLoop
	}
	if !g.referralHostAllowed(target) {
		g.stats.Rejected++
		return BindResult{}, ErrReferralNotAllowed
	}
	if conn.PendingDN == "" {
		g.stats.Rejected++
		return BindResult{}, ErrReferralMismatch
	}

	conn.ReferralFollowed = true
	conn.BoundDN = conn.PendingDN
	conn.PendingReferral = ""
	conn.PendingDN = ""
	g.stats.Bound++
	return BindResult{DN: conn.BoundDN, Bound: true}, nil
}

func (g *LdapBindGate) referralHostAllowed(host string) bool {
	host = canonicalHost(host)
	for _, allowed := range g.cfg.AllowedReferralHosts {
		if canonicalHost(allowed) == host {
			return true
		}
	}
	return false
}

func canonicalHost(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

// CloseConnection closes one connection; closing twice is accepted.
func (g *LdapBindGate) CloseConnection(connID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, exists := g.conns[connID]
	if !exists {
		return ErrConnectionNotFound
	}
	g.closeConnLocked(conn)
	return nil
}

func (g *LdapBindGate) closeConnLocked(conn *bindConn) {
	if conn.Closed {
		return
	}
	conn.Closed = true
	g.stats.Closed++
}

// Stats returns the bind, rejection, referral and close counters.
func (g *LdapBindGate) Stats() BindStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Reset clears connections and counters but keeps accounts and configuration.
func (g *LdapBindGate) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conns = make(map[string]*bindConn)
	g.stats = BindStats{}
}

// Snapshot exports configuration, accounts, connection state and counters.
func (g *LdapBindGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload, err := json.Marshal(snapshotPayload{
		Config:      cloneBindConfig(g.cfg),
		Accounts:    g.accounts,
		Connections: g.conns,
		Stats:       g.stats,
	})
	if err != nil {
		return nil, err
	}

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: sha256.Sum256(payload),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// Restore replaces accounts, connection state and counters from a snapshot.
func (g *LdapBindGate) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	actualChecksum := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(actualChecksum[:], envelope.Checksum[:]) != 1 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := decodeStrict(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Accounts == nil || payload.Connections == nil {
		return ErrBadSnapshot
	}
	for _, conn := range payload.Connections {
		if conn == nil {
			return ErrBadSnapshot
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = cloneBindConfig(payload.Config)
	g.accounts = payload.Accounts
	g.conns = payload.Connections
	g.stats = payload.Stats
	return nil
}

func decodeStrict(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing snapshot data")
		}
		return err
	}
	return nil
}

func cloneBindConfig(cfg BindConfig) BindConfig {
	if cfg.AllowedReferralHosts != nil {
		hosts := make([]string, len(cfg.AllowedReferralHosts))
		copy(hosts, cfg.AllowedReferralHosts)
		cfg.AllowedReferralHosts = hosts
	}
	return cfg
}
