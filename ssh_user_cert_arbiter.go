package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while enrolling issuers, revoking certificate serials and
// admitting user certificate sessions.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrIssuerUnknown         = errors.New("issuer unknown")
	ErrIssuerExists          = errors.New("issuer generation already registered")
	ErrIssuerRetired         = errors.New("issuer retired")
	ErrGenerationMismatch    = errors.New("certificate generation mismatch")
	ErrGenerationRegression  = errors.New("issuer generation regression")
	ErrPrincipalNotAllowed   = errors.New("principal not allowed")
	ErrRevocationBudget      = errors.New("revocation set budget exhausted")
	ErrSerialRevoked         = errors.New("certificate serial revoked")
	ErrCertNotYetValid       = errors.New("certificate not yet valid")
	ErrCertExpired           = errors.New("certificate expired")
	ErrMissingCriticalOption = errors.New("missing critical option")
	ErrUnknownCriticalOption = errors.New("unknown critical option")
	ErrAddressMismatch       = errors.New("source address mismatch")
	ErrSessionBudget         = errors.New("session budget exhausted")
	ErrSessionUnknown        = errors.New("session unknown")
	ErrBadSnapshot           = errors.New("malformed certificate snapshot")
)

// SshCertConfig carries the per-issuer revocation bound and the per-principal
// active session bound. Non-positive values mean no bound.
type SshCertConfig struct {
	MaxRevokedPerIssuer     int
	MaxSessionsPerPrincipal int
}

// SshIssuer describes the current generation of one trusted issuer.
type SshIssuer struct {
	IssuerID   string
	Generation int
	Retired    bool
	Principals int
	Revoked    int
}

// SshCert is one user certificate declaration.
type SshCert struct {
	IssuerID        string
	Generation      int
	Serial          int
	Principal       string
	ValidFrom       int64
	ValidUntil      int64
	CriticalOptions map[string]string
}

// SshSessionRequest carries the session facts fixed at admission time.
type SshSessionRequest struct {
	SourceAddress string
}

// SshAdmission is one admitted user certificate session.
type SshAdmission struct {
	SessionID     string
	IssuerID      string
	Generation    int
	Serial        int
	Principal     string
	SourceAddress string
	ForcedCommand string
	CreatedAt     int64
	Active        bool
}

// SshStats reports issuer, revocation and session totals.
type SshStats struct {
	Issuers        int
	RetiredIssuers int
	Admissions     int
	Rejections     int
	Revocations    int
	ActiveSessions int
	Terminated     int
}

const (
	snapshotMagic   = "gsb/batch62-go-safety-net-12/ssh-user-cert-arbiter"
	snapshotVersion = 1

	criticalOptionForceCommand  = "force-command"
	criticalOptionSourceAddress = "source-address"

	sessionIDPrefix = "session-"
)

// generationState holds one registered issuer generation: its principal
// allowlist and its own revocation set. Revocation sets are never shared
// between generations.
type generationState struct {
	generation int
	principals map[string]struct{}
	revoked    map[int]struct{}
}

// issuerState tracks the current generation pointer and the issuer-wide
// retirement flag. Every generation remains readable for cross-generation
// revocation checks even after a newer generation advances.
type issuerState struct {
	id          string
	currentGen  int
	retired     bool
	generations map[int]*generationState
}

type snapshotEnvelope struct {
	Magic        string           `json:"magic"`
	Version      int              `json:"version"`
	Config       SshCertConfig    `json:"config"`
	SessionCount int              `json:"session_count"`
	Counters     snapshotCounters `json:"counters"`
	Issuers      []issuerSnapshot `json:"issuers"`
	Sessions     []SshAdmission   `json:"sessions"`
}

type snapshotCounters struct {
	Admissions  int `json:"admissions"`
	Rejections  int `json:"rejections"`
	Revocations int `json:"revocations"`
	Terminated  int `json:"terminated"`
}

