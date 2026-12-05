package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while delivering mail, claiming attachments and expiring
// mailbox entries.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrMailExists         = errors.New("mail already exists")
	ErrMailNotFound       = errors.New("mail not found")
	ErrMailNotRead        = errors.New("mail not read")
	ErrMailAlreadyClaimed = errors.New("mail already claimed")
	ErrMailboxFull        = errors.New("mailbox full")
	ErrInsufficientSlots  = errors.New("backpack slots insufficient")
	ErrClaimConflict      = errors.New("claim number used for another mail")
	ErrBadSnapshot        = errors.New("malformed mail snapshot")
)

// MailConfig carries the mailbox quota and the backpack slot count.
type MailConfig struct {
	MaxMailSlots  int
	BackpackSlots int
}

// Attachment is one backpack-bound attachment entry.
type Attachment struct {
	ItemID string
	Count  int
}

// MailEntry is one mailbox entry with its separate attachment list.
type MailEntry struct {
	MailID      string
	Sender      string
	ArrivalSeq  int
	ExpireSeq   int
	Attachments []Attachment
	Read        bool
	Claimed     bool
}

// ClaimResult reports one whole-mail claim.
type ClaimResult struct {
	MailID  string
	ClaimNo string
	Items   []Attachment
}

// BatchClaimResult reports a batch claim in arrival order.
type BatchClaimResult struct {
	Results []ClaimResult
	Skipped []string
}

// ExpiredMail reports one expired and removed mail.
type ExpiredMail struct {
	MailID   string
	Sender   string
	Returned []Attachment
}

// MailStats reports mailbox, backpack and claim counters.
type MailStats struct {
	Mails               int
	Unread              int
	ClaimedMails        int
	BackpackEntries     int
	FreeSlots           int
	Claims              int
	ReturnedAttachments int
	ExpiredMails        int
}

const (
	snapshotMagic   = "gsb/batch62-go-game-dev-09/mail-attachment-warden"
	snapshotVersion = 1

	claimKindSingle = "single"
	claimKindBatch  = "batch"
)

// claimRecord is the idempotency ledger for one claim number.
type claimRecord struct {
	claimNo string
	kind    string
	mailID  string
	result  ClaimResult
	batch   BatchClaimResult
}

// snapshotClaim is the JSON form of one claim record.
type snapshotClaim struct {
	ClaimNo string           `json:"claim_no"`
	Kind    string           `json:"kind"`
	MailID  string           `json:"mail_id,omitempty"`
	Result  ClaimResult      `json:"result,omitempty"`
	Batch   BatchClaimResult `json:"batch,omitempty"`
}

// snapshotData is the durable state envelope.
type snapshotData struct {
	Magic         string                  `json:"magic"`
	Version       int                     `json:"version"`
	Config        MailConfig              `json:"config"`
	Mails         []MailEntry             `json:"mails"`
	Backpack      []Attachment            `json:"backpack"`
	Returned      map[string][]Attachment `json:"returned"`
	Claims        []snapshotClaim         `json:"claims"`
	ClaimsCount   int                     `json:"claims_count"`
	ReturnedCount int                     `json:"returned_count"`
	ExpiredCount  int                     `json:"expired_count"`
}

// MailAttachmentWarden owns mailbox entries, the backpack and the returned
// attachment ledger. All exported methods are safe for concurrent use; the
// mutex guards every state transition so a whole-mail claim and the matching
// backpack transfer commit as one atomic critical section.
type MailAttachmentWarden struct {
	cfg           MailConfig
	mu            sync.Mutex
	mails         map[string]*MailEntry
	mailOrder     []string
	backpack      []Attachment
	returned      map[string][]Attachment
	claims        map[string]*claimRecord
	claimsCount   int
	returnedCount int
	expiredCount  int
}

