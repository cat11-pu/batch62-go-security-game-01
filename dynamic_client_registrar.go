package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while verifying software statements and registering callers.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrNoTrustKey           = errors.New("no trust key configured")
	ErrUnknownKey           = errors.New("trust key unknown")
	ErrBadSignature         = errors.New("software statement signature mismatch")
	ErrStatementNotYetValid = errors.New("software statement not yet valid")
	ErrStatementExpired     = errors.New("software statement expired")
	ErrInvalidRedirect      = errors.New("invalid redirect uri")
	ErrRedirectBudget       = errors.New("redirect uri budget exhausted")
	ErrClientNotFound       = errors.New("client not found")
	ErrClientDisabled       = errors.New("client disabled")
	ErrSoftwareKeyConflict  = errors.New("software statement key conflict")
	ErrBadSnapshot          = errors.New("malformed registrar snapshot")
)

const (
	statusRegistered = "registered"
	statusRestricted = "restricted"
	statusDisabled   = "disabled"

	clientIDPrefix = "client-"

	snapshotFormat  = "gsb/batch62-go-safety-auth-05/dynamic-client-registrar"
	snapshotVersion = 1
)

// RegistrarConfig carries the redirect URI budget and the accepted schemes.
// An empty scheme list accepts only https.
type RegistrarConfig struct {
	MaxRedirectURIs int
	AllowedSchemes  []string
}

// SoftwareStatement is the signed declaration submitted for dynamic
// registration.
type SoftwareStatement struct {
	SoftwareID   string
	RedirectURIs []string
	KeyID        string
	IssuedAt     time.Time
	ExpiresAt    time.Time
	Signature    []byte
}

// ClientMetadata is one registered caller entry.
type ClientMetadata struct {
	ClientID     string
	SoftwareID   string
	RedirectURIs []string
	KeyID        string
	Status       string
	Revision     int
}

// RegistrarStats reports registered callers by status.
type RegistrarStats struct {
	Clients    int
	Registered int
	Restricted int
	Disabled   int
	Rejected   int
}

// clientRecord is the mutable internal form of one caller entry.
type clientRecord struct {
	ClientID     string
	SoftwareID   string
	RedirectURIs []string
	KeyID        string
	Status       string
	Revision     int
}

func (rec *clientRecord) metadata() ClientMetadata {
	return ClientMetadata{
		ClientID:     rec.ClientID,
		SoftwareID:   rec.SoftwareID,
		RedirectURIs: cloneStrings(rec.RedirectURIs),
		KeyID:        rec.KeyID,
		Status:       rec.Status,
		Revision:     rec.Revision,
	}
}

// snapshotClient is the persisted form of one caller record.
type snapshotClient struct {
	ClientID     string   `json:"clientId"`
	SoftwareID   string   `json:"softwareId"`
	RedirectURIs []string `json:"redirectUris"`
	KeyID        string   `json:"keyId"`
	Status       string   `json:"status"`
	Revision     int      `json:"revision"`
}

// snapshotData is the versioned envelope written by Snapshot and read by
// Restore.
type snapshotData struct {
	Format   string            `json:"format"`
	Version  int               `json:"version"`
	Config   RegistrarConfig   `json:"config"`
	Now      time.Time         `json:"now"`
	Keys     map[string][]byte `json:"keys"`
	Clients  []snapshotClient  `json:"clients"`
	Software map[string]string `json:"software"`
	Seq      uint64            `json:"seq"`
	Rejected int               `json:"rejected"`
}

// DynamicClientRegistrar owns trust keys, software statement verification and
// the caller records created from accepted statements.
type DynamicClientRegistrar struct {
	cfg       RegistrarConfig
	now       time.Time
	mu        sync.Mutex
	keys      map[string][]byte
	clients   map[string]*clientRecord
	software  map[string]string
	clientSeq uint64
	rejected  int
}

