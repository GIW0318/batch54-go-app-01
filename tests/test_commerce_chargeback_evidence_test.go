package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-02"
)

var commerceBase = time.Date(2026, time.January, 5, 9, 0, 0, 0, time.UTC)

func newLedger() *impl.CommerceChargebackEvidence {
	ledger := impl.NewCommerceChargebackEvidence(impl.ChargebackConfig{MaxCases: 8, MaxEvidence: 4})
	ledger.SetClock(commerceBase)
	return ledger
}

func mustTxn(t *testing.T, ledger *impl.CommerceChargebackEvidence, txnID string, amount int64) {
	t.Helper()
	if err := ledger.RegisterTransaction(txnID, amount); err != nil {
		t.Fatalf("RegisterTransaction(%q, %d) failed: %v", txnID, amount, err)
	}
}

func openCase(t *testing.T, ledger *impl.CommerceChargebackEvidence, noticeID, txnID string, amount int64, deadline time.Time) impl.ChargebackCase {
	t.Helper()
	chargeback, err := ledger.OpenCase(noticeID, txnID, amount, deadline)
	if err != nil {
		t.Fatalf("OpenCase(%q) failed: %v", noticeID, err)
	}
	return chargeback
}

func submitEvidence(t *testing.T, ledger *impl.CommerceChargebackEvidence, noticeID, entryID, source, digest string, at time.Time) impl.EvidenceEntry {
	t.Helper()
	entry, err := ledger.SubmitEvidence(noticeID, entryID, source, digest, at)
	if err != nil {
		t.Fatalf("SubmitEvidence(%q, %q) failed: %v", noticeID, entryID, err)
	}
	return entry
}

func sealCase(t *testing.T, ledger *impl.CommerceChargebackEvidence, noticeID string, at time.Time) impl.EvidenceBundle {
	t.Helper()
	bundle, err := ledger.Seal(noticeID, at)
	if err != nil {
		t.Fatalf("Seal(%q) failed: %v", noticeID, err)
	}
	return bundle
}

func deadlineFromBase(days int) time.Time {
	return commerceBase.AddDate(0, 0, days)
}

func TestRegisterTransactionValidation(t *testing.T) {
	ledger := newLedger()

	mustTxn(t, ledger, "txn-1", 10000)
	if amount := ledger.DeclaredAmount("txn-1"); amount != 0 {
		t.Fatalf("declared amount after registration = %d, want 0", amount)
	}
	if err := ledger.RegisterTransaction(" ", 100); !errors.Is(err, impl.ErrInvalidTxn) {
		t.Fatalf("blank transaction error = %v, want ErrInvalidTxn", err)
	}
	if err := ledger.RegisterTransaction("txn-zero", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero transaction error = %v, want ErrInvalidAmount", err)
	}
	if err := ledger.RegisterTransaction("txn-1", 20000); !errors.Is(err, impl.ErrTxnExists) {
		t.Fatalf("duplicate transaction error = %v, want ErrTxnExists", err)
	}
}

func TestOpenCaseValidation(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)

	if _, err := ledger.OpenCase(" ", "txn-1", 1000, deadlineFromBase(7)); !errors.Is(err, impl.ErrInvalidNotice) {
		t.Fatalf("blank notice error = %v, want ErrInvalidNotice", err)
	}
	if _, err := ledger.OpenCase("notice-x", "txn-missing", 1000, deadlineFromBase(7)); !errors.Is(err, impl.ErrTxnNotFound) {
		t.Fatalf("unknown transaction error = %v, want ErrTxnNotFound", err)
	}
	if _, err := ledger.OpenCase("notice-x", "txn-1", 0, deadlineFromBase(7)); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := ledger.OpenCase("notice-x", "txn-1", 1000, commerceBase); !errors.Is(err, impl.ErrInvalidDeadline) {
		t.Fatalf("deadline at open time error = %v, want ErrInvalidDeadline", err)
	}
	if _, err := ledger.OpenCase("notice-x", "txn-1", 10001, deadlineFromBase(7)); !errors.Is(err, impl.ErrAmountExceeded) {
		t.Fatalf("amount above transaction error = %v, want ErrAmountExceeded", err)
	}

	chargeback := openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))
	if chargeback.State != impl.CaseOpened {
		t.Fatalf("new case state = %q, want %q", chargeback.State, impl.CaseOpened)
	}
	if chargeback.EvidenceCount != 0 || chargeback.NoticeID != "notice-1" || chargeback.TxnID != "txn-1" {
		t.Fatalf("new case = %+v, want empty notice-1 on txn-1", chargeback)
	}
	if amount := ledger.DeclaredAmount("txn-1"); amount != 4000 {
		t.Fatalf("declared amount = %d, want 4000", amount)
	}
}

