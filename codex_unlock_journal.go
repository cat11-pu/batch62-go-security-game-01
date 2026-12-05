package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// Entry progression states. The only legal direction is
// unknown -> discovered -> unlocked -> completed.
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

const (
	snapshotFormat  = "codex-unlock-journal"
	snapshotVersion = 1
)

// entry is the mutable internal record of one codex entry.
type entry struct {
	id        string
	chapter   string
	hidden    bool
	threshold int
	count     int
	state     EntryState
}

// snapshotEntry is the on-disk representation of an entry.
type snapshotEntry struct {
	EntryID   string     `json:"entry_id"`
	Chapter   string     `json:"chapter"`
	Hidden    bool       `json:"hidden"`
	Threshold int        `json:"threshold"`
	Count     int        `json:"count"`
	State     EntryState `json:"state"`
}

// snapshotPayload is the versioned, self-describing journal snapshot.
type snapshotPayload struct {
	Format       string                     `json:"format"`
	Version      int                        `json:"version"`
	Entries      []snapshotEntry            `json:"entries"`
	EncounterIDs []string                   `json:"encounter_ids"`
	Chapters     map[string]ChapterProgress `json:"chapters"`
}

// journalState is a fully decoded candidate state used by Restore so that a
// rejected payload never mutates the live journal.
type journalState struct {
	entries        map[string]*entry
	chapters       map[string]struct{}
	usedEncounters map[string]struct{}
	progress       map[string]ChapterProgress
}

// CodexUnlockJournal owns entries, encounter counters, hidden masking and the
// frozen chapter completion generations. Every field is guarded by mu; the
// mutex makes chapter generation replacement and encounter deduplication
// atomic under concurrent access.
type CodexUnlockJournal struct {
	cfg JournalConfig

	mu sync.Mutex

	entries        map[string]*entry
	chapters       map[string]struct{}
	usedEncounters map[string]struct{}
	frameCounts    map[uint64]int
	progress       map[string]ChapterProgress
}

// NewCodexUnlockJournal builds an empty journal with the given limits.
func NewCodexUnlockJournal(cfg JournalConfig) *CodexUnlockJournal {
	return &CodexUnlockJournal{
		cfg:            cfg,
		entries:        make(map[string]*entry),
		chapters:       make(map[string]struct{}),
		usedEncounters: make(map[string]struct{}),
		frameCounts:    make(map[uint64]int),
		progress:       make(map[string]ChapterProgress),
	}
}

// Config returns the limits the journal was built with.
func (j *CodexUnlockJournal) Config() JournalConfig {
	return j.cfg
}

func hasText(value string) bool {
	return strings.TrimSpace(value) != ""
}

func validEntryState(state EntryState) bool {
	switch state {
	case StateUnknown, StateDiscovered, StateUnlocked, StateCompleted:
		return true
	default:
		return false
	}
}

// RegisterEntry adds one entry to a chapter.
func (j *CodexUnlockJournal) RegisterEntry(entryID, chapter string, hidden bool, threshold int) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.cfg.MaxCountPerEntry <= 0 || j.cfg.MaxEncountersPerFrame <= 0 {
		return ErrInvalidRequest
	}
	if !hasText(entryID) || !hasText(chapter) {
		return ErrInvalidRequest
	}
	if threshold <= 0 || threshold > j.cfg.MaxCountPerEntry {
		return ErrInvalidRequest
	}
	if _, exists := j.entries[entryID]; exists {
		return ErrEntryExists
	}

	j.entries[entryID] = &entry{
		id:        entryID,
		chapter:   chapter,
		hidden:    hidden,
		threshold: threshold,
		state:     StateUnknown,
	}
	j.chapters[chapter] = struct{}{}
	return nil
}