type issuerSnapshot struct {
	ID          string               `json:"id"`
	CurrentGen  int                  `json:"current_generation"`
	Retired     bool                 `json:"retired"`
	Generations []generationSnapshot `json:"generations"`
}

type generationSnapshot struct {
	Generation int      `json:"generation"`
	Principals []string `json:"principals"`
	Revoked    []int    `json:"revoked"`
}

// SshUserCertArbiter owns issuer generations, principal allowlists, revocation
// sets and admitted sessions. Every state transition happens while holding mu,
// so generation advancement, revocation writes and session budget accounting
// are atomic with respect to concurrent admissions and snapshots.
type SshUserCertArbiter struct {
	cfg SshCertConfig
	mu  sync.Mutex

	issuers  map[string]*issuerState
	sessions map[string]SshAdmission

	// sessionCount is the monotonic number of session identifiers minted. It
	// survives snapshots so a restored arbiter never reuses an identifier.
	sessionCount int

	admissions  int
	rejections  int
	revocations int
	terminated  int
}

// NewSshUserCertArbiter builds an empty arbiter with the given limits.
func NewSshUserCertArbiter(cfg SshCertConfig) *SshUserCertArbiter {
	return &SshUserCertArbiter{
		cfg:      cfg,
		issuers:  make(map[string]*issuerState),
		sessions: make(map[string]SshAdmission),
	}
}

