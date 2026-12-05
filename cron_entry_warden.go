package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported while loading job files, evaluating admission policy and
// running user job tables.
var (
	ErrInvalidRequest     = errors.New("invalid job request")
	ErrFileNotOwned       = errors.New("job file is not owned by the user")
	ErrFileInsecure       = errors.New("job file or parent directory is writable by others")
	ErrGroupDenied        = errors.New("user group is denied")
	ErrUserNotAllowed     = errors.New("user group is not allowed")
	ErrEntryBudget        = errors.New("job entry budget exhausted")
	ErrEnvBudget          = errors.New("environment budget exhausted")
	ErrTableNotFound      = errors.New("job table not found")
	ErrNotRunning         = errors.New("no instance is running")
	ErrGenerationMismatch = errors.New("job table generation mismatch")
	ErrBadSnapshot        = errors.New("malformed job snapshot")
)

const (
	snapshotMagic   = "gsb/batch62-go-safety-sys-09:cron-entry-warden:snapshot"
	snapshotVersion = 1
)

// CronConfig carries the per-user entry and environment bounds. A
// non-positive bound means no bound.
type CronConfig struct {
	MaxEntriesPerUser  int
	MaxEnvBytesPerUser int
}

// Principal is one user with the groups it belongs to.
type Principal struct {
	Name   string
	Groups []string
}

// JobEntry is one scheduled command.
type JobEntry struct {
	Schedule string
	Command  string
}

// JobFile is one submitted job file together with its ownership properties.
type JobFile struct {
	Path                   string
	Owner                  string
	GroupWritable          bool
	OtherWritable          bool
	ParentWritableByOthers bool
	Entries                []JobEntry
	Env                    []string
}

// JobTable is one loaded job table generation.
type JobTable struct {
	User       string
	Generation int
	Entries    []JobEntry
	EnvBytes   int
}

// TriggerResult reports whether a trigger started or was skipped.
type TriggerResult struct {
	User       string
	Generation int
	Ran        bool
	Skipped    bool
}

// CronStats reports loaded users, entries, running instances and counters.
type CronStats struct {
	Users    int
	Entries  int
	Running  int
	Skipped  int
	Rejected int
}

// runningInstance is the run-time view of one triggered instance. It keeps the
// generation and entry snapshot the table had when the trigger started, so a
// later table replacement never rewrites the running old instance.
type runningInstance struct {
	generation int
	entries    []JobEntry
}

// userState aggregates the current table generation and the single live
// instance slot of one user.
type userState struct {
	table      *JobTable
	generation int
	running    *runningInstance
	lastEnd    int64
	hasLastEnd bool
}

// CronEntryWarden owns the per-user job tables, the admission policy and the
// single-instance run state. All exported operations take w.mu, so table
// replacement, trigger and finish run in one critical section and every
// running instance observes the entry snapshot it started with.
type CronEntryWarden struct {
	cfg           CronConfig
	mu            sync.Mutex
	allowedGroups []string
	deniedGroups  []string
	users         map[string]*userState
	tick          int64
	skipped       int
	rejected      int
}

// NewCronEntryWarden builds an empty warden with the given bounds.
func NewCronEntryWarden(cfg CronConfig) *CronEntryWarden {
	return &CronEntryWarden{
		cfg:   cfg,
		users: make(map[string]*userState),
	}
}

// Config returns the bounds the warden was built with.
func (w *CronEntryWarden) Config() CronConfig {
	return w.cfg
}

// normalizeGroups rejects blank names and de-duplicates names while keeping
// first-occurrence order.
func normalizeGroups(groups []string) ([]string, error) {
	seen := make(map[string]struct{}, len(groups))
	result := make([]string, 0, len(groups))
	for _, group := range groups {
		if strings.TrimSpace(group) == "" {
			return nil, ErrInvalidRequest
		}
		if _, exists := seen[group]; exists {
			continue
		}
		seen[group] = struct{}{}
		result = append(result, group)
	}
	return result, nil
}

func containsGroup(groups []string, want string) bool {
	for _, group := range groups {
		if group == want {
			return true
		}
	}
	return false
}