// RecordEncounter applies one encounter to an entry. The same encounter ID is
// idempotent: a replay returns the entry's current state without touching any
// counter. A frame budget rejection is fail-closed and neither consumes the
// budget slot nor registers the encounter ID.
func (j *CodexUnlockJournal) RecordEncounter(encounterID, entryID string, frame uint64) (EntryState, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	target, ok := j.entries[entryID]
	if !ok {
		return StateUnknown, ErrEntryNotFound
	}

	if _, seen := j.usedEncounters[encounterID]; seen {
		return target.state, nil
	}

	if j.frameCounts[frame] >= j.cfg.MaxEncountersPerFrame {
		return target.state, ErrFrameBudget
	}

	// Admit the encounter exactly once: register its ID and spend one frame
	// slot before advancing the entry.
	j.usedEncounters[encounterID] = struct{}{}
	j.frameCounts[frame]++
	j.advance(target)

	return target.state, nil
}

// advance applies one admitted encounter to an entry and moves its state
// forward along the monotonic chain. The caller holds j.mu.
func (j *CodexUnlockJournal) advance(target *entry) {
	if target.state == StateCompleted {
		return
	}

	firstEncounter := target.state == StateUnknown
	if target.count < j.cfg.MaxCountPerEntry {
		target.count++
	}

	switch {
	case target.hidden && firstEncounter:
		// The first valid encounter only reveals a hidden entry. Threshold
		// unlocking is evaluated from the following encounter onward.
		target.state = StateDiscovered
	case target.count >= j.cfg.MaxCountPerEntry:
		target.state = StateCompleted
	case target.count >= target.threshold:
		target.state = StateUnlocked
	default:
		target.state = StateDiscovered
	}
}

// Entry returns the queryable view of one entry. Hidden entries stay masked
// until their first valid encounter.
func (j *CodexUnlockJournal) Entry(entryID string) (EntryView, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	target, ok := j.entries[entryID]
	if !ok {
		return EntryView{}, ErrEntryNotFound
	}
	if target.hidden && target.state == StateUnknown {
		return EntryView{}, ErrEntryHidden
	}
	return EntryView{
		EntryID:   target.id,
		Chapter:   target.chapter,
		Hidden:    target.hidden,
		Threshold: target.threshold,
		Count:     target.count,
		State:     target.state,
	}, nil
}

// ChapterProgress returns the last frozen completion of one chapter. A
// chapter that has never been refreshed yields the zero generation snapshot.
func (j *CodexUnlockJournal) ChapterProgress(chapter string) (ChapterProgress, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if _, ok := j.chapters[chapter]; !ok {
		return ChapterProgress{}, ErrChapterNotFound
	}
	if snapshot, ok := j.progress[chapter]; ok {
		return snapshot, nil
	}
	return ChapterProgress{Chapter: chapter}, nil
}

// RefreshChapter recomputes the whole chapter generation from the current
// entries and replaces the frozen snapshot in one assignment, so readers can
// never observe a half-updated generation.
func (j *CodexUnlockJournal) RefreshChapter(chapter string) (ChapterProgress, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if _, ok := j.chapters[chapter]; !ok {
		return ChapterProgress{}, ErrChapterNotFound
	}

	total := 0
	unlocked := 0
	for _, target := range j.entries {
		if target.chapter != chapter {
			continue
		}
		total++
		if target.state == StateUnlocked || target.state == StateCompleted {
			unlocked++
		}
	}

	snapshot := ChapterProgress{
		Chapter:    chapter,
		Total:      total,
		Unlocked:   unlocked,
		Percent:    completionPercent(unlocked, total),
		Generation: j.progress[chapter].Generation + 1,
	}
	j.progress[chapter] = snapshot
	return snapshot, nil
}

func completionPercent(unlocked, total int) int {
	if total <= 0 {
		return 0
	}
	return unlocked * 100 / total
}

// EncounterCount returns the accumulated count of one entry.
func (j *CodexUnlockJournal) EncounterCount(entryID string) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	target, ok := j.entries[entryID]
	if !ok {
		return 0, ErrEntryNotFound
	}
	if target.hidden && target.state == StateUnknown {
		return 0, ErrEntryHidden
	}
	return target.count, nil
}

