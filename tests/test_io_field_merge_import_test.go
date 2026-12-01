package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-06"
)

var mergeBaseTime = time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)

func newMerger() *impl.ImportExportFieldMerge {
	return impl.NewImportExportFieldMerge(impl.MergeConfig{
		MaxRows:           100,
		MaxBaselineFields: 10,
	})
}

func setTargetRow(t *testing.T, m *impl.ImportExportFieldMerge, rowID string, values map[string]string) {
	t.Helper()
	if _, err := m.SetTargetRow(rowID, values); err != nil {
		t.Fatalf("SetTargetRow(%q) failed: %v", rowID, err)
	}
}

func mergeRow(t *testing.T, m *impl.ImportExportFieldMerge, row impl.FieldMergeRow) impl.RowMergeResult {
	t.Helper()
	result, err := m.MergeRow(row)
	if err != nil {
		t.Fatalf("MergeRow(%q) failed: %v", row.RowID, err)
	}
	return result
}

func decisionFor(t *testing.T, result impl.RowMergeResult, field string) impl.FieldDecision {
	t.Helper()
	for _, decision := range result.Decisions {
		if decision.Field == field {
			return decision
		}
	}
	t.Fatalf("decision for field %q not present in %+v", field, result.Decisions)
	return impl.FieldDecision{}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestParseRowValidatesIdentityAndSnapshots(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)

	if _, err := m.ParseRow(impl.FieldMergeRow{RowID: "  ", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "y"}}); !errors.Is(err, impl.ErrInvalidRowID) {
		t.Fatalf("blank row id error = %v, want ErrInvalidRowID", err)
	}
	if _, err := m.ParseRow(impl.FieldMergeRow{RowID: "r-1", Incoming: map[string]string{"a": "y"}}); !errors.Is(err, impl.ErrMissingBaseline) {
		t.Fatalf("missing baseline error = %v, want ErrMissingBaseline", err)
	}
	if _, err := m.ParseRow(impl.FieldMergeRow{RowID: "r-1", Baseline: map[string]string{"a": "x"}}); !errors.Is(err, impl.ErrMissingIncoming) {
		t.Fatalf("missing incoming error = %v, want ErrMissingIncoming", err)
	}

	parsed, err := m.ParseRow(impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x"},
		Incoming: map[string]string{"a": "y", "b": "x"},
	})
	if err != nil {
		t.Fatalf("ParseRow failed: %v", err)
	}
	if parsed.RowID != "r-1" || parsed.FieldCount != 2 {
		t.Fatalf("parsed row = %+v, want row r-1 with two baseline fields", parsed)
	}
}

func TestParseRowStoresBaselineAndRejectsRepeat(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	row := impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"name": "old", "tier": "basic"},
		Incoming: map[string]string{"name": "new", "tier": "basic"},
	}
	if _, err := m.ParseRow(row); err != nil {
		t.Fatalf("ParseRow failed: %v", err)
	}
	baseline, ok := m.Baseline("r-1")
	if !ok {
		t.Fatal("Baseline(r-1) not found")
	}
	if baseline["name"] != "old" || baseline["tier"] != "basic" {
		t.Fatalf("stored baseline = %v, want the export-time values", baseline)
	}
	if _, ok := m.Baseline("r-missing"); ok {
		t.Fatal("Baseline(r-missing) reported a row")
	}
	if _, err := m.ParseRow(row); !errors.Is(err, impl.ErrRowExists) {
		t.Fatalf("duplicate ParseRow error = %v, want ErrRowExists", err)
	}
}

func TestParseRowLimits(t *testing.T) {
	m := impl.NewImportExportFieldMerge(impl.MergeConfig{
		MaxRows:           1,
		MaxBaselineFields: 2,
	})
	m.SetNow(mergeBaseTime)

	if _, err := m.ParseRow(impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x", "c": "x"},
		Incoming: map[string]string{"a": "y"},
	}); !errors.Is(err, impl.ErrBaselineTooLarge) {
		t.Fatalf("oversized baseline error = %v, want ErrBaselineTooLarge", err)
	}
	if _, err := m.ParseRow(impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "y"},
	}); err != nil {
		t.Fatalf("first ParseRow failed: %v", err)
	}
	if _, err := m.ParseRow(impl.FieldMergeRow{
		RowID:    "r-2",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "y"},
	}); !errors.Is(err, impl.ErrRowLimit) {
		t.Fatalf("row beyond limit error = %v, want ErrRowLimit", err)
	}
}