// cloneEntries returns an independent copy of an entry slice so callers and
// later table replacements cannot mutate a published snapshot.
func cloneEntries(entries []JobEntry) []JobEntry {
	cloned := make([]JobEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

// SetPolicy replaces the allowed and denied group lists. Blank names are
// rejected and duplicates are collapsed; the two lists may overlap and
// adjudication always gives the denied list precedence.
func (w *CronEntryWarden) SetPolicy(allowedGroups, deniedGroups []string) error {
	allowed, err := normalizeGroups(allowedGroups)
	if err != nil {
		return err
	}
	denied, err := normalizeGroups(deniedGroups)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.allowedGroups = allowed
	w.deniedGroups = denied
	return nil
}

// validateInstallRequest enforces the non-empty user, file path and every
// entry schedule/command requirement.
func validateInstallRequest(principal Principal, file JobFile) error {
	if strings.TrimSpace(principal.Name) == "" {
		return ErrInvalidRequest
	}
	if strings.TrimSpace(file.Path) == "" {
		return ErrInvalidRequest
	}
	for _, entry := range file.Entries {
		if strings.TrimSpace(entry.Schedule) == "" || strings.TrimSpace(entry.Command) == "" {
			return ErrInvalidRequest
		}
	}
	return nil
}

// admit evaluates the policy with deny-first precedence. The caller holds w.mu.
func (w *CronEntryWarden) admit(principal Principal) error {
	for _, group := range principal.Groups {
		if containsGroup(w.deniedGroups, group) {
			return ErrGroupDenied
		}
	}
	if len(w.allowedGroups) == 0 {
		return nil
	}
	for _, group := range principal.Groups {
		if containsGroup(w.allowedGroups, group) {
			return nil
		}
	}
	return ErrUserNotAllowed
}

func environmentByteSize(env []string) int {
	total := 0
	for _, item := range env {
		total += len(item)
	}
	return total
}

// Install validates one job file and atomically replaces the user table.
// Every failure is counted as a rejection and leaves the previous table and
// generation untouched; a successful replacement bumps the generation by
// one without disturbing an already running instance.
func (w *CronEntryWarden) Install(principal Principal, file JobFile) (JobTable, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateInstallRequest(principal, file); err != nil {
		w.rejected++
		return JobTable{}, err
	}
	if file.Owner != principal.Name {
		w.rejected++
		return JobTable{}, ErrFileNotOwned
	}
	if file.GroupWritable || file.OtherWritable || file.ParentWritableByOthers {
		w.rejected++
		return JobTable{}, ErrFileInsecure
	}
	if err := w.admit(principal); err != nil {
		w.rejected++
		return JobTable{}, err
	}
	if w.cfg.MaxEntriesPerUser > 0 && len(file.Entries) > w.cfg.MaxEntriesPerUser {
		w.rejected++
		return JobTable{}, ErrEntryBudget
	}
	envBytes := environmentByteSize(file.Env)
	if w.cfg.MaxEnvBytesPerUser > 0 && envBytes > w.cfg.MaxEnvBytesPerUser {
		w.rejected++
		return JobTable{}, ErrEnvBudget
	}

	state := w.users[principal.Name]
	if state == nil {
		state = &userState{}
		w.users[principal.Name] = state
	}
	generation := state.generation + 1
	table := &JobTable{
		User:       principal.Name,
		Generation: generation,
		Entries:    cloneEntries(file.Entries),
		EnvBytes:   envBytes,
	}
	state.table = table
	state.generation = generation

	result := *table
	result.Entries = cloneEntries(table.Entries)
	return result, nil
}

// Table returns a defensive copy of the current job table of one user.
func (w *CronEntryWarden) Table(user string) (JobTable, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := w.users[user]
	if state == nil || state.table == nil {
		return JobTable{}, false
	}
	table := *state.table
	table.Entries = cloneEntries(state.table.Entries)
	return table, true
}

// SetTick moves the logical clock used for overlap decisions. The clock is
// only advanced through this call; system time is never read.
func (w *CronEntryWarden) SetTick(tick int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick = tick
}

// Trigger starts one instance for a user or skips it when one is running or
// the logical clock is not later than the previous run's end tick.
func (w *CronEntryWarden) Trigger(user string) (TriggerResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	state := w.users[user]
	if state == nil || state.table == nil {
		return TriggerResult{}, ErrTableNotFound
	}

	if state.running != nil {
		w.skipped++
		return TriggerResult{
			User:       user,
			Generation: state.running.generation,
			Skipped:    true,
		}, nil
	}
	if state.hasLastEnd && w.tick <= state.lastEnd {
		w.skipped++
		return TriggerResult{
			User:       user,
			Generation: state.table.Generation,
			Skipped:    true,
		}, nil
	}

	generation := state.table.Generation
	state.running = &runningInstance{
		generation: generation,
		entries:    cloneEntries(state.table.Entries),
	}
	return TriggerResult{
		User:       user,
		Generation: generation,
		Ran:        true,
	}, nil
}

// Finish ends the running instance whose loaded generation equals the
// supplied generation. A mismatched generation is rejected and the instance
// keeps occupying the single-instance slot.
func (w *CronEntryWarden) Finish(user string, generation int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	state := w.users[user]
	if state == nil || state.table == nil {
		return ErrTableNotFound
	}
	if state.running == nil {
		return ErrNotRunning
	}
	if state.running.generation != generation {
		return ErrGenerationMismatch
	}
	state.running = nil
	state.lastEnd = w.tick
	state.hasLastEnd = true
	return nil
}

// Stats reports users, entries, running instances and the cumulative counters.
func (w *CronEntryWarden) Stats() CronStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := CronStats{Skipped: w.skipped, Rejected: w.rejected}
	for _, state := range w.users {
		if state.table != nil {
			stats.Users++
			stats.Entries += len(state.table.Entries)
		}
		if state.running != nil {
			stats.Running++
		}
	}
	return stats
}

// snapshotPayload is the versioned representation of the whole warden state:
// tables, table generations, running generations and their entry snapshots,
// logical clock, policy and counters.
type snapshotPayload struct {
	Magic         string         `json:"magic"`
	Version       int            `json:"version"`
	Tick          int64          `json:"tick"`
	AllowedGroups []string       `json:"allowed_groups"`
	DeniedGroups  []string       `json:"denied_groups"`
	Skipped       int            `json:"skipped"`
	Rejected      int            `json:"rejected"`
	Users         []snapshotUser `json:"users"`
}

type snapshotUser struct {
	Name           string     `json:"name"`
	Generation     int        `json:"generation"`
	Entries        []JobEntry `json:"entries"`
	EnvBytes       int        `json:"env_bytes"`
	RunningGen     int        `json:"running_generation"`
	RunningEntries []JobEntry `json:"running_entries,omitempty"`
	LastEndTick    int64      `json:"last_end_tick"`
	HasLastEnd     bool       `json:"has_last_end"`
}

// Snapshot serializes the complete warden state.
func (w *CronEntryWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	payload := snapshotPayload{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Tick:          w.tick,
		AllowedGroups: append([]string(nil), w.allowedGroups...),
		DeniedGroups:  append([]string(nil), w.deniedGroups...),
		Skipped:       w.skipped,
		Rejected:      w.rejected,
		Users:         make([]snapshotUser, 0, len(w.users)),
	}
	for name, state := range w.users {
		record := snapshotUser{
			Name:        name,
			LastEndTick: state.lastEnd,
			HasLastEnd:  state.hasLastEnd,
		}
		if state.table != nil {
			record.Generation = state.table.Generation
			record.Entries = cloneEntries(state.table.Entries)
			record.EnvBytes = state.table.EnvBytes
		}
		if state.running != nil {
			record.RunningGen = state.running.generation
			record.RunningEntries = cloneEntries(state.running.entries)
		}
		payload.Users = append(payload.Users, record)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal cron entry warden snapshot: %w", err)
	}
	return data, nil
}

func normalizeSnapshotGroups(groups []string) ([]string, error) {
	seen := make(map[string]struct{}, len(groups))
	result := make([]string, 0, len(groups))
	for _, group := range groups {
		if strings.TrimSpace(group) == "" {
			return nil, ErrInvalidRequest
		}
		if _, exists := seen[group]; exists {
			continue
		}
		seen[group] = struct{}{}
		result = append(result, group)
	}
	return result, nil
}

// decodeSnapshot validates the payload and builds fresh state. It never
// touches the receiver, so a rejected restore leaves the current state intact.
func decodeSnapshot(data []byte) (*snapshotPayload, map[string]*userState, error) {
	if len(data) == 0 || len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil, ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return nil, nil, ErrBadSnapshot
	}
	allowed, err := normalizeSnapshotGroups(payload.AllowedGroups)
	if err != nil {
		return nil, nil, ErrBadSnapshot
	}
	denied, err := normalizeSnapshotGroups(payload.DeniedGroups)
	if err != nil {
		return nil, nil, ErrBadSnapshot
	}

	users := make(map[string]*userState, len(payload.Users))
	for _, record := range payload.Users {
		if strings.TrimSpace(record.Name) == "" || record.Generation <= 0 {
			return nil, nil, ErrBadSnapshot
		}
		for _, entry := range record.Entries {
			if strings.TrimSpace(entry.Schedule) == "" || strings.TrimSpace(entry.Command) == "" {
				return nil, nil, ErrBadSnapshot
			}
		}
		if record.RunningGen < 0 || record.RunningGen > record.Generation {
			return nil, nil, ErrBadSnapshot
		}
		state := &userState{
			table: &JobTable{
				User:       record.Name,
				Generation: record.Generation,
				Entries:    cloneEntries(record.Entries),
				EnvBytes:   record.EnvBytes,
			},
			generation: record.Generation,
			lastEnd:    record.LastEndTick,
			hasLastEnd: record.HasLastEnd,
		}
		if record.RunningGen > 0 {
			runningEntries := cloneEntries(record.RunningEntries)
			if len(runningEntries) == 0 {
				runningEntries = cloneEntries(record.Entries)
			}
			state.running = &runningInstance{
				generation: record.RunningGen,
				entries:    runningEntries,
			}
		}
		users[record.Name] = state
	}
	payload.AllowedGroups = allowed
	payload.DeniedGroups = denied
	return &payload, users, nil
}

// Restore replaces the whole warden state from a snapshot. Empty or
// unrecognizable payloads are rejected with ErrBadSnapshot and the existing
// state is preserved. Restored running instances keep occupying the
// single-instance slot and table generations continue from the restored value.
func (w *CronEntryWarden) Restore(data []byte) error {
	payload, users, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.allowedGroups = payload.AllowedGroups
	w.deniedGroups = payload.DeniedGroups
	w.users = users
	w.tick = payload.Tick
	w.skipped = payload.Skipped
	w.rejected = payload.Rejected
	return nil
}