func TestOpenCaseDuplicateNotice(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))

	if _, err := ledger.OpenCase("notice-1", "txn-1", 1000, deadlineFromBase(9)); !errors.Is(err, impl.ErrCaseExists) {
		t.Fatalf("duplicate notice error = %v, want ErrCaseExists", err)
	}
	openCase(t, ledger, "notice-2", "txn-1", 5000, deadlineFromBase(9))
	if stored, ok := ledger.Case("notice-1"); !ok || stored.AmountCents != 4000 {
		t.Fatalf("first case = %+v ok=%v, want unchanged 4000", stored, ok)
	}
}

func TestCaseLimit(t *testing.T) {
	ledger := impl.NewCommerceChargebackEvidence(impl.ChargebackConfig{MaxCases: 1, MaxEvidence: 4})
	ledger.SetClock(commerceBase)
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 1000, deadlineFromBase(7))

	if _, err := ledger.OpenCase("notice-2", "txn-1", 1000, deadlineFromBase(7)); !errors.Is(err, impl.ErrCaseLimit) {
		t.Fatalf("second case error = %v, want ErrCaseLimit", err)
	}
	if _, ok := ledger.Case("notice-2"); ok {
		t.Fatalf("rejected case must not exist")
	}
}

func TestSubmitEvidenceFlow(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))

	first := submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	if first.Source != "gateway" || first.Digest != "sha256:aaa" || first.NoticeID != "notice-1" {
		t.Fatalf("first evidence = %+v, want gateway sha256:aaa", first)
	}
	submitEvidence(t, ledger, "notice-1", "ev-2", "carrier", "sha256:bbb", commerceBase.Add(2*time.Hour))

	if stored, _ := ledger.Case("notice-1"); stored.State != impl.CaseCollecting || stored.EvidenceCount != 2 {
		t.Fatalf("case after evidence = state %q count %d, want collecting/2", stored.State, stored.EvidenceCount)
	}
	entries, err := ledger.Evidence("notice-1")
	if err != nil {
		t.Fatalf("Evidence failed: %v", err)
	}
	if len(entries) != 2 || entries[0].EntryID != "ev-1" || entries[1].EntryID != "ev-2" {
		t.Fatalf("evidence order = %+v, want ev-1 then ev-2", entries)
	}
}

func TestSubmitEvidenceValidation(t *testing.T) {
	ledger := impl.NewCommerceChargebackEvidence(impl.ChargebackConfig{MaxCases: 4, MaxEvidence: 2})
	ledger.SetClock(commerceBase)
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))

	at := commerceBase.Add(time.Hour)
	if _, err := ledger.SubmitEvidence("notice-1", " ", "gateway", "sha256:aaa", at); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank entry error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := ledger.SubmitEvidence("notice-1", "ev-1", " ", "sha256:aaa", at); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank source error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := ledger.SubmitEvidence("notice-1", "ev-1", "gateway", "", at); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank digest error = %v, want ErrInvalidEvidence", err)
	}

	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", at)
	if _, err := ledger.SubmitEvidence("notice-1", "ev-1", "gateway", "sha256:ccc", at); !errors.Is(err, impl.ErrEvidenceExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEvidenceExists", err)
	}
	submitEvidence(t, ledger, "notice-1", "ev-2", "carrier", "sha256:bbb", at)
	if _, err := ledger.SubmitEvidence("notice-1", "ev-3", "carrier", "sha256:ddd", at); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("third entry error = %v, want ErrEvidenceLimit", err)
	}
}

func TestEvidenceReturnsCopy(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))

	entries, err := ledger.Evidence("notice-1")
	if err != nil {
		t.Fatalf("Evidence failed: %v", err)
	}
	entries[0].Source = "tampered"
	entries[0].Digest = "sha256:zzz"

	fresh, err := ledger.Evidence("notice-1")
	if err != nil {
		t.Fatalf("second Evidence failed: %v", err)
	}
	if fresh[0].Source != "gateway" || fresh[0].Digest != "sha256:aaa" {
		t.Fatalf("stored evidence mutated: %+v", fresh[0])
	}
}