// NewMailAttachmentWarden builds an empty warden with the given quota and
// backpack size.
func NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden {
	return &MailAttachmentWarden{
		cfg:      cfg,
		mails:    make(map[string]*MailEntry),
		returned: make(map[string][]Attachment),
		claims:   make(map[string]*claimRecord),
	}
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneAttachments(in []Attachment) []Attachment {
	if len(in) == 0 {
		return nil
	}
	out := make([]Attachment, len(in))
	copy(out, in)
	return out
}

func sortedAttachments(in []Attachment) []Attachment {
	out := cloneAttachments(in)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ItemID < out[j].ItemID
	})
	return out
}

func cloneMail(mail *MailEntry) MailEntry {
	copied := *mail
	copied.Attachments = cloneAttachments(mail.Attachments)
	return copied
}

func cloneClaimResult(result ClaimResult) ClaimResult {
	result.Items = cloneAttachments(result.Items)
	return result
}

func cloneBatchResult(batch BatchClaimResult) BatchClaimResult {
	out := BatchClaimResult{
		Results: make([]ClaimResult, len(batch.Results)),
		Skipped: append([]string(nil), batch.Skipped...),
	}
	for i, result := range batch.Results {
		out.Results[i] = cloneClaimResult(result)
	}
	if batch.Results == nil {
		out.Results = []ClaimResult{}
	}
	if batch.Skipped == nil {
		out.Skipped = []string{}
	}
	return out
}

// validateMail enforces the request rules for a delivered mail.
func validateMail(mail MailEntry) error {
	if !nonBlank(mail.MailID) || !nonBlank(mail.Sender) {
		return ErrInvalidRequest
	}
	if mail.ArrivalSeq <= 0 || mail.ExpireSeq < 0 {
		return ErrInvalidRequest
	}
	for _, attachment := range mail.Attachments {
		if !nonBlank(attachment.ItemID) || attachment.Count <= 0 {
			return ErrInvalidRequest
		}
	}
	return nil
}

// orderedMailIDs returns the current mail IDs sorted by arrival sequence,
// keeping delivery order as the tie breaker for equal sequences. The caller
// must hold w.mu.
func (w *MailAttachmentWarden) orderedMailIDsLocked() []string {
	ids := append([]string(nil), w.mailOrder...)
	sort.SliceStable(ids, func(i, j int) bool {
		return w.mails[ids[i]].ArrivalSeq < w.mails[ids[j]].ArrivalSeq
	})
	return ids
}

func (w *MailAttachmentWarden) removeMailOrderLocked(mailID string) {
	for i, id := range w.mailOrder {
		if id == mailID {
			w.mailOrder = append(w.mailOrder[:i], w.mailOrder[i+1:]...)
			return
		}
	}
}

// Config returns the quota and backpack size the warden was built with (or
// restored from a snapshot).
func (w *MailAttachmentWarden) Config() MailConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Deliver adds one mail. A full mailbox rejects the mail instead of evicting
// another entry.
func (w *MailAttachmentWarden) Deliver(mail MailEntry) error {
	if err := validateMail(mail); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.mails[mail.MailID]; exists {
		return ErrMailExists
	}
	if len(w.mails) >= w.cfg.MaxMailSlots {
		return ErrMailboxFull
	}

	stored := cloneMail(&mail)
	w.mails[stored.MailID] = &stored
	w.mailOrder = append(w.mailOrder, stored.MailID)
	return nil
}

