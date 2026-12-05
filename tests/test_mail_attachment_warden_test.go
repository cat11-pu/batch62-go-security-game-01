package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-09"
)

func newMailWarden(cfg impl.MailConfig) *impl.MailAttachmentWarden {
	return impl.NewMailAttachmentWarden(cfg)
}

func mailLimits() impl.MailConfig {
	return impl.MailConfig{MaxMailSlots: 10, BackpackSlots: 5}
}

func mustDeliverMail(t *testing.T, w *impl.MailAttachmentWarden, mail impl.MailEntry) {
	t.Helper()
	if err := w.Deliver(mail); err != nil {
		t.Fatalf("Deliver(%q) failed: %v", mail.MailID, err)
	}
}

func mustReadMail(t *testing.T, w *impl.MailAttachmentWarden, mailID string) {
	t.Helper()
	if err := w.MarkRead(mailID); err != nil {
		t.Fatalf("MarkRead(%q) failed: %v", mailID, err)
	}
}

func mustClaimMail(t *testing.T, w *impl.MailAttachmentWarden, mailID, claimNo string) impl.ClaimResult {
	t.Helper()
	result, err := w.Claim(mailID, claimNo)
	if err != nil {
		t.Fatalf("Claim(%q, %q) failed: %v", mailID, claimNo, err)
	}
	return result
}

func mustFindMail(t *testing.T, w *impl.MailAttachmentWarden, mailID string) impl.MailEntry {
	t.Helper()
	mail, ok := w.Find(mailID)
	if !ok {
		t.Fatalf("Find(%q) reported a missing mail", mailID)
	}
	return mail
}

func mailEntry(id, sender string, seq, expire int, read bool, attachments ...impl.Attachment) impl.MailEntry {
	return impl.MailEntry{
		MailID:      id,
		Sender:      sender,
		ArrivalSeq:  seq,
		ExpireSeq:   expire,
		Attachments: attachments,
		Read:        read,
	}
}

func TestConfigAndFreeSlots(t *testing.T) {
	cfg := impl.MailConfig{MaxMailSlots: 6, BackpackSlots: 4}
	w := newMailWarden(cfg)
	if got := w.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if free := w.FreeSlots(); free != 4 {
		t.Fatalf("free slots = %d, want 4", free)
	}
	if backpack := w.Backpack(); len(backpack) != 0 {
		t.Fatalf("backpack = %+v, want empty", backpack)
	}
	if mailbox := w.Mailbox(); len(mailbox) != 0 {
		t.Fatalf("mailbox = %+v, want empty", mailbox)
	}
	stats := w.Stats()
	if stats.Mails != 0 || stats.FreeSlots != 4 || stats.BackpackEntries != 0 {
		t.Fatalf("stats = %+v, want an empty warden", stats)
	}
}