func TestMergeImportedSideOnly(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "x", "b": "x"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x"},
		Incoming: map[string]string{"a": "y", "b": "x"},
	})
	if result.State != impl.RowStateApplied {
		t.Fatalf("row state = %q, want %q", result.State, impl.RowStateApplied)
	}
	if !equalStrings(result.MergedFields, []string{"a"}) {
		t.Fatalf("merged fields = %v, want [a]", result.MergedFields)
	}
	if len(result.ConflictFields) != 0 {
		t.Fatalf("conflict fields = %v, want none", result.ConflictFields)
	}
	imported := decisionFor(t, result, "a")
	if imported.Decision != impl.DecisionImported || imported.AppliedValue != "y" {
		t.Fatalf("decision for a = %+v, want imported y", imported)
	}
	unchanged := decisionFor(t, result, "b")
	if unchanged.Decision != impl.DecisionUnchanged {
		t.Fatalf("decision for b = %+v, want unchanged", unchanged)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" || values["b"] != "x" {
		t.Fatalf("target values = %v, want a=y b=x", values)
	}
}

func TestMergeTargetSideOnly(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "y"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "x"},
	})
	if result.State != impl.RowStateApplied {
		t.Fatalf("row state = %q, want %q", result.State, impl.RowStateApplied)
	}
	if len(result.MergedFields) != 0 {
		t.Fatalf("merged fields = %v, want none", result.MergedFields)
	}
	if !equalStrings(result.TargetKeptFields, []string{"a"}) {
		t.Fatalf("target kept fields = %v, want [a]", result.TargetKeptFields)
	}
	kept := decisionFor(t, result, "a")
	if kept.Decision != impl.DecisionTargetKept || kept.AppliedValue != "y" {
		t.Fatalf("decision for a = %+v, want target kept y", kept)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" {
		t.Fatalf("target value = %v, want y preserved", values)
	}
}

func TestMergeBothSidesSameValue(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "y"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "y"},
	})
	if result.State != impl.RowStateApplied {
		t.Fatalf("row state = %q, want %q", result.State, impl.RowStateApplied)
	}
	if len(result.ConflictFields) != 0 {
		t.Fatalf("conflict fields = %v, want none", result.ConflictFields)
	}
	decision := decisionFor(t, result, "a")
	if decision.Decision != impl.DecisionBothSame || decision.AppliedValue != "y" {
		t.Fatalf("decision for a = %+v, want both sides same y", decision)
	}
}

func TestMergeConflictKeepsTargetAndAppliesOtherFields(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "y", "b": "x", "c": "x"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x", "c": "x"},
		Incoming: map[string]string{"a": "z", "b": "q", "c": "x"},
	})
	if result.State != impl.RowStatePartial {
		t.Fatalf("row state = %q, want %q", result.State, impl.RowStatePartial)
	}
	if !equalStrings(result.ConflictFields, []string{"a"}) {
		t.Fatalf("conflict fields = %v, want [a]", result.ConflictFields)
	}
	if !equalStrings(result.MergedFields, []string{"b"}) {
		t.Fatalf("merged fields = %v, want [b]", result.MergedFields)
	}
	conflict := decisionFor(t, result, "a")
	if conflict.Decision != impl.DecisionConflict || conflict.AppliedValue != "y" {
		t.Fatalf("decision for a = %+v, want conflict keeping target y", conflict)
	}
	imported := decisionFor(t, result, "b")
	if imported.Decision != impl.DecisionImported || imported.AppliedValue != "q" {
		t.Fatalf("decision for b = %+v, want imported q", imported)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" || values["b"] != "q" || values["c"] != "x" {
		t.Fatalf("target values = %v, want a=y b=q c=x", values)
	}
}

func TestMergeAllConflictLeavesRowUntouched(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "y"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "z"},
	})
	if result.State != impl.RowStateConflict {
		t.Fatalf("row state = %q, want %q", result.State, impl.RowStateConflict)
	}
	if len(result.MergedFields) != 0 {
		t.Fatalf("merged fields = %v, want none", result.MergedFields)
	}
	if !equalStrings(result.ConflictFields, []string{"a"}) {
		t.Fatalf("conflict fields = %v, want [a]", result.ConflictFields)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" {
		t.Fatalf("target values after conflict = %v, want a=y untouched", values)
	}
}

