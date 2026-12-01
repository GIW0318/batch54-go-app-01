package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-04"
)

var notifyBaseTime = time.Date(2026, 7, 3, 9, 15, 0, 0, time.UTC)

func newReconciler(maxAttempts int) *impl.NotifyReceiptReconciler {
	r := impl.NewNotifyReceiptReconciler(impl.ReconcileConfig{MaxAttemptsPerChannel: maxAttempts})
	r.SetNow(notifyBaseTime)
	return r
}

func registerAttempt(t *testing.T, r *impl.NotifyReceiptReconciler, notifyID, channel, attemptID, messageID, token string) impl.ChannelAttempt {
	t.Helper()
	attempt, err := r.RegisterAttempt(notifyID, channel, attemptID, messageID, token)
	if err != nil {
		t.Fatalf("RegisterAttempt(%q,%q,%q) failed: %v", notifyID, channel, messageID, err)
	}
	return attempt
}

func submitReceipt(t *testing.T, r *impl.NotifyReceiptReconciler, receipt impl.Receipt) impl.Receipt {
	t.Helper()
	stored, err := r.SubmitReceipt(receipt)
	if err != nil {
		t.Fatalf("SubmitReceipt(%q) failed: %v", receipt.MessageID, err)
	}
	return stored
}

func receiptsOf(t *testing.T, r *impl.NotifyReceiptReconciler, notifyID string) []impl.Receipt {
	t.Helper()
	receipts, err := r.Receipts(notifyID)
	if err != nil {
		t.Fatalf("Receipts(%q) failed: %v", notifyID, err)
	}
	return receipts
}

func TestRegisterAttemptRequiresIdentifiers(t *testing.T) {
	r := newReconciler(3)

	if _, err := r.RegisterAttempt("  ", "email", "a1", "m1", "tok"); !errors.Is(err, impl.ErrInvalidNotify) {
		t.Fatalf("blank notify error = %v, want ErrInvalidNotify", err)
	}
	if _, err := r.RegisterAttempt("notif-1", "", "a1", "m1", "tok"); !errors.Is(err, impl.ErrInvalidChannel) {
		t.Fatalf("blank channel error = %v, want ErrInvalidChannel", err)
	}
	if _, err := r.RegisterAttempt("notif-1", "email", "  ", "m1", "tok"); !errors.Is(err, impl.ErrInvalidAttemptID) {
		t.Fatalf("blank attempt error = %v, want ErrInvalidAttemptID", err)
	}
	if _, err := r.RegisterAttempt("notif-1", "email", "a1", "", "tok"); !errors.Is(err, impl.ErrInvalidMessageID) {
		t.Fatalf("blank message error = %v, want ErrInvalidMessageID", err)
	}

	attempt := registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	if attempt.NotifyID != "notif-1" || attempt.Channel != "email" || attempt.MessageID != "m1" {
		t.Fatalf("attempt = %+v, want notif-1/email/m1", attempt)
	}
	if !attempt.CreatedAt.Equal(notifyBaseTime) {
		t.Fatalf("attempt CreatedAt = %v, want %v", attempt.CreatedAt, notifyBaseTime)
	}
	attempts, err := r.Attempts("notif-1")
	if err != nil {
		t.Fatalf("Attempts(notif-1) failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].AttemptID != "a1" {
		t.Fatalf("attempts = %+v, want one attempt a1", attempts)
	}
}

func TestRegisterAttemptRejectsDuplicateAndLimit(t *testing.T) {
	r := newReconciler(2)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	if _, err := r.RegisterAttempt("notif-1", "sms", "a1", "m2", "tok-2"); !errors.Is(err, impl.ErrAttemptExists) {
		t.Fatalf("duplicate attempt error = %v, want ErrAttemptExists", err)
	}
	registerAttempt(t, r, "notif-1", "email", "a2", "m2", "tok-2")
	if _, err := r.RegisterAttempt("notif-1", "email", "a3", "m3", "tok-3"); !errors.Is(err, impl.ErrAttemptLimit) {
		t.Fatalf("third email attempt error = %v, want ErrAttemptLimit", err)
	}
}

func TestAttemptsSortedByChannelAndID(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "sms", "s1", "m-sms", "tok-sms")
	registerAttempt(t, r, "notif-1", "email", "e2", "m-email-2", "tok-email-2")
	registerAttempt(t, r, "notif-1", "email", "e1", "m-email-1", "tok-email-1")

	attempts, err := r.Attempts("notif-1")
	if err != nil {
		t.Fatalf("Attempts(notif-1) failed: %v", err)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempts len = %d, want 3", len(attempts))
	}
	wantIDs := []string{"e1", "e2", "s1"}
	for i, attempt := range attempts {
		if attempt.AttemptID != wantIDs[i] {
			t.Fatalf("attempts[%d] = %q, want %q", i, attempt.AttemptID, wantIDs[i])
		}
	}
}