func TestDeliverValidatesAndRejectsDuplicates(t *testing.T) {
	w := newMailWarden(mailLimits())
	if err := w.Deliver(impl.MailEntry{Sender: "sender-a", ArrivalSeq: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mail error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Deliver(impl.MailEntry{MailID: "m1", ArrivalSeq: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sender error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Deliver(mailEntry("m1", "sender-a", 0, 5, false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero arrival error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Deliver(mailEntry("m1", "sender-a", 1, -1, false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative expiry error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Deliver(mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a"})); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero count error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Deliver(mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{Count: 1})); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a", Count: 2}))
	if err := w.Deliver(mailEntry("m1", "sender-b", 2, 5, false)); !errors.Is(err, impl.ErrMailExists) {
		t.Fatalf("duplicate mail error = %v, want ErrMailExists", err)
	}
	mail := mustFindMail(t, w, "m1")
	if mail.Sender != "sender-a" || mail.Read || mail.Claimed || len(mail.Attachments) != 1 {
		t.Fatalf("mail = %+v, want an unread unclaimed entry", mail)
	}
}

func TestMarkReadIsIdempotent(t *testing.T) {
	w := newMailWarden(mailLimits())
	if err := w.MarkRead(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank read error = %v, want ErrInvalidRequest", err)
	}
	if err := w.MarkRead("m-ghost"); !errors.Is(err, impl.ErrMailNotFound) {
		t.Fatalf("unknown read error = %v, want ErrMailNotFound", err)
	}
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	if mail := mustFindMail(t, w, "m1"); mail.Read {
		t.Fatalf("mail before read = %+v, want unread", mail)
	}
	mustReadMail(t, w, "m1")
	if mail := mustFindMail(t, w, "m1"); !mail.Read {
		t.Fatalf("mail after read = %+v, want read", mail)
	}
	mustReadMail(t, w, "m1")
}

func TestClaimRequiresReadMail(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	if _, err := w.Claim("m1", "claim-1"); !errors.Is(err, impl.ErrMailNotRead) {
		t.Fatalf("unread claim error = %v, want ErrMailNotRead", err)
	}
	if mail := mustFindMail(t, w, "m1"); mail.Claimed {
		t.Fatalf("mail after rejected claim = %+v, want unclaimed", mail)
	}
	if backpack := w.Backpack(); len(backpack) != 0 {
		t.Fatalf("backpack after rejected claim = %+v, want empty", backpack)
	}
	if free := w.FreeSlots(); free != 5 {
		t.Fatalf("free slots = %d, want 5", free)
	}
}

func TestClaimTransfersWholeMail(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false,
		impl.Attachment{ItemID: "item-b", Count: 2},
		impl.Attachment{ItemID: "item-a", Count: 1},
	))
	mustReadMail(t, w, "m1")
	result := mustClaimMail(t, w, "m1", "claim-1")
	if result.MailID != "m1" || result.ClaimNo != "claim-1" || len(result.Items) != 2 {
		t.Fatalf("claim result = %+v, want two items for m1", result)
	}
	mail := mustFindMail(t, w, "m1")
	if !mail.Claimed {
		t.Fatalf("mail after claim = %+v, want claimed", mail)
	}
	backpack := w.Backpack()
	if len(backpack) != 2 || backpack[0].ItemID != "item-a" || backpack[1].ItemID != "item-b" {
		t.Fatalf("backpack = %+v, want item-a then item-b", backpack)
	}
	if free := w.FreeSlots(); free != 3 {
		t.Fatalf("free slots = %d, want 3", free)
	}
	if stats := w.Stats(); stats.Claims != 1 || stats.ClaimedMails != 1 || stats.BackpackEntries != 2 {
		t.Fatalf("stats = %+v, want one claim and two backpack entries", stats)
	}
}

func TestClaimRejectsInsufficientSlots(t *testing.T) {
	cfg := mailLimits()
	cfg.BackpackSlots = 1
	w := newMailWarden(cfg)
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false,
		impl.Attachment{ItemID: "item-a", Count: 1},
		impl.Attachment{ItemID: "item-b", Count: 1},
	))
	mustReadMail(t, w, "m1")
	if _, err := w.Claim("m1", "claim-1"); !errors.Is(err, impl.ErrInsufficientSlots) {
		t.Fatalf("insufficient claim error = %v, want ErrInsufficientSlots", err)
	}
	if mail := mustFindMail(t, w, "m1"); mail.Claimed {
		t.Fatalf("mail after rejected claim = %+v, want unclaimed", mail)
	}
	if backpack := w.Backpack(); len(backpack) != 0 {
		t.Fatalf("backpack after rejected claim = %+v, want empty", backpack)
	}
	if free := w.FreeSlots(); free != 1 {
		t.Fatalf("free slots = %d, want 1", free)
	}
}

func TestClaimIsIdempotentByClaimNumber(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	mustDeliverMail(t, w, mailEntry("m2", "sender-a", 2, 5, false, impl.Attachment{ItemID: "item-b", Count: 1}))
	mustReadMail(t, w, "m1")
	mustReadMail(t, w, "m2")
	first := mustClaimMail(t, w, "m1", "claim-1")
	again := mustClaimMail(t, w, "m1", "claim-1")
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("repeated claim = %+v, want %+v", again, first)
	}
	if backpack := w.Backpack(); len(backpack) != 1 {
		t.Fatalf("backpack after repeated claim = %+v, want one entry", backpack)
	}
	if stats := w.Stats(); stats.Claims != 1 {
		t.Fatalf("claims = %d, want 1", stats.Claims)
	}
	if _, err := w.Claim("m2", "claim-1"); !errors.Is(err, impl.ErrClaimConflict) {
		t.Fatalf("claim number conflict error = %v, want ErrClaimConflict", err)
	}
}

func TestClaimSameMailWithNewNumberRejected(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	mustReadMail(t, w, "m1")
	mustClaimMail(t, w, "m1", "claim-1")
	if _, err := w.Claim("m1", "claim-2"); !errors.Is(err, impl.ErrMailAlreadyClaimed) {
		t.Fatalf("second claim error = %v, want ErrMailAlreadyClaimed", err)
	}
	if backpack := w.Backpack(); len(backpack) != 1 {
		t.Fatalf("backpack = %+v, want a single transfer", backpack)
	}
	if stats := w.Stats(); stats.Claims != 1 {
		t.Fatalf("claims = %d, want 1", stats.Claims)
	}
}

func TestClaimBatchTransfersInArrivalOrder(t *testing.T) {
	cfg := mailLimits()
	cfg.BackpackSlots = 8
	w := newMailWarden(cfg)
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	mustDeliverMail(t, w, mailEntry("m2", "sender-b", 2, 9, false,
		impl.Attachment{ItemID: "item-b", Count: 1},
		impl.Attachment{ItemID: "item-c", Count: 1},
	))
	mustReadMail(t, w, "m1")
	mustReadMail(t, w, "m2")
	result, err := w.ClaimBatch("batch-1", []string{"m2", "m1"})
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if len(result.Skipped) != 0 {
		t.Fatalf("skipped mails = %v, want none", result.Skipped)
	}
	if len(result.Results) != 2 || result.Results[0].MailID != "m1" || result.Results[1].MailID != "m2" {
		t.Fatalf("batch results = %+v, want m1 then m2", result.Results)
	}
	if !mustFindMail(t, w, "m1").Claimed || !mustFindMail(t, w, "m2").Claimed {
		t.Fatal("batch claim left one mail unclaimed")
	}
	if backpack := w.Backpack(); len(backpack) != 3 {
		t.Fatalf("backpack = %+v, want three entries", backpack)
	}
	if free := w.FreeSlots(); free != 5 {
		t.Fatalf("free slots = %d, want 5", free)
	}
}

func TestExpireReturnsUnclaimedAttachments(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 5, false,
		impl.Attachment{ItemID: "item-b", Count: 3},
		impl.Attachment{ItemID: "item-a", Count: 1},
	))
	before, err := w.Expire(4)
	if err != nil {
		t.Fatalf("Expire(4) failed: %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("expired before due = %+v, want none", before)
	}
	if _, ok := w.Find("m1"); !ok {
		t.Fatal("mail expired before its due point")
	}
	expired, err := w.Expire(5)
	if err != nil {
		t.Fatalf("Expire(5) failed: %v", err)
	}
	if len(expired) != 1 || expired[0].MailID != "m1" || len(expired[0].Returned) != 2 {
		t.Fatalf("expired = %+v, want m1 with two returned attachments", expired)
	}
	if _, ok := w.Find("m1"); ok {
		t.Fatal("expired mail is still in the mailbox")
	}
	returned := w.Returned("sender-a")
	if len(returned) != 2 || returned[0].ItemID != "item-a" || returned[1].ItemID != "item-b" {
		t.Fatalf("returned = %+v, want two sorted attachments", returned)
	}
	if stats := w.Stats(); stats.ReturnedAttachments != 2 || stats.ExpiredMails != 1 {
		t.Fatalf("stats = %+v, want two returned attachments and one expiry", stats)
	}
}