// NewDynamicClientRegistrar builds an empty registrar with the given limits.
func NewDynamicClientRegistrar(cfg RegistrarConfig) *DynamicClientRegistrar {
	return &DynamicClientRegistrar{
		cfg:      cloneConfig(cfg),
		keys:     make(map[string][]byte),
		clients:  make(map[string]*clientRecord),
		software: make(map[string]string),
	}
}

// Config returns the limits the registrar was built with.
func (r *DynamicClientRegistrar) Config() RegistrarConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneConfig(r.cfg)
}

// SetNow moves the module clock used for statement validity.
func (r *DynamicClientRegistrar) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// SetTrustKey installs or replaces one trust key.
func (r *DynamicClientRegistrar) SetTrustKey(keyID string, key []byte) error {
	if strings.TrimSpace(keyID) == "" || len(key) == 0 {
		return ErrInvalidRequest
	}
	keyCopy := append([]byte(nil), key...)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys == nil {
		r.keys = make(map[string][]byte)
	}
	r.keys[keyID] = keyCopy
	return nil
}

// VerifyStatement checks the statement signature and its validity window.
func (r *DynamicClientRegistrar) VerifyStatement(statement SoftwareStatement) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.verifyLocked(statement)
}

// Register verifies one statement and converges it onto one caller record by
// software identifier.
func (r *DynamicClientRegistrar) Register(statement SoftwareStatement) (ClientMetadata, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.verifyLocked(statement); err != nil {
		r.rejected++
		return ClientMetadata{}, err
	}

	if clientID, exists := r.software[statement.SoftwareID]; exists {
		existing := r.clients[clientID]
		if existing.KeyID != statement.KeyID {
			r.rejected++
			return ClientMetadata{}, ErrSoftwareKeyConflict
		}
		return existing.metadata(), nil
	}

	record := &clientRecord{
		ClientID:     r.nextClientIDLocked(),
		SoftwareID:   statement.SoftwareID,
		RedirectURIs: cloneStrings(statement.RedirectURIs),
		KeyID:        statement.KeyID,
		Status:       statusRegistered,
		Revision:     1,
	}
	r.clients[record.ClientID] = record
	r.software[record.SoftwareID] = record.ClientID
	return record.metadata(), nil
}

// Lookup returns one caller record by caller identifier.
func (r *DynamicClientRegistrar) Lookup(clientID string) (ClientMetadata, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.clients[clientID]
	if !ok {
		return ClientMetadata{}, false
	}
	return record.metadata(), true
}

// LookupBySoftware returns one caller record by software identifier.
func (r *DynamicClientRegistrar) LookupBySoftware(softwareID string) (ClientMetadata, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	clientID, ok := r.software[softwareID]
	if !ok {
		return ClientMetadata{}, false
	}
	return r.clients[clientID].metadata(), true
}

// Restrict moves one caller into the restricted state.
func (r *DynamicClientRegistrar) Restrict(clientID string) (ClientMetadata, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.clients[clientID]
	if !ok {
		return ClientMetadata{}, ErrClientNotFound
	}
	switch record.Status {
	case statusRestricted:
		return record.metadata(), nil
	case statusDisabled:
		return ClientMetadata{}, ErrClientDisabled
	case statusRegistered:
		record.Status = statusRestricted
		record.Revision++
		return record.metadata(), nil
	default:
		return ClientMetadata{}, ErrClientNotFound
	}
}

// Disable moves one caller into the disabled state.
func (r *DynamicClientRegistrar) Disable(clientID string) (ClientMetadata, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.clients[clientID]
	if !ok {
		return ClientMetadata{}, ErrClientNotFound
	}
	switch record.Status {
	case statusDisabled:
		return record.metadata(), nil
	case statusRegistered, statusRestricted:
		record.Status = statusDisabled
		record.Revision++
		return record.metadata(), nil
	default:
		return ClientMetadata{}, ErrClientNotFound
	}
}

