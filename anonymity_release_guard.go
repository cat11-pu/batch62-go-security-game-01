package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while preparing and publishing anonymity views.
var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrUnknownColumn     = errors.New("unknown column")
	ErrHierarchyConflict = errors.New("hierarchy conflict")
	ErrInvalidRow        = errors.New("invalid row")
	ErrTooManyRows       = errors.New("row budget exhausted")
	ErrNoRows            = errors.New("no rows loaded")
	ErrCannotGeneralize  = errors.New("cannot generalize further")
	ErrSuppressionBudget = errors.New("suppression budget exhausted")
	ErrReleaseFloor      = errors.New("remaining rows below release floor")
	ErrLevelRegression   = errors.New("generalization level regression")
	ErrGenerationBudget  = errors.New("generation budget exhausted")
	ErrStaleGeneration   = errors.New("stale generation snapshot")
	ErrBadSnapshot       = errors.New("malformed release snapshot")
)

// ReleaseConfig carries the quasi-identifier columns, thresholds and budgets.
type ReleaseConfig struct {
	QuasiColumns         []string
	SensitiveColumn      string
	MinClassSize         int
	MinSensitiveDistinct int
	SuppressionBudget    int
	MinRemainingRows     int
	MaxLevels            int
	MaxRows              int
	MaxGenerations       int
}

// HierarchyEdge maps one quasi-identifier value to its parent at the next
// generalization level.
type HierarchyEdge struct {
	Column string
	Child  string
	Parent string
}

// ReleaseRow is one record of the dataset.
type ReleaseRow struct {
	ID        string
	Quasi     []string
	Sensitive string
}

// ReleasePlan is the outcome of generalization and suppression before a view
// is published.
type ReleasePlan struct {
	Levels            []int
	Rows              []ReleaseRow
	Suppressed        int
	SuppressedClasses int
	Classes           int
}

// ReleaseView is one frozen published view.
type ReleaseView struct {
	Generation int
	Levels     []int
	Rows       []ReleaseRow
	Suppressed int
	Classes    int
}

// ReleaseStats reports row, generation and suppression totals.
type ReleaseStats struct {
	Rows            int
	Generations     int
	Suppressed      int
	Generalizations int
	Rejected        int
}

// AnonymityReleaseGuard owns the dataset rows, hierarchy edges, current levels
// and frozen published views.
type AnonymityReleaseGuard struct {
	cfg       ReleaseConfig
	mu        sync.Mutex
	hierarchy map[string]map[string]string
	rows      []ReleaseRow
	levels    []int
	views     []ReleaseView
	stats     ReleaseStats
}

// NewAnonymityReleaseGuard builds an empty guard with the given policy.
func NewAnonymityReleaseGuard(cfg ReleaseConfig) *AnonymityReleaseGuard {
	cfg = cloneReleaseConfig(cfg)
	return &AnonymityReleaseGuard{
		cfg:       cfg,
		hierarchy: make(map[string]map[string]string),
		levels:    make([]int, len(cfg.QuasiColumns)),
	}
}

// Config returns the policy the guard was built with.
func (g *AnonymityReleaseGuard) Config() ReleaseConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneReleaseConfig(g.cfg)
}

// AddHierarchy registers one parent edge for a quasi-identifier value.
func (g *AnonymityReleaseGuard) AddHierarchy(edge HierarchyEdge) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validReleaseConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if _, ok := quasiColumnIndex(g.cfg, edge.Column); !ok {
		return ErrUnknownColumn
	}

	columnMap := g.hierarchy[edge.Column]
	if columnMap == nil {
		columnMap = make(map[string]string)
		g.hierarchy[edge.Column] = columnMap
	}

	if _, exists := columnMap[edge.Child]; exists {
		return ErrHierarchyConflict
	}
	if edge.Child == edge.Parent {
		return ErrHierarchyConflict
	}

	// Walk parent links already registered for this column. Reaching the new
	// child means this edge would close a cycle.
	for current := edge.Parent; ; {
		if current == edge.Child {
			return ErrHierarchyConflict
		}
		parent, ok := columnMap[current]
		if !ok {
			break
		}
		current = parent
	}

	columnMap[edge.Child] = edge.Parent
	return nil
}

// LoadRows validates and replaces the draft dataset rows.
func (g *AnonymityReleaseGuard) LoadRows(rows []ReleaseRow) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validReleaseConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if len(rows) == 0 {
		return ErrNoRows
	}
	if len(rows) > g.cfg.MaxRows {
		return ErrTooManyRows
	}
	if err := validateReleaseRows(g.cfg, rows); err != nil {
		return err
	}

	g.rows = cloneReleaseRows(rows)
	g.stats.Rows = len(rows)
	return nil
}

