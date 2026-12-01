package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-02"
)

var reworkBase = time.Date(2026, 9, 15, 7, 30, 0, 0, time.UTC)

func newReworkLedger() *impl.ImportExportReworkLedger {
	return impl.NewImportExportReworkLedger(impl.ReworkConfig{
		MaxRounds:      5,
		MaxExemption:   7 * 24 * time.Hour,
		MaxReceiptRows: 100000,
	})
}

func mustOpenBatch(t *testing.T, ledger *impl.ImportExportReworkLedger, batchID string, totalRows int) impl.BatchStatus {
	t.Helper()
	status, err := ledger.OpenBatch(batchID, totalRows)
	if err != nil {
		t.Fatalf("OpenBatch(%q, %d) failed: %v", batchID, totalRows, err)
	}
	return status
}

func mustRegisterRejects(t *testing.T, ledger *impl.ImportExportReworkLedger, batchID string, rows []impl.RejectInput) []impl.RejectCase {
	t.Helper()
	cases, err := ledger.RegisterRejects(batchID, rows)
	if err != nil {
		t.Fatalf("RegisterRejects(%q) failed: %v", batchID, err)
	}
	return cases
}

func rejectIDByRow(t *testing.T, cases []impl.RejectCase, rowNumber int) string {
	t.Helper()
	for _, reject := range cases {
		if reject.RowNumber == rowNumber {
			return reject.ID
		}
	}
	t.Fatalf("no reject case for row %d", rowNumber)
	return ""
}

func TestOpenBatchAndRegisterRejects(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)

	status := mustOpenBatch(t, ledger, "batch-1", 10)
	if status.State != impl.BatchStateInProgress || status.TotalRows != 10 || status.Open != 0 {
		t.Fatalf("opened batch = %+v, want in_progress total 10 open 0", status)
	}
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 5, Reason: "missing price"},
		{RowNumber: 9, Reason: "bad currency"},
	})
	if len(cases) != 3 {
		t.Fatalf("registered cases = %d, want 3", len(cases))
	}
	seen := map[string]bool{}
	for i, wantRow := range []int{2, 5, 9} {
		if cases[i].RowNumber != wantRow {
			t.Fatalf("case %d row = %d, want %d", i, cases[i].RowNumber, wantRow)
		}
		if cases[i].ID == "" {
			t.Fatalf("case %d has empty stable id", i)
		}
		if seen[cases[i].ID] {
			t.Fatalf("duplicate stable id %q", cases[i].ID)
		}
		seen[cases[i].ID] = true
		if cases[i].Round != 1 || cases[i].State != impl.RejectStateRejected {
			t.Fatalf("case %d = %+v, want round 1 rejected", i, cases[i])
		}
		if !cases[i].CreatedAt.Equal(reworkBase) {
			t.Fatalf("case %d created time = %v, want %v", i, cases[i].CreatedAt, reworkBase)
		}
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Open != 3 || progress.Closed != 0 {
		t.Fatalf("progress = %+v, want open 3 closed 0", progress)
	}
	if got := len(ledger.ListRejects("batch-1")); got != 3 {
		t.Fatalf("listed rejects = %d, want 3", got)
	}
}

func TestRegisterRejectsValidation(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)

	if _, err := ledger.RegisterRejects("batch-missing", []impl.RejectInput{{RowNumber: 1, Reason: "bad"}}); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown batch error = %v, want ErrBatchNotFound", err)
	}
	mustOpenBatch(t, ledger, "batch-1", 5)
	mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 5, Reason: "bad total"}})
	if _, err := ledger.RegisterRejects("batch-1", []impl.RejectInput{{RowNumber: 5, Reason: "again"}}); !errors.Is(err, impl.ErrRejectExists) {
		t.Fatalf("duplicate row error = %v, want ErrRejectExists", err)
	}
	if _, err := ledger.RegisterRejects("batch-1", []impl.RejectInput{{RowNumber: 6, Reason: " "}}); !errors.Is(err, impl.ErrInvalidReject) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReject", err)
	}
	if _, err := ledger.RegisterRejects("batch-1", []impl.RejectInput{{RowNumber: 0, Reason: "bad"}}); !errors.Is(err, impl.ErrInvalidReject) {
		t.Fatalf("row zero error = %v, want ErrInvalidReject", err)
	}
}

