package task

import (
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-07"
)

func ioBaseTime() time.Time {
	return time.Date(2026, 3, 2, 7, 0, 0, 0, time.UTC)
}

func newImportQueue() *impl.ImportExportPendingReference {
	q := impl.NewImportExportPendingReference(impl.QueueConfig{
		PendingTimeout:         24 * time.Hour,
		MaxBatchRows:           3,
		MaxPendingPerReference: 2,
		MaxCompensation:        100,
	})
	q.SetNow(ioBaseTime())
	return q
}

func submitRow(t *testing.T, q *impl.ImportExportPendingReference, rowID, objectKey, referenceKey string) impl.RowResult {
	t.Helper()
	result, err := q.SubmitRow(impl.Row{RowID: rowID, ObjectKey: objectKey, ReferenceKey: referenceKey})
	if err != nil {
		t.Fatalf("SubmitRow(%q, %q, %q) failed: %v", rowID, objectKey, referenceKey, err)
	}
	return result
}

func rowState(t *testing.T, q *impl.ImportExportPendingReference, rowID string) impl.RowRecord {
	t.Helper()
	record, ok := q.RowState(rowID)
	if !ok {
		t.Fatalf("row %q not found", rowID)
	}
	return record
}

func TestSubmitRowValidation(t *testing.T) {
	q := newImportQueue()
	if _, err := q.SubmitRow(impl.Row{RowID: " ", ObjectKey: "obj-a"}); !errors.Is(err, impl.ErrInvalidRowID) {
		t.Fatalf("blank row id error = %v, want ErrInvalidRowID", err)
	}
	if _, err := q.SubmitRow(impl.Row{RowID: "row-a", ObjectKey: " "}); !errors.Is(err, impl.ErrInvalidObjectKey) {
		t.Fatalf("blank object key error = %v, want ErrInvalidObjectKey", err)
	}
	if _, err := q.SubmitRow(impl.Row{RowID: "row-b", ObjectKey: "obj-b", ReferenceKey: " "}); !errors.Is(err, impl.ErrInvalidReference) {
		t.Fatalf("blank reference key error = %v, want ErrInvalidReference", err)
	}
}

func TestDuplicateRowRejected(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-a", "obj-a", "")
	if _, err := q.SubmitRow(impl.Row{RowID: "row-a", ObjectKey: "obj-a", ReferenceKey: ""}); !errors.Is(err, impl.ErrRowExists) {
		t.Fatalf("duplicate row error = %v, want ErrRowExists", err)
	}
}

func TestRowWithoutReferenceCommits(t *testing.T) {
	q := newImportQueue()
	result := submitRow(t, q, "row-a", "obj-a", "")
	if result.State != impl.RowStateCommitted {
		t.Fatalf("state without reference = %q, want %q", result.State, impl.RowStateCommitted)
	}
	if result.Seq <= 0 {
		t.Fatalf("row sequence = %d, want positive", result.Seq)
	}
	if record := rowState(t, q, "row-a"); record.State != impl.RowStateCommitted || record.ObjectKey != "obj-a" {
		t.Fatalf("committed row record = %+v, want committed obj-a", record)
	}
}

