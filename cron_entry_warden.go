package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// CronEntryWarden owns the per-user job tables, the admission policy and the
// single-instance run state.
type CronEntryWarden struct {
	cfg CronConfig
	mu  sync.Mutex
}

// NewCronEntryWarden builds an empty warden with the given bounds.
func NewCronEntryWarden(cfg CronConfig) *CronEntryWarden {
	return &CronEntryWarden{cfg: cfg}
}

// Config returns the bounds the warden was built with.
func (w *CronEntryWarden) Config() CronConfig {
	return w.cfg
}

// SetPolicy replaces the allowed and denied group lists.
func (w *CronEntryWarden) SetPolicy(allowedGroups, deniedGroups []string) error {
	return errNotImplemented
}

// Install validates one job file and atomically replaces the user table.
func (w *CronEntryWarden) Install(principal Principal, file JobFile) (JobTable, error) {
	return JobTable{}, errNotImplemented
}

// Table returns the current job table of one user.
func (w *CronEntryWarden) Table(user string) (JobTable, bool) {
	return JobTable{}, false
}

// SetTick moves the logical clock used for overlap decisions.
func (w *CronEntryWarden) SetTick(tick int64) {
}

// Trigger starts one instance for a user or skips it when one is running.
func (w *CronEntryWarden) Trigger(user string) (TriggerResult, error) {
	return TriggerResult{}, errNotImplemented
}

// Finish ends the running instance of one user generation.
func (w *CronEntryWarden) Finish(user string, generation int) error {
	return errNotImplemented
}

// Stats reports users, entries, running instances and counters.
func (w *CronEntryWarden) Stats() CronStats {
	return CronStats{}
}

// Snapshot exports tables, generations, policy, clock and counters.
func (w *CronEntryWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *CronEntryWarden) Restore(data []byte) error {
	return errNotImplemented
}
