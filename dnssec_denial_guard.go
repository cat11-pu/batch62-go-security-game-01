package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/dnssec-denial-guard"
	snapshotVersion = 1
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

type zoneChain struct {
	epoch   int
	nsec3   bool
	records []DenialRecord
}

// DnssecDenialGuard owns one loaded denial chain per zone and verifies denial
// queries against the chain of the queried zone.
type DnssecDenialGuard struct {
	cfg   DenialConfig
	mu    sync.Mutex
	zones map[string]*zoneChain
	stats DenialStats
}

// NewDnssecDenialGuard builds an empty guard with the given limits.
func NewDnssecDenialGuard(cfg DenialConfig) *DnssecDenialGuard {
	return &DnssecDenialGuard{
		cfg:   cfg,
		zones: make(map[string]*zoneChain),
	}
}

// Config returns the limits the guard was built with.
func (g *DnssecDenialGuard) Config() DenialConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// LoadChain validates and replaces the denial chain of one zone, returning the
// zone epoch.
func (g *DnssecDenialGuard) LoadChain(zone string, records []DenialRecord) (int, error) {
	zone = normalizeName(zone)
	if zone == "" || len(records) == 0 {
		return 0, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	candidate, nsec3, err := buildChain(records, g.cfg.MaxChainRecords)
	if err != nil {
		return 0, err
	}

	nextEpoch := 1
	if current, ok := g.zones[zone]; ok {
		nextEpoch = current.epoch + 1
	}
	g.zones[zone] = &zoneChain{
		epoch:   nextEpoch,
		nsec3:   nsec3,
		records: candidate,
	}
	g.stats.Loads++
	return nextEpoch, nil
}

// ChainEpoch returns the epoch of one loaded chain.
func (g *DnssecDenialGuard) ChainEpoch(zone string) (int, bool) {
	zone = normalizeName(zone)
	g.mu.Lock()
	defer g.mu.Unlock()
	current, ok := g.zones[zone]
	if !ok {
		return 0, false
	}
	return current.epoch, true
}

// ChainSize returns the number of records in one loaded chain.
func (g *DnssecDenialGuard) ChainSize(zone string) int {
	zone = normalizeName(zone)
	g.mu.Lock()
	defer g.mu.Unlock()
	current, ok := g.zones[zone]
	if !ok {
		return 0
	}
	return len(current.records)
}

// Verify decides one denial query against the chain of its zone.
func (g *DnssecDenialGuard) Verify(query DenialQuery) (DenialVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Queries++
	zone := normalizeName(query.Zone)
	current, ok := g.zones[zone]
	if !ok {
		g.stats.Rejected++
		return DenialVerdict{}, ErrZoneUnknown
	}

	var (
		verdict DenialVerdict
		err     error
	)
	if current.nsec3 {
		verdict, err = verifyNSEC3(zone, query, current)
	} else {
		verdict, err = verifyNSEC(zone, query, current)
	}
	if err != nil {
		if errors.Is(err, ErrChainBroken) {
			g.stats.Broken++
		} else {
			g.stats.Rejected++
		}
		return DenialVerdict{}, err
	}

	if verdict.Denied {
		g.stats.Denied++
		switch verdict.Reason {
		case "nodata":
			g.stats.Nodata++
		case "nxdomain":
			g.stats.Nxdomain++
		}
	}
	return verdict, nil
}

// Stats reports the accumulated counters.
func (g *DnssecDenialGuard) Stats() DenialStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.Zones = len(g.zones)
	return stats
}

// ResetStats clears the accumulated counters and keeps the loaded chains.
func (g *DnssecDenialGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = DenialStats{}
}

type snapshotZone struct {
	Zone    string
	Epoch   int
	NSEC3   bool
	Records []DenialRecord
}

type snapshotDoc struct {
	Magic   string
	Version int
	Config  DenialConfig
	Stats   DenialStats
	Zones   []snapshotZone
}

