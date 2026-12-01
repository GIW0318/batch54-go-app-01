package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-04"
)

var importClock = time.Date(2026, 8, 20, 3, 0, 0, 0, time.UTC)

func newInverseLog(cfg impl.ImportConfig) *impl.ImportExportInverseLog {
	log := impl.NewImportExportInverseLog(cfg)
	log.SetNow(importClock)
	return log
}

func insertImportRow(key, value string) impl.ImportedRow {
	return impl.ImportedRow{RowKey: key, Kind: impl.RowKindInsert, Value: value}
}

func updateImportRow(key, value, previous string) impl.ImportedRow {
	return impl.ImportedRow{
		RowKey:        key,
		Kind:          impl.RowKindUpdate,
		Value:         value,
		PreviousValue: previous,
	}
}

func findInverseOp(t *testing.T, ops []impl.InverseOp, rowKey string) impl.InverseOp {
	t.Helper()
	for _, op := range ops {
		if op.RowKey == rowKey {
			return op
		}
	}
	t.Fatalf("inverse op for row %q not found in %+v", rowKey, ops)
	return impl.InverseOp{}
}

func TestRecordImportBuildsInverseOps(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{})
	cfg := log.Config()
	if cfg.MaxRows != 1000000 || cfg.Retention != 180*24*time.Hour {
		t.Fatalf("default config = %+v, want one million rows and 180 days", cfg)
	}
	if err := log.LoadRow("r3", "old"); err != nil {
		t.Fatalf("LoadRow failed: %v", err)
	}

	batch, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("r1", "v1"),
		insertImportRow("r2", "v2"),
		updateImportRow("r3", "new", "old"),
	})
	if err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if batch.State != impl.BatchStateImported || batch.Rows != 3 || batch.Executed != 0 || batch.Conflicts != 0 {
		t.Fatalf("batch after import = %+v, want imported with three rows", batch)
	}
	ops := log.Ops("b-1")
	if len(ops) != 3 {
		t.Fatalf("inverse op count = %d, want 3", len(ops))
	}
	first := findInverseOp(t, ops, "r1")
	if first.Kind != impl.OpKindUndoInsert || first.ImportVersion != 1 || first.State != impl.OpStatePending {
		t.Fatalf("insert inverse op = %+v", first)
	}
	updated := findInverseOp(t, ops, "r3")
	if updated.Kind != impl.OpKindRestoreOld || updated.OldValue != "old" || updated.ImportVersion != 2 {
		t.Fatalf("update inverse op = %+v, want restore old at version 2", updated)
	}
	if row, ok := log.CurrentRow("r1"); !ok || row.Version != 1 || row.Value != "v1" {
		t.Fatalf("inserted row = %+v", row)
	}
	if row, ok := log.CurrentRow("r3"); !ok || row.Version != 2 || row.Value != "new" {
		t.Fatalf("updated row = %+v, want version 2 with new value", row)
	}
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("r9", "v9")}); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("duplicate batch error = %v, want ErrBatchExists", err)
	}
}

func TestRecordImportValidation(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 2})
	if _, err := log.RecordImport(" ", []impl.ImportedRow{insertImportRow("a", "v")}); !errors.Is(err, impl.ErrInvalidBatchID) {
		t.Fatalf("blank batch error = %v, want ErrInvalidBatchID", err)
	}
	if _, err := log.RecordImport("b-1", nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("empty batch error = %v, want ErrEmptyBatch", err)
	}
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow(" ", "v")}); !errors.Is(err, impl.ErrInvalidRowKey) {
		t.Fatalf("blank row key error = %v, want ErrInvalidRowKey", err)
	}
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{{RowKey: "a", Kind: "merge", Value: "v"}}); !errors.Is(err, impl.ErrInvalidOpKind) {
		t.Fatalf("invalid row kind error = %v, want ErrInvalidOpKind", err)
	}
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("a", "v"), insertImportRow("a", "w")}); !errors.Is(err, impl.ErrRowExists) {
		t.Fatalf("duplicate row key error = %v, want ErrRowExists", err)
	}
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("a", "v"), insertImportRow("b", "v"), insertImportRow("c", "v")}); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("row limit error = %v, want ErrBatchTooLarge", err)
	}

	seeded := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if err := seeded.LoadRow("x", "existing"); err != nil {
		t.Fatalf("LoadRow failed: %v", err)
	}
	if _, err := seeded.RecordImport("b-2", []impl.ImportedRow{insertImportRow("x", "again")}); !errors.Is(err, impl.ErrRowExists) {
		t.Fatalf("insert over existing row error = %v, want ErrRowExists", err)
	}
	if _, err := seeded.RecordImport("b-2", []impl.ImportedRow{updateImportRow("y", "new", "old")}); !errors.Is(err, impl.ErrRowNotFound) {
		t.Fatalf("update of missing row error = %v, want ErrRowNotFound", err)
	}
}