func TestExportReceiptContainsOpenRows(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 5, Reason: "missing price"},
		{RowNumber: 9, Reason: "bad currency"},
	})

	receipt, err := ledger.ExportReceipt("batch-1")
	if err != nil {
		t.Fatalf("ExportReceipt failed: %v", err)
	}
	if len(receipt.Rows) != 3 {
		t.Fatalf("receipt rows = %d, want 3", len(receipt.Rows))
	}
	if len(receipt.Columns) == 0 {
		t.Fatal("receipt has no column definitions")
	}
	if !receipt.GeneratedAt.Equal(reworkBase) {
		t.Fatalf("receipt generated time = %v, want %v", receipt.GeneratedAt, reworkBase)
	}
	for i, wantRow := range []int{2, 5, 9} {
		if receipt.Rows[i].RowNumber != wantRow {
			t.Fatalf("receipt row %d = %d, want %d", i, receipt.Rows[i].RowNumber, wantRow)
		}
		if receipt.Rows[i].RejectID != rejectIDByRow(t, cases, wantRow) {
			t.Fatalf("receipt row %d id = %q, want stable id of row %d", i, receipt.Rows[i].RejectID, wantRow)
		}
	}
	stored, ok := ledger.RejectState(cases[0].ID)
	if !ok || stored.State != impl.RejectStateExported {
		t.Fatalf("case after export = %+v, want exported", stored)
	}
}

func TestExportReceiptExcludesClosedRows(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 5, Reason: "missing price"},
		{RowNumber: 9, Reason: "bad currency"},
	})
	closedID := rejectIDByRow(t, cases, 5)
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: closedID, Columns: map[string]string{"price": "19.00"}}}); err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}

	receipt, err := ledger.ExportReceipt("batch-1")
	if err != nil {
		t.Fatalf("ExportReceipt failed: %v", err)
	}
	if len(receipt.Rows) != 2 {
		t.Fatalf("receipt rows = %d, want 2", len(receipt.Rows))
	}
	for _, row := range receipt.Rows {
		if row.RejectID == closedID {
			t.Fatalf("closed reject %q appeared in the receipt", closedID)
		}
	}
	if receipt.Rows[0].RowNumber != 2 || receipt.Rows[1].RowNumber != 9 {
		t.Fatalf("receipt rows = %d,%d, want 2,9", receipt.Rows[0].RowNumber, receipt.Rows[1].RowNumber)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Open != 2 {
		t.Fatalf("open rows = %d, want 2", progress.Open)
	}
}

func TestReceiptRowLimit(t *testing.T) {
	ledger := impl.NewImportExportReworkLedger(impl.ReworkConfig{
		MaxRounds:      5,
		MaxExemption:   7 * 24 * time.Hour,
		MaxReceiptRows: 2,
	})
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 1, Reason: "bad sku"},
		{RowNumber: 2, Reason: "bad price"},
		{RowNumber: 3, Reason: "bad currency"},
	})

	if _, err := ledger.ExportReceipt("batch-1"); !errors.Is(err, impl.ErrReceiptTooLarge) {
		t.Fatalf("oversized receipt error = %v, want ErrReceiptTooLarge", err)
	}
	stored, ok := ledger.RejectState(cases[0].ID)
	if !ok || stored.State != impl.RejectStateRejected {
		t.Fatalf("case after refused export = %+v, want rejected", stored)
	}
}

func TestSubmitCorrectionClosesRow(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 5, Reason: "missing price"},
	})
	targetID := rejectIDByRow(t, cases, 2)

	results, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: targetID, Columns: map[string]string{"sku": "SKU-9"}}})
	if err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	if !results[0].Closed || results[0].Round != 1 || results[0].State != impl.RejectStateClosed {
		t.Fatalf("result = %+v, want closed at round 1", results[0])
	}
	stored, ok := ledger.RejectState(targetID)
	if !ok {
		t.Fatalf("RejectState(%q) not found", targetID)
	}
	if stored.State != impl.RejectStateClosed || !stored.ClosedAt.Equal(reworkBase) {
		t.Fatalf("closed case = %+v, want closed at %v", stored, reworkBase)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Closed != 1 || progress.Open != 1 {
		t.Fatalf("progress = %+v, want closed 1 open 1", progress)
	}
}

func TestSubmitCorrectionUnmatchedRowIsAtomic(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 5, Reason: "missing price"},
	})
	targetID := rejectIDByRow(t, cases, 2)

	_, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{
		{RejectID: targetID, Columns: map[string]string{"sku": "SKU-9"}},
		{RejectID: "rej-unknown", Columns: map[string]string{"sku": "SKU-0"}},
	})
	if !errors.Is(err, impl.ErrUnmatchedRow) {
		t.Fatalf("unmatched correction error = %v, want ErrUnmatchedRow", err)
	}
	stored, ok := ledger.RejectState(targetID)
	if !ok || stored.State != impl.RejectStateRejected || stored.Round != 1 {
		t.Fatalf("case after atomic failure = %+v, want untouched rejected row", stored)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Closed != 0 {
		t.Fatalf("closed rows = %d, want 0", progress.Closed)
	}
}