// Snapshot exports chains, epochs and counters.
func (g *DnssecDenialGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	names := make([]string, 0, len(g.zones))
	for name := range g.zones {
		names = append(names, name)
	}
	sort.Strings(names)

	zones := make([]snapshotZone, 0, len(names))
	for _, name := range names {
		current := g.zones[name]
		records := make([]DenialRecord, len(current.records))
		for i, record := range current.records {
			record.Types = append([]string(nil), record.Types...)
			records[i] = record
		}
		zones = append(zones, snapshotZone{
			Zone:    name,
			Epoch:   current.epoch,
			NSEC3:   current.nsec3,
			Records: records,
		})
	}

	stats := g.stats
	stats.Zones = len(g.zones)
	doc := snapshotDoc{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  g.cfg,
		Stats:   stats,
		Zones:   zones,
	}
	return json.Marshal(doc)
}

// Restore replaces the whole guard state from a snapshot.
func (g *DnssecDenialGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	zones := make(map[string]*zoneChain, len(doc.Zones))
	for _, saved := range doc.Zones {
		name := normalizeName(saved.Zone)
		if name == "" || saved.Epoch <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := zones[name]; exists {
			return ErrBadSnapshot
		}
		records, nsec3, err := buildChain(saved.Records, doc.Config.MaxChainRecords)
		if err != nil || nsec3 != saved.NSEC3 {
			return ErrBadSnapshot
		}
		zones[name] = &zoneChain{
			epoch:   saved.Epoch,
			nsec3:   nsec3,
			records: records,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = doc.Config
	g.zones = zones
	g.stats = doc.Stats
	g.stats.Zones = len(zones)
	return nil
}

func verifyNSEC(zone string, query DenialQuery, current *zoneChain) (DenialVerdict, error) {
	name := normalizeName(query.Name)
	queryType, ok := normalizeType(query.Type)
	if name == "" || !ok {
		return DenialVerdict{}, ErrInvalidRequest
	}

	verdict := DenialVerdict{
		Zone:  zone,
		Name:  name,
		Type:  queryType,
		Epoch: current.epoch,
	}

	if owner := findOwner(current.records, name); owner >= 0 {
		if typeContains(current.records[owner].Types, queryType) {
			return DenialVerdict{}, ErrNameExists
		}
		verdict.Denied = true
		verdict.Reason = "nodata"
		return verdict, nil
	}

	wildcard := normalizeName(query.Wildcard)
	if wildcard == "" {
		return DenialVerdict{}, ErrInvalidRequest
	}

	covered := coverIndex(current.records, name)
	if err := checkChainLink(current.records, covered); err != nil {
		return DenialVerdict{}, err
	}

	if findOwner(current.records, wildcard) >= 0 {
		return DenialVerdict{}, ErrWildcardExists
	}
	wildcardCovered := coverIndex(current.records, wildcard)
	if err := checkChainLink(current.records, wildcardCovered); err != nil {
		return DenialVerdict{}, err
	}

	verdict.Denied = true
	verdict.Reason = "nxdomain"
	return verdict, nil
}

func verifyNSEC3(zone string, query DenialQuery, current *zoneChain) (DenialVerdict, error) {
	queryType, ok := normalizeType(query.Type)
	hashedName := normalizeName(query.HashedName)
	if !ok || hashedName == "" {
		return DenialVerdict{}, ErrInvalidRequest
	}

	verdict := DenialVerdict{
		Zone:  zone,
		Name:  normalizeName(query.Name),
		Type:  queryType,
		Epoch: current.epoch,
	}

	if owner := findOwner(current.records, hashedName); owner >= 0 {
		if typeContains(current.records[owner].Types, queryType) {
			return DenialVerdict{}, ErrNameExists
		}
		verdict.Denied = true
		verdict.Reason = "nodata"
		return verdict, nil
	}

	wildcardHash := normalizeName(query.WildcardHash)
	if wildcardHash == "" {
		return DenialVerdict{}, ErrInvalidRequest
	}

	covered := coverIndex(current.records, hashedName)
	if err := checkChainLink(current.records, covered); err != nil {
		return DenialVerdict{}, err
	}
	optOut := current.records[covered].OptOut
	if optOut && queryType == "DS" {
		return DenialVerdict{}, ErrOptOutAmbiguous
	}

	if findOwner(current.records, wildcardHash) >= 0 {
		return DenialVerdict{}, ErrWildcardExists
	}
	wildcardCovered := coverIndex(current.records, wildcardHash)
	if err := checkChainLink(current.records, wildcardCovered); err != nil {
		return DenialVerdict{}, err
	}
	if current.records[wildcardCovered].OptOut {
		if queryType == "DS" {
			return DenialVerdict{}, ErrOptOutAmbiguous
		}
		optOut = true
	}

	verdict.Denied = true
	verdict.Reason = "nxdomain"
	verdict.OptOut = optOut
	return verdict, nil
}

func buildChain(records []DenialRecord, maxRecords int) ([]DenialRecord, bool, error) {
	if len(records) == 0 {
		return nil, false, ErrInvalidRequest
	}
	if maxRecords > 0 && len(records) > maxRecords {
		return nil, false, ErrChainBudget
	}

	nsec3 := records[0].NSEC3
	normalized := make([]DenialRecord, 0, len(records))
	owners := make(map[string]struct{}, len(records))
	for _, record := range records {
		if record.NSEC3 != nsec3 {
			return nil, false, ErrMixedChain
		}
		owner := normalizeName(record.Owner)
		next := normalizeName(record.Next)
		if owner == "" || next == "" {
			return nil, false, ErrInvalidRequest
		}
		types, err := normalizeTypes(record.Types)
		if err != nil {
			return nil, false, err
		}
		if _, exists := owners[owner]; exists {
			return nil, false, ErrDuplicateOwner
		}
		owners[owner] = struct{}{}
		normalized = append(normalized, DenialRecord{
			Owner:      owner,
			Next:       next,
			Types:      types,
			NSEC3:      record.NSEC3,
			OptOut:     record.OptOut,
			Salt:       record.Salt,
			Iterations: record.Iterations,
		})
	}

	if len(normalized) > 1 {
		for _, record := range normalized {
			if record.Owner == record.Next {
				return nil, false, ErrInvalidInterval
			}
		}
	}

	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].Owner < normalized[j].Owner
	})
	return normalized, nsec3, nil
}

func normalizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ToLower(name)
	name = strings.TrimRight(name, ".")
	return name
}

func normalizeType(name string) (string, bool) {
	name = strings.ToUpper(strings.TrimSpace(name))
	return name, name != ""
}

func normalizeTypes(types []string) ([]string, error) {
	normalized := make([]string, 0, len(types))
	seen := make(map[string]struct{}, len(types))
	for _, name := range types {
		value, ok := normalizeType(name)
		if !ok {
			return nil, ErrInvalidRequest
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func typeContains(types []string, wanted string) bool {
	for _, name := range types {
		if name == wanted {
			return true
		}
	}
	return false
}

func findOwner(records []DenialRecord, owner string) int {
	index := sort.Search(len(records), func(i int) bool {
		return records[i].Owner >= owner
	})
	if index < len(records) && records[index].Owner == owner {
		return index
	}
	return -1
}

func coverIndex(records []DenialRecord, name string) int {
	index := sort.Search(len(records), func(i int) bool {
		return records[i].Owner > name
	})
	if index == 0 {
		return len(records) - 1
	}
	return index - 1
}

func checkChainLink(records []DenialRecord, index int) error {
	successor := records[(index+1)%len(records)].Owner
	if records[index].Next != successor {
		return ErrChainBroken
	}
	return nil
}
