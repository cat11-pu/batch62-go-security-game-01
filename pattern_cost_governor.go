package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering patterns and consuming match budgets.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrInvalidPattern  = errors.New("invalid pattern")
	ErrPatternExists   = errors.New("pattern already registered")
	ErrPatternNotFound = errors.New("pattern not found")
	ErrPatternBudget   = errors.New("pattern budget exhausted")
	ErrStaleTick       = errors.New("stale logical tick")
	ErrBadSnapshot     = errors.New("malformed pattern cost snapshot")
)

// Complexity levels assigned from one pattern's structure.
const (
	ComplexityLiteral    = 1
	ComplexityQuantified = 2
	ComplexityNested     = 3
	ComplexitySevere     = 4
)

// Compile options understood by the governor.
const (
	FlagNone     = 0
	FlagExtended = 1
)

// Rejection reasons reported in a match decision.
const (
	ReasonLength          = "length"
	ReasonLevelLimit      = "level-limit"
	ReasonExecutionBudget = "execution-budget"
	ReasonByteBudget      = "byte-budget"
	ReasonRestricted      = "restricted"
)

const (
	snapshotMagic   = "pattern-cost-governor"
	snapshotVersion = 1
)

// PatternConfig carries the match budgets and restriction bounds.
type PatternConfig struct {
	WindowTicks         int
	AbsoluteMaxBytes    int
	ShortInputBytes     int
	LevelInputLimits    [4]int
	ExecutionsPerWindow int
	BytesPerWindow      int
	MaxPatterns         int
	RestrictAfter       int
	RestrictTicks       int
}

// PatternSpec is one registration request.
type PatternSpec struct {
	PatternID  string
	Expression string
	Flags      int
}

// PatternRecord is the registered view of one pattern.
type PatternRecord struct {
	PatternID       string
	Expression      string
	Flags           int
	Complexity      int
	Restricted      bool
	RestrictedUntil int
	Executions      int
	InputBytes      int
	Overruns        int
}

// MatchRequest asks for one match against one registered pattern.
type MatchRequest struct {
	PatternID string
	Input     string
	Tick      int
}

// MatchDecision reports whether a request was allowed and whether it matched.
type MatchDecision struct {
	Allowed    bool
	Matched    bool
	Reason     string
	Complexity int
	InputBytes int
	Restricted bool
}

// PatternStats reports registration and match totals.
type PatternStats struct {
	Patterns           int
	Restricted         int
	Allowed            int
	Rejected           int
	BudgetRejections   int
	LengthRejections   int
	RestrictionEntries int
	WindowStart        int
}

type compiledPattern struct {
	record PatternRecord
	re     *regexp.Regexp
}

// PatternCostGovernor owns registered patterns and their per-window budgets.
type PatternCostGovernor struct {
	mu          sync.Mutex
	cfg         PatternConfig
	cfgErr      error
	patterns    map[string]*compiledPattern
	windowStart int
	stats       PatternStats
}

// NewPatternCostGovernor builds an empty governor with the given budgets.
func NewPatternCostGovernor(cfg PatternConfig) *PatternCostGovernor {
	g := &PatternCostGovernor{
		cfg:      cfg,
		patterns: make(map[string]*compiledPattern),
	}
	if err := validateConfig(cfg); err != nil {
		g.cfgErr = err
	}
	return g
}

// Config returns the budgets the governor was built with.
func (g *PatternCostGovernor) Config() PatternConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Classify returns the complexity level of one expression under the given
// compile options.
func (g *PatternCostGovernor) Classify(expression string, flags int) (int, error) {
	return classifyPattern(expression, flags)
}

// Register adds or merges one pattern registration.
func (g *PatternCostGovernor) Register(spec PatternSpec) (PatternRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfgErr != nil {
		return PatternRecord{}, ErrInvalidConfig
	}
	if strings.TrimSpace(spec.PatternID) == "" || strings.TrimSpace(spec.Expression) == "" {
		return PatternRecord{}, ErrInvalidRequest
	}
	if !validFlags(spec.Flags) {
		return PatternRecord{}, ErrInvalidRequest
	}

	level, re, err := compileAndClassify(spec.Expression, spec.Flags)
	if err != nil {
		return PatternRecord{}, err
	}

	if existing, ok := g.patterns[spec.PatternID]; ok {
		if existing.record.Expression != spec.Expression {
			return PatternRecord{}, ErrPatternExists
		}
		mergedFlags := existing.record.Flags | spec.Flags
		mergedLevel, _, err := compileAndClassify(spec.Expression, mergedFlags)
		if err != nil {
			return PatternRecord{}, err
		}
		if level > mergedLevel {
			mergedLevel = level
		}
		if existing.record.Complexity > mergedLevel {
			mergedLevel = existing.record.Complexity
		}
		existing.record.Flags = mergedFlags
		existing.record.Complexity = mergedLevel
		return existing.record, nil
	}

	if len(g.patterns) >= g.cfg.MaxPatterns {
		return PatternRecord{}, ErrPatternBudget
	}

	p := &compiledPattern{
		record: PatternRecord{
			PatternID:  spec.PatternID,
			Expression: spec.Expression,
			Flags:      spec.Flags,
			Complexity: level,
		},
		re: re,
	}
	g.patterns[spec.PatternID] = p
	return p.record, nil
}