// Config returns the limits the arbiter was built with.
func (a *SshUserCertArbiter) Config() SshCertConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterIssuer enrolls a new issuer generation with its principal allowlist.
func (a *SshUserCertArbiter) RegisterIssuer(issuerID string, generation int, principals []string) (SshIssuer, error) {
	if !validRegistration(issuerID, generation, principals) {
		return SshIssuer{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if issuer, ok := a.issuers[issuerID]; ok {
		switch {
		case generation == issuer.currentGen:
			return SshIssuer{}, ErrIssuerExists
		case generation < issuer.currentGen:
			return SshIssuer{}, ErrGenerationRegression
		}
		// Advancing to a higher generation installs the new generation table
		// and moves the current pointer in the same critical section; the
		// older generation and its revocation set stay intact and readable.
		gen := newGenerationState(generation, principals)
		issuer.generations[generation] = gen
		issuer.currentGen = generation
		return a.issuerInfoLocked(issuer), nil
	}

	issuer := &issuerState{
		id:          issuerID,
		currentGen:  generation,
		generations: make(map[int]*generationState),
	}
	issuer.generations[generation] = newGenerationState(generation, principals)
	a.issuers[issuerID] = issuer
	return a.issuerInfoLocked(issuer), nil
}

// RetireIssuer retires every generation of one issuer for new sessions and
// returns the current generation.
func (a *SshUserCertArbiter) RetireIssuer(issuerID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	issuer, ok := a.issuers[issuerID]
	if !ok {
		return 0, ErrIssuerUnknown
	}
	if issuer.retired {
		return 0, ErrIssuerRetired
	}
	issuer.retired = true
	return issuer.currentGen, nil
}

// RevokeSerial adds one certificate serial to the revocation set of one
// issuer generation. Duplicate revocations are idempotent and do not consume
// budget or counter.
func (a *SshUserCertArbiter) RevokeSerial(issuerID string, generation, serial int) error {
	if serial <= 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	issuer, ok := a.issuers[issuerID]
	if !ok {
		return ErrIssuerUnknown
	}
	gen, ok := issuer.generations[generation]
	if !ok {
		return ErrGenerationMismatch
	}
	if _, exists := gen.revoked[serial]; exists {
		return nil
	}
	if a.cfg.MaxRevokedPerIssuer > 0 && len(gen.revoked) >= a.cfg.MaxRevokedPerIssuer {
		return ErrRevocationBudget
	}

	gen.revoked[serial] = struct{}{}
	a.revocations++
	return nil
}

// IssuerInfo returns the current generation of one issuer.
func (a *SshUserCertArbiter) IssuerInfo(issuerID string) (SshIssuer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	issuer, ok := a.issuers[issuerID]
	if !ok {
		return SshIssuer{}, false
	}
	return a.issuerInfoLocked(issuer), true
}

// IsRevoked reports whether one serial is in the revocation set of the named
// issuer generation exactly. Cross-generation aggregation is performed by
// Admit when evaluating a certificate against its own and earlier generations.
func (a *SshUserCertArbiter) IsRevoked(issuerID string, generation, serial int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	issuer, ok := a.issuers[issuerID]
	if !ok {
		return false
	}
	gen, ok := issuer.generations[generation]
	if !ok {
		return false
	}
	_, revoked := gen.revoked[serial]
	return revoked
}

// Admit checks one certificate against the issuer generation, validity window,
// revocation sets and critical options, then creates a session. Every failed
// attempt increments the rejection counter exactly once.
func (a *SshUserCertArbiter) Admit(cert SshCert, req SshSessionRequest, now int64) (SshAdmission, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	admission, err := a.admitLocked(cert, req, now)
	if err != nil {
		a.rejections++
		return SshAdmission{}, err
	}
	return admission, nil
}

// Terminate closes one active session. Terminating an unknown or already
// closed session is ErrSessionUnknown and releases nothing twice.
func (a *SshUserCertArbiter) Terminate(sessionID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, ok := a.sessions[sessionID]
	if !ok || !session.Active {
		return ErrSessionUnknown
	}
	session.Active = false
	a.sessions[sessionID] = session
	a.terminated++
	return nil
}

// LookupSession returns one admitted session record, including a retained
// record whose Active flag is false after termination.
func (a *SshUserCertArbiter) LookupSession(sessionID string) (SshAdmission, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	session, ok := a.sessions[sessionID]
	return session, ok
}

// ActiveSessions counts the active sessions of one principal.
func (a *SshUserCertArbiter) ActiveSessions(principal string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeCountLocked(principal)
}

// Stats reports the accumulated counters.
func (a *SshUserCertArbiter) Stats() SshStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	retiredIssuers := 0
	for _, issuer := range a.issuers {
		if issuer.retired {
			retiredIssuers++
		}
	}
	return SshStats{
		Issuers:        len(a.issuers),
		RetiredIssuers: retiredIssuers,
		Admissions:     a.admissions,
		Rejections:     a.rejections,
		Revocations:    a.revocations,
		ActiveSessions: a.activeTotalLocked(),
		Terminated:     a.terminated,
	}
}

// Snapshot exports issuer generations, revocation sets, sessions and counters
// as one self-describing JSON document.
func (a *SshUserCertArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := snapshotEnvelope{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       a.cfg,
		SessionCount: a.sessionCount,
		Counters: snapshotCounters{
			Admissions:  a.admissions,
			Rejections:  a.rejections,
			Revocations: a.revocations,
			Terminated:  a.terminated,
		},
		Sessions: make([]SshAdmission, 0, len(a.sessions)),
		Issuers:  make([]issuerSnapshot, 0, len(a.issuers)),
	}

	for _, session := range a.sessions {
		snapshot.Sessions = append(snapshot.Sessions, session)
	}
	sort.Slice(snapshot.Sessions, func(i, j int) bool {
		return snapshot.Sessions[i].SessionID < snapshot.Sessions[j].SessionID
	})

	issuerIDs := make([]string, 0, len(a.issuers))
	for issuerID := range a.issuers {
		issuerIDs = append(issuerIDs, issuerID)
	}
	sort.Strings(issuerIDs)
	for _, issuerID := range issuerIDs {
		issuer := a.issuers[issuerID]
		issuerSnap := issuerSnapshot{
			ID:          issuer.id,
			CurrentGen:  issuer.currentGen,
			Retired:     issuer.retired,
			Generations: make([]generationSnapshot, 0, len(issuer.generations)),
		}
		generations := make([]int, 0, len(issuer.generations))
		for generation := range issuer.generations {
			generations = append(generations, generation)
		}
		sort.Ints(generations)
		for _, generation := range generations {
			gen := issuer.generations[generation]
			genSnap := generationSnapshot{Generation: generation}
			for principal := range gen.principals {
				genSnap.Principals = append(genSnap.Principals, principal)
			}
			sort.Strings(genSnap.Principals)
			for serial := range gen.revoked {
				genSnap.Revoked = append(genSnap.Revoked, serial)
			}
			sort.Ints(genSnap.Revoked)
			issuerSnap.Generations = append(issuerSnap.Generations, genSnap)
		}
		snapshot.Issuers = append(snapshot.Issuers, issuerSnap)
	}

	data, err := json.Marshal(&snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal ssh user cert snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot. Malformed or
// foreign payloads return ErrBadSnapshot and leave the live state untouched.
func (a *SshUserCertArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	issuers := make(map[string]*issuerState, len(snapshot.Issuers))
	for _, issuerSnap := range snapshot.Issuers {
		if issuerSnap.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := issuers[issuerSnap.ID]; duplicate {
			return ErrBadSnapshot
		}
		issuer := &issuerState{
			id:          issuerSnap.ID,
			currentGen:  issuerSnap.CurrentGen,
			retired:     issuerSnap.Retired,
			generations: make(map[int]*generationState, len(issuerSnap.Generations)),
		}
		for _, genSnap := range issuerSnap.Generations {
			gen := &generationState{
				generation: genSnap.Generation,
				principals: make(map[string]struct{}, len(genSnap.Principals)),
				revoked:    make(map[int]struct{}, len(genSnap.Revoked)),
			}
			for _, principal := range genSnap.Principals {
				if principal == "" {
					return ErrBadSnapshot
				}
				gen.principals[principal] = struct{}{}
			}
			for _, serial := range genSnap.Revoked {
				gen.revoked[serial] = struct{}{}
			}
			issuer.generations[genSnap.Generation] = gen
		}
		issuers[issuerSnap.ID] = issuer
	}

	sessions := make(map[string]SshAdmission, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		if session.SessionID == "" {
			return ErrBadSnapshot
		}
		sessions[session.SessionID] = session
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = snapshot.Config
	a.issuers = issuers
	a.sessions = sessions
	a.sessionCount = snapshot.SessionCount
	a.admissions = snapshot.Counters.Admissions
	a.rejections = snapshot.Counters.Rejections
	a.revocations = snapshot.Counters.Revocations
	a.terminated = snapshot.Counters.Terminated
	return nil
}

func validRegistration(issuerID string, generation int, principals []string) bool {
	if issuerID == "" || generation <= 0 || len(principals) == 0 {
		return false
	}
	for _, principal := range principals {
		if principal == "" {
			return false
		}
	}
	return true
}

func newGenerationState(generation int, principals []string) *generationState {
	gen := &generationState{
		generation: generation,
		principals: make(map[string]struct{}, len(principals)),
		revoked:    make(map[int]struct{}),
	}
	for _, principal := range principals {
		gen.principals[principal] = struct{}{}
	}
	return gen
}

func (a *SshUserCertArbiter) issuerInfoLocked(issuer *issuerState) SshIssuer {
	info := SshIssuer{
		IssuerID:   issuer.id,
		Generation: issuer.currentGen,
		Retired:    issuer.retired,
	}
	if current, ok := issuer.generations[issuer.currentGen]; ok {
		info.Principals = len(current.principals)
		info.Revoked = len(current.revoked)
	}
	return info
}

func (a *SshUserCertArbiter) activeCountLocked(principal string) int {
	count := 0
	for _, session := range a.sessions {
		if session.Active && session.Principal == principal {
			count++
		}
	}
	return count
}

func (a *SshUserCertArbiter) activeTotalLocked() int {
	count := 0
	for _, session := range a.sessions {
		if session.Active {
			count++
		}
	}
	return count
}

func (a *SshUserCertArbiter) admitLocked(cert SshCert, req SshSessionRequest, now int64) (SshAdmission, error) {
	// Validity window shape: an inverted window is an invalid request rather
	// than a time-based rejection.
	if cert.ValidFrom > cert.ValidUntil {
		return SshAdmission{}, ErrInvalidRequest
	}

	// Critical options: any name outside the two mandated options rejects the
	// whole certificate; the mandated options must each carry a non-empty
	// value. Unknown names are never silently ignored.
	for optionName := range cert.CriticalOptions {
		if optionName != criticalOptionForceCommand && optionName != criticalOptionSourceAddress {
			return SshAdmission{}, ErrUnknownCriticalOption
		}
	}
	forcedCommand := cert.CriticalOptions[criticalOptionForceCommand]
	certSourceAddress := cert.CriticalOptions[criticalOptionSourceAddress]
	if forcedCommand == "" || certSourceAddress == "" {
		return SshAdmission{}, ErrMissingCriticalOption
	}

	// Issuer trust state: unknown issuer, retired issuer, then generation.
	issuer, ok := a.issuers[cert.IssuerID]
	if !ok {
		return SshAdmission{}, ErrIssuerUnknown
	}
	if issuer.retired {
		return SshAdmission{}, ErrIssuerRetired
	}
	if cert.Generation != issuer.currentGen {
		return SshAdmission{}, ErrGenerationMismatch
	}
	currentGeneration := issuer.generations[issuer.currentGen]

	// Principal must be on the allowlist registered for this generation.
	if _, allowed := currentGeneration.principals[cert.Principal]; !allowed {
		return SshAdmission{}, ErrPrincipalNotAllowed
	}

	// Logical-time validity window; both endpoints are inclusive. A timestamp
	// equal to ValidUntil is still valid (the closing-edge off-by-one).
	if now < cert.ValidFrom {
		return SshAdmission{}, ErrCertNotYetValid
	}
	if now > cert.ValidUntil {
		return SshAdmission{}, ErrCertExpired
	}

	// Revocation is cumulative over the certified generation and every earlier
	// generation. Revocations recorded only in a later generation never flow
	// backwards.
	for generation, gen := range issuer.generations {
		if generation > cert.Generation {
			continue
		}
		if _, revoked := gen.revoked[cert.Serial]; revoked {
			return SshAdmission{}, ErrSerialRevoked
		}
	}

	// The request source address must match the address frozen in the cert's
	// source-address critical option. This check precedes budget consumption.
	if req.SourceAddress != certSourceAddress {
		return SshAdmission{}, ErrAddressMismatch
	}

	// Per-principal active session cap. The count and the subsequent insertion
	// happen in the same locked section, so at most MaxSessionsPerPrincipal
	// sessions can ever succeed concurrently.
	if a.cfg.MaxSessionsPerPrincipal > 0 &&
		a.activeCountLocked(cert.Principal) >= a.cfg.MaxSessionsPerPrincipal {
		return SshAdmission{}, ErrSessionBudget
	}

	// Mint a fresh identifier and freeze the admission facts. Forced command,
	// source address and principal are copied into the session record and are
	// never mutated by later rotation, retirement or revocation.
	a.sessionCount++
	admission := SshAdmission{
		SessionID:     fmt.Sprintf("%s%d", sessionIDPrefix, a.sessionCount),
		IssuerID:      cert.IssuerID,
		Generation:    cert.Generation,
		Serial:        cert.Serial,
		Principal:     cert.Principal,
		SourceAddress: certSourceAddress,
		ForcedCommand: forcedCommand,
		CreatedAt:     now,
		Active:        true,
	}
	a.sessions[admission.SessionID] = admission
	a.admissions++
	return admission, nil
}