// CurrentLevels returns the current generalization levels.
func (g *AnonymityReleaseGuard) CurrentLevels() []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.levelsCopyLocked()
}

// SetLevels raises the current generalization levels.
func (g *AnonymityReleaseGuard) SetLevels(levels []int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validReleaseConfig(g.cfg) {
		return ErrInvalidConfig
	}

	quasiCount := len(g.cfg.QuasiColumns)
	if len(levels) != quasiCount {
		return ErrInvalidRequest
	}

	current := g.levelsCopyLocked()
	for i, level := range levels {
		if level < current[i] {
			return ErrLevelRegression
		}
	}

	maxLevels := g.maxLevelsLocked()
	for i, level := range levels {
		if level < 0 || level > maxLevels[i] {
			return ErrInvalidRequest
		}
	}

	increase := 0
	for i, level := range levels {
		if level > current[i] {
			increase += level - current[i]
		}
	}
	g.levels = cloneInts(levels)
	g.stats.Generalizations += increase
	return nil
}

// Plan computes generalization and suppression without publishing a view.
func (g *AnonymityReleaseGuard) Plan() (ReleasePlan, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan, err := g.planLocked()
	if err != nil {
		g.stats.Rejected++
		return ReleasePlan{}, err
	}
	return plan, nil
}

// Publish freezes the current plan as a new generation.
func (g *AnonymityReleaseGuard) Publish() (ReleaseView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validReleaseConfig(g.cfg) {
		g.stats.Rejected++
		return ReleaseView{}, ErrInvalidConfig
	}
	if len(g.views) >= g.cfg.MaxGenerations {
		g.stats.Rejected++
		return ReleaseView{}, ErrGenerationBudget
	}

	plan, err := g.planLocked()
	if err != nil {
		g.stats.Rejected++
		return ReleaseView{}, err
	}

	generation := 1
	if len(g.views) > 0 {
		generation = g.views[len(g.views)-1].Generation + 1
	}

	current := g.levelsCopyLocked()
	increase := 0
	for i := range plan.Levels {
		if plan.Levels[i] > current[i] {
			increase += plan.Levels[i] - current[i]
		}
	}

	g.levels = cloneInts(plan.Levels)
	g.stats.Generalizations += increase
	g.stats.Suppressed += plan.Suppressed
	g.stats.Generations++

	view := ReleaseView{
		Generation: generation,
		Levels:     cloneInts(plan.Levels),
		Rows:       cloneReleaseRows(plan.Rows),
		Suppressed: plan.Suppressed,
		Classes:    plan.Classes,
	}
	g.views = append(g.views, view)
	return cloneReleaseView(view), nil
}

// View returns one frozen published view.
func (g *AnonymityReleaseGuard) View(generation int) (ReleaseView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, view := range g.views {
		if view.Generation == generation {
			return cloneReleaseView(view), true
		}
	}
	return ReleaseView{}, false
}

// Latest returns the most recent frozen view.
func (g *AnonymityReleaseGuard) Latest() (ReleaseView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.views) == 0 {
		return ReleaseView{}, false
	}
	return cloneReleaseView(g.views[len(g.views)-1]), true
}

// Stats reports row, generation and suppression totals.
func (g *AnonymityReleaseGuard) Stats() ReleaseStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Rows = len(g.rows)
	return stats
}

// Reset clears rows, levels, views and counters while keeping the config and
// hierarchy edges.
func (g *AnonymityReleaseGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.rows = nil
	g.levels = make([]int, len(g.cfg.QuasiColumns))
	g.views = nil
	g.stats = ReleaseStats{}
}

const releaseSnapshotVersion = 1

type releaseSnapshot struct {
	Version   int             `json:"version"`
	Config    ReleaseConfig   `json:"config"`
	Hierarchy []HierarchyEdge `json:"hierarchy"`
	Rows      []ReleaseRow    `json:"rows"`
	Levels    []int           `json:"levels"`
	Views     []ReleaseView   `json:"views"`
	Stats     ReleaseStats    `json:"stats"`
}