func TestMergeWritesImportedFieldsOnly(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "x", "b": "w"})

	result := mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x"},
		Incoming: map[string]string{"a": "y", "b": "x"},
	})
	if !equalStrings(result.MergedFields, []string{"a"}) {
		t.Fatalf("merged fields = %v, want [a]", result.MergedFields)
	}
	if !equalStrings(result.TargetKeptFields, []string{"b"}) {
		t.Fatalf("target kept fields = %v, want [b]", result.TargetKeptFields)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" || values["b"] != "w" {
		t.Fatalf("target values = %v, want a=y b=w", values)
	}
	stored, ok := m.Result("r-1")
	if !ok || stored.State != impl.RowStateApplied {
		t.Fatalf("stored result = %+v, want applied", stored)
	}
}

func TestMergeIsIdempotentOnSecondPass(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "x"})
	row := impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "y"},
	}
	if _, err := m.MergeRow(row); err != nil {
		t.Fatalf("first MergeRow failed: %v", err)
	}
	second := mergeRow(t, m, row)
	if second.State != impl.RowStateApplied {
		t.Fatalf("second pass state = %q, want %q", second.State, impl.RowStateApplied)
	}
	if len(second.MergedFields) != 0 || len(second.ConflictFields) != 0 {
		t.Fatalf("second pass fields = %+v, want no changes and no conflicts", second)
	}
	decision := decisionFor(t, second, "a")
	if decision.Decision != impl.DecisionBothSame || decision.AppliedValue != "y" {
		t.Fatalf("second pass decision = %+v, want both sides same y", decision)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "y" {
		t.Fatalf("target values = %v, want a=y", values)
	}
}

func TestBatchProcessesRowsIndependently(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "x"})
	setTargetRow(t, m, "r-2", map[string]string{"a": "y"})

	batch, err := m.MergeBatch([]impl.FieldMergeRow{
		{RowID: "r-1", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "y"}},
		{RowID: "r-2", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "z"}},
	})
	if err != nil {
		t.Fatalf("MergeBatch failed: %v", err)
	}
	if len(batch.Results) != 2 {
		t.Fatalf("batch results = %d, want 2", len(batch.Results))
	}
	if batch.Applied != 1 || batch.Conflict != 1 || batch.Partial != 0 || batch.Rejected != 0 {
		t.Fatalf("batch counters = %+v, want one applied and one conflict", batch)
	}
	if batch.Results[0].State != impl.RowStateApplied || batch.Results[1].State != impl.RowStateConflict {
		t.Fatalf("batch row states = %q,%q, want applied,conflict", batch.Results[0].State, batch.Results[1].State)
	}
	firstValues, ok := m.TargetValues("r-1")
	if !ok || firstValues["a"] != "y" {
		t.Fatalf("r-1 target = %v, want a=y applied", firstValues)
	}
	secondValues, ok := m.TargetValues("r-2")
	if !ok || secondValues["a"] != "y" {
		t.Fatalf("r-2 target = %v, want a=y untouched", secondValues)
	}
	summary := m.Summary()
	if summary.Rows != 2 || summary.Applied != 1 || summary.Conflict != 1 || summary.FieldsMerged != 1 || summary.FieldsConflicted != 1 {
		t.Fatalf("summary = %+v, want rows 2 with one merged and one conflicted field", summary)
	}
}

func TestBatchLimitRejectsWholeBatch(t *testing.T) {
	m := impl.NewImportExportFieldMerge(impl.MergeConfig{
		MaxRows:           2,
		MaxBaselineFields: 10,
	})
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "x"})

	rows := []impl.FieldMergeRow{
		{RowID: "r-1", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "y"}},
		{RowID: "r-2", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "y"}},
		{RowID: "r-3", Baseline: map[string]string{"a": "x"}, Incoming: map[string]string{"a": "y"}},
	}
	if _, err := m.MergeBatch(rows); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("oversized batch error = %v, want ErrBatchTooLarge", err)
	}
	if values, ok := m.TargetValues("r-1"); !ok || values["a"] != "x" {
		t.Fatalf("target r-1 after rejected batch = %v, want untouched", values)
	}
}