// Lookup returns a copy of one registered pattern.
func (g *PatternCostGovernor) Lookup(patternID string) (PatternRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	p, ok := g.patterns[patternID]
	if !ok {
		return PatternRecord{}, false
	}
	return p.record, true
}

// Remove deletes one registered pattern.
func (g *PatternCostGovernor) Remove(patternID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.patterns[patternID]; !ok {
		return ErrPatternNotFound
	}
	delete(g.patterns, patternID)
	return nil
}

// Match evaluates one request against the registered pattern and its budgets.
func (g *PatternCostGovernor) Match(req MatchRequest) (MatchDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfgErr != nil {
		return MatchDecision{}, ErrInvalidConfig
	}
	if strings.TrimSpace(req.PatternID) == "" {
		return MatchDecision{}, ErrInvalidRequest
	}

	p, ok := g.patterns[req.PatternID]
	if !ok {
		return MatchDecision{}, ErrPatternNotFound
	}
	if req.Tick < g.windowStart {
		return MatchDecision{}, ErrStaleTick
	}

	g.advanceWindow(req.Tick)
	g.restoreExpiredRestrictions(req.Tick)

	inputBytes := len(req.Input)
	decision := MatchDecision{
		Complexity: p.record.Complexity,
		InputBytes: inputBytes,
		Restricted: p.record.Restricted,
	}

	if inputBytes > g.cfg.AbsoluteMaxBytes {
		return g.reject(p, ReasonLength, req.Tick, decision)
	}
	if p.record.Restricted && inputBytes > g.cfg.ShortInputBytes {
		return g.reject(p, ReasonRestricted, req.Tick, decision)
	}

	levelLimit := g.cfg.LevelInputLimits[p.record.Complexity-1]
	if inputBytes > g.cfg.ShortInputBytes && inputBytes > levelLimit {
		return g.reject(p, ReasonLevelLimit, req.Tick, decision)
	}
	if p.record.Executions >= g.cfg.ExecutionsPerWindow {
		return g.reject(p, ReasonExecutionBudget, req.Tick, decision)
	}
	if inputBytes > g.cfg.BytesPerWindow-p.record.InputBytes {
		return g.reject(p, ReasonByteBudget, req.Tick, decision)
	}

	p.record.Executions++
	p.record.InputBytes += inputBytes
	if !p.record.Restricted {
		p.record.Overruns = 0
	}
	g.stats.Allowed++

	decision.Allowed = true
	decision.Matched = p.re.MatchString(req.Input)
	decision.Restricted = p.record.Restricted
	return decision, nil
}

// Stats reports registration and match totals.
func (g *PatternCostGovernor) Stats() PatternStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Patterns = len(g.patterns)
	stats.Restricted = 0
	for _, p := range g.patterns {
		if p.record.Restricted {
			stats.Restricted++
		}
	}
	stats.WindowStart = g.windowStart
	return stats
}

// Reset clears registered patterns and counters while keeping the config.
func (g *PatternCostGovernor) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.patterns = make(map[string]*compiledPattern)
	g.windowStart = 0
	g.stats = PatternStats{}
}

// Snapshot exports patterns, budgets and counters.
func (g *PatternCostGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfgErr != nil {
		return nil, ErrInvalidConfig
	}

	state := snapshotState{
		Config:      g.cfg,
		WindowStart: g.windowStart,
		Stats:       g.stats,
	}
	state.Stats.Patterns = len(g.patterns)
	state.Stats.Restricted = 0
	for _, p := range g.patterns {
		if p.record.Restricted {
			state.Stats.Restricted++
		}
	}
	state.Stats.WindowStart = g.windowStart

	ids := make([]string, 0, len(g.patterns))
	for id := range g.patterns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	state.Patterns = make([]PatternRecord, 0, len(ids))
	for _, id := range ids {
		state.Patterns = append(state.Patterns, g.patterns[id].record)
	}

	stateData, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateData)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    state,
	}
	return json.Marshal(envelope)
}