// Snapshot exports the config, hierarchy, rows, levels, views and counters.
func (g *AnonymityReleaseGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	edges := make([]HierarchyEdge, 0)
	for _, column := range g.cfg.QuasiColumns {
		for child, parent := range g.hierarchy[column] {
			edges = append(edges, HierarchyEdge{
				Column: column,
				Child:  child,
				Parent: parent,
			})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Column != edges[j].Column {
			return quasiColumnOrder(g.cfg, edges[i].Column) < quasiColumnOrder(g.cfg, edges[j].Column)
		}
		return edges[i].Child < edges[j].Child
	})

	snapshot := releaseSnapshot{
		Version:   releaseSnapshotVersion,
		Config:    cloneReleaseConfig(g.cfg),
		Hierarchy: edges,
		Rows:      cloneReleaseRows(g.rows),
		Levels:    g.levelsCopyLocked(),
		Views:     cloneReleaseViews(g.views),
		Stats:     g.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the guard state from a snapshot.
func (g *AnonymityReleaseGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot releaseSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != releaseSnapshotVersion {
		return ErrBadSnapshot
	}

	cfg := cloneReleaseConfig(snapshot.Config)
	if !validReleaseConfig(cfg) {
		return ErrBadSnapshot
	}

	hierarchy := make(map[string]map[string]string)
	for _, edge := range snapshot.Hierarchy {
		if err := addReleaseHierarchy(cfg, hierarchy, edge); err != nil {
			return ErrBadSnapshot
		}
	}

	quasiCount := len(cfg.QuasiColumns)
	if len(snapshot.Levels) != quasiCount {
		return ErrBadSnapshot
	}
	maxLevels := releaseMaxLevels(cfg, hierarchy)
	for i, level := range snapshot.Levels {
		if level < 0 || level > maxLevels[i] {
			return ErrBadSnapshot
		}
	}

	if len(snapshot.Rows) > cfg.MaxRows {
		return ErrBadSnapshot
	}
	if len(snapshot.Rows) > 0 {
		if err := validateReleaseRows(cfg, snapshot.Rows); err != nil {
			return ErrBadSnapshot
		}
	}

	views := cloneReleaseViews(snapshot.Views)
	if len(views) > cfg.MaxGenerations {
		return ErrBadSnapshot
	}
	for i, view := range views {
		if view.Generation != i+1 {
			return ErrBadSnapshot
		}
		if len(view.Levels) != quasiCount || view.Suppressed < 0 || view.Classes < 0 {
			return ErrBadSnapshot
		}
		for column, level := range view.Levels {
			if level < 0 || level > maxLevels[column] {
				return ErrBadSnapshot
			}
		}
		if len(view.Rows) > cfg.MaxRows {
			return ErrBadSnapshot
		}
		if len(view.Rows) > 0 {
			if err := validateReleaseRows(cfg, view.Rows); err != nil {
				return ErrBadSnapshot
			}
		}
		if i > 0 {
			previousLevels := views[i-1].Levels
			for column, level := range view.Levels {
				if level < previousLevels[column] {
					return ErrBadSnapshot
				}
			}
		}
	}

	latestLevels := make([]int, quasiCount)
	if len(views) > 0 {
		latestLevels = cloneInts(views[len(views)-1].Levels)
	}
	for i, level := range snapshot.Levels {
		if level < latestLevels[i] {
			return ErrBadSnapshot
		}
	}

	stats := snapshot.Stats
	if stats.Rows < 0 || stats.Generations < 0 || stats.Suppressed < 0 || stats.Generalizations < 0 || stats.Rejected < 0 {
		return ErrBadSnapshot
	}
	if stats.Rows != len(snapshot.Rows) || stats.Generations != len(views) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	currentLatestGeneration := 0
	if len(g.views) > 0 {
		currentLatestGeneration = g.views[len(g.views)-1].Generation
	}
	snapshotLatestGeneration := 0
	if len(views) > 0 {
		snapshotLatestGeneration = views[len(views)-1].Generation
	}
	if snapshotLatestGeneration < currentLatestGeneration {
		return ErrStaleGeneration
	}

	currentLevels := g.levelsCopyLocked()
	for i, level := range snapshot.Levels {
		if level < currentLevels[i] {
			return ErrStaleGeneration
		}
	}

	g.cfg = cfg
	g.hierarchy = hierarchy
	g.rows = cloneReleaseRows(snapshot.Rows)
	g.levels = cloneInts(snapshot.Levels)
	g.views = views
	g.stats = stats
	return nil
}

func (g *AnonymityReleaseGuard) planLocked() (ReleasePlan, error) {
	if !validReleaseConfig(g.cfg) {
		return ReleasePlan{}, ErrInvalidConfig
	}
	if len(g.rows) == 0 {
		return ReleasePlan{}, ErrNoRows
	}

	levels := g.levelsCopyLocked()
	maximums := g.maxLevelsLocked()

	for {
		classes := g.partitionLocked(levels)
		var lowClass *releaseClass
		for i := range classes {
			if len(classes[i].rowIndexes) < g.cfg.MinClassSize {
				lowClass = &classes[i]
				break
			}
		}
		if lowClass == nil {
			break
		}

		advanced := false
		for column := range g.cfg.QuasiColumns {
			if levels[column] >= maximums[column] {
				continue
			}
			currentValue := lowClass.values[column]
			if _, ok := g.hierarchy[g.cfg.QuasiColumns[column]][currentValue]; ok {
				levels[column]++
				advanced = true
				break
			}
		}
		if !advanced {
			return ReleasePlan{}, ErrCannotGeneralize
		}
	}

	classes := g.partitionLocked(levels)
	plan := ReleasePlan{
		Levels:  cloneInts(levels),
		Classes: len(classes),
	}

	suppressedRows := make([]bool, len(g.rows))
	for _, class := range classes {
		distinctSensitive := make(map[string]struct{})
		for _, rowIndex := range class.rowIndexes {
			distinctSensitive[g.rows[rowIndex].Sensitive] = struct{}{}
		}
		if len(distinctSensitive) < g.cfg.MinSensitiveDistinct {
			plan.Suppressed += len(class.rowIndexes)
			plan.SuppressedClasses++
			for _, rowIndex := range class.rowIndexes {
				suppressedRows[rowIndex] = true
			}
		}
	}

	if plan.Suppressed > g.cfg.SuppressionBudget {
		return ReleasePlan{}, ErrSuppressionBudget
	}
	if len(g.rows)-plan.Suppressed < g.cfg.MinRemainingRows {
		return ReleasePlan{}, ErrReleaseFloor
	}

	plan.Rows = make([]ReleaseRow, 0, len(g.rows)-plan.Suppressed)
	for rowIndex, row := range g.rows {
		if suppressedRows[rowIndex] {
			continue
		}
		plan.Rows = append(plan.Rows, generalizedReleaseRow(row, levels, g.hierarchy, g.cfg.QuasiColumns))
	}
	return plan, nil
}

type releaseClass struct {
	key        string
	values     []string
	rowIndexes []int
}

func (g *AnonymityReleaseGuard) partitionLocked(levels []int) []releaseClass {
	classesByKey := make(map[string]int)
	classes := make([]releaseClass, 0)

	for rowIndex, row := range g.rows {
		values := make([]string, len(g.cfg.QuasiColumns))
		var key strings.Builder
		for column, name := range g.cfg.QuasiColumns {
			values[column] = generalizedValue(row.Quasi[column], levels[column], g.hierarchy[name])
			encoded := strconv.Itoa(len(values[column]))
			key.WriteString(encoded)
			key.WriteByte(':')
			key.WriteString(values[column])
			key.WriteByte(';')
		}

		encodedKey := key.String()
		classIndex, ok := classesByKey[encodedKey]
		if !ok {
			classIndex = len(classes)
			classesByKey[encodedKey] = classIndex
			classes = append(classes, releaseClass{
				key:        encodedKey,
				values:     values,
				rowIndexes: []int{rowIndex},
			})
			continue
		}
		classes[classIndex].rowIndexes = append(classes[classIndex].rowIndexes, rowIndex)
	}
	return classes
}

func generalizedValue(value string, level int, hierarchy map[string]string) string {
	for currentLevel := 0; currentLevel < level; currentLevel++ {
		parent, ok := hierarchy[value]
		if !ok {
			break
		}
		value = parent
	}
	return value
}

func generalizedReleaseRow(row ReleaseRow, levels []int, hierarchy map[string]map[string]string, quasiColumns []string) ReleaseRow {
	result := ReleaseRow{
		ID:        row.ID,
		Quasi:     make([]string, len(row.Quasi)),
		Sensitive: row.Sensitive,
	}
	for column, name := range quasiColumns {
		result.Quasi[column] = generalizedValue(row.Quasi[column], levels[column], hierarchy[name])
	}
	return result
}

func (g *AnonymityReleaseGuard) levelsCopyLocked() []int {
	if len(g.levels) != len(g.cfg.QuasiColumns) {
		return make([]int, len(g.cfg.QuasiColumns))
	}
	return cloneInts(g.levels)
}

func (g *AnonymityReleaseGuard) maxLevelsLocked() []int {
	return releaseMaxLevels(g.cfg, g.hierarchy)
}

func validReleaseConfig(cfg ReleaseConfig) bool {
	if len(cfg.QuasiColumns) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(cfg.QuasiColumns))
	for _, column := range cfg.QuasiColumns {
		if column == "" {
			return false
		}
		if _, ok := seen[column]; ok {
			return false
		}
		seen[column] = struct{}{}
	}
	if cfg.SensitiveColumn != "" {
		if _, ok := seen[cfg.SensitiveColumn]; ok {
			return false
		}
	}
	if cfg.MinClassSize < 1 || cfg.MinSensitiveDistinct < 1 {
		return false
	}
	if cfg.SuppressionBudget < 0 || cfg.MinRemainingRows < 0 {
		return false
	}
	if cfg.MaxLevels <= 0 || cfg.MaxRows <= 0 || cfg.MaxGenerations <= 0 {
		return false
	}
	return true
}

func quasiColumnIndex(cfg ReleaseConfig, column string) (int, bool) {
	for i, candidate := range cfg.QuasiColumns {
		if candidate == column {
			return i, true
		}
	}
	return 0, false
}

func quasiColumnOrder(cfg ReleaseConfig, column string) int {
	if index, ok := quasiColumnIndex(cfg, column); ok {
		return index
	}
	return len(cfg.QuasiColumns)
}

func validateReleaseRows(cfg ReleaseConfig, rows []ReleaseRow) error {
	seenIDs := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if row.ID == "" {
			return ErrInvalidRow
		}
		if _, ok := seenIDs[row.ID]; ok {
			return ErrInvalidRow
		}
		seenIDs[row.ID] = struct{}{}
		if len(row.Quasi) != len(cfg.QuasiColumns) {
			return ErrInvalidRow
		}
	}
	return nil
}