func TestRetryWithFreshBaselineResolvesConflict(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	setTargetRow(t, m, "r-1", map[string]string{"a": "y"})
	row := impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x"},
		Incoming: map[string]string{"a": "z"},
	}
	first := mergeRow(t, m, row)
	if first.State != impl.RowStateConflict {
		t.Fatalf("initial state = %q, want conflict", first.State)
	}

	retried, err := m.RetryRow("r-1", map[string]string{"a": "y"})
	if err != nil {
		t.Fatalf("RetryRow failed: %v", err)
	}
	if retried.State != impl.RowStateApplied || !equalStrings(retried.MergedFields, []string{"a"}) {
		t.Fatalf("retried result = %+v, want applied field a", retried)
	}
	if decision := decisionFor(t, retried, "a"); decision.Decision != impl.DecisionImported || decision.AppliedValue != "z" {
		t.Fatalf("retried decision = %+v, want imported z", decision)
	}
	values, ok := m.TargetValues("r-1")
	if !ok || values["a"] != "z" {
		t.Fatalf("target after retry = %v, want a=z", values)
	}
	if _, err := m.RetryRow("r-1", map[string]string{"a": "z"}); !errors.Is(err, impl.ErrNoConflicts) {
		t.Fatalf("retry without conflicts error = %v, want ErrNoConflicts", err)
	}
}

func TestResultAndConflictQueries(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	if _, ok := m.Result("r-missing"); ok {
		t.Fatal("Result(r-missing) reported a row")
	}
	if _, err := m.Conflicts("r-missing"); !errors.Is(err, impl.ErrRowNotFound) {
		t.Fatalf("Conflicts(unknown) error = %v, want ErrRowNotFound", err)
	}

	setTargetRow(t, m, "r-1", map[string]string{"a": "y", "b": "x"})
	mergeRow(t, m, impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x"},
		Incoming: map[string]string{"a": "z", "b": "q"},
	})
	result, ok := m.Result("r-1")
	if !ok || result.State != impl.RowStatePartial {
		t.Fatalf("Result(r-1) = %+v, want partial", result)
	}
	conflicts, err := m.Conflicts("r-1")
	if err != nil {
		t.Fatalf("Conflicts(r-1) failed: %v", err)
	}
	if len(conflicts) != 1 || conflicts[0].Field != "a" || conflicts[0].Decision != impl.DecisionConflict {
		t.Fatalf("conflicts = %+v, want only field a", conflicts)
	}
}

func TestSnapshotRestoreKeepsTargetsAndResults(t *testing.T) {
	m := newMerger()
	m.SetNow(mergeBaseTime)
	row := impl.FieldMergeRow{
		RowID:    "r-1",
		Baseline: map[string]string{"a": "x", "b": "x"},
		Incoming: map[string]string{"a": "z", "b": "q"},
	}
	if _, err := m.ParseRow(row); err != nil {
		t.Fatalf("ParseRow failed: %v", err)
	}
	setTargetRow(t, m, "r-1", map[string]string{"a": "y", "b": "x"})
	mergeRow(t, m, row)

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMerger()
	restored.SetNow(mergeBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	values, ok := restored.TargetValues("r-1")
	if !ok || values["a"] != "y" || values["b"] != "q" {
		t.Fatalf("restored target = %v, want a=y b=q", values)
	}
	result, ok := restored.Result("r-1")
	if !ok || result.State != impl.RowStatePartial {
		t.Fatalf("restored result = %+v, want partial", result)
	}
	conflicts, err := restored.Conflicts("r-1")
	if err != nil || len(conflicts) != 1 || conflicts[0].Field != "a" {
		t.Fatalf("restored conflicts = %+v, %v, want field a", conflicts, err)
	}
	if baseline, ok := restored.Baseline("r-1"); !ok || baseline["a"] != "x" {
		t.Fatalf("restored baseline = %v, want export-time a=x", baseline)
	}

	if err := restored.Restore([]byte(`{"rows":[{"row_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if values, ok := restored.TargetValues("r-1"); !ok || values["a"] != "y" {
		t.Fatalf("target after malformed restore = %v, want unchanged", values)
	}
}
