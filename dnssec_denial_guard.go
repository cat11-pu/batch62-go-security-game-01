package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading denial chains and verifying denial proofs.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrZoneUnknown     = errors.New("zone unknown")
	ErrChainBudget     = errors.New("denial chain budget exhausted")
	ErrDuplicateOwner  = errors.New("duplicate chain owner")
	ErrMixedChain      = errors.New("mixed nsec and nsec3 records")
	ErrInvalidInterval = errors.New("empty chain interval")
	ErrNameExists      = errors.New("name and type exist")
	ErrWildcardExists  = errors.New("wildcard owner exists")
	ErrChainBroken     = errors.New("denial chain broken")
	ErrOptOutAmbiguous = errors.New("opt-out interval cannot prove a delegation")
	ErrBadSnapshot     = errors.New("malformed denial snapshot")
)

// DenialConfig carries the bound on the number of records kept for one zone.
// A non-positive value means no bound.
type DenialConfig struct {
	MaxChainRecords int
}

// DenialRecord is one NSEC or NSEC3 record of a zone denial chain. NSEC records
// carry owner and next names; NSEC3 records carry hashed owner and next labels.
type DenialRecord struct {
	Owner      string
	Next       string
	Types      []string
	NSEC3      bool
	OptOut     bool
	Salt       string
	Iterations int
}

// DenialQuery asks whether one name and type can be denied. NSEC3 chains use
// HashedName and WildcardHash instead of the plain names.
type DenialQuery struct {
	Zone         string
	Name         string
	Type         string
	HashedName   string
	Wildcard     string
	WildcardHash string
}

// DenialVerdict reports the denial decision for one query.
type DenialVerdict struct {
	Zone   string
	Name   string
	Type   string
	Denied bool
	Reason string
	Epoch  int
	OptOut bool
}

// DenialStats reports chain and query counters.
type DenialStats struct {
	Zones    int
	Loads    int
	Queries  int
	Denied   int
	Nodata   int
	Nxdomain int
	Broken   int
	Rejected int
}

// DnssecDenialGuard owns one loaded denial chain per zone and verifies denial
// queries against the chain of the queried zone.
type DnssecDenialGuard struct {
	cfg DenialConfig
	mu  sync.Mutex
}

// NewDnssecDenialGuard builds an empty guard with the given limits.
func NewDnssecDenialGuard(cfg DenialConfig) *DnssecDenialGuard {
	return &DnssecDenialGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *DnssecDenialGuard) Config() DenialConfig {
	return g.cfg
}

// LoadChain validates and replaces the denial chain of one zone, returning the
// zone epoch.
func (g *DnssecDenialGuard) LoadChain(zone string, records []DenialRecord) (int, error) {
	return 0, errNotImplemented
}

// ChainEpoch returns the epoch of one loaded chain.
func (g *DnssecDenialGuard) ChainEpoch(zone string) (int, bool) {
	return 0, false
}

// ChainSize returns the number of records in one loaded chain.
func (g *DnssecDenialGuard) ChainSize(zone string) int {
	return 0
}

// Verify decides one denial query against the chain of its zone.
func (g *DnssecDenialGuard) Verify(query DenialQuery) (DenialVerdict, error) {
	return DenialVerdict{}, errNotImplemented
}

// Stats reports the accumulated counters.
func (g *DnssecDenialGuard) Stats() DenialStats {
	return DenialStats{}
}

// ResetStats clears the accumulated counters and keeps the loaded chains.
func (g *DnssecDenialGuard) ResetStats() {
}

// Snapshot exports chains, epochs and counters.
func (g *DnssecDenialGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *DnssecDenialGuard) Restore(data []byte) error {
	return errNotImplemented
}