func addReleaseHierarchy(cfg ReleaseConfig, hierarchy map[string]map[string]string, edge HierarchyEdge) error {
	if _, ok := quasiColumnIndex(cfg, edge.Column); !ok {
		return ErrUnknownColumn
	}

	columnMap := hierarchy[edge.Column]
	if columnMap == nil {
		columnMap = make(map[string]string)
		hierarchy[edge.Column] = columnMap
	}
	if _, exists := columnMap[edge.Child]; exists {
		return ErrHierarchyConflict
	}
	if edge.Child == edge.Parent {
		return ErrHierarchyConflict
	}
	for current := edge.Parent; ; {
		if current == edge.Child {
			return ErrHierarchyConflict
		}
		parent, ok := columnMap[current]
		if !ok {
			break
		}
		current = parent
	}
	columnMap[edge.Child] = edge.Parent
	return nil
}

func releaseMaxLevels(cfg ReleaseConfig, hierarchy map[string]map[string]string) []int {
	maxLevels := make([]int, len(cfg.QuasiColumns))
	for column, name := range cfg.QuasiColumns {
		depth := hierarchyDepth(hierarchy[name])
		if depth > cfg.MaxLevels {
			depth = cfg.MaxLevels
		}
		maxLevels[column] = depth
	}
	return maxLevels
}