func TestSealRequiresEvidence(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))

	if _, err := ledger.Seal("notice-1", commerceBase.Add(time.Hour)); !errors.Is(err, impl.ErrNoEvidence) {
		t.Fatalf("seal without evidence error = %v, want ErrNoEvidence", err)
	}

	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	sealedAt := commerceBase.Add(2 * time.Hour)
	bundle := sealCase(t, ledger, "notice-1", sealedAt)
	if len(bundle.Entries) != 1 || bundle.Entries[0].EntryID != "ev-1" {
		t.Fatalf("bundle entries = %+v, want ev-1", bundle.Entries)
	}
	if bundle.Digest == "" {
		t.Fatalf("bundle digest must not be empty")
	}
	if !bundle.SealedAt.Equal(sealedAt) {
		t.Fatalf("bundle sealed at = %v, want %v", bundle.SealedAt, sealedAt)
	}
	if stored, _ := ledger.Case("notice-1"); stored.State != impl.CaseSealed {
		t.Fatalf("case state after seal = %q, want %q", stored.State, impl.CaseSealed)
	}
}

func TestSealAfterDeadlineRejected(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	deadline := deadlineFromBase(2)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadline)
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))

	if _, err := ledger.SubmitEvidence("notice-1", "ev-2", "carrier", "sha256:bbb", deadline.Add(time.Minute)); !errors.Is(err, impl.ErrDeadlinePassed) {
		t.Fatalf("late evidence error = %v, want ErrDeadlinePassed", err)
	}
	if _, err := ledger.Seal("notice-1", deadline.Add(time.Minute)); !errors.Is(err, impl.ErrDeadlinePassed) {
		t.Fatalf("late seal error = %v, want ErrDeadlinePassed", err)
	}
	if stored, _ := ledger.Case("notice-1"); stored.State != impl.CaseCollecting || stored.EvidenceCount != 1 {
		t.Fatalf("case after late attempts = %+v, want collecting with one entry", stored)
	}
}

func TestSubmitAfterSealRejected(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	sealCase(t, ledger, "notice-1", commerceBase.Add(2*time.Hour))

	if _, err := ledger.SubmitEvidence("notice-1", "ev-2", "carrier", "sha256:bbb", commerceBase.Add(3*time.Hour)); !errors.Is(err, impl.ErrCaseSealed) {
		t.Fatalf("evidence after seal error = %v, want ErrCaseSealed", err)
	}
	if _, err := ledger.Seal("notice-1", commerceBase.Add(3*time.Hour)); !errors.Is(err, impl.ErrCaseSealed) {
		t.Fatalf("second seal error = %v, want ErrCaseSealed", err)
	}
	if entries, _ := ledger.Evidence("notice-1"); len(entries) != 1 {
		t.Fatalf("evidence count after seal attempt = %d, want 1", len(entries))
	}
}

func TestDecideFlow(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	sealCase(t, ledger, "notice-1", commerceBase.Add(2*time.Hour))

	if _, err := ledger.Decide("notice-1", "maybe", commerceBase.Add(3*time.Hour)); !errors.Is(err, impl.ErrInvalidVerdict) {
		t.Fatalf("invalid verdict error = %v, want ErrInvalidVerdict", err)
	}
	decided, err := ledger.Decide("notice-1", impl.VerdictWon, commerceBase.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("Decide(won) failed: %v", err)
	}
	if decided.State != impl.CaseWon || decided.Verdict != impl.VerdictWon {
		t.Fatalf("decided case = state %q verdict %q, want won/won", decided.State, decided.Verdict)
	}
	if _, err := ledger.Decide("notice-1", impl.VerdictLost, commerceBase.Add(4*time.Hour)); !errors.Is(err, impl.ErrCaseDecided) {
		t.Fatalf("second verdict error = %v, want ErrCaseDecided", err)
	}
}

func TestDecideRequiresSeal(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))

	if _, err := ledger.Decide("notice-1", impl.VerdictLost, commerceBase.Add(time.Hour)); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("decide before seal error = %v, want ErrNotSealed", err)
	}
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	if _, err := ledger.Decide("notice-1", impl.VerdictLost, commerceBase.Add(2*time.Hour)); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("decide while collecting error = %v, want ErrNotSealed", err)
	}
}