func TestSubmitReceiptUnknownMessageIsUnattributed(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")

	stored := submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m-ghost",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})
	if stored.Attributed {
		t.Fatal("receipt for an unknown message was attributed")
	}
	if got := len(receiptsOf(t, r, "notif-1")); got != 1 {
		t.Fatalf("receipts len = %d, want 1", got)
	}
	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictPending {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictPending)
	}
	if verdict.EvidenceCount != 0 {
		t.Fatalf("verdict evidence count = %d, want 0", verdict.EvidenceCount)
	}
}

func TestSubmitReceiptAttachesEvidenceToAttempt(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")

	stored := submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})
	if !stored.Attributed || stored.AttemptID != "a1" {
		t.Fatalf("receipt attribution = %+v, want attributed to a1", stored)
	}
	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictDelivered {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictDelivered)
	}
	if len(verdict.DeliveredChannels) != 1 || verdict.DeliveredChannels[0] != "email" {
		t.Fatalf("delivered channels = %v, want [email]", verdict.DeliveredChannels)
	}
	if len(verdict.RetryChannels) != 0 {
		t.Fatalf("retry channels = %v, want none", verdict.RetryChannels)
	}
	if verdict.EvidenceCount != 1 {
		t.Fatalf("evidence count = %d, want 1", verdict.EvidenceCount)
	}
}

func TestSubmitReceiptIsIdempotent(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	receipt := impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	}
	first := submitReceipt(t, r, receipt)
	second := submitReceipt(t, r, receipt)
	if first.MessageID != second.MessageID || first.Status != second.Status || !second.EventAt.Equal(first.EventAt) {
		t.Fatalf("repeat receipt = %+v, want %+v", second, first)
	}
	if got := len(receiptsOf(t, r, "notif-1")); got != 1 {
		t.Fatalf("receipts len = %d, want 1 after repeat", got)
	}
	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.EvidenceCount != 1 {
		t.Fatalf("evidence count = %d, want 1 after repeat", verdict.EvidenceCount)
	}
}

func TestConflictingReceiptsKeepBothEvidence(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceClient,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime.Add(time.Minute),
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceClient,
		Status:    impl.ReceiptBounced,
		EventAt:   notifyBaseTime.Add(time.Minute),
	})

	if got := len(receiptsOf(t, r, "notif-1")); got != 2 {
		t.Fatalf("receipts len = %d, want 2 for conflicting evidence", got)
	}
	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictInsufficient {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictInsufficient)
	}
	if verdict.EvidenceCount != 2 {
		t.Fatalf("evidence count = %d, want 2", verdict.EvidenceCount)
	}
}

func TestResolveConflictPrefersHigherAuthority(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceClient,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime.Add(time.Minute),
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptBounced,
		EventAt:   notifyBaseTime.Add(time.Minute),
	})

	resolution, err := r.ResolveConflict("notif-1", "m1")
	if err != nil {
		t.Fatalf("ResolveConflict failed: %v", err)
	}
	if !resolution.Resolved {
		t.Fatal("conflict between client and gateway evidence was not resolved")
	}
	if resolution.Status != impl.ReceiptBounced || resolution.Source != impl.SourceGateway {
		t.Fatalf("resolution = %+v, want gateway bounce", resolution)
	}
}

