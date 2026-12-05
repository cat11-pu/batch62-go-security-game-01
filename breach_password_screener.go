package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while loading corpus chunks and screening credentials.
var (
	ErrInvalidConfig       = errors.New("invalid config")
	ErrInvalidChunk        = errors.New("invalid corpus chunk")
	ErrInvalidEntry        = errors.New("invalid corpus entry")
	ErrInvalidQuery        = errors.New("invalid query")
	ErrStaleVersion        = errors.New("corpus version regression")
	ErrNotReady            = errors.New("corpus not ready")
	ErrQueryBudget         = errors.New("query budget exhausted")
	ErrScreenerUnavailable = errors.New("screener unavailable")
	ErrBadSnapshot         = errors.New("malformed screener snapshot")
)

// Fallback policies used when the screener is unavailable.
const (
	FallbackDeny   = "deny"
	FallbackRecord = "record"
)

// Screening statuses reported to the caller.
const (
	StatusHit               = "hit"
	StatusMiss              = "miss"
	StatusResourceExhausted = "resource-exhausted"
	StatusUnavailable       = "unavailable"
	StatusRecordOnly        = "record-only"
)

const (
	digestHexLength       = 64
	snapshotMagic         = "breach-password-screener-snapshot-v1\n"
	snapshotFormatVersion = 1
)

// ScreenerConfig carries the prefix width, query budget and fallback policy.
type ScreenerConfig struct {
	PrefixBytes      int
	DailyQueryBudget int
	MaxResults       int
	Fallback         string
}

// CorpusChunk is one increment of the breached credential corpus.
type CorpusChunk struct {
	Version int
	Entries []string
}

// ScreenResult reports the outcome of one screening query.
type ScreenResult struct {
	Status        string
	Hit           bool
	MatchedSuffix string
	Day           int
}

// ProbeResult reports one bounded prefix listing.
type ProbeResult struct {
	Prefix    string
	Suffixes  []string
	Truncated bool
	Status    string
}

// ScreenerStats reports corpus and query totals.
type ScreenerStats struct {
	Watermark             int
	Entries               int
	Buckets               int
	Queries               int
	Hits                  int
	Misses                int
	BudgetRejections      int
	UnavailableRejections int
}

type screenerSnapshot struct {
	Format            int                 `json:"format"`
	Watermark         int                 `json:"watermark"`
	Buckets           map[string][]string `json:"buckets"`
	UsedByDay         map[string]int      `json:"usedByDay"`
	Available         bool                `json:"available"`
	UnavailableReason string              `json:"unavailableReason,omitempty"`
	Stats             ScreenerStats       `json:"stats"`
}

// BreachPasswordScreener owns corpus buckets, the version watermark and query
// budgets.
type BreachPasswordScreener struct {
	cfg ScreenerConfig
	mu  sync.Mutex

	buckets   map[string]map[string]struct{}
	watermark int
	entries   int

	usedByDay map[int]int

	available         bool
	unavailableReason string

	queries               int
	hits                  int
	misses                int
	budgetRejections      int
	unavailableRejections int
}

// NewBreachPasswordScreener builds an empty screener with the given policy.
func NewBreachPasswordScreener(cfg ScreenerConfig) *BreachPasswordScreener {
	return &BreachPasswordScreener{
		cfg:       cfg,
		buckets:   make(map[string]map[string]struct{}),
		usedByDay: make(map[int]int),
		available: true,
	}
}

// Config returns the policy the screener was built with.
func (s *BreachPasswordScreener) Config() ScreenerConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func validConfig(cfg ScreenerConfig) bool {
	if cfg.PrefixBytes < 1 || cfg.PrefixBytes > 16 {
		return false
	}
	if cfg.DailyQueryBudget <= 0 || cfg.MaxResults <= 0 {
		return false
	}
	return cfg.Fallback == FallbackDeny || cfg.Fallback == FallbackRecord
}

func validHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for i := 0; i < length; i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// Load appends one corpus increment and advances the version watermark.
func (s *BreachPasswordScreener) Load(chunk CorpusChunk) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return ErrInvalidConfig
	}
	if chunk.Version < 1 || len(chunk.Entries) == 0 {
		return ErrInvalidChunk
	}

	normalized := make([]string, len(chunk.Entries))
	for i, entry := range chunk.Entries {
		if !validHex(entry, digestHexLength) {
			return ErrInvalidEntry
		}
		normalized[i] = strings.ToLower(entry)
	}
	if chunk.Version <= s.watermark {
		return ErrStaleVersion
	}

	prefixLength := s.cfg.PrefixBytes * 2
	additions := make(map[string]map[string]struct{})
	for _, digest := range normalized {
		prefix, suffix := digest[:prefixLength], digest[prefixLength:]
		if _, ok := additions[prefix]; !ok {
			additions[prefix] = make(map[string]struct{})
		}
		additions[prefix][suffix] = struct{}{}
	}

	if s.buckets == nil {
		s.buckets = make(map[string]map[string]struct{})
	}
	for prefix, suffixes := range additions {
		bucket, ok := s.buckets[prefix]
		if !ok {
			bucket = make(map[string]struct{})
			s.buckets[prefix] = bucket
		}
		for suffix := range suffixes {
			if _, exists := bucket[suffix]; exists {
				continue
			}
			bucket[suffix] = struct{}{}
			s.entries++
		}
	}
	s.watermark = chunk.Version
	return nil
}