// Stats reports entries, states, encounters and chapters.
func (j *CodexUnlockJournal) Stats() JournalStats {
	j.mu.Lock()
	defer j.mu.Unlock()

	stats := JournalStats{
		Entries:    len(j.entries),
		Chapters:   len(j.chapters),
		Encounters: len(j.usedEncounters),
	}
	for _, target := range j.entries {
		switch target.state {
		case StateDiscovered:
			stats.Discovered++
		case StateUnlocked:
			stats.Unlocked++
		case StateCompleted:
			stats.Completed++
		}
	}
	return stats
}

// Snapshot exports entries, counts, used encounter identifiers and chapter
// completion generations as a versioned JSON payload.
func (j *CodexUnlockJournal) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	payload := snapshotPayload{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Entries:      make([]snapshotEntry, 0, len(j.entries)),
		EncounterIDs: make([]string, 0, len(j.usedEncounters)),
		Chapters:     make(map[string]ChapterProgress, len(j.progress)),
	}
	for _, target := range j.entries {
		payload.Entries = append(payload.Entries, snapshotEntry{
			EntryID:   target.id,
			Chapter:   target.chapter,
			Hidden:    target.hidden,
			Threshold: target.threshold,
			Count:     target.count,
			State:     target.state,
		})
	}
	for encounterID := range j.usedEncounters {
		payload.EncounterIDs = append(payload.EncounterIDs, encounterID)
	}
	for chapter, snapshot := range j.progress {
		payload.Chapters[chapter] = snapshot
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole journal state from a snapshot. Any empty or
// unrecognizable payload returns ErrBadSnapshot and leaves the live journal
// untouched.
func (j *CodexUnlockJournal) Restore(data []byte) error {
	restored, err := decodeJournalState(data)
	if err != nil {
		return ErrBadSnapshot
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	j.entries = restored.entries
	j.chapters = restored.chapters
	j.usedEncounters = restored.usedEncounters
	j.progress = restored.progress
	// Frame budgets are runtime-only counters; the persisted deduplication
	// set still guarantees replay idempotency after restore.
	j.frameCounts = make(map[uint64]int)
	return nil
}

func decodeJournalState(data []byte) (*journalState, error) {
	var payload snapshotPayload
	if len(data) == 0 {
		return nil, errors.New("empty snapshot payload")
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return nil, errors.New("unrecognized snapshot format")
	}

	state := &journalState{
		entries:        make(map[string]*entry, len(payload.Entries)),
		chapters:       make(map[string]struct{}),
		usedEncounters: make(map[string]struct{}, len(payload.EncounterIDs)),
		progress:       make(map[string]ChapterProgress, len(payload.Chapters)),
	}

	for _, saved := range payload.Entries {
		if !hasText(saved.EntryID) || !hasText(saved.Chapter) {
			return nil, errors.New("snapshot entry missing identifier")
		}
		if saved.Threshold <= 0 || saved.Count < 0 || !validEntryState(saved.State) {
			return nil, errors.New("snapshot entry has invalid fields")
		}
		if _, exists := state.entries[saved.EntryID]; exists {
			return nil, errors.New("duplicate entry in snapshot")
		}
		state.entries[saved.EntryID] = &entry{
			id:        saved.EntryID,
			chapter:   saved.Chapter,
			hidden:    saved.Hidden,
			threshold: saved.Threshold,
			count:     saved.Count,
			state:     saved.State,
		}
		state.chapters[saved.Chapter] = struct{}{}
	}

	for _, encounterID := range payload.EncounterIDs {
		state.usedEncounters[encounterID] = struct{}{}
	}

	for chapter, saved := range payload.Chapters {
		if !hasText(chapter) || saved.Generation < 0 || saved.Total < 0 ||
			saved.Unlocked < 0 || saved.Unlocked > saved.Total || saved.Percent < 0 {
			return nil, errors.New("snapshot chapter progress invalid")
		}
		saved.Chapter = chapter
		state.progress[chapter] = saved
	}

	return state, nil
}