func TestSettleOverdueAutoLost(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	mustTxn(t, ledger, "txn-2", 8000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(2))
	openCase(t, ledger, "notice-2", "txn-2", 3000, deadlineFromBase(9))
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))

	settled, err := ledger.SettleOverdue(deadlineFromBase(3))
	if err != nil {
		t.Fatalf("SettleOverdue failed: %v", err)
	}
	if len(settled) != 1 || settled[0].NoticeID != "notice-1" || settled[0].State != impl.CaseAutoLost {
		t.Fatalf("settled overdue = %+v, want one auto_lost notice-1", settled)
	}
	if status, err := ledger.DeadlineStatus("notice-1", deadlineFromBase(3)); err != nil || status != impl.DeadlineAutoLost {
		t.Fatalf("deadline status = %q err=%v, want auto_lost", status, err)
	}
	if _, err := ledger.Seal("notice-1", deadlineFromBase(3)); !errors.Is(err, impl.ErrCaseDecided) {
		t.Fatalf("seal after auto lost error = %v, want ErrCaseDecided", err)
	}
	again, err := ledger.SettleOverdue(deadlineFromBase(4))
	if err != nil {
		t.Fatalf("second SettleOverdue failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second sweep = %+v, want none", again)
	}
	if stored, _ := ledger.Case("notice-2"); stored.State != impl.CaseOpened {
		t.Fatalf("future case state = %q, want untouched opened", stored.State)
	}
}

func TestPendingCasesAndDeclaredAmount(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 20000)
	mustTxn(t, ledger, "txn-2", 9000)
	openCase(t, ledger, "notice-late", "txn-1", 3000, deadlineFromBase(6))
	openCase(t, ledger, "notice-early", "txn-1", 2000, deadlineFromBase(2))
	openCase(t, ledger, "notice-sealed", "txn-2", 1000, deadlineFromBase(4))
	submitEvidence(t, ledger, "notice-sealed", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	sealCase(t, ledger, "notice-sealed", commerceBase.Add(2*time.Hour))

	pending := ledger.PendingCases(commerceBase.Add(3 * time.Hour))
	if len(pending) != 2 {
		t.Fatalf("pending count = %d, want 2", len(pending))
	}
	if pending[0].NoticeID != "notice-early" || pending[1].NoticeID != "notice-late" {
		t.Fatalf("pending order = %s, %s, want early then late", pending[0].NoticeID, pending[1].NoticeID)
	}
	if amount := ledger.DeclaredAmount("txn-1"); amount != 5000 {
		t.Fatalf("declared amount txn-1 = %d, want 5000", amount)
	}
	if amount := ledger.DeclaredAmount("txn-2"); amount != 1000 {
		t.Fatalf("declared amount txn-2 = %d, want 1000", amount)
	}
	if status, err := ledger.DeadlineStatus("notice-sealed", commerceBase.Add(3*time.Hour)); err != nil || status != impl.DeadlineSealed {
		t.Fatalf("sealed deadline status = %q err=%v, want sealed", status, err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	ledger := newLedger()
	mustTxn(t, ledger, "txn-1", 10000)
	openCase(t, ledger, "notice-1", "txn-1", 4000, deadlineFromBase(7))
	submitEvidence(t, ledger, "notice-1", "ev-1", "gateway", "sha256:aaa", commerceBase.Add(time.Hour))
	sealCase(t, ledger, "notice-1", commerceBase.Add(2*time.Hour))
	if _, err := ledger.Decide("notice-1", impl.VerdictWon, commerceBase.Add(3*time.Hour)); err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Case("notice-1")
	if !ok || stored.State != impl.CaseWon || stored.Verdict != impl.VerdictWon {
		t.Fatalf("restored case = %+v ok=%v, want won", stored, ok)
	}
	entries, err := restored.Evidence("notice-1")
	if err != nil {
		t.Fatalf("restored Evidence failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Digest != "sha256:aaa" {
		t.Fatalf("restored evidence = %+v, want one sha256:aaa entry", entries)
	}
	if amount := restored.DeclaredAmount("txn-1"); amount != 4000 {
		t.Fatalf("restored declared amount = %d, want 4000", amount)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