func TestResolveConflictUsesEarlierEventWithinAuthority(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "sms", "a1", "m1", "tok-1")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "sms",
		MessageID: "m1",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime.Add(5 * time.Minute),
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "sms",
		MessageID: "m1",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptFailed,
		EventAt:   notifyBaseTime.Add(time.Minute),
	})

	resolution, err := r.ResolveConflict("notif-1", "m1")
	if err != nil {
		t.Fatalf("ResolveConflict failed: %v", err)
	}
	if !resolution.Resolved || resolution.Status != impl.ReceiptFailed {
		t.Fatalf("resolution = %+v, want earlier carrier failure", resolution)
	}
	if !resolution.EventAt.Equal(notifyBaseTime.Add(time.Minute)) {
		t.Fatalf("resolution event = %v, want %v", resolution.EventAt, notifyBaseTime.Add(time.Minute))
	}
}

func TestResolveConflictReportsTieAsInsufficient(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	tieTime := notifyBaseTime.Add(3 * time.Minute)
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceClient,
		Status:    impl.ReceiptDelivered,
		EventAt:   tieTime,
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceClient,
		Status:    impl.ReceiptBounced,
		EventAt:   tieTime,
	})

	resolution, err := r.ResolveConflict("notif-1", "m1")
	if err != nil {
		t.Fatalf("ResolveConflict failed: %v", err)
	}
	if resolution.Resolved {
		t.Fatalf("tie resolution = %+v, want unresolved", resolution)
	}
	if resolution.Reason != impl.VerdictInsufficient {
		t.Fatalf("tie reason = %q, want %q", resolution.Reason, impl.VerdictInsufficient)
	}
	queries := r.Queries()
	if len(queries) != 1 || queries[0].MessageID != "m1" || queries[0].NotifyID != "notif-1" {
		t.Fatalf("queries = %+v, want one ticket for notif-1/m1", queries)
	}
	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictInsufficient {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictInsufficient)
	}
}

func TestRecomputeVerdictDeliveredWithRetryList(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a-email", "m-email", "tok-e")
	registerAttempt(t, r, "notif-1", "sms", "a-sms", "m-sms", "tok-s")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m-email",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptBounced,
		EventAt:   notifyBaseTime,
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "sms",
		MessageID: "m-sms",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})

	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictDelivered {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictDelivered)
	}
	if len(verdict.DeliveredChannels) != 1 || verdict.DeliveredChannels[0] != "sms" {
		t.Fatalf("delivered channels = %v, want [sms]", verdict.DeliveredChannels)
	}
	if len(verdict.RetryChannels) != 1 || verdict.RetryChannels[0] != "email" {
		t.Fatalf("retry channels = %v, want [email]", verdict.RetryChannels)
	}
}

func TestRecomputeVerdictFailedWhenAllChannelsFail(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "sms", "a-sms", "m-sms", "tok-s")
	registerAttempt(t, r, "notif-1", "email", "a-email", "m-email", "tok-e")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m-email",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptBounced,
		EventAt:   notifyBaseTime,
	})
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "sms",
		MessageID: "m-sms",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptFailed,
		EventAt:   notifyBaseTime,
	})

	verdict, err := r.RecomputeVerdict("notif-1")
	if err != nil {
		t.Fatalf("RecomputeVerdict failed: %v", err)
	}
	if verdict.Status != impl.VerdictFailed {
		t.Fatalf("verdict = %q, want %q", verdict.Status, impl.VerdictFailed)
	}
	if len(verdict.DeliveredChannels) != 0 {
		t.Fatalf("delivered channels = %v, want none", verdict.DeliveredChannels)
	}
	if len(verdict.RetryChannels) != 2 || verdict.RetryChannels[0] != "email" || verdict.RetryChannels[1] != "sms" {
		t.Fatalf("retry channels = %v, want [email sms]", verdict.RetryChannels)
	}
}