// Stats reports callers by status.
func (r *DynamicClientRegistrar) Stats() RegistrarStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := RegistrarStats{
		Clients:  len(r.clients),
		Rejected: r.rejected,
	}
	for _, record := range r.clients {
		switch record.Status {
		case statusRegistered:
			stats.Registered++
		case statusRestricted:
			stats.Restricted++
		case statusDisabled:
			stats.Disabled++
		}
	}
	return stats
}

// Snapshot exports trust keys, caller records and the software index.
func (r *DynamicClientRegistrar) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotData{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   cloneConfig(r.cfg),
		Now:      r.now,
		Keys:     make(map[string][]byte, len(r.keys)),
		Clients:  make([]snapshotClient, 0, len(r.clients)),
		Software: make(map[string]string, len(r.software)),
		Seq:      r.clientSeq,
		Rejected: r.rejected,
	}
	for keyID, key := range r.keys {
		snapshot.Keys[keyID] = append([]byte(nil), key...)
	}
	for _, record := range r.clients {
		snapshot.Clients = append(snapshot.Clients, snapshotClient{
			ClientID:     record.ClientID,
			SoftwareID:   record.SoftwareID,
			RedirectURIs: cloneStrings(record.RedirectURIs),
			KeyID:        record.KeyID,
			Status:       record.Status,
			Revision:     record.Revision,
		})
	}
	for softwareID, clientID := range r.software {
		snapshot.Software[softwareID] = clientID
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal registrar snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole registrar state from a snapshot. A payload that
// is empty or not a recognized snapshot leaves the current state untouched.
func (r *DynamicClientRegistrar) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	keys := make(map[string][]byte, len(snapshot.Keys))
	for keyID, key := range snapshot.Keys {
		keys[keyID] = append([]byte(nil), key...)
	}
	clients := make(map[string]*clientRecord, len(snapshot.Clients))
	for _, saved := range snapshot.Clients {
		clients[saved.ClientID] = &clientRecord{
			ClientID:     saved.ClientID,
			SoftwareID:   saved.SoftwareID,
			RedirectURIs: cloneStrings(saved.RedirectURIs),
			KeyID:        saved.KeyID,
			Status:       saved.Status,
			Revision:     saved.Revision,
		}
	}
	software := make(map[string]string, len(snapshot.Software))
	for softwareID, clientID := range snapshot.Software {
		software[softwareID] = clientID
	}
	sequence := snapshot.Seq
	if sequence < uint64(len(clients)) {
		sequence = uint64(len(clients))
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = cloneConfig(snapshot.Config)
	r.now = snapshot.Now
	r.keys = keys
	r.clients = clients
	r.software = software
	r.clientSeq = sequence
	r.rejected = snapshot.Rejected
	return nil
}

// verifyLocked runs the complete fail-closed statement pipeline. The caller
// must hold r.mu.
func (r *DynamicClientRegistrar) verifyLocked(statement SoftwareStatement) error {
	if strings.TrimSpace(statement.SoftwareID) == "" {
		return ErrInvalidRequest
	}
	if len(r.keys) == 0 {
		return ErrNoTrustKey
	}
	key, known := r.keys[statement.KeyID]
	if !known {
		return ErrUnknownKey
	}
	if !signatureMatches(statement, key) {
		return ErrBadSignature
	}
	if statement.IssuedAt.After(r.now) {
		return ErrStatementNotYetValid
	}
	if statement.ExpiresAt.Before(r.now) {
		return ErrStatementExpired
	}
	if err := validateRedirectURIs(statement.RedirectURIs, r.cfg.AllowedSchemes); err != nil {
		return err
	}
	if r.cfg.MaxRedirectURIs > 0 && len(statement.RedirectURIs) > r.cfg.MaxRedirectURIs {
		return ErrRedirectBudget
	}
	return nil
}

// signatureMatches reproduces the canonical statement payload and checks the
// HMAC-SHA256 tag in constant time.
func signatureMatches(statement SoftwareStatement, key []byte) bool {
	payload := strings.Join([]string{
		statement.SoftwareID,
		strings.Join(statement.RedirectURIs, "\n"),
		statement.KeyID,
		strconv.FormatInt(statement.IssuedAt.Unix(), 10),
		strconv.FormatInt(statement.ExpiresAt.Unix(), 10),
	}, "\n")
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	expected := mac.Sum(nil)
	return hmac.Equal(statement.Signature, expected)
}

// validateRedirectURIs enforces presence, parseability, host shape, userinfo
// and fragment absence, the scheme allow-list and the host-form bans.
func validateRedirectURIs(redirectURIs []string, allowedSchemes []string) error {
	if len(redirectURIs) == 0 {
		return ErrInvalidRedirect
	}

	allowed := make(map[string]struct{})
	if len(allowedSchemes) == 0 {
		allowed["https"] = struct{}{}
	} else {
		for _, scheme := range allowedSchemes {
			if normalized := strings.ToLower(strings.TrimSpace(scheme)); normalized != "" {
				allowed[normalized] = struct{}{}
			}
		}
	}

	for _, rawURI := range redirectURIs {
		if strings.TrimSpace(rawURI) == "" {
			return ErrInvalidRedirect
		}
		parsed, err := url.Parse(rawURI)
		if err != nil {
			return ErrInvalidRedirect
		}
		if parsed.Host == "" || parsed.User != nil {
			return ErrInvalidRedirect
		}
		if strings.Contains(rawURI, "#") || parsed.Fragment != "" || parsed.RawFragment != "" {
			return ErrInvalidRedirect
		}
		if strings.Contains(parsed.Host, "*") || strings.HasPrefix(parsed.Host, ".") {
			return ErrInvalidRedirect
		}
		if _, ok := allowed[strings.ToLower(parsed.Scheme)]; !ok {
			return ErrInvalidRedirect
		}
	}
	return nil
}

// nextClientIDLocked allocates a process-unique caller identifier. The
// caller must hold r.mu.
func (r *DynamicClientRegistrar) nextClientIDLocked() string {
	for {
		r.clientSeq++
		clientID := clientIDPrefix + strconv.FormatUint(r.clientSeq, 10)
		if _, taken := r.clients[clientID]; !taken {
			return clientID
		}
	}
}

func validateSnapshot(snapshot *snapshotData) error {
	for keyID, key := range snapshot.Keys {
		if strings.TrimSpace(keyID) == "" || len(key) == 0 {
			return ErrBadSnapshot
		}
	}

	clientsByID := make(map[string]snapshotClient, len(snapshot.Clients))
	for _, saved := range snapshot.Clients {
		if saved.ClientID == "" || saved.SoftwareID == "" || saved.KeyID == "" {
			return ErrBadSnapshot
		}
		if saved.Revision < 1 || len(saved.RedirectURIs) == 0 {
			return ErrBadSnapshot
		}
		switch saved.Status {
		case statusRegistered, statusRestricted, statusDisabled:
		default:
			return ErrBadSnapshot
		}
		if _, duplicate := clientsByID[saved.ClientID]; duplicate {
			return ErrBadSnapshot
		}
		clientsByID[saved.ClientID] = saved
	}

	for softwareID, clientID := range snapshot.Software {
		if strings.TrimSpace(softwareID) == "" {
			return ErrBadSnapshot
		}
		saved, ok := clientsByID[clientID]
		if !ok || saved.SoftwareID != softwareID {
			return ErrBadSnapshot
		}
	}
	for _, saved := range snapshot.Clients {
		if snapshot.Software[saved.SoftwareID] != saved.ClientID {
			return ErrBadSnapshot
		}
	}
	return nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneConfig(cfg RegistrarConfig) RegistrarConfig {
	cfg.AllowedSchemes = cloneStrings(cfg.AllowedSchemes)
	return cfg
}