func TestRepeatedCorrectionIsIdempotent(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 10)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 2, Reason: "unknown sku"}})
	targetID := cases[0].ID
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: targetID}}); err != nil {
		t.Fatalf("first SubmitCorrection failed: %v", err)
	}
	first, ok := ledger.RejectState(targetID)
	if !ok {
		t.Fatalf("RejectState(%q) not found", targetID)
	}

	results, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: targetID}})
	if err != nil {
		t.Fatalf("repeated SubmitCorrection failed: %v", err)
	}
	if len(results) != 1 || !results[0].Closed || results[0].Round != 1 {
		t.Fatalf("repeated result = %+v, want closed at round 1", results)
	}
	second, ok := ledger.RejectState(targetID)
	if !ok || second.Round != first.Round || !second.ClosedAt.Equal(first.ClosedAt) {
		t.Fatalf("case after repeated correction = %+v, want first result preserved", second)
	}
}

func TestReworkRoundLimit(t *testing.T) {
	ledger := impl.NewImportExportReworkLedger(impl.ReworkConfig{
		MaxRounds:      2,
		MaxExemption:   7 * 24 * time.Hour,
		MaxReceiptRows: 100000,
	})
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 4)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 3, Reason: "unknown sku"}})
	targetID := cases[0].ID
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: targetID}}); err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}

	reopened, err := ledger.ReopenReject(targetID, "still failing downstream")
	if err != nil {
		t.Fatalf("ReopenReject failed: %v", err)
	}
	if reopened.Round != 2 || reopened.State != impl.RejectStatePendingResubmit {
		t.Fatalf("reopened case = %+v, want round 2 pending_resubmit", reopened)
	}
	if !reopened.ClosedAt.IsZero() {
		t.Fatalf("reopened case closed time = %v, want zero", reopened.ClosedAt)
	}
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: targetID}}); err != nil {
		t.Fatalf("second SubmitCorrection failed: %v", err)
	}
	if _, err := ledger.ReopenReject(targetID, "again"); !errors.Is(err, impl.ErrRoundLimit) {
		t.Fatalf("third round error = %v, want ErrRoundLimit", err)
	}
	stored, ok := ledger.RejectState(targetID)
	if !ok || stored.State != impl.RejectStateClosed || stored.Round != 2 {
		t.Fatalf("case after round limit = %+v, want closed at round 2", stored)
	}
}

func TestExemptionAllowsBatchClosure(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 6)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 4, Reason: "missing price"},
	})
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: rejectIDByRow(t, cases, 2)}}); err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}
	exemptID := rejectIDByRow(t, cases, 4)
	exempted, err := ledger.GrantExemption(exemptID, reworkBase.Add(48*time.Hour))
	if err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}
	if exempted.State != impl.RejectStateExempted || !exempted.ExemptUntil.Equal(reworkBase.Add(48*time.Hour)) {
		t.Fatalf("exempted case = %+v, want exempted until +48h", exempted)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Closed != 1 || progress.Exempt != 1 || progress.Open != 0 {
		t.Fatalf("progress = %+v, want closed 1 exempt 1 open 0", progress)
	}
	if progress.State != impl.BatchStatePendingClose {
		t.Fatalf("batch state = %q, want %q", progress.State, impl.BatchStatePendingClose)
	}
	closed, err := ledger.CloseBatch("batch-1")
	if err != nil {
		t.Fatalf("CloseBatch failed: %v", err)
	}
	if closed.State != impl.BatchStateCompleted {
		t.Fatalf("closed batch state = %q, want %q", closed.State, impl.BatchStateCompleted)
	}
}

func TestExemptionWindowLimit(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 4)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 2, Reason: "unknown sku"}})
	targetID := cases[0].ID

	if _, err := ledger.GrantExemption(targetID, reworkBase.Add(8*24*time.Hour)); !errors.Is(err, impl.ErrExemptionTooLong) {
		t.Fatalf("long exemption error = %v, want ErrExemptionTooLong", err)
	}
	stored, ok := ledger.RejectState(targetID)
	if !ok || stored.State != impl.RejectStateRejected {
		t.Fatalf("case after refused exemption = %+v, want rejected", stored)
	}
}