func TestMailboxOrderedByArrival(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m3", "sender-c", 3, 9, false))
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false))
	mustDeliverMail(t, w, mailEntry("m2", "sender-b", 2, 9, false))
	mailbox := w.Mailbox()
	if len(mailbox) != 3 || mailbox[0].MailID != "m1" || mailbox[1].MailID != "m2" || mailbox[2].MailID != "m3" {
		t.Fatalf("mailbox = %+v, want arrival order", mailbox)
	}
}

func TestStatsCountsMailActivity(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false,
		impl.Attachment{ItemID: "item-a", Count: 1},
		impl.Attachment{ItemID: "item-b", Count: 1},
	))
	mustReadMail(t, w, "m1")
	mustClaimMail(t, w, "m1", "claim-1")
	mustDeliverMail(t, w, mailEntry("m2", "sender-b", 2, 2, false, impl.Attachment{ItemID: "item-c", Count: 1}))
	if _, err := w.Expire(2); err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	stats := w.Stats()
	if stats.Mails != 1 || stats.Unread != 0 || stats.ClaimedMails != 1 {
		t.Fatalf("mail stats = %+v, want one claimed mail and no unread mail", stats)
	}
	if stats.BackpackEntries != 2 || stats.FreeSlots != 3 || stats.Claims != 1 {
		t.Fatalf("backpack stats = %+v, want two entries, three free slots and one claim", stats)
	}
	if stats.ReturnedAttachments != 1 || stats.ExpiredMails != 1 {
		t.Fatalf("expiry stats = %+v, want one returned attachment and one expiry", stats)
	}
}