func hierarchyDepth(hierarchy map[string]string) int {
	maximum := 0
	visiting := make(map[string]bool)
	memo := make(map[string]int)

	var depth func(string) int
	depth = func(value string) int {
		if known, ok := memo[value]; ok {
			return known
		}
		if visiting[value] {
			return 0
		}
		visiting[value] = true
		parent, ok := hierarchy[value]
		result := 0
		if ok {
			result = 1 + depth(parent)
		}
		delete(visiting, value)
		memo[value] = result
		return result
	}

	for child := range hierarchy {
		candidate := depth(child)
		if candidate > maximum {
			maximum = candidate
		}
	}
	return maximum
}

func cloneReleaseConfig(cfg ReleaseConfig) ReleaseConfig {
	cfg.QuasiColumns = cloneStrings(cfg.QuasiColumns)
	return cfg
}

func cloneReleaseRows(rows []ReleaseRow) []ReleaseRow {
	if rows == nil {
		return nil
	}
	result := make([]ReleaseRow, len(rows))
	for i, row := range rows {
		result[i] = ReleaseRow{
			ID:        row.ID,
			Quasi:     cloneStrings(row.Quasi),
			Sensitive: row.Sensitive,
		}
	}
	return result
}

func cloneReleaseView(view ReleaseView) ReleaseView {
	return ReleaseView{
		Generation: view.Generation,
		Levels:     cloneInts(view.Levels),
		Rows:       cloneReleaseRows(view.Rows),
		Suppressed: view.Suppressed,
		Classes:    view.Classes,
	}
}

func cloneReleaseViews(views []ReleaseView) []ReleaseView {
	if views == nil {
		return nil
	}
	result := make([]ReleaseView, len(views))
	for i, view := range views {
		result[i] = cloneReleaseView(view)
	}
	return result
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	result := make([]int, len(values))
	copy(result, values)
	return result
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}
