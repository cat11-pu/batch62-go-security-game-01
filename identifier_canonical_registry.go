package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// IdentifierStats reports the current registry occupancy.
type IdentifierStats struct {
	Tenants   int
	Records   int
	Reserved  int
	Confirmed int
	Rejected  int
}

// IdentifierCanonicalRegistry owns normalized identifiers, their reserved
// claims and the explicit arbitration outcome.
type IdentifierCanonicalRegistry struct {
	cfg CanonicalConfig
	mu  sync.Mutex
}

// Normalize applies the shared compatibility fold used by both registration
// and login.
func Normalize(raw string) (string, error) {
	return "", errNotImplemented
}

// NewIdentifierCanonicalRegistry builds an empty registry with the given
// bound.
func NewIdentifierCanonicalRegistry(cfg CanonicalConfig) *IdentifierCanonicalRegistry {
	return &IdentifierCanonicalRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *IdentifierCanonicalRegistry) Config() CanonicalConfig {
	return r.cfg
}

// Register claims one raw identifier for a principal inside one tenant.
func (r *IdentifierCanonicalRegistry) Register(tenant, raw, principal string) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Confirm resolves a reserved or disputed record in favor of one claimant.
func (r *IdentifierCanonicalRegistry) Confirm(tenant, canonical, principal string) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Reject retires one record that must never resolve.
func (r *IdentifierCanonicalRegistry) Reject(tenant, canonical string) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Resolve returns the confirmed record for one raw login identifier.
func (r *IdentifierCanonicalRegistry) Resolve(tenant, raw string) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Lookup returns the record for one raw identifier regardless of status.
func (r *IdentifierCanonicalRegistry) Lookup(tenant, raw string) (IdentifierRecord, bool) {
	return IdentifierRecord{}, false
}

// Claimants returns the pending arbitration claimants of one canonical form.
func (r *IdentifierCanonicalRegistry) Claimants(tenant, canonical string) []string {
	return nil
}

// Stats reports records by status.
func (r *IdentifierCanonicalRegistry) Stats() IdentifierStats {
	return IdentifierStats{}
}

// Snapshot exports every tenant record and its arbitration state.
func (r *IdentifierCanonicalRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *IdentifierCanonicalRegistry) Restore(data []byte) error {
	return errNotImplemented
}
