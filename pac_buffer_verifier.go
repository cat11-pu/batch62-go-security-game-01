package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while signing, verifying and mapping PAC credentials.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrKeysNotSet       = errors.New("keys not set")
	ErrSignature        = errors.New("signature mismatch")
	ErrBufferBudget     = errors.New("pac buffer budget exceeded")
	ErrDuplicateBuffer  = errors.New("duplicate pac buffer")
	ErrMissingLogonInfo = errors.New("missing logon info buffer")
	ErrIdentityMismatch = errors.New("upn does not match subject")
	ErrBadSnapshot      = errors.New("malformed pac verifier snapshot")
)

// Buffer kinds understood by the verifier.
const (
	PacLogonInfo = "logon-info"
	PacUPN       = "upn"
	PacGroup     = "group"
)

// PacConfig carries the buffer bounds applied before any identity mapping.
type PacConfig struct {
	MaxBuffers     int `json:"maxBuffers"`
	MaxBufferBytes int `json:"maxBufferBytes"`
	MaxTotalBytes  int `json:"maxTotalBytes"`
}

// PacBuffer is one buffer carried inside a PAC credential.
type PacBuffer struct {
	Kind    string
	Index   int
	Payload []byte
}

// PacTicket is one service credential with its PAC buffers.
type PacTicket struct {
	Subject string
	Service string
	Buffers []PacBuffer
}

// PacSignatures holds the KDC signature and the service signature.
type PacSignatures struct {
	KDC     []byte
	Service []byte
}

// PacIdentity is the identity view derived from a verified credential.
type PacIdentity struct {
	Subject string
	Service string
	UPN     string
	Groups  []string
}

// PacStats reports counters for accepted and rejected credentials.
type PacStats struct {
	Accepted          int `json:"accepted"`
	Rejected          int `json:"rejected"`
	RejectedSignature int `json:"rejectedSignature"`
	RejectedBudget    int `json:"rejectedBudget"`
	RejectedMapping   int `json:"rejectedMapping"`
}

// PacBufferVerifier validates PAC signatures and maps identity fields.
type PacBufferVerifier struct {
	cfg        PacConfig
	kdcKey     []byte
	serviceKey []byte
	keysSet    bool
	stats      PacStats
	mu         sync.Mutex
}

// NewPacBufferVerifier builds an empty verifier with the given bounds.
func NewPacBufferVerifier(cfg PacConfig) *PacBufferVerifier {
	return &PacBufferVerifier{cfg: cfg}
}