// MarkRead marks one mail as read. Repeated calls are successful no-ops.
func (w *MailAttachmentWarden) MarkRead(mailID string) error {
	if !nonBlank(mailID) {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	mail, ok := w.mails[mailID]
	if !ok {
		return ErrMailNotFound
	}
	mail.Read = true
	return nil
}

// settleLocked transfers every attachment entry of one mail into the
// backpack and marks the mail claimed. The slot budget has already been
// checked by the caller, so this commit cannot partially fail. The caller
// must hold w.mu.
func (w *MailAttachmentWarden) settleLocked(mail *MailEntry, claimNo string) ClaimResult {
	items := sortedAttachments(mail.Attachments)
	w.backpack = append(w.backpack, cloneAttachments(mail.Attachments)...)
	sort.SliceStable(w.backpack, func(i, j int) bool {
		return w.backpack[i].ItemID < w.backpack[j].ItemID
	})
	mail.Claimed = true
	return ClaimResult{MailID: mail.MailID, ClaimNo: claimNo, Items: items}
}

// replayClaimLocked resolves a repeated claim number against the ledger.
// The caller must hold w.mu.
func replayClaimLocked(record *claimRecord, mailID string) (ClaimResult, error) {
	if record.kind == claimKindBatch {
		for i := range record.batch.Results {
			if record.batch.Results[i].MailID == mailID {
				return cloneClaimResult(record.batch.Results[i]), nil
			}
		}
		return ClaimResult{}, ErrClaimConflict
	}
	if record.mailID != mailID {
		return ClaimResult{}, ErrClaimConflict
	}
	return cloneClaimResult(record.result), nil
}

// claimSingleLocked contains the whole-mail claim state machine. The caller
// must hold w.mu.
func (w *MailAttachmentWarden) claimSingleLocked(mailID, claimNo string) (ClaimResult, error) {
	if record, ok := w.claims[claimNo]; ok {
		return replayClaimLocked(record, mailID)
	}

	mail, ok := w.mails[mailID]
	if !ok {
		return ClaimResult{}, ErrMailNotFound
	}
	if mail.Claimed {
		return ClaimResult{}, ErrMailAlreadyClaimed
	}
	if !mail.Read {
		return ClaimResult{}, ErrMailNotRead
	}
	// Slots are budgeted per attachment entry; the whole mail must fit or
	// nothing is transferred.
	if len(w.backpack)+len(mail.Attachments) > w.cfg.BackpackSlots {
		return ClaimResult{}, ErrInsufficientSlots
	}

	result := w.settleLocked(mail, claimNo)
	w.claims[claimNo] = &claimRecord{
		claimNo: claimNo,
		kind:    claimKindSingle,
		mailID:  mailID,
		result:  result,
	}
	w.claimsCount++
	return cloneClaimResult(result), nil
}

// Claim transfers every attachment of one read mail into the backpack when
// all attachments fit. The claim number makes the operation idempotent.
func (w *MailAttachmentWarden) Claim(mailID, claimNo string) (ClaimResult, error) {
	if !nonBlank(mailID) {
		return ClaimResult{}, ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	return w.claimSingleLocked(mailID, claimNo)
}

// ClaimBatch claims several mails in arrival order. Each mail settles
// independently: a failure is recorded in Skipped and processing continues.
// The batch claim number is itself idempotent: a replay returns the cached
// batch outcome.
func (w *MailAttachmentWarden) ClaimBatch(claimNo string, mailIDs []string) (BatchClaimResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if record, ok := w.claims[claimNo]; ok {
		if record.kind == claimKindBatch {
			return cloneBatchResult(record.batch), nil
		}
		return BatchClaimResult{}, ErrClaimConflict
	}

	type batchTask struct {
		id    string
		mail  *MailEntry
		index int
		known bool
	}

	tasks := make([]batchTask, 0, len(mailIDs))
	for index, id := range mailIDs {
		task := batchTask{id: id, index: index}
		if mail, ok := w.mails[id]; ok {
			task.mail = mail
			task.known = true
		}
		tasks = append(tasks, task)
	}
	// Known mails first, ordered by arrival sequence (delivery order breaks
	// ties); unknown ids keep their input order at the end.
	sort.SliceStable(tasks, func(i, j int) bool {
		left, right := tasks[i], tasks[j]
		if left.known != right.known {
			return left.known
		}
		if left.known && left.mail.ArrivalSeq != right.mail.ArrivalSeq {
			return left.mail.ArrivalSeq < right.mail.ArrivalSeq
		}
		return left.index < right.index
	})

	batch := BatchClaimResult{Results: []ClaimResult{}, Skipped: []string{}}
	for _, task := range tasks {
		if !task.known {
			batch.Skipped = append(batch.Skipped, task.id)
			continue
		}
		mail := task.mail
		switch {
		case mail.Claimed:
			batch.Skipped = append(batch.Skipped, task.id)
		case !mail.Read:
			batch.Skipped = append(batch.Skipped, task.id)
		case len(w.backpack)+len(mail.Attachments) > w.cfg.BackpackSlots:
			batch.Skipped = append(batch.Skipped, task.id)
		default:
			batch.Results = append(batch.Results, w.settleLocked(mail, claimNo))
			w.claimsCount++
		}
	}

	w.claims[claimNo] = &claimRecord{
		claimNo: claimNo,
		kind:    claimKindBatch,
		batch:   cloneBatchResult(batch),
	}
	return cloneBatchResult(batch), nil
}

// Expire removes due mails and returns the still-present attachments of
// unclaimed mails to their senders. Claimed mails are deleted without any
// return, and expiry sequence zero means "never expire".
func (w *MailAttachmentWarden) Expire(nowSeq int) ([]ExpiredMail, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	expired := make([]ExpiredMail, 0)
	for _, mailID := range w.orderedMailIDsLocked() {
		mail := w.mails[mailID]
		if mail.ExpireSeq <= 0 || mail.ExpireSeq > nowSeq {
			continue
		}

		delete(w.mails, mailID)
		w.removeMailOrderLocked(mailID)
		w.expiredCount++

		entry := ExpiredMail{MailID: mail.MailID, Sender: mail.Sender}
		if mail.Claimed {
			// Already transferred once; never generate returns again.
			entry.Returned = []Attachment{}
		} else {
			entry.Returned = sortedAttachments(mail.Attachments)
			if len(mail.Attachments) > 0 {
				w.returned[mail.Sender] = append(w.returned[mail.Sender], cloneAttachments(mail.Attachments)...)
				sort.SliceStable(w.returned[mail.Sender], func(i, j int) bool {
					return w.returned[mail.Sender][i].ItemID < w.returned[mail.Sender][j].ItemID
				})
				w.returnedCount += len(mail.Attachments)
			}
		}
		expired = append(expired, entry)
	}
	return expired, nil
}

// Mailbox lists mails in arrival order.
func (w *MailAttachmentWarden) Mailbox() []MailEntry {
	w.mu.Lock()
	defer w.mu.Unlock()

	ids := w.orderedMailIDsLocked()
	mailbox := make([]MailEntry, 0, len(ids))
	for _, mailID := range ids {
		mailbox = append(mailbox, cloneMail(w.mails[mailID]))
	}
	return mailbox
}

// Backpack lists backpack attachment entries ordered by item identifier.
func (w *MailAttachmentWarden) Backpack() []Attachment {
	w.mu.Lock()
	defer w.mu.Unlock()
	return sortedAttachments(w.backpack)
}

// Returned lists the attachments returned to one sender, ordered by item
// identifier.
func (w *MailAttachmentWarden) Returned(sender string) []Attachment {
	w.mu.Lock()
	defer w.mu.Unlock()
	return sortedAttachments(w.returned[sender])
}

// FreeSlots reports how many backpack attachment-entry slots are still free.
func (w *MailAttachmentWarden) FreeSlots() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg.BackpackSlots - len(w.backpack)
}

// Find returns one mailbox entry.
func (w *MailAttachmentWarden) Find(mailID string) (MailEntry, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	mail, ok := w.mails[mailID]
	if !ok {
		return MailEntry{}, false
	}
	return cloneMail(mail), true
}

// Stats reports mailbox, backpack and claim counters.
func (w *MailAttachmentWarden) Stats() MailStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := MailStats{
		Mails:               len(w.mails),
		BackpackEntries:     len(w.backpack),
		FreeSlots:           w.cfg.BackpackSlots - len(w.backpack),
		Claims:              w.claimsCount,
		ReturnedAttachments: w.returnedCount,
		ExpiredMails:        w.expiredCount,
	}
	for _, mail := range w.mails {
		if !mail.Read {
			stats.Unread++
		}
		if mail.Claimed {
			stats.ClaimedMails++
		}
	}
	return stats
}