// Restore replaces the governor state from a snapshot.
func (g *PatternCostGovernor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || envelope.Checksum == "" {
		return ErrBadSnapshot
	}
	stateData, err := json.Marshal(envelope.State)
	if err != nil {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(stateData)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	state := envelope.State
	if err := validateConfig(state.Config); err != nil {
		return ErrBadSnapshot
	}
	if state.WindowStart < 0 || state.Stats.Allowed < 0 || state.Stats.Rejected < 0 ||
		state.Stats.BudgetRejections < 0 || state.Stats.LengthRejections < 0 ||
		state.Stats.RestrictionEntries < 0 || state.Stats.Patterns < 0 || state.Stats.Restricted < 0 {
		return ErrBadSnapshot
	}
	if len(state.Patterns) > state.Config.MaxPatterns {
		return ErrBadSnapshot
	}

	restored := make(map[string]*compiledPattern, len(state.Patterns))
	for _, record := range state.Patterns {
		if strings.TrimSpace(record.PatternID) == "" || strings.TrimSpace(record.Expression) == "" {
			return ErrBadSnapshot
		}
		if !validFlags(record.Flags) {
			return ErrBadSnapshot
		}
		level, re, err := compileAndClassify(record.Expression, record.Flags)
		if err != nil || level != record.Complexity {
			return ErrBadSnapshot
		}
		if record.Executions < 0 || record.Executions > state.Config.ExecutionsPerWindow ||
			record.InputBytes < 0 || record.InputBytes > state.Config.BytesPerWindow ||
			record.Overruns < 0 || record.RestrictedUntil < 0 {
			return ErrBadSnapshot
		}
		if !record.Restricted && record.RestrictedUntil != 0 {
			return ErrBadSnapshot
		}
		if _, exists := restored[record.PatternID]; exists {
			return ErrBadSnapshot
		}
		restored[record.PatternID] = &compiledPattern{record: record, re: re}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = state.Config
	g.cfgErr = nil
	g.patterns = restored
	g.windowStart = state.WindowStart
	g.stats = state.Stats
	return nil
}

// advanceWindow moves the governor to the fixed window containing tick and
// clears the per-pattern budgets when at least one window boundary is crossed.
func (g *PatternCostGovernor) advanceWindow(tick int) {
	if tick-g.windowStart < g.cfg.WindowTicks {
		return
	}
	g.windowStart = tick - tick%g.cfg.WindowTicks
	for _, p := range g.patterns {
		p.record.Executions = 0
		p.record.InputBytes = 0
	}
}

// restoreExpiredRestrictions applies the logical clock's passage to every
// restricted pattern, not just the one currently being matched.
func (g *PatternCostGovernor) restoreExpiredRestrictions(tick int) {
	for _, p := range g.patterns {
		if p.record.Restricted && tick >= p.record.RestrictedUntil {
			p.record.Restricted = false
			p.record.RestrictedUntil = 0
			p.record.Overruns = 0
		}
	}
}

func (g *PatternCostGovernor) reject(p *compiledPattern, reason string, tick int, decision MatchDecision) (MatchDecision, error) {
	decision.Allowed = false
	decision.Matched = false
	decision.Reason = reason
	decision.Restricted = p.record.Restricted
	g.stats.Rejected++

	switch reason {
	case ReasonLength:
		g.stats.LengthRejections++
	case ReasonLevelLimit, ReasonExecutionBudget, ReasonByteBudget:
		g.stats.BudgetRejections++
	}

	// Every budget gate overrun contributes to the consecutive-overrun streak.
	// A restriction rejection itself is not a fresh overrun.
	if reason != ReasonRestricted {
		p.record.Overruns++
		if !p.record.Restricted && p.record.Overruns >= g.cfg.RestrictAfter {
			p.record.Restricted = true
			p.record.RestrictedUntil = saturatingAdd(tick, g.cfg.RestrictTicks)
			g.stats.RestrictionEntries++
			decision.Restricted = true
		}
	}
	return decision, nil
}

func validateConfig(cfg PatternConfig) error {
	if cfg.WindowTicks <= 0 ||
		cfg.AbsoluteMaxBytes < 0 ||
		cfg.ShortInputBytes < 0 ||
		cfg.ExecutionsPerWindow < 0 ||
		cfg.BytesPerWindow < 0 ||
		cfg.MaxPatterns < 0 ||
		cfg.RestrictAfter < 0 ||
		cfg.RestrictTicks < 0 {
		return ErrInvalidConfig
	}
	for _, limit := range cfg.LevelInputLimits {
		if limit < 0 {
			return ErrInvalidConfig
		}
	}
	return nil
}

func validFlags(flags int) bool {
	return flags == FlagNone || flags == FlagExtended
}

func compileAndClassify(expression string, flags int) (int, *regexp.Regexp, error) {
	if strings.TrimSpace(expression) == "" {
		return 0, nil, ErrInvalidPattern
	}
	if !validFlags(flags) {
		return 0, nil, ErrInvalidRequest
	}
	re, err := regexp.Compile(expression)
	if err != nil {
		return 0, nil, ErrInvalidPattern
	}
	level := structuralLevel(expression, flags)
	return level, re, nil
}

func classifyPattern(expression string, flags int) (int, error) {
	level, _, err := compileAndClassify(expression, flags)
	return level, err
}

type shape struct {
	hasQuantifier  bool
	hasStrongQuant bool
	hasQuest       bool
	hasAlternation bool
	hasNested      bool
	hasOptional    bool
}

func mergeShape(dst *shape, src shape) {
	dst.hasQuantifier = dst.hasQuantifier || src.hasQuantifier
	dst.hasStrongQuant = dst.hasStrongQuant || src.hasStrongQuant
	dst.hasQuest = dst.hasQuest || src.hasQuest
	dst.hasAlternation = dst.hasAlternation || src.hasAlternation
	dst.hasNested = dst.hasNested || src.hasNested
	dst.hasOptional = dst.hasOptional || src.hasOptional
}

func structuralLevel(expression string, flags int) int {
	var info shape
	info, _ = scanSequence(expression, 0, false)

	level := ComplexityLiteral
	if info.hasQuantifier || info.hasAlternation {
		level = ComplexityQuantified
	}
	if info.hasNested || info.hasOptional {
		level = ComplexityNested
	}
	if info.hasNested && info.hasOptional {
		level = ComplexitySevere
	}
	if flags&FlagExtended != 0 && level >= ComplexityQuantified && level < ComplexitySevere {
		level++
	}
	return level
}

func scanSequence(s string, pos int, inGroup bool) (shape, int) {
	var out shape
	for pos < len(s) {
		switch s[pos] {
		case ')':
			if inGroup {
				return out, pos + 1
			}
			pos++
		case '|':
			out.hasAlternation = true
			pos++
		case '[':
			pos = skipCharClass(s, pos)
			var q quantifierKind
			q, pos = consumeQuantifier(s, pos)
			applyQuantifier(&out, q, shape{}, false)
		case '\\':
			pos = skipEscape(s, pos)
			var q quantifierKind
			q, pos = consumeQuantifier(s, pos)
			applyQuantifier(&out, q, shape{}, false)
		case '(':
			var inner shape
			var empty bool
			var innerStart int
			innerStart, pos, empty = groupContentStart(s, pos)
			if !empty {
				inner, pos = scanSequence(s, innerStart, true)
			}
			mergeShape(&out, inner)
			var q quantifierKind
			q, pos = consumeQuantifier(s, pos)
			applyQuantifier(&out, q, inner, true)
		default:
			pos = advanceRune(s, pos)
			var q quantifierKind
			q, pos = consumeQuantifier(s, pos)
			applyQuantifier(&out, q, shape{}, false)
		}
	}
	return out, pos
}

func advanceRune(s string, pos int) int {
	if pos >= len(s) {
		return pos
	}
	return pos + 1
}

func applyQuantifier(out *shape, q quantifierKind, inner shape, isGroup bool) {
	if q.kind == 0 {
		return
	}
	optional := q.kind == '?' || (q.kind == '{' && q.optional)
	out.hasQuantifier = true
	if !optional {
		out.hasStrongQuant = true
	}
	if optional {
		out.hasQuest = true
	}

	// A non-optional quantifier over a group containing another strong
	// quantifier is a nested-quantifier construct.
	if isGroup && !optional && inner.hasStrongQuant {
		out.hasNested = true
	}
	// An optional group, or an optional element inside a quantified group,
	// is the separate optional-group-plus-quantifier construct.
	if isGroup && (optional || inner.hasQuest) {
		out.hasOptional = true
	}
}

type quantifierKind struct {
	kind     byte
	optional bool
}

func consumeQuantifier(s string, pos int) (quantifierKind, int) {
	if pos >= len(s) {
		return quantifierKind{}, pos
	}
	switch s[pos] {
	case '*', '+', '?':
		kind := s[pos]
		pos++
		if pos < len(s) && s[pos] == '?' {
			pos++
		}
		return quantifierKind{kind: kind, optional: kind == '?'}, pos
	case '{':
		end := pos + 1
		for end < len(s) && s[end] != '}' {
			end++
		}
		if end >= len(s) || !validRepeatBody(s[pos+1:end]) {
			return quantifierKind{}, pos
		}
		body := s[pos+1 : end]
		optional := isOptionalRepeat(body)
		pos = end + 1
		if pos < len(s) && s[pos] == '?' {
			pos++
		}
		return quantifierKind{kind: '{', optional: optional}, pos
	default:
		return quantifierKind{}, pos
	}
}

func validRepeatBody(body string) bool {
	if body == "" {
		return false
	}
	seenDigit := false
	seenComma := false
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] >= '0' && body[i] <= '9':
			seenDigit = true
		case body[i] == ',' && !seenComma:
			seenComma = true
		default:
			return false
		}
	}
	return seenDigit
}