// Config returns the buffer bounds the verifier was built with.
func (v *PacBufferVerifier) Config() PacConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// SetKeys installs the KDC and service keys used for signature checks.
func (v *PacBufferVerifier) SetKeys(kdcKey, serviceKey []byte) error {
	if len(kdcKey) == 0 || len(serviceKey) == 0 {
		return ErrInvalidRequest
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.kdcKey = append([]byte(nil), kdcKey...)
	v.serviceKey = append([]byte(nil), serviceKey...)
	v.keysSet = true
	return nil
}

// SignPAC computes both signatures for a credential. It is a construction
// helper used by issuers; it never accepts or rejects a credential.
func (v *PacBufferVerifier) SignPAC(ticket PacTicket) (PacSignatures, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.keysSet {
		return PacSignatures{}, ErrKeysNotSet
	}
	if err := validateTicketShape(ticket); err != nil {
		return PacSignatures{}, err
	}
	if err := v.validateBuffersLocked(ticket.Buffers); err != nil {
		return PacSignatures{}, err
	}
	canonical := canonicalPAC(ticket)
	return PacSignatures{
		KDC:     hmacSum(v.kdcKey, []byte("kdc"), canonical),
		Service: hmacSum(v.serviceKey, []byte("svc"), canonical),
	}, nil
}

// Verify checks both signatures, applies the buffer policy and returns the
// mapped identity. Structural checks, budget adjudication, signature
// verification and mapping all happen inside one critical section so a
// rejection never leaves a partial identity behind.
func (v *PacBufferVerifier) Verify(ticket PacTicket, sig PacSignatures) (PacIdentity, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := validateTicketShape(ticket); err != nil {
		v.recordRejectionLocked(err)
		return PacIdentity{}, err
	}
	if err := v.validateBuffersLocked(ticket.Buffers); err != nil {
		v.recordRejectionLocked(err)
		return PacIdentity{}, err
	}
	if !v.keysSet {
		v.recordRejectionLocked(ErrKeysNotSet)
		return PacIdentity{}, ErrKeysNotSet
	}

	canonical := canonicalPAC(ticket)
	expectedKDC := hmacSum(v.kdcKey, []byte("kdc"), canonical)
	expectedService := hmacSum(v.serviceKey, []byte("svc"), canonical)
	if len(sig.KDC) == 0 || len(sig.Service) == 0 ||
		!hmac.Equal(sig.KDC, expectedKDC) || !hmac.Equal(sig.Service, expectedService) {
		v.recordRejectionLocked(ErrSignature)
		return PacIdentity{}, ErrSignature
	}

	identity, err := mapTicketIdentity(ticket)
	if err != nil {
		v.recordRejectionLocked(err)
		return PacIdentity{}, err
	}
	v.stats.Accepted++
	return identity, nil
}

// ValidateBuffers applies the structural rules and the count and byte bounds
// to a buffer list.
func (v *PacBufferVerifier) ValidateBuffers(buffers []PacBuffer) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.validateBuffersLocked(buffers)
}

// MapIdentity maps a structurally valid ticket to an identity view. It does
// not touch the verifier counters.
func (v *PacBufferVerifier) MapIdentity(ticket PacTicket) (PacIdentity, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := validateTicketShape(ticket); err != nil {
		return PacIdentity{}, err
	}
	if err := v.validateBuffersLocked(ticket.Buffers); err != nil {
		return PacIdentity{}, err
	}
	return mapTicketIdentity(ticket)
}

// Stats returns the accepted and rejected counters.
func (v *PacBufferVerifier) Stats() PacStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stats
}

// Reset clears the counters but keeps the configuration and keys.
func (v *PacBufferVerifier) Reset() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stats = PacStats{}
}

const snapshotKind = "pac-buffer-verifier/v1"

type pacSnapshot struct {
	Kind   string    `json:"kind"`
	Config PacConfig `json:"config"`
	Stats  PacStats  `json:"stats"`
}

// Snapshot exports the configuration and counters.
func (v *PacBufferVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return json.Marshal(pacSnapshot{Kind: snapshotKind, Config: v.cfg, Stats: v.stats})
}

// Restore replaces the configuration and counters from a snapshot. Keys that
// were set before the restore keep working afterwards. A malformed payload
// leaves the current configuration and counters untouched.
func (v *PacBufferVerifier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap pacSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Kind != snapshotKind {
		return ErrBadSnapshot
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = snap.Config
	v.stats = snap.Stats
	return nil
}

// validateTicketShape checks the subject and service identifiers.
func validateTicketShape(ticket PacTicket) error {
	if strings.TrimSpace(ticket.Subject) == "" || strings.TrimSpace(ticket.Service) == "" {
		return ErrInvalidRequest
	}
	return nil
}

// validateBuffersLocked applies structural rules first, then the count and
// byte budgets, then the duplicate rules. Unknown kinds still consume budget.
func (v *PacBufferVerifier) validateBuffersLocked(buffers []PacBuffer) error {
	for _, buf := range buffers {
		if buf.Index < 0 || strings.TrimSpace(buf.Kind) == "" {
			return ErrInvalidRequest
		}
	}
	if len(buffers) > v.cfg.MaxBuffers {
		return ErrBufferBudget
	}
	total := 0
	for _, buf := range buffers {
		if len(buf.Payload) > v.cfg.MaxBufferBytes {
			return ErrBufferBudget
		}
		total += len(buf.Payload)
	}
	if total > v.cfg.MaxTotalBytes {
		return ErrBufferBudget
	}
	seenIndex := make(map[int]struct{}, len(buffers))
	var seenLogon, seenUPN bool
	for _, buf := range buffers {
		if _, dup := seenIndex[buf.Index]; dup {
			return ErrDuplicateBuffer
		}
		seenIndex[buf.Index] = struct{}{}
		switch buf.Kind {
		case PacLogonInfo:
			if seenLogon {
				return ErrDuplicateBuffer
			}
			seenLogon = true
		case PacUPN:
			if seenUPN {
				return ErrDuplicateBuffer
			}
			seenUPN = true
		}
	}
	return nil
}

// sortedBuffers returns the buffers ordered by index so that neither the
// signature nor the identity mapping depends on submission order.
func sortedBuffers(buffers []PacBuffer) []PacBuffer {
	sorted := append([]PacBuffer(nil), buffers...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Index < sorted[j].Index })
	return sorted
}