// Snapshot exports mails, backpack, returned attachments, the claim ledger
// and configuration as one versioned JSON payload.
func (w *MailAttachmentWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snap := snapshotData{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Config:        w.cfg,
		Mails:         make([]MailEntry, 0, len(w.mailOrder)),
		Backpack:      sortedAttachments(w.backpack),
		Returned:      make(map[string][]Attachment, len(w.returned)),
		Claims:        make([]snapshotClaim, 0, len(w.claims)),
		ClaimsCount:   w.claimsCount,
		ReturnedCount: w.returnedCount,
		ExpiredCount:  w.expiredCount,
	}
	for _, mailID := range w.mailOrder {
		snap.Mails = append(snap.Mails, cloneMail(w.mails[mailID]))
	}
	for sender, list := range w.returned {
		snap.Returned[sender] = sortedAttachments(list)
	}
	claimNos := make([]string, 0, len(w.claims))
	for claimNo := range w.claims {
		claimNos = append(claimNos, claimNo)
	}
	sort.Strings(claimNos)
	for _, claimNo := range claimNos {
		record := w.claims[claimNo]
		item := snapshotClaim{
			ClaimNo: record.claimNo,
			Kind:    record.kind,
			MailID:  record.mailID,
		}
		if record.kind == claimKindBatch {
			item.Batch = cloneBatchResult(record.batch)
		} else {
			item.Result = cloneClaimResult(record.result)
		}
		snap.Claims = append(snap.Claims, item)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validateSnapshot(snap *snapshotData) error {
	seenMails := make(map[string]struct{}, len(snap.Mails))
	for i := range snap.Mails {
		mail := snap.Mails[i]
		if err := validateMail(mail); err != nil {
			return err
		}
		if _, dup := seenMails[mail.MailID]; dup {
			return ErrBadSnapshot
		}
		seenMails[mail.MailID] = struct{}{}
	}
	for _, attachment := range snap.Backpack {
		if !nonBlank(attachment.ItemID) || attachment.Count <= 0 {
			return ErrBadSnapshot
		}
	}
	for sender, list := range snap.Returned {
		if !nonBlank(sender) {
			return ErrBadSnapshot
		}
		for _, attachment := range list {
			if !nonBlank(attachment.ItemID) || attachment.Count <= 0 {
				return ErrBadSnapshot
			}
		}
	}
	for _, claim := range snap.Claims {
		if claim.Kind != claimKindSingle && claim.Kind != claimKindBatch {
			return ErrBadSnapshot
		}
		if claim.ClaimNo == "" && claim.Kind == claimKindSingle && claim.Result.MailID == "" {
			return ErrBadSnapshot
		}
	}
	if snap.ClaimsCount < 0 || snap.ReturnedCount < 0 || snap.ExpiredCount < 0 {
		return ErrBadSnapshot
	}
	return nil
}

// Restore replaces the whole warden state from a snapshot. Any empty or
// unrecognizable payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (w *MailAttachmentWarden) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.cfg = snap.Config
	w.mails = make(map[string]*MailEntry, len(snap.Mails))
	w.mailOrder = make([]string, 0, len(snap.Mails))
	for i := range snap.Mails {
		mail := cloneMail(&snap.Mails[i])
		w.mails[mail.MailID] = &mail
		w.mailOrder = append(w.mailOrder, mail.MailID)
	}
	w.backpack = sortedAttachments(snap.Backpack)
	w.returned = make(map[string][]Attachment, len(snap.Returned))
	for sender, list := range snap.Returned {
		w.returned[sender] = sortedAttachments(list)
	}
	w.claims = make(map[string]*claimRecord, len(snap.Claims))
	for _, item := range snap.Claims {
		record := &claimRecord{
			claimNo: item.ClaimNo,
			kind:    item.Kind,
			mailID:  item.MailID,
		}
		if item.Kind == claimKindBatch {
			record.batch = cloneBatchResult(item.Batch)
		} else {
			record.result = cloneClaimResult(item.Result)
			if record.mailID == "" {
				record.mailID = record.result.MailID
			}
		}
		w.claims[record.claimNo] = record
	}
	w.claimsCount = snap.ClaimsCount
	w.returnedCount = snap.ReturnedCount
	w.expiredCount = snap.ExpiredCount
	return nil
}
