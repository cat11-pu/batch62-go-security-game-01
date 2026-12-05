package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Errors reported by identifier normalization and record arbitration.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrInvalidIdentifier   = errors.New("invalid identifier")
	ErrIdentifierTooLong   = errors.New("identifier too long")
	ErrIdentifierCollision = errors.New("identifier collision")
	ErrIdentifierTaken     = errors.New("identifier already taken")
	ErrNotClaimant         = errors.New("not an arbitration claimant")
	ErrIdentifierReserved  = errors.New("identifier is reserved")
	ErrIdentifierRejected  = errors.New("identifier rejected")
	ErrIdentifierUnknown   = errors.New("identifier unknown")
	ErrRecordConfirmed     = errors.New("identifier already confirmed")
	ErrBadSnapshot         = errors.New("malformed identifier snapshot")
)

const (
	recordStatusReserved   = "reserved"
	recordStatusDisputed   = "disputed"
	recordStatusConfirmed  = "confirmed"
	recordStatusRejected   = "rejected"
	registrySnapshotMagic  = "gsb/identifier-canonical-registry"
	registrySnapshotFormat = 1
)

// CanonicalConfig carries the byte bound applied after normalization. A
// non-positive value means no bound.
type CanonicalConfig struct {
	MaxIdentifierBytes int
}

// IdentifierRecord is one normalized identifier owned by one tenant.
type IdentifierRecord struct {
	Tenant    string
	Canonical string
	Status    string
	Holder    string
	RawForms  []string
	Revision  int
}

// IdentifierStats reports the current registry occupancy. Reserved includes
// both a new reservation and a reservation that is disputed.
type IdentifierStats struct {
	Tenants   int
	Records   int
	Reserved  int
	Confirmed int
	Rejected  int
}

type identifierRecordState struct {
	record    IdentifierRecord
	claimants []string
}

// IdentifierCanonicalRegistry owns normalized identifiers, their reserved
// claims and the explicit arbitration outcome.
type IdentifierCanonicalRegistry struct {
	cfg CanonicalConfig
	mu  sync.RWMutex

	records map[string]map[string]*identifierRecordState
}

type snapshotEnvelope struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Payload json.RawMessage `json:"payload"`
}

type snapshotPayload struct {
	Config  CanonicalConfig  `json:"config"`
	Records []snapshotRecord `json:"records"`
}

type snapshotRecord struct {
	Tenant    string   `json:"tenant"`
	Canonical string   `json:"canonical"`
	Status    string   `json:"status"`
	Holder    string   `json:"holder"`
	RawForms  []string `json:"raw_forms"`
	Revision  int      `json:"revision"`
	Claimants []string `json:"claimants"`
}

// Normalize applies the shared compatibility fold used by both registration
// and login.
func Normalize(raw string) (string, error) {
	var folded strings.Builder
	folded.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r >= '\uFF01' && r <= '\uFF5E':
			r -= 0xFEE0
		case r == '\u3000':
			r = ' '
		case r == '\u3002' || r == '\uFF61':
			r = '.'
		case isZeroWidthRune(r):
			continue
		}
		folded.WriteRune(r)
	}

	canonical := strings.TrimSpace(strings.ToLower(folded.String()))
	if canonical == "" {
		return "", ErrInvalidIdentifier
	}
	for _, r := range canonical {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrInvalidIdentifier
		}
	}
	return canonical, nil
}

func isZeroWidthRune(r rune) bool {
	if r == '\u034F' || unicode.Is(unicode.Cf, r) {
		return true
	}
	return r >= '\uFE00' && r <= '\uFE0F'
}

func normalizeWithLimit(raw string, maxBytes int) (string, error) {
	canonical, err := Normalize(raw)
	if err != nil {
		return "", err
	}
	if maxBytes > 0 && len(canonical) > maxBytes {
		return "", ErrIdentifierTooLong
	}
	return canonical, nil
}

// NewIdentifierCanonicalRegistry builds an empty registry with the given
// bound.
func NewIdentifierCanonicalRegistry(cfg CanonicalConfig) *IdentifierCanonicalRegistry {
	return &IdentifierCanonicalRegistry{
		cfg:     cfg,
		records: make(map[string]map[string]*identifierRecordState),
	}
}