func TestStaleMessageReceiptOnlySettlesOldAttempt(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-old")
	registerAttempt(t, r, "notif-1", "email", "a2", "m2", "tok-new")

	attempts, err := r.Attempts("notif-1")
	if err != nil {
		t.Fatalf("Attempts(notif-1) failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempts len = %d, want 2", len(attempts))
	}
	if !attempts[0].Superseded || attempts[1].Superseded {
		t.Fatalf("attempt supersede flags = %v/%v, want old superseded and new active", attempts[0].Superseded, attempts[1].Superseded)
	}

	stored := submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})
	if !stored.Attributed || stored.AttemptID != "a1" {
		t.Fatalf("old message receipt = %+v, want attribution to a1", stored)
	}
	receipts := receiptsOf(t, r, "notif-1")
	if len(receipts) != 1 || receipts[0].AttemptID != "a1" {
		t.Fatalf("receipts = %+v, want one receipt on a1", receipts)
	}
}

func TestReconcileSettlesOnceAndIsIdempotent(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceGateway,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})

	settled, err := r.Reconcile("notif-1")
	if err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	if settled.Status != impl.VerdictSettled || !settled.Settled {
		t.Fatalf("settled verdict = %+v, want settled", settled)
	}
	if len(settled.DeliveredChannels) != 1 || settled.DeliveredChannels[0] != "email" {
		t.Fatalf("settled delivered channels = %v, want [email]", settled.DeliveredChannels)
	}
	again, err := r.Reconcile("notif-1")
	if err != nil {
		t.Fatalf("repeat Reconcile failed: %v", err)
	}
	if again.Status != impl.VerdictSettled || again.EvidenceCount != settled.EvidenceCount {
		t.Fatalf("repeat settle = %+v, want %+v", again, settled)
	}
	current, ok := r.GetVerdict("notif-1")
	if !ok || !current.Settled {
		t.Fatalf("GetVerdict = %+v/%v, want settled", current, ok)
	}

	registerAttempt(t, r, "notif-2", "sms", "b1", "m9", "tok-9")
	if _, err := r.Reconcile("notif-2"); !errors.Is(err, impl.ErrVerdictNotReady) {
		t.Fatalf("pending Reconcile error = %v, want ErrVerdictNotReady", err)
	}
}

func TestSnapshotRestoreKeepsEvidenceAndVerdicts(t *testing.T) {
	r := newReconciler(3)
	registerAttempt(t, r, "notif-1", "email", "a1", "m1", "tok-1")
	submitReceipt(t, r, impl.Receipt{
		NotifyID:  "notif-1",
		Channel:   "email",
		MessageID: "m1",
		Source:    impl.SourceCarrier,
		Status:    impl.ReceiptDelivered,
		EventAt:   notifyBaseTime,
	})
	if _, err := r.Reconcile("notif-1"); err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	blob, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newReconciler(3)
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict, ok := restored.GetVerdict("notif-1")
	if !ok || !verdict.Settled || verdict.Status != impl.VerdictSettled {
		t.Fatalf("restored verdict = %+v/%v, want settled", verdict, ok)
	}
	if got := len(receiptsOf(t, restored, "notif-1")); got != 1 {
		t.Fatalf("restored receipts = %d, want 1", got)
	}
	attempts, err := restored.Attempts("notif-1")
	if err != nil {
		t.Fatalf("restored Attempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].MessageID != "m1" {
		t.Fatalf("restored attempts = %+v, want one m1 attempt", attempts)
	}
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if kept, ok := restored.GetVerdict("notif-1"); !ok || kept.Status != impl.VerdictSettled {
		t.Fatal("bad Restore damaged the settled verdict")
	}
}