func TestExemptionRevokeAndAbsoluteExpiry(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 4)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 2, Reason: "unknown sku"}})
	targetID := cases[0].ID
	if _, err := ledger.GrantExemption(targetID, reworkBase.Add(time.Hour)); err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}

	revoked, err := ledger.RevokeExemption(targetID)
	if err != nil {
		t.Fatalf("RevokeExemption failed: %v", err)
	}
	if revoked.State != impl.RejectStatePendingResubmit || !revoked.ExemptUntil.IsZero() {
		t.Fatalf("revoked case = %+v, want pending_resubmit without deadline", revoked)
	}
	if _, err := ledger.GrantExemption(targetID, reworkBase.Add(time.Hour)); err != nil {
		t.Fatalf("second GrantExemption failed: %v", err)
	}
	ledger.SetNow(reworkBase.Add(2 * time.Hour))
	expired, err := ledger.Advance(reworkBase.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired exemptions = %d, want 1", expired)
	}
	stored, ok := ledger.RejectState(targetID)
	if !ok || stored.State != impl.RejectStatePendingResubmit {
		t.Fatalf("case after expiry = %+v, want pending_resubmit", stored)
	}
	if _, err := ledger.CloseBatch("batch-1"); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("close with expired exemption error = %v, want ErrBatchOpen", err)
	}
}

func TestCloseBatchRejectedWhileRowsOpen(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 3)
	mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{{RowNumber: 1, Reason: "bad sku"}})

	if _, err := ledger.CloseBatch("batch-1"); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("close with open row error = %v, want ErrBatchOpen", err)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.State != impl.BatchStateInProgress || progress.Open != 1 {
		t.Fatalf("progress = %+v, want in_progress open 1", progress)
	}
}

func TestBatchCompletesOnlyAfterAllRowsClosed(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 5)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 2, Reason: "unknown sku"},
		{RowNumber: 4, Reason: "missing price"},
	})
	corrections := []impl.CorrectionInput{
		{RejectID: rejectIDByRow(t, cases, 2)},
		{RejectID: rejectIDByRow(t, cases, 4)},
	}
	if _, err := ledger.SubmitCorrection("batch-1", corrections); err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}
	progress, err := ledger.Progress("batch-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Closed != 2 || progress.Open != 0 || progress.State != impl.BatchStatePendingClose {
		t.Fatalf("progress = %+v, want closed 2 open 0 pending_close", progress)
	}
	closed, err := ledger.CloseBatch("batch-1")
	if err != nil {
		t.Fatalf("CloseBatch failed: %v", err)
	}
	if closed.State != impl.BatchStateCompleted {
		t.Fatalf("closed batch state = %q, want %q", closed.State, impl.BatchStateCompleted)
	}
	again, err := ledger.CloseBatch("batch-1")
	if err != nil {
		t.Fatalf("repeated CloseBatch failed: %v", err)
	}
	if again.State != impl.BatchStateCompleted {
		t.Fatalf("repeated closed batch state = %q, want %q", again.State, impl.BatchStateCompleted)
	}
}

func TestSnapshotRestoreReworkLedger(t *testing.T) {
	ledger := newReworkLedger()
	ledger.SetNow(reworkBase)
	mustOpenBatch(t, ledger, "batch-1", 8)
	cases := mustRegisterRejects(t, ledger, "batch-1", []impl.RejectInput{
		{RowNumber: 1, Reason: "unknown sku"},
		{RowNumber: 3, Reason: "missing price"},
		{RowNumber: 7, Reason: "bad currency"},
	})
	closedID := rejectIDByRow(t, cases, 1)
	exemptID := rejectIDByRow(t, cases, 3)
	if _, err := ledger.SubmitCorrection("batch-1", []impl.CorrectionInput{{RejectID: closedID}}); err != nil {
		t.Fatalf("SubmitCorrection failed: %v", err)
	}
	if _, err := ledger.GrantExemption(exemptID, reworkBase.Add(48*time.Hour)); err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newReworkLedger()
	restored.SetNow(reworkBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	progress, err := restored.Progress("batch-1")
	if err != nil {
		t.Fatalf("restored Progress failed: %v", err)
	}
	if progress.Closed != 1 || progress.Exempt != 1 || progress.Open != 1 || progress.State != impl.BatchStateInProgress {
		t.Fatalf("restored progress = %+v, want closed 1 exempt 1 open 1 in_progress", progress)
	}
	closedCase, ok := restored.RejectState(closedID)
	if !ok || closedCase.State != impl.RejectStateClosed {
		t.Fatalf("restored closed case = %+v, want closed", closedCase)
	}
	exemptCase, ok := restored.RejectState(exemptID)
	if !ok || exemptCase.State != impl.RejectStateExempted || exemptCase.ExemptUntil.IsZero() {
		t.Fatalf("restored exempt case = %+v, want exempted with deadline", exemptCase)
	}
	if _, err := restored.CloseBatch("batch-1"); !errors.Is(err, impl.ErrBatchOpen) {
		t.Fatalf("restored close error = %v, want ErrBatchOpen", err)
	}
	if err := restored.Restore([]byte("not-a-rework-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	after, err := restored.Progress("batch-1")
	if err != nil || after.Open != 1 {
		t.Fatalf("progress after corrupt restore = %+v/%v, want open 1", after, err)
	}
}
