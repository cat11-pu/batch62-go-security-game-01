package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MailAttachmentWarden owns mailbox entries, the backpack and the returned
// attachment ledger.
type MailAttachmentWarden struct {
	cfg MailConfig
	mu  sync.Mutex
}

// NewMailAttachmentWarden builds an empty warden with the given quota and
// backpack size.
func NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden {
	return &MailAttachmentWarden{cfg: cfg}
}

// Config returns the quota and backpack size the warden was built with.
func (w *MailAttachmentWarden) Config() MailConfig {
	return w.cfg
}

// Deliver adds one mail. A full mailbox rejects the mail instead of evicting
// another entry.
func (w *MailAttachmentWarden) Deliver(mail MailEntry) error {
	return errNotImplemented
}

// MarkRead marks one mail as read.
func (w *MailAttachmentWarden) MarkRead(mailID string) error {
	return errNotImplemented
}

// Claim transfers every attachment of one read mail into the backpack when
// all attachments fit.
func (w *MailAttachmentWarden) Claim(mailID, claimNo string) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// ClaimBatch claims several mails in arrival order.
func (w *MailAttachmentWarden) ClaimBatch(claimNo string, mailIDs []string) (BatchClaimResult, error) {
	return BatchClaimResult{}, errNotImplemented
}

// Expire removes due mails and returns the still-present attachments of
// unclaimed mails to their senders.
func (w *MailAttachmentWarden) Expire(nowSeq int) ([]ExpiredMail, error) {
	return nil, errNotImplemented
}

// Mailbox lists mails in arrival order.
func (w *MailAttachmentWarden) Mailbox() []MailEntry {
	return nil
}

// Backpack lists backpack attachment entries ordered by item.
func (w *MailAttachmentWarden) Backpack() []Attachment {
	return nil
}

// Returned lists the attachments returned to one sender.
func (w *MailAttachmentWarden) Returned(sender string) []Attachment {
	return nil
}

// FreeSlots reports how many backpack slots are still free.
func (w *MailAttachmentWarden) FreeSlots() int {
	return 0
}

// Find returns one mailbox entry.
func (w *MailAttachmentWarden) Find(mailID string) (MailEntry, bool) {
	return MailEntry{}, false
}

// Stats reports mailbox, backpack and claim counters.
func (w *MailAttachmentWarden) Stats() MailStats {
	return MailStats{}
}

// Snapshot exports mails, backpack, returned attachments and the claim
// ledger.
func (w *MailAttachmentWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *MailAttachmentWarden) Restore(data []byte) error {
	return errNotImplemented
}