// Watermark returns the highest corpus version loaded so far.
func (s *BreachPasswordScreener) Watermark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watermark
}

// Ready reports whether at least one corpus increment has been loaded.
func (s *BreachPasswordScreener) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watermark > 0
}

func (s *BreachPasswordScreener) unavailableStatusLocked() (string, error) {
	s.unavailableRejections++
	if s.cfg.Fallback == FallbackRecord {
		return StatusRecordOnly, nil
	}
	return StatusUnavailable, ErrScreenerUnavailable
}

func (s *BreachPasswordScreener) takeBudgetLocked(day int) bool {
	if s.usedByDay == nil {
		s.usedByDay = make(map[int]int)
	}
	used := s.usedByDay[day]
	if used >= s.cfg.DailyQueryBudget {
		return false
	}
	s.usedByDay[day] = used + 1
	s.queries++
	return true
}

func (s *BreachPasswordScreener) screenDigestLocked(digest string, day int) (ScreenResult, error) {
	if !s.available {
		status, err := s.unavailableStatusLocked()
		return ScreenResult{Status: status, Day: day}, err
	}
	if !s.takeBudgetLocked(day) {
		s.budgetRejections++
		return ScreenResult{Status: StatusResourceExhausted, Day: day}, ErrQueryBudget
	}

	prefixLength := s.cfg.PrefixBytes * 2
	prefix, suffix := digest[:prefixLength], digest[prefixLength:]
	if bucket, ok := s.buckets[prefix]; ok {
		if _, hit := bucket[suffix]; hit {
			s.hits++
			return ScreenResult{
				Status:        StatusHit,
				Hit:           true,
				MatchedSuffix: suffix,
				Day:           day,
			}, nil
		}
	}

	s.misses++
	return ScreenResult{Status: StatusMiss, Hit: false, Day: day}, nil
}

// Screen hashes one credential and checks it against the corpus buckets.
func (s *BreachPasswordScreener) Screen(password string, day int) (ScreenResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return ScreenResult{}, ErrInvalidConfig
	}
	if s.watermark == 0 {
		return ScreenResult{}, ErrNotReady
	}
	if password == "" {
		return ScreenResult{}, ErrInvalidQuery
	}

	sum := sha256.Sum256([]byte(password))
	digest := hex.EncodeToString(sum[:])
	return s.screenDigestLocked(digest, day)
}

// CheckDigest checks one hex digest against the corpus buckets.
func (s *BreachPasswordScreener) CheckDigest(digest string, day int) (ScreenResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return ScreenResult{}, ErrInvalidConfig
	}
	if s.watermark == 0 {
		return ScreenResult{}, ErrNotReady
	}
	if !validHex(digest, digestHexLength) {
		return ScreenResult{}, ErrInvalidQuery
	}

	return s.screenDigestLocked(strings.ToLower(digest), day)
}

// Probe lists at most MaxResults suffixes of one prefix.
func (s *BreachPasswordScreener) Probe(prefix string, day int) (ProbeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return ProbeResult{}, ErrInvalidConfig
	}
	if s.watermark == 0 {
		return ProbeResult{}, ErrNotReady
	}
	if !validHex(prefix, s.cfg.PrefixBytes*2) {
		return ProbeResult{}, ErrInvalidQuery
	}
	prefix = strings.ToLower(prefix)

	if !s.available {
		status, err := s.unavailableStatusLocked()
		return ProbeResult{Prefix: prefix, Suffixes: []string{}, Status: status}, err
	}
	if !s.takeBudgetLocked(day) {
		s.budgetRejections++
		return ProbeResult{
			Prefix:   prefix,
			Status:   StatusResourceExhausted,
			Suffixes: []string{},
		}, ErrQueryBudget
	}

	bucket := s.buckets[prefix]
	suffixes := make([]string, 0, len(bucket))
	for suffix := range bucket {
		suffixes = append(suffixes, suffix)
	}
	sort.Strings(suffixes)

	truncated := len(suffixes) > s.cfg.MaxResults
	if truncated {
		suffixes = suffixes[:s.cfg.MaxResults]
	}
	return ProbeResult{
		Prefix:    prefix,
		Suffixes:  suffixes,
		Truncated: truncated,
		Status:    StatusMiss,
	}, nil
}

// SetUnavailable marks the screener unavailable with a diagnostic reason.
func (s *BreachPasswordScreener) SetUnavailable(reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return ErrInvalidConfig
	}
	s.available = false
	s.unavailableReason = reason
	return nil
}

// ClearUnavailable marks the screener available again.
func (s *BreachPasswordScreener) ClearUnavailable() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.available = true
	s.unavailableReason = ""
}

