package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering entries, recording encounters and
// refreshing chapter completion.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrEntryExists     = errors.New("entry already registered")
	ErrEntryNotFound   = errors.New("entry not found")
	ErrEntryHidden     = errors.New("entry still hidden")
	ErrFrameBudget     = errors.New("frame encounter budget exceeded")
	ErrChapterNotFound = errors.New("chapter not found")
	ErrBadSnapshot     = errors.New("malformed journal snapshot")
)

// EntryState is one step of the entry progression.
type EntryState string

// Entry progression states.
const (
	StateUnknown    EntryState = "unknown"
	StateDiscovered EntryState = "discovered"
	StateUnlocked   EntryState = "unlocked"
	StateCompleted  EntryState = "completed"
)

// JournalConfig carries the per-entry count ceiling and the per-frame
// encounter budget.
type JournalConfig struct {
	MaxCountPerEntry      int
	MaxEncountersPerFrame int
}

// EntryView is the queryable view of one journal entry.
type EntryView struct {
	EntryID   string
	Chapter   string
	Hidden    bool
	Threshold int
	Count     int
	State     EntryState
}

// ChapterProgress is one frozen completion snapshot of a chapter.
type ChapterProgress struct {
	Chapter    string
	Total      int
	Unlocked   int
	Percent    int
	Generation int
}

// JournalStats reports the journal occupancy.
type JournalStats struct {
	Entries    int
	Discovered int
	Unlocked   int
	Completed  int
	Encounters int
	Chapters   int
}

// CodexUnlockJournal owns entries, encounter counters, hidden masking and the
// frozen chapter completion generations.
type CodexUnlockJournal struct {
	cfg JournalConfig
	mu  sync.Mutex
}

// NewCodexUnlockJournal builds an empty journal with the given limits.
func NewCodexUnlockJournal(cfg JournalConfig) *CodexUnlockJournal {
	return &CodexUnlockJournal{cfg: cfg}
}

// Config returns the limits the journal was built with.
func (j *CodexUnlockJournal) Config() JournalConfig {
	return j.cfg
}

// RegisterEntry adds one entry to a chapter.
func (j *CodexUnlockJournal) RegisterEntry(entryID, chapter string, hidden bool, threshold int) error {
	return errNotImplemented
}

// RecordEncounter applies one encounter to an entry.
func (j *CodexUnlockJournal) RecordEncounter(encounterID, entryID string, frame uint64) (EntryState, error) {
	return StateUnknown, errNotImplemented
}

// Entry returns the queryable view of one entry.
func (j *CodexUnlockJournal) Entry(entryID string) (EntryView, error) {
	return EntryView{}, errNotImplemented
}

// ChapterProgress returns the last frozen completion of one chapter.
func (j *CodexUnlockJournal) ChapterProgress(chapter string) (ChapterProgress, error) {
	return ChapterProgress{}, errNotImplemented
}

// RefreshChapter recomputes and freezes one chapter completion generation.
func (j *CodexUnlockJournal) RefreshChapter(chapter string) (ChapterProgress, error) {
	return ChapterProgress{}, errNotImplemented
}

// EncounterCount returns the accumulated count of one entry.
func (j *CodexUnlockJournal) EncounterCount(entryID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports entries, states, encounters and chapters.
func (j *CodexUnlockJournal) Stats() JournalStats {
	return JournalStats{}
}

// Snapshot exports entries, counts, used encounter identifiers and chapter
// completion generations.
func (j *CodexUnlockJournal) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole journal state from a snapshot.
func (j *CodexUnlockJournal) Restore(data []byte) error {
	return errNotImplemented
}