func TestRollbackExecutesAllCleanOps(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
		insertImportRow("c", "v3"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	plan, err := log.RollbackPrecheck("b-1")
	if err != nil {
		t.Fatalf("RollbackPrecheck failed: %v", err)
	}
	if plan.Rows != 3 || plan.Executable != 3 || plan.Conflicts != 0 {
		t.Fatalf("precheck plan = %+v, want three executable", plan)
	}
	result, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	if result.Executed != 3 || result.Conflicts != 0 {
		t.Fatalf("rollback result = %+v, want three executed", result)
	}
	batch, ok := log.BatchState("b-1")
	if !ok || batch.State != impl.BatchStateRolled || batch.Executed != 3 {
		t.Fatalf("batch after rollback = %+v, want rolled back", batch)
	}
	for _, key := range []string{"a", "b", "c"} {
		if _, ok := log.CurrentRow(key); ok {
			t.Fatalf("row %q still exists after rollback", key)
		}
	}
}

func TestRollbackPreservesLaterEditsAsConflicts(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	result, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	if result.Executed != 1 || result.Conflicts != 1 {
		t.Fatalf("rollback result = %+v, want one executed one conflict", result)
	}
	if _, ok := log.CurrentRow("a"); ok {
		t.Fatal("clean row a still exists after rollback")
	}
	row, ok := log.CurrentRow("b")
	if !ok || row.Value != "edited" || row.Version != 2 {
		t.Fatalf("conflicted row = %+v, want edited version 2 kept", row)
	}
	conflicts := log.Conflicts("b-1")
	if len(conflicts) != 1 || conflicts[0].RowKey != "b" {
		t.Fatalf("conflicts = %+v, want row b", conflicts)
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStatePartial {
		t.Fatalf("batch state = %q, want partial", batch.State)
	}
}

func TestRollbackStopsAtFirstConflict(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
		insertImportRow("c", "v3"),
		insertImportRow("d", "v4"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	result, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	if result.Executed != 1 || result.Conflicts != 1 {
		t.Fatalf("rollback result = %+v, want one executed one conflict", result)
	}
	if _, ok := log.CurrentRow("a"); ok {
		t.Fatal("row a still exists after rollback")
	}
	if _, ok := log.CurrentRow("b"); !ok {
		t.Fatal("conflicted row b was removed")
	}
	if _, ok := log.CurrentRow("c"); !ok {
		t.Fatal("pending row c was removed before its inverse op ran")
	}
	if _, ok := log.CurrentRow("d"); !ok {
		t.Fatal("pending row d was removed before its inverse op ran")
	}
	ops := log.Ops("b-1")
	states := map[string]string{}
	for _, op := range ops {
		states[op.RowKey] = op.State
	}
	if states["a"] != impl.OpStateExecuted || states["b"] != impl.OpStateConflict {
		t.Fatalf("executed op states = %+v", states)
	}
	if states["c"] != impl.OpStatePending || states["d"] != impl.OpStatePending {
		t.Fatalf("pending op states = %+v, want c and d pending", states)
	}
}

func TestRollbackTwiceSkipsExecutedOps(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
		insertImportRow("c", "v3"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if result, err := log.ExecuteRollback("b-1"); err != nil || result.Executed != 3 {
		t.Fatalf("first rollback = (%+v,%v)", result, err)
	}
	second, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("second ExecuteRollback failed: %v", err)
	}
	if second.Executed != 0 {
		t.Fatalf("second rollback executed = %d, want 0", second.Executed)
	}
	if second.Skipped != 3 {
		t.Fatalf("second rollback skipped = %d, want 3", second.Skipped)
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStateRolled || batch.Executed != 3 {
		t.Fatalf("batch after second rollback = %+v", batch)
	}
}

func TestPrecheckDoesNotChangeState(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("a", "v1"), insertImportRow("b", "v2")}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	plan, err := log.RollbackPrecheck("b-1")
	if err != nil {
		t.Fatalf("RollbackPrecheck failed: %v", err)
	}
	if plan.Executable != 1 || plan.Conflicts != 1 {
		t.Fatalf("precheck plan = %+v, want one executable one conflict", plan)
	}
	for _, op := range log.Ops("b-1") {
		if op.State != impl.OpStatePending {
			t.Fatalf("op %q state after precheck = %q, want pending", op.RowKey, op.State)
		}
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStateImported {
		t.Fatalf("batch state after precheck = %q, want imported", batch.State)
	}
	for _, key := range []string{"a", "b"} {
		if _, ok := log.CurrentRow(key); !ok {
			t.Fatalf("row %q missing after precheck", key)
		}
	}
}

func TestReferenceAfterPrecheckTurnsConflict(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("b", "v2"),
		insertImportRow("a", "v1"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	plan, err := log.RollbackPrecheck("b-1")
	if err != nil {
		t.Fatalf("RollbackPrecheck failed: %v", err)
	}
	if plan.Executable != 2 || plan.Conflicts != 0 {
		t.Fatalf("clean precheck = %+v, want two executable", plan)
	}
	if err := log.AddReference("a", "ref-1"); err != nil {
		t.Fatalf("AddReference failed: %v", err)
	}
	if err := log.AddReference("a", "ref-2"); err != nil {
		t.Fatalf("second AddReference failed: %v", err)
	}
	if err := log.AddReference("a", "ref-1"); !errors.Is(err, impl.ErrReferenceExists) {
		t.Fatalf("duplicate reference error = %v, want ErrReferenceExists", err)
	}
	result, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	if result.Executed != 1 || result.Conflicts != 1 {
		t.Fatalf("rollback result = %+v, want one executed one conflict", result)
	}
	if _, ok := log.CurrentRow("b"); ok {
		t.Fatal("row b still exists after rollback")
	}
	row, ok := log.CurrentRow("a")
	if !ok {
		t.Fatal("referenced row a was removed")
	}
	if len(row.Refs) != 2 {
		t.Fatalf("referenced row refs = %v, want two", row.Refs)
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStatePartial {
		t.Fatalf("batch state = %q, want partial", batch.State)
	}
}

func TestRollbackUnknownBatchRejected(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{})
	if _, err := log.RollbackPrecheck("b-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("precheck unknown batch error = %v, want ErrBatchNotFound", err)
	}
	if _, err := log.ExecuteRollback("b-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("execute unknown batch error = %v, want ErrBatchNotFound", err)
	}
	if _, err := log.RetryRollback("b-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("retry unknown batch error = %v, want ErrBatchNotFound", err)
	}
	if conflicts := log.Conflicts("b-missing"); len(conflicts) != 0 {
		t.Fatalf("conflicts for unknown batch = %+v, want none", conflicts)
	}
	if _, ok := log.BatchState("b-missing"); ok {
		t.Fatal("unknown batch reported as present")
	}
}

func TestRetryProcessesPendingOps(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
		insertImportRow("c", "v3"),
		insertImportRow("d", "v4"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	first, err := log.ExecuteRollback("b-1")
	if err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	if first.Executed != 1 || first.Conflicts != 1 {
		t.Fatalf("first rollback = %+v, want one executed one conflict", first)
	}
	retry, err := log.RetryRollback("b-1")
	if err != nil {
		t.Fatalf("RetryRollback failed: %v", err)
	}
	if retry.Executed != 2 || retry.Conflicts != 1 {
		t.Fatalf("retry result = %+v, want two executed one conflict", retry)
	}
	if _, ok := log.CurrentRow("c"); ok {
		t.Fatal("row c still exists after retry")
	}
	if _, ok := log.CurrentRow("d"); ok {
		t.Fatal("row d still exists after retry")
	}
	if _, ok := log.CurrentRow("b"); !ok {
		t.Fatal("conflicted row b was removed by retry")
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStatePartial || batch.Executed != 3 || batch.Conflicts != 1 {
		t.Fatalf("batch after retry = %+v, want partial with three executed", batch)
	}
	last, err := log.RetryRollback("b-1")
	if err != nil {
		t.Fatalf("final RetryRollback failed: %v", err)
	}
	if last.Executed != 0 || last.Skipped != 4 {
		t.Fatalf("final retry = %+v, want nothing executed and four skipped", last)
	}
}

func TestRetryAfterCompleteRollback(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("a", "v1"), insertImportRow("b", "v2")}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if result, err := log.ExecuteRollback("b-1"); err != nil || result.Executed != 2 {
		t.Fatalf("first rollback = (%+v,%v)", result, err)
	}
	retry, err := log.RetryRollback("b-1")
	if err != nil {
		t.Fatalf("RetryRollback failed: %v", err)
	}
	if retry.Executed != 0 || retry.Skipped != 2 {
		t.Fatalf("retry after completion = %+v, want zero executed two skipped", retry)
	}
	if batch, _ := log.BatchState("b-1"); batch.State != impl.BatchStateRolled {
		t.Fatalf("batch state after retry = %q, want rolled back", batch.State)
	}
}

func TestOpsKeepImportFacts(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	if _, err := log.ExecuteRollback("b-1"); err != nil {
		t.Fatalf("ExecuteRollback failed: %v", err)
	}
	ops := log.Ops("b-1")
	if len(ops) != 2 {
		t.Fatalf("inverse op count after rollback = %d, want 2", len(ops))
	}
	first := findInverseOp(t, ops, "a")
	if first.Kind != impl.OpKindUndoInsert || first.ImportVersion != 1 || first.OldValue != "" {
		t.Fatalf("executed insert op facts = %+v, want import-time facts kept", first)
	}
	if first.State != impl.OpStateExecuted {
		t.Fatalf("executed insert op state = %q, want executed", first.State)
	}
	if _, err := log.RetryRollback("b-1"); err != nil {
		t.Fatalf("RetryRollback failed: %v", err)
	}
	if again := findInverseOp(t, log.Ops("b-1"), "a"); again.ImportVersion != 1 || again.OldValue != "" {
		t.Fatalf("insert op facts changed after retry = %+v", again)
	}
}

func TestUpdateRowAndReferenceValidation(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.UpdateRow("missing", "value"); !errors.Is(err, impl.ErrRowNotFound) {
		t.Fatalf("update missing row error = %v, want ErrRowNotFound", err)
	}
	if err := log.AddReference("missing", "ref-1"); !errors.Is(err, impl.ErrRowNotFound) {
		t.Fatalf("reference missing row error = %v, want ErrRowNotFound", err)
	}
	if err := log.LoadRow("row-1", "value"); err != nil {
		t.Fatalf("LoadRow failed: %v", err)
	}
	if err := log.LoadRow("row-1", "again"); !errors.Is(err, impl.ErrRowExists) {
		t.Fatalf("duplicate LoadRow error = %v, want ErrRowExists", err)
	}
	if err := log.AddReference("row-1", " "); !errors.Is(err, impl.ErrInvalidReferenceID) {
		t.Fatalf("blank reference error = %v, want ErrInvalidReferenceID", err)
	}
	if err := log.AddReference("row-1", "ref-1"); err != nil {
		t.Fatalf("AddReference failed: %v", err)
	}
	if err := log.AddReference("row-1", "ref-1"); !errors.Is(err, impl.ErrReferenceExists) {
		t.Fatalf("duplicate reference error = %v, want ErrReferenceExists", err)
	}
	updated, err := log.UpdateRow("row-1", "next")
	if err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	if updated.Version != 2 || updated.Value != "next" {
		t.Fatalf("updated row = %+v, want version 2 with next value", updated)
	}
}

func TestSnapshotRestoreKeepsPartialBatch(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{
		insertImportRow("a", "v1"),
		insertImportRow("b", "v2"),
		insertImportRow("c", "v3"),
	}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if _, err := log.UpdateRow("b", "edited"); err != nil {
		t.Fatalf("UpdateRow failed: %v", err)
	}
	if result, err := log.ExecuteRollback("b-1"); err != nil || result.Executed != 1 || result.Conflicts != 1 {
		t.Fatalf("first rollback = (%+v,%v)", result, err)
	}
	data, err := log.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	batch, ok := restored.BatchState("b-1")
	if !ok || batch.State != impl.BatchStatePartial || batch.Executed != 1 || batch.Conflicts != 1 {
		t.Fatalf("restored batch = %+v, want partial with one executed", batch)
	}
	if row, ok := restored.CurrentRow("b"); !ok || row.Value != "edited" {
		t.Fatalf("restored conflicted row = %+v, want edited", row)
	}
	if _, ok := restored.CurrentRow("a"); ok {
		t.Fatal("restored log brought back rolled back row a")
	}
	if _, ok := restored.CurrentRow("c"); !ok {
		t.Fatal("restored log lost pending row c")
	}
	retry, err := restored.RetryRollback("b-1")
	if err != nil {
		t.Fatalf("restored RetryRollback failed: %v", err)
	}
	if retry.Executed != 1 || retry.Conflicts != 1 {
		t.Fatalf("restored retry = %+v, want one executed one conflict", retry)
	}
	if _, ok := restored.CurrentRow("c"); ok {
		t.Fatal("row c still exists after restored retry")
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	log := newInverseLog(impl.ImportConfig{MaxRows: 10})
	if _, err := log.RecordImport("b-1", []impl.ImportedRow{insertImportRow("a", "v1")}); err != nil {
		t.Fatalf("RecordImport failed: %v", err)
	}
	if err := log.Restore([]byte(`{"batches":[{"batch_id":"b-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if batch, ok := log.BatchState("b-1"); !ok || batch.State != impl.BatchStateImported {
		t.Fatalf("batch after malformed restore = %+v, want imported", batch)
	}
	if row, ok := log.CurrentRow("a"); !ok || row.Value != "v1" {
		t.Fatalf("row after malformed restore = %+v", row)
	}
}