// Config returns the limits the registry was built with.
func (r *IdentifierCanonicalRegistry) Config() CanonicalConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// Register claims one raw identifier for a principal inside one tenant.
func (r *IdentifierCanonicalRegistry) Register(tenant, raw, principal string) (IdentifierRecord, error) {
	if blank(tenant) || blank(principal) {
		return IdentifierRecord{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initializeLocked()

	canonical, err := normalizeWithLimit(raw, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return IdentifierRecord{}, err
	}

	tenantRecords := r.records[tenant]
	state, ok := tenantRecords[canonical]
	if !ok {
		state = &identifierRecordState{
			record: IdentifierRecord{
				Tenant:    tenant,
				Canonical: canonical,
				Status:    recordStatusReserved,
				Holder:    principal,
				RawForms:  []string{raw},
				Revision:  1,
			},
			claimants: []string{principal},
		}
		if tenantRecords == nil {
			tenantRecords = make(map[string]*identifierRecordState)
			r.records[tenant] = tenantRecords
		}
		tenantRecords[canonical] = state
		return cloneRecord(state.record), nil
	}

	switch state.record.Status {
	case recordStatusRejected:
		return cloneRecord(state.record), ErrIdentifierRejected
	case recordStatusConfirmed:
		if state.record.Holder != principal {
			return cloneRecord(state.record), ErrIdentifierTaken
		}
		if !containsString(state.record.RawForms, raw) {
			state.record.RawForms = append(state.record.RawForms, raw)
			state.record.Revision++
		}
		return cloneRecord(state.record), nil
	}

	if containsString(state.claimants, principal) {
		if !containsString(state.record.RawForms, raw) {
			state.record.RawForms = append(state.record.RawForms, raw)
			state.record.Revision++
		}
		return cloneRecord(state.record), nil
	}

	state.claimants = append(state.claimants, principal)
	if !containsString(state.record.RawForms, raw) {
		state.record.RawForms = append(state.record.RawForms, raw)
	}
	state.record.Status = recordStatusDisputed
	state.record.Revision++
	return cloneRecord(state.record), ErrIdentifierCollision
}

// Confirm resolves a reserved or disputed record in favor of one claimant.
func (r *IdentifierCanonicalRegistry) Confirm(tenant, canonical, principal string) (IdentifierRecord, error) {
	if blank(tenant) || blank(principal) {
		return IdentifierRecord{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initializeLocked()

	canonical, err := normalizeWithLimit(canonical, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return IdentifierRecord{}, err
	}
	state, ok := r.findLocked(tenant, canonical)
	if !ok {
		return IdentifierRecord{}, ErrIdentifierUnknown
	}

	switch state.record.Status {
	case recordStatusRejected:
		return cloneRecord(state.record), ErrIdentifierRejected
	case recordStatusConfirmed:
		if state.record.Holder != principal {
			return cloneRecord(state.record), ErrIdentifierTaken
		}
		return cloneRecord(state.record), nil
	}

	if !containsString(state.claimants, principal) {
		return cloneRecord(state.record), ErrNotClaimant
	}

	state.record.Status = recordStatusConfirmed
	state.record.Holder = principal
	state.record.Revision++
	state.claimants = nil
	return cloneRecord(state.record), nil
}

// Reject retires one record that must never resolve.
func (r *IdentifierCanonicalRegistry) Reject(tenant, canonical string) (IdentifierRecord, error) {
	if blank(tenant) {
		return IdentifierRecord{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initializeLocked()

	canonical, err := normalizeWithLimit(canonical, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return IdentifierRecord{}, err
	}
	state, ok := r.findLocked(tenant, canonical)
	if !ok {
		return IdentifierRecord{}, ErrIdentifierUnknown
	}

	switch state.record.Status {
	case recordStatusConfirmed:
		return cloneRecord(state.record), ErrRecordConfirmed
	case recordStatusRejected:
		return cloneRecord(state.record), nil
	}

	state.record.Status = recordStatusRejected
	state.record.Revision++
	state.claimants = nil
	return cloneRecord(state.record), nil
}

// Resolve returns the confirmed record for one raw login identifier.
func (r *IdentifierCanonicalRegistry) Resolve(tenant, raw string) (IdentifierRecord, error) {
	if blank(tenant) {
		return IdentifierRecord{}, ErrInvalidRequest
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	canonical, err := normalizeWithLimit(raw, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return IdentifierRecord{}, err
	}
	state, ok := r.findLocked(tenant, canonical)
	if !ok {
		return IdentifierRecord{}, ErrIdentifierUnknown
	}
	if state.record.Status == recordStatusConfirmed {
		return cloneRecord(state.record), nil
	}
	if state.record.Status == recordStatusRejected {
		return cloneRecord(state.record), ErrIdentifierRejected
	}
	return cloneRecord(state.record), ErrIdentifierReserved
}

// Lookup returns the record for one raw identifier regardless of status.
func (r *IdentifierCanonicalRegistry) Lookup(tenant, raw string) (IdentifierRecord, bool) {
	if blank(tenant) {
		return IdentifierRecord{}, false
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	canonical, err := normalizeWithLimit(raw, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return IdentifierRecord{}, false
	}
	state, ok := r.findLocked(tenant, canonical)
	if !ok {
		return IdentifierRecord{}, false
	}
	return cloneRecord(state.record), true
}

// Claimants returns the pending arbitration claimants of one canonical form.
func (r *IdentifierCanonicalRegistry) Claimants(tenant, canonical string) []string {
	if blank(tenant) {
		return nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	canonical, err := normalizeWithLimit(canonical, r.cfg.MaxIdentifierBytes)
	if err != nil {
		return nil
	}
	state, ok := r.findLocked(tenant, canonical)
	if !ok || len(state.claimants) == 0 {
		return nil
	}
	return append([]string(nil), state.claimants...)
}

// Stats reports records by status.
func (r *IdentifierCanonicalRegistry) Stats() IdentifierStats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := IdentifierStats{}
	for _, tenantRecords := range r.records {
		if len(tenantRecords) > 0 {
			stats.Tenants++
		}
		for _, state := range tenantRecords {
			stats.Records++
			switch state.record.Status {
			case recordStatusReserved, recordStatusDisputed:
				stats.Reserved++
			case recordStatusConfirmed:
				stats.Confirmed++
			case recordStatusRejected:
				stats.Rejected++
			}
		}
	}
	return stats
}

// Snapshot exports every tenant record and its arbitration state.
func (r *IdentifierCanonicalRegistry) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	payload := snapshotPayload{
		Config:  r.cfg,
		Records: make([]snapshotRecord, 0, countRecords(r.records)),
	}
	for _, tenantRecords := range r.records {
		for _, state := range tenantRecords {
			payload.Records = append(payload.Records, snapshotRecord{
				Tenant:    state.record.Tenant,
				Canonical: state.record.Canonical,
				Status:    state.record.Status,
				Holder:    state.record.Holder,
				RawForms:  append([]string(nil), state.record.RawForms...),
				Revision:  state.record.Revision,
				Claimants: append([]string(nil), state.claimants...),
			})
		}
	}
	sort.Slice(payload.Records, func(i, j int) bool {
		if payload.Records[i].Tenant != payload.Records[j].Tenant {
			return payload.Records[i].Tenant < payload.Records[j].Tenant
		}
		return payload.Records[i].Canonical < payload.Records[j].Canonical
	})

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return json.Marshal(snapshotEnvelope{
		Magic:   registrySnapshotMagic,
		Version: registrySnapshotFormat,
		Payload: rawPayload,
	})
}

// Restore replaces the whole registry state from a snapshot.
func (r *IdentifierCanonicalRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != registrySnapshotMagic || envelope.Version != registrySnapshotFormat || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := decodeStrict(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	restored, err := buildRestoredRecords(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = payload.Config
	r.records = restored
	return nil
}

func buildRestoredRecords(payload snapshotPayload) (map[string]map[string]*identifierRecordState, error) {
	records := make(map[string]map[string]*identifierRecordState)
	for _, sr := range payload.Records {
		if blank(sr.Tenant) || sr.Canonical == "" || blank(sr.Holder) || sr.Revision < 1 {
			return nil, ErrBadSnapshot
		}
		normalized, err := normalizeWithLimit(sr.Canonical, payload.Config.MaxIdentifierBytes)
		if err != nil || normalized != sr.Canonical {
			return nil, ErrBadSnapshot
		}
		if len(sr.RawForms) == 0 {
			return nil, ErrBadSnapshot
		}
		for _, raw := range sr.RawForms {
			form, formErr := normalizeWithLimit(raw, payload.Config.MaxIdentifierBytes)
			if formErr != nil || form != sr.Canonical {
				return nil, ErrBadSnapshot
			}
		}

		tenantRecords := records[sr.Tenant]
		if tenantRecords == nil {
			tenantRecords = make(map[string]*identifierRecordState)
			records[sr.Tenant] = tenantRecords
		}
		if _, exists := tenantRecords[sr.Canonical]; exists {
			return nil, ErrBadSnapshot
		}
		if err := validateSnapshotStatus(sr); err != nil {
			return nil, ErrBadSnapshot
		}

		tenantRecords[sr.Canonical] = &identifierRecordState{
			record: IdentifierRecord{
				Tenant:    sr.Tenant,
				Canonical: sr.Canonical,
				Status:    sr.Status,
				Holder:    sr.Holder,
				RawForms:  append([]string(nil), sr.RawForms...),
				Revision:  sr.Revision,
			},
			claimants: append([]string(nil), sr.Claimants...),
		}
	}
	return records, nil
}

func validateSnapshotStatus(sr snapshotRecord) error {
	switch sr.Status {
	case recordStatusReserved:
		if len(sr.Claimants) == 0 || !containsString(sr.Claimants, sr.Holder) {
			return ErrBadSnapshot
		}
	case recordStatusDisputed:
		if len(sr.Claimants) < 2 || !containsString(sr.Claimants, sr.Holder) {
			return ErrBadSnapshot
		}
	case recordStatusConfirmed, recordStatusRejected:
		if len(sr.Claimants) != 0 {
			return ErrBadSnapshot
		}
	default:
		return ErrBadSnapshot
	}
	return nil
}

func decodeStrict(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	return nil
}

func (r *IdentifierCanonicalRegistry) initializeLocked() {
	if r.records == nil {
		r.records = make(map[string]map[string]*identifierRecordState)
	}
}

func (r *IdentifierCanonicalRegistry) findLocked(tenant, canonical string) (*identifierRecordState, bool) {
	tenantRecords := r.records[tenant]
	if tenantRecords == nil {
		return nil, false
	}
	state, ok := tenantRecords[canonical]
	return state, ok
}

func cloneRecord(record IdentifierRecord) IdentifierRecord {
	record.RawForms = append([]string(nil), record.RawForms...)
	return record
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func countRecords(records map[string]map[string]*identifierRecordState) int {
	total := 0
	for _, tenantRecords := range records {
		total += len(tenantRecords)
	}
	return total
}