func TestMissingParentGoesPending(t *testing.T) {
	q := newImportQueue()
	result := submitRow(t, q, "row-c", "obj-c", "parent-p")
	if result.State != impl.RowStatePending {
		t.Fatalf("state with missing parent = %q, want %q", result.State, impl.RowStatePending)
	}
	if record := rowState(t, q, "row-c"); record.State != impl.RowStatePending {
		t.Fatalf("pending row state = %q, want %q", record.State, impl.RowStatePending)
	}
	pending, err := q.PendingFor("parent-p")
	if err != nil {
		t.Fatalf("PendingFor failed: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("pending count = %d, want 1", len(pending))
	}
	if pending[0].RowID != "row-c" || pending[0].ReferenceKey != "parent-p" || pending[0].Seq != result.Seq {
		t.Fatalf("pending entry = %+v, want row-c parent-p seq %d", pending[0], result.Seq)
	}
}

func TestNotifyParentArrivedWakesChild(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	report, err := q.NotifyParentArrived("parent-p")
	if err != nil {
		t.Fatalf("NotifyParentArrived failed: %v", err)
	}
	if len(report.Committed) != 1 || report.Committed[0] != "row-c" {
		t.Fatalf("committed rows = %v, want [row-c]", report.Committed)
	}
	if report.Remaining != 0 {
		t.Fatalf("remaining pending = %d, want 0", report.Remaining)
	}
	if record := rowState(t, q, "row-c"); record.State != impl.RowStateCommitted {
		t.Fatalf("row state after parent arrival = %q, want committed", record.State)
	}
	pending, err := q.PendingFor("parent-p")
	if err != nil {
		t.Fatalf("PendingFor failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after wake = %v, want empty", pending)
	}
}

func TestWakePendingRequiresArrivedParent(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	if _, err := q.WakePending("parent-p"); !errors.Is(err, impl.ErrParentNotArrived) {
		t.Fatalf("wake before parent arrival error = %v, want ErrParentNotArrived", err)
	}
}

func TestWakeCascadesToGrandchild(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-g", "obj-g", "child-c")
	submitRow(t, q, "row-c", "child-c", "parent-p")

	report, err := q.NotifyParentArrived("parent-p")
	if err != nil {
		t.Fatalf("NotifyParentArrived failed: %v", err)
	}
	if report.Remaining != 0 {
		t.Fatalf("remaining pending = %d, want 0", report.Remaining)
	}
	if record := rowState(t, q, "row-c"); record.State != impl.RowStateCommitted {
		t.Fatalf("child row state = %q, want committed", record.State)
	}
	if record := rowState(t, q, "row-g"); record.State != impl.RowStateCommitted {
		t.Fatalf("grandchild row state = %q, want committed", record.State)
	}
	for _, reference := range []string{"child-c", "parent-p"} {
		pending, err := q.PendingFor(reference)
		if err != nil {
			t.Fatalf("PendingFor(%q) failed: %v", reference, err)
		}
		if len(pending) != 0 {
			t.Fatalf("pending for %q = %v, want empty", reference, pending)
		}
	}
}

func TestExpiredPendingRejectedWithReason(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	now := ioBaseTime().Add(25 * time.Hour)
	q.SetNow(now)
	rejected, err := q.CleanupExpired(now)
	if err != nil {
		t.Fatalf("CleanupExpired failed: %v", err)
	}
	if rejected != 1 {
		t.Fatalf("expired rows = %d, want 1", rejected)
	}
	record := rowState(t, q, "row-c")
	if record.State != impl.RowStateRejected {
		t.Fatalf("expired row state = %q, want %q", record.State, impl.RowStateRejected)
	}
	if record.Reason != impl.RejectReasonTimeout {
		t.Fatalf("expired row reason = %q, want %q", record.Reason, impl.RejectReasonTimeout)
	}
	pending, err := q.PendingFor("parent-p")
	if err != nil {
		t.Fatalf("PendingFor failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after cleanup = %v, want empty", pending)
	}
}

func TestLateParentDoesNotReviveExpiredRow(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	now := ioBaseTime().Add(25 * time.Hour)
	q.SetNow(now)
	if _, err := q.CleanupExpired(now); err != nil {
		t.Fatalf("CleanupExpired failed: %v", err)
	}
	report, err := q.NotifyParentArrived("parent-p")
	if err != nil {
		t.Fatalf("NotifyParentArrived failed: %v", err)
	}
	if len(report.Committed) != 0 {
		t.Fatalf("late parent committed rows = %v, want empty", report.Committed)
	}
	if record := rowState(t, q, "row-c"); record.State != impl.RowStateRejected {
		t.Fatalf("expired row state after late parent = %q, want rejected", record.State)
	}
}

func TestRevokeParentCompensatesCommittedChild(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-p", "parent-p", "")
	submitRow(t, q, "row-c", "obj-c", "parent-p")

	report, err := q.RevokeParent("parent-p")
	if err != nil {
		t.Fatalf("RevokeParent failed: %v", err)
	}
	if report.ParentKey != "parent-p" {
		t.Fatalf("revoked parent key = %q, want parent-p", report.ParentKey)
	}
	if len(report.Compensated) != 1 || report.Compensated[0] != "row-c" {
		t.Fatalf("compensated rows = %v, want [row-c]", report.Compensated)
	}
	list, err := q.CompensationList()
	if err != nil {
		t.Fatalf("CompensationList failed: %v", err)
	}
	if len(list) != 1 || list[0].RowID != "row-c" || list[0].ParentKey != "parent-p" {
		t.Fatalf("compensation list = %+v, want one row-c entry", list)
	}
}

func TestRevokeCascadesToGrandchild(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-p", "parent-p", "")
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	submitRow(t, q, "row-g", "obj-g", "obj-c")

	report, err := q.RevokeParent("parent-p")
	if err != nil {
		t.Fatalf("RevokeParent failed: %v", err)
	}
	got := append([]string(nil), report.Compensated...)
	sort.Strings(got)
	if strings.Join(got, ",") != "row-c,row-g" {
		t.Fatalf("compensated rows = %q, want row-c,row-g", strings.Join(got, ","))
	}
	list, err := q.CompensationList()
	if err != nil {
		t.Fatalf("CompensationList failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("compensation list length = %d, want 2", len(list))
	}
}

func TestPendingPerReferenceLimit(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-1", "obj-1", "parent-p")
	submitRow(t, q, "row-2", "obj-2", "parent-p")
	if _, err := q.SubmitRow(impl.Row{RowID: "row-3", ObjectKey: "obj-3", ReferenceKey: "parent-p"}); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third pending row error = %v, want ErrPendingLimit", err)
	}
	pending, err := q.PendingFor("parent-p")
	if err != nil {
		t.Fatalf("PendingFor failed: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending count after rejection = %d, want 2", len(pending))
	}
}

func TestBatchRowLimit(t *testing.T) {
	q := newImportQueue()
	rows := make([]impl.Row, 0, 4)
	for i := 0; i < 4; i++ {
		rows = append(rows, impl.Row{RowID: "row-" + string(rune('a'+i)), ObjectKey: "obj-" + string(rune('a'+i))})
	}
	if _, err := q.SubmitBatch(rows); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("oversized batch error = %v, want ErrBatchLimit", err)
	}
	if _, ok := q.RowState("row-a"); ok {
		t.Fatal("row from rejected batch was committed")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-p", "parent-p", "")
	submitRow(t, q, "row-c", "obj-c", "parent-p")
	submitRow(t, q, "row-g", "obj-g", "missing-parent")
	if _, err := q.RevokeParent("parent-p"); err != nil {
		t.Fatalf("RevokeParent failed: %v", err)
	}
	payload, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newImportQueue()
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending, err := restored.PendingFor("missing-parent")
	if err != nil {
		t.Fatalf("restored PendingFor failed: %v", err)
	}
	if len(pending) != 1 || pending[0].RowID != "row-g" {
		t.Fatalf("restored pending = %+v, want row-g", pending)
	}
	if record := rowState(t, restored, "row-c"); record.State != impl.RowStateCommitted {
		t.Fatalf("restored row-c state = %q, want committed", record.State)
	}
	list, err := restored.CompensationList()
	if err != nil {
		t.Fatalf("restored CompensationList failed: %v", err)
	}
	if len(list) != 1 || list[0].RowID != "row-c" {
		t.Fatalf("restored compensation list = %+v, want row-c", list)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	pending, err = restored.PendingFor("missing-parent")
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending queue lost after malformed snapshot: %v %v", pending, err)
	}
}

func TestRowStateUnknownRow(t *testing.T) {
	q := newImportQueue()
	submitRow(t, q, "row-a", "obj-a", "")
	if _, ok := q.RowState("row-missing"); ok {
		t.Fatal("RowState reported an unknown row as present")
	}
	if record := rowState(t, q, "row-a"); record.State != impl.RowStateCommitted {
		t.Fatalf("known row state = %q, want committed", record.State)
	}
}