func isOptionalRepeat(body string) bool {
	comma := strings.IndexByte(body, ',')
	if comma < 0 {
		return body == "0"
	}
	min := body[:comma]
	max := body[comma+1:]
	if min != "0" {
		return false
	}
	return max == "0" || max == "1"
}

func skipCharClass(s string, pos int) int {
	i := pos + 1
	if i < len(s) && s[i] == '^' {
		i++
	}
	if i < len(s) && s[i] == ']' {
		i++
	}
	for i < len(s) {
		if s[i] == '\\' {
			i = skipEscape(s, i)
			continue
		}
		if s[i] == '[' && i+1 < len(s) && (s[i+1] == ':' || s[i+1] == '.' || s[i+1] == '=') {
			marker := s[i+1]
			i += 2
			for i+1 < len(s) && !(s[i] == marker && s[i+1] == ']') {
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			continue
		}
		if s[i] == ']' {
			return i + 1
		}
		i++
	}
	return len(s)
}

func skipEscape(s string, pos int) int {
	if pos >= len(s) {
		return pos
	}
	i := pos + 1
	if i >= len(s) {
		return i
	}
	if s[i] == 'Q' {
		i++
		for i+1 < len(s) {
			if s[i] == '\\' && s[i+1] == 'E' {
				return i + 2
			}
			i++
		}
		return len(s)
	}
	if s[i] == 'x' || s[i] == 'p' || s[i] == 'P' {
		if i+1 < len(s) && s[i+1] == '{' {
			i += 2
			for i < len(s) && s[i] != '}' {
				i++
			}
			if i < len(s) {
				return i + 1
			}
			return len(s)
		}
	}
	return i + 1
}

func groupContentStart(s string, pos int) (contentStart int, afterEmptyGroup int, empty bool) {
	i := pos + 1
	if i >= len(s) || s[i] != '?' {
		return i, i, false
	}
	i++
	if i >= len(s) {
		return i, i, false
	}
	if s[i] == ':' {
		return i + 1, i + 1, false
	}
	if s[i] == 'P' && i+1 < len(s) && s[i+1] == '<' {
		i += 2
		for i < len(s) && s[i] != '>' {
			i++
		}
		if i < len(s) && s[i] == '>' {
			return i + 1, i + 1, false
		}
		return i, i, false
	}
	if s[i] == '<' {
		i++
		for i < len(s) && s[i] != '>' {
			i++
		}
		if i < len(s) && s[i] == '>' {
			return i + 1, i + 1, false
		}
		return i, i, false
	}
	for i < len(s) {
		switch s[i] {
		case ':':
			return i + 1, i + 1, false
		case ')':
			return i + 1, i + 1, true
		default:
			i++
		}
	}
	return i, i, false
}

type snapshotState struct {
	Config      PatternConfig   `json:"config"`
	WindowStart int             `json:"window_start"`
	Stats       PatternStats    `json:"stats"`
	Patterns    []PatternRecord `json:"patterns"`
}

type snapshotEnvelope struct {
	Magic    string        `json:"magic"`
	Version  int           `json:"version"`
	Checksum string        `json:"checksum"`
	State    snapshotState `json:"state"`
}

func saturatingAdd(a, b int) int {
	maxInt := int(^uint(0) >> 1)
	if b <= 0 {
		return a
	}
	if a > maxInt-b {
		return maxInt
	}
	return a + b
}