// canonicalPAC serializes the ticket in a deterministic, order-independent
// form that both signatures cover.
func canonicalPAC(ticket PacTicket) []byte {
	var buf bytes.Buffer
	buf.WriteString(ticket.Subject)
	buf.WriteByte(0)
	buf.WriteString(ticket.Service)
	buf.WriteByte(0)
	for _, b := range sortedBuffers(ticket.Buffers) {
		buf.WriteString(b.Kind)
		buf.WriteByte(0)
		var num [4]byte
		binary.BigEndian.PutUint32(num[:], uint32(int32(b.Index)))
		buf.Write(num[:])
		binary.BigEndian.PutUint32(num[:], uint32(len(b.Payload)))
		buf.Write(num[:])
		buf.Write(b.Payload)
	}
	return buf.Bytes()
}

func hmacSum(key, domain, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(domain)
	mac.Write([]byte{0})
	mac.Write(payload)
	return mac.Sum(nil)
}

// mapTicketIdentity derives the identity view from a validated ticket,
// processing buffers in ascending index order.
func mapTicketIdentity(ticket PacTicket) (PacIdentity, error) {
	identity := PacIdentity{
		Subject: ticket.Subject,
		Service: ticket.Service,
		UPN:     ticket.Subject,
		Groups:  []string{},
	}
	hasLogon := false
	seenGroups := make(map[string]struct{})
	for _, buf := range sortedBuffers(ticket.Buffers) {
		switch buf.Kind {
		case PacLogonInfo:
			hasLogon = true
		case PacUPN:
			upn := string(buf.Payload)
			local := upn
			if at := strings.IndexByte(upn, '@'); at >= 0 {
				local = upn[:at]
			}
			if local != ticket.Subject {
				return PacIdentity{}, ErrIdentityMismatch
			}
			identity.UPN = upn
		case PacGroup:
			name := string(buf.Payload)
			if strings.TrimSpace(name) == "" {
				continue
			}
			if _, dup := seenGroups[name]; dup {
				continue
			}
			seenGroups[name] = struct{}{}
			identity.Groups = append(identity.Groups, name)
		default:
			// Unknown kinds consume budget but never map to identity fields.
		}
	}
	if !hasLogon {
		return PacIdentity{}, ErrMissingLogonInfo
	}
	return identity, nil
}

// recordRejectionLocked classifies a rejection into the stats counters.
func (v *PacBufferVerifier) recordRejectionLocked(err error) {
	v.stats.Rejected++
	switch {
	case errors.Is(err, ErrSignature):
		v.stats.RejectedSignature++
	case errors.Is(err, ErrBufferBudget):
		v.stats.RejectedBudget++
	case errors.Is(err, ErrMissingLogonInfo), errors.Is(err, ErrIdentityMismatch):
		v.stats.RejectedMapping++
	}
}