// Available reports whether the screener can serve queries.
func (s *BreachPasswordScreener) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

// BudgetRemaining returns the remaining daily query slots for one logical day.
func (s *BreachPasswordScreener) BudgetRemaining(day int) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return 0
	}
	remaining := s.cfg.DailyQueryBudget - s.usedByDay[day]
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Stats reports corpus and query totals.
func (s *BreachPasswordScreener) Stats() ScreenerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statsLocked()
}

func (s *BreachPasswordScreener) statsLocked() ScreenerStats {
	return ScreenerStats{
		Watermark:             s.watermark,
		Entries:               s.entries,
		Buckets:               len(s.buckets),
		Queries:               s.queries,
		Hits:                  s.hits,
		Misses:                s.misses,
		BudgetRejections:      s.budgetRejections,
		UnavailableRejections: s.unavailableRejections,
	}
}

// Reset clears the corpus, budgets and counters while keeping the config.
func (s *BreachPasswordScreener) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.buckets = make(map[string]map[string]struct{})
	s.watermark = 0
	s.entries = 0
	s.usedByDay = make(map[int]int)
	s.queries = 0
	s.hits = 0
	s.misses = 0
	s.budgetRejections = 0
	s.unavailableRejections = 0
}

// Snapshot exports the corpus, budgets and counters.
func (s *BreachPasswordScreener) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(s.cfg) {
		return nil, ErrInvalidConfig
	}

	buckets := make(map[string][]string, len(s.buckets))
	for prefix, bucket := range s.buckets {
		suffixes := make([]string, 0, len(bucket))
		for suffix := range bucket {
			suffixes = append(suffixes, suffix)
		}
		sort.Strings(suffixes)
		buckets[prefix] = suffixes
	}

	usedByDay := make(map[string]int, len(s.usedByDay))
	for day, used := range s.usedByDay {
		usedByDay[strconv.Itoa(day)] = used
	}

	payload := screenerSnapshot{
		Format:            snapshotFormatVersion,
		Watermark:         s.watermark,
		Buckets:           buckets,
		UsedByDay:         usedByDay,
		Available:         s.available,
		UnavailableReason: s.unavailableReason,
		Stats:             s.statsLocked(),
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return append(append([]byte(nil), snapshotMagic...), data...), nil
}

// Restore replaces the screener state from a snapshot.
func (s *BreachPasswordScreener) Restore(data []byte) error {
	if !validConfig(s.cfg) {
		return ErrInvalidConfig
	}
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var payload screenerSnapshot
	if err := json.Unmarshal(data[len(snapshotMagic):], &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormatVersion || payload.Watermark < 0 {
		return ErrBadSnapshot
	}

	prefixLength := s.cfg.PrefixBytes * 2
	suffixLength := digestHexLength - prefixLength
	buckets := make(map[string]map[string]struct{}, len(payload.Buckets))
	restoredEntries := 0
	for rawPrefix, rawSuffixes := range payload.Buckets {
		if !validHex(rawPrefix, prefixLength) || len(rawSuffixes) == 0 {
			return ErrBadSnapshot
		}
		prefix := strings.ToLower(rawPrefix)
		bucket := make(map[string]struct{}, len(rawSuffixes))
		for _, rawSuffix := range rawSuffixes {
			if !validHex(rawSuffix, suffixLength) {
				return ErrBadSnapshot
			}
			suffix := strings.ToLower(rawSuffix)
			if _, duplicate := bucket[suffix]; duplicate {
				return ErrBadSnapshot
			}
			bucket[suffix] = struct{}{}
			restoredEntries++
		}
		buckets[prefix] = bucket
	}
	if (payload.Watermark > 0 && restoredEntries == 0) || (payload.Watermark == 0 && restoredEntries > 0) {
		return ErrBadSnapshot
	}

	usedByDay := make(map[int]int, len(payload.UsedByDay))
	for rawDay, used := range payload.UsedByDay {
		day, err := strconv.Atoi(rawDay)
		if err != nil || used < 0 || used > s.cfg.DailyQueryBudget {
			return ErrBadSnapshot
		}
		if _, duplicate := usedByDay[day]; duplicate {
			return ErrBadSnapshot
		}
		usedByDay[day] = used
	}

	stats := payload.Stats
	if stats.Watermark < 0 || stats.Entries < 0 || stats.Buckets < 0 ||
		stats.Queries < 0 || stats.Hits < 0 || stats.Misses < 0 ||
		stats.BudgetRejections < 0 || stats.UnavailableRejections < 0 {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if payload.Watermark < s.watermark {
		return ErrStaleVersion
	}

	s.buckets = buckets
	s.watermark = payload.Watermark
	s.entries = restoredEntries
	s.usedByDay = usedByDay
	s.available = payload.Available
	s.unavailableReason = payload.UnavailableReason
	s.queries = stats.Queries
	s.hits = stats.Hits
	s.misses = stats.Misses
	s.budgetRejections = stats.BudgetRejections
	s.unavailableRejections = stats.UnavailableRejections
	return nil
}