func TestSnapshotRestorePreservesWarden(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false,
		impl.Attachment{ItemID: "item-a", Count: 1},
		impl.Attachment{ItemID: "item-b", Count: 1},
	))
	mustReadMail(t, w, "m1")
	mustClaimMail(t, w, "m1", "claim-1")
	mustDeliverMail(t, w, mailEntry("m2", "sender-b", 2, 9, false, impl.Attachment{ItemID: "item-c", Count: 1}))
	mustReadMail(t, w, "m2")
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMailWarden(impl.MailConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != w.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), w.Config())
	}
	if restored.Stats() != w.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), w.Stats())
	}
	if !mustFindMail(t, restored, "m1").Claimed || mustFindMail(t, restored, "m2").Claimed {
		t.Fatal("restored claim states differ from the snapshot")
	}
	if backpack := restored.Backpack(); len(backpack) != 2 {
		t.Fatalf("restored backpack = %+v, want two entries", backpack)
	}
	again := mustClaimMail(t, restored, "m1", "claim-1")
	if len(again.Items) != 2 {
		t.Fatalf("restored duplicate claim = %+v, want the cached result", again)
	}
	mustClaimMail(t, restored, "m2", "claim-2")
	if backdrop := restored.Backpack(); len(backdrop) != 3 {
		t.Fatalf("backpack after restored claim = %+v, want three entries", backdrop)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false, impl.Attachment{ItemID: "item-a", Count: 1}))
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty restore error = %v, want ErrBadSnapshot", err)
	}
	if mail := mustFindMail(t, w, "m1"); mail.Claimed {
		t.Fatalf("mail after bad restore = %+v, want the original state", mail)
	}
	if got := w.Config(); got != (impl.MailConfig{MaxMailSlots: 10, BackpackSlots: 5}) {
		t.Fatalf("config after bad restore = %+v", got)
	}
	if free := w.FreeSlots(); free != 5 {
		t.Fatalf("free slots after bad restore = %d, want 5", free)
	}
}

func TestConcurrentClaimDeliversOnce(t *testing.T) {
	w := newMailWarden(mailLimits())
	mustDeliverMail(t, w, mailEntry("m1", "sender-a", 1, 9, false,
		impl.Attachment{ItemID: "item-a", Count: 1},
		impl.Attachment{ItemID: "item-b", Count: 1},
	))
	mustReadMail(t, w, "m1")

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.ClaimResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := w.Claim("m1", "claim-1")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent claim error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.MailID != "m1" || len(result.Items) != 2 {
			t.Fatalf("concurrent result = %+v, want the first claim result", result)
		}
	}
	if backpack := w.Backpack(); len(backpack) != 2 {
		t.Fatalf("backpack = %+v, want exactly two entries", backpack)
	}
	if stats := w.Stats(); stats.Claims != 1 || stats.ClaimedMails != 1 {
		t.Fatalf("stats = %+v, want one claim", stats)
	}
}
