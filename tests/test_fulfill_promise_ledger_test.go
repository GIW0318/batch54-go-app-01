package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-07"
)

var promiseBase = time.Date(2026, 7, 6, 8, 0, 0, 0, time.UTC)

func newPromiseLedger() *impl.FulfillPromiseLedger {
	return impl.NewFulfillPromiseLedger(impl.PromiseConfig{
		MaxBatchLines: 4,
		MaxPromises:   20,
		LeadTime:      24 * time.Hour,
	})
}

func createPromise(t *testing.T, l *impl.FulfillPromiseLedger, promiseID, orderID, lineID, warehouseID, batchID string) impl.Promise {
	t.Helper()
	promise, err := l.CreatePromise(impl.PromiseSpec{
		PromiseID:   promiseID,
		OrderID:     orderID,
		LineID:      lineID,
		WarehouseID: warehouseID,
		BatchID:     batchID,
		PromisedAt:  promiseBase.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreatePromise(%q) failed: %v", promiseID, err)
	}
	if promise.PromiseID != promiseID {
		t.Fatalf("CreatePromise(%q).PromiseID = %q", promiseID, promise.PromiseID)
	}
	return promise
}

func activateBatch(t *testing.T, l *impl.FulfillPromiseLedger, batchID string) impl.Batch {
	t.Helper()
	batch, err := l.ActivateBatch(batchID)
	if err != nil {
		t.Fatalf("ActivateBatch(%q) failed: %v", batchID, err)
	}
	if batch.BatchID != batchID {
		t.Fatalf("ActivateBatch(%q).BatchID = %q", batchID, batch.BatchID)
	}
	return batch
}

func promiseOf(t *testing.T, l *impl.FulfillPromiseLedger, promiseID string) impl.Promise {
	t.Helper()
	promise, ok := l.PromiseState(promiseID)
	if !ok {
		t.Fatalf("PromiseState(%q) not found", promiseID)
	}
	return promise
}

func batchOf(t *testing.T, l *impl.FulfillPromiseLedger, batchID string) impl.Batch {
	t.Helper()
	batch, ok := l.BatchState(batchID)
	if !ok {
		t.Fatalf("BatchState(%q) not found", batchID)
	}
	return batch
}

func historyOf(t *testing.T, l *impl.FulfillPromiseLedger, orderID, lineID string) []impl.Promise {
	t.Helper()
	history := l.GetHistory(orderID, lineID)
	if len(history) == 0 {
		t.Fatalf("GetHistory(%q,%q) empty", orderID, lineID)
	}
	return history
}

func TestCreatePromiseStartsDraft(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)

	promise := createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	if promise.State != impl.PromiseStateDraft {
		t.Fatalf("new promise state = %q, want %q", promise.State, impl.PromiseStateDraft)
	}
	if promise.Version != 1 {
		t.Fatalf("new promise version = %d, want 1", promise.Version)
	}
	if !promise.PromisedAt.Equal(promiseBase.Add(24 * time.Hour)) {
		t.Fatalf("promised at = %v", promise.PromisedAt)
	}

	batch := batchOf(t, l, "batch-1")
	if batch.State != impl.BatchStateDraft {
		t.Fatalf("new batch state = %q, want %q", batch.State, impl.BatchStateDraft)
	}
	if batch.WarehouseID != "wh-1" {
		t.Fatalf("new batch warehouse = %q, want wh-1", batch.WarehouseID)
	}
	if len(batch.PromiseIDs) != 1 || batch.PromiseIDs[0] != "p-1" {
		t.Fatalf("new batch promises = %v, want [p-1]", batch.PromiseIDs)
	}
}

func TestCreatePromiseValidation(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)

	cases := []struct {
		name string
		spec impl.PromiseSpec
		want error
	}{
		{
			name: "blank promise id",
			spec: impl.PromiseSpec{OrderID: "order-1", LineID: "line-1", WarehouseID: "wh-1", BatchID: "batch-1", PromisedAt: promiseBase},
			want: impl.ErrInvalidPromise,
		},
		{
			name: "blank order",
			spec: impl.PromiseSpec{PromiseID: "p-1", LineID: "line-1", WarehouseID: "wh-1", BatchID: "batch-1", PromisedAt: promiseBase},
			want: impl.ErrInvalidPromise,
		},
		{
			name: "blank line",
			spec: impl.PromiseSpec{PromiseID: "p-1", OrderID: "order-1", WarehouseID: "wh-1", BatchID: "batch-1", PromisedAt: promiseBase},
			want: impl.ErrInvalidPromise,
		},
		{
			name: "blank warehouse",
			spec: impl.PromiseSpec{PromiseID: "p-1", OrderID: "order-1", LineID: "line-1", BatchID: "batch-1", PromisedAt: promiseBase},
			want: impl.ErrInvalidPromise,
		},
		{
			name: "blank batch",
			spec: impl.PromiseSpec{PromiseID: "p-1", OrderID: "order-1", LineID: "line-1", WarehouseID: "wh-1", PromisedAt: promiseBase},
			want: impl.ErrInvalidPromise,
		},
		{
			name: "zero date",
			spec: impl.PromiseSpec{PromiseID: "p-1", OrderID: "order-1", LineID: "line-1", WarehouseID: "wh-1", BatchID: "batch-1"},
			want: impl.ErrInvalidPromiseDate,
		},
	}
	for _, tc := range cases {
		if _, err := l.CreatePromise(tc.spec); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}

	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	if _, err := l.CreatePromise(impl.PromiseSpec{
		PromiseID:   "p-1",
		OrderID:     "order-2",
		LineID:      "line-2",
		WarehouseID: "wh-1",
		BatchID:     "batch-2",
		PromisedAt:  promiseBase,
	}); !errors.Is(err, impl.ErrPromiseExists) {
		t.Fatalf("duplicate promise id error = %v, want ErrPromiseExists", err)
	}
	if _, err := l.CreatePromise(impl.PromiseSpec{
		PromiseID:   "p-2",
		OrderID:     "order-1",
		LineID:      "line-1",
		WarehouseID: "wh-1",
		BatchID:     "batch-2",
		PromisedAt:  promiseBase,
	}); !errors.Is(err, impl.ErrPromiseExists) {
		t.Fatalf("duplicate order line error = %v, want ErrPromiseExists", err)
	}
	if _, err := l.CreatePromise(impl.PromiseSpec{
		PromiseID:   "p-3",
		OrderID:     "order-3",
		LineID:      "line-3",
		WarehouseID: "wh-2",
		BatchID:     "batch-1",
		PromisedAt:  promiseBase,
	}); !errors.Is(err, impl.ErrWarehouseMismatch) {
		t.Fatalf("warehouse mismatch error = %v, want ErrWarehouseMismatch", err)
	}
}

func TestCreatePromiseLimit(t *testing.T) {
	l := impl.NewFulfillPromiseLedger(impl.PromiseConfig{
		MaxBatchLines: 4,
		MaxPromises:   2,
		LeadTime:      24 * time.Hour,
	})
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	createPromise(t, l, "p-2", "order-1", "line-2", "wh-1", "batch-1")

	if _, err := l.CreatePromise(impl.PromiseSpec{
		PromiseID:   "p-3",
		OrderID:     "order-1",
		LineID:      "line-3",
		WarehouseID: "wh-1",
		BatchID:     "batch-1",
		PromisedAt:  promiseBase,
	}); !errors.Is(err, impl.ErrPromiseLimit) {
		t.Fatalf("promise limit error = %v, want ErrPromiseLimit", err)
	}
}

func TestActivateBatchMakesPromisesActive(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	createPromise(t, l, "p-2", "order-1", "line-2", "wh-1", "batch-1")

	batch := activateBatch(t, l, "batch-1")
	if batch.State != impl.BatchStateActive {
		t.Fatalf("activated batch state = %q, want %q", batch.State, impl.BatchStateActive)
	}
	if !batch.ActivatedAt.Equal(promiseBase) {
		t.Fatalf("activated at = %v, want %v", batch.ActivatedAt, promiseBase)
	}
	for _, promiseID := range []string{"p-1", "p-2"} {
		promise := promiseOf(t, l, promiseID)
		if promise.State != impl.PromiseStateActive {
			t.Fatalf("%s state = %q, want %q", promiseID, promise.State, impl.PromiseStateActive)
		}
	}
	if _, err := l.ActivateBatch("batch-1"); !errors.Is(err, impl.ErrBatchActive) {
		t.Fatalf("second activation error = %v, want ErrBatchActive", err)
	}
	if _, err := l.ActivateBatch("batch-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown batch activation error = %v, want ErrBatchNotFound", err)
	}
}

func TestActivateBatchLimitAndSplit(t *testing.T) {
	l := impl.NewFulfillPromiseLedger(impl.PromiseConfig{
		MaxBatchLines: 2,
		MaxPromises:   20,
		LeadTime:      24 * time.Hour,
	})
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	createPromise(t, l, "p-2", "order-1", "line-2", "wh-1", "batch-1")
	createPromise(t, l, "p-3", "order-1", "line-3", "wh-1", "batch-1")

	if _, err := l.ActivateBatch("batch-1"); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("over capacity activation error = %v, want ErrBatchLimit", err)
	}
	for _, promiseID := range []string{"p-1", "p-2", "p-3"} {
		if state := promiseOf(t, l, promiseID).State; state != impl.PromiseStateDraft {
			t.Fatalf("%s state = %q, want draft", promiseID, state)
		}
	}

	recalc, err := l.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}
	if recalc.Created != 3 || recalc.Skipped != 0 {
		t.Fatalf("recalculation created=%d skipped=%d, want 3 and 0", recalc.Created, recalc.Skipped)
	}
	if len(recalc.NewBatchIDs) != 2 {
		t.Fatalf("new batch count = %d, want 2", len(recalc.NewBatchIDs))
	}
	for _, batchID := range recalc.NewBatchIDs {
		activateBatch(t, l, batchID)
	}
	for _, lineID := range []string{"line-1", "line-2", "line-3"} {
		history := historyOf(t, l, "order-1", lineID)
		if len(history) != 2 || history[1].Version != 2 {
			t.Fatalf("%s history = %+v, want two versions", lineID, history)
		}
		if history[1].State != impl.PromiseStateActive {
			t.Fatalf("%s latest version state = %q, want active", lineID, history[1].State)
		}
	}
}

func TestActivateBatchConflictsOnSharedLine(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")

	recalc, err := l.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}
	if len(recalc.NewBatchIDs) != 1 {
		t.Fatalf("new batch count = %d, want 1", len(recalc.NewBatchIDs))
	}
	newBatchID := recalc.NewBatchIDs[0]
	if _, err := l.ActivateBatch(newBatchID); !errors.Is(err, impl.ErrBatchConflict) {
		t.Fatalf("conflicting activation error = %v, want ErrBatchConflict", err)
	}
	if state := batchOf(t, l, newBatchID).State; state != impl.BatchStateDraft {
		t.Fatalf("new batch state after conflict = %q, want draft", state)
	}
	if state := promiseOf(t, l, "p-1").State; state != impl.PromiseStateActive {
		t.Fatalf("original promise state = %q, want active", state)
	}
}

func TestSupersedeBatchThenActivateNext(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")
	recalc, err := l.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}
	newBatchID := recalc.NewBatchIDs[0]

	retired, err := l.SupersedeBatch("batch-1")
	if err != nil {
		t.Fatalf("SupersedeBatch failed: %v", err)
	}
	if retired != 1 {
		t.Fatalf("superseded promise count = %d, want 1", retired)
	}
	if state := promiseOf(t, l, "p-1").State; state != impl.PromiseStateSuperseded {
		t.Fatalf("old promise state = %q, want superseded", state)
	}
	activateBatch(t, l, newBatchID)
	history := historyOf(t, l, "order-1", "line-1")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	if history[0].Version != 1 || history[0].State != impl.PromiseStateSuperseded {
		t.Fatalf("history[0] = %+v, want version 1 superseded", history[0])
	}
	if history[1].Version != 2 || history[1].State != impl.PromiseStateActive {
		t.Fatalf("history[1] = %+v, want version 2 active", history[1])
	}
}

func TestRecalculateSkipsHandedOverLine(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")
	handover, err := l.RecordHandover("order-1", "line-1", promiseBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("RecordHandover failed: %v", err)
	}
	if !handover.At.Equal(promiseBase.Add(time.Hour)) {
		t.Fatalf("handover at = %v", handover.At)
	}

	recalc, err := l.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}
	if recalc.Skipped != 1 || recalc.Created != 0 {
		t.Fatalf("recalculation skipped=%d created=%d, want 1 and 0", recalc.Skipped, recalc.Created)
	}
	if len(recalc.NewBatchIDs) != 0 {
		t.Fatalf("new batch ids = %v, want none", recalc.NewBatchIDs)
	}
	if len(recalc.FrozenLines) != 1 || recalc.FrozenLines[0] != "line-1" {
		t.Fatalf("frozen lines = %v, want [line-1]", recalc.FrozenLines)
	}
	promise := promiseOf(t, l, "p-1")
	if promise.State != impl.PromiseStateActive {
		t.Fatalf("handed over promise state = %q, want active", promise.State)
	}
	if !promise.PromisedAt.Equal(promiseBase.Add(24 * time.Hour)) {
		t.Fatalf("handed over promise date = %v, want unchanged", promise.PromisedAt)
	}
	if history := historyOf(t, l, "order-1", "line-1"); len(history) != 1 {
		t.Fatalf("handed over line history = %+v, want one version", history)
	}
}

func TestRecalculateCreatesNewVersion(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")

	l.SetNow(promiseBase.Add(12 * time.Hour))
	recalc, err := l.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}
	if recalc.Created != 1 || recalc.Skipped != 0 {
		t.Fatalf("recalculation created=%d skipped=%d, want 1 and 0", recalc.Created, recalc.Skipped)
	}
	if len(recalc.NewBatchIDs) != 1 {
		t.Fatalf("new batch count = %d, want 1", len(recalc.NewBatchIDs))
	}
	if state := batchOf(t, l, recalc.NewBatchIDs[0]).State; state != impl.BatchStateDraft {
		t.Fatalf("new batch state = %q, want draft", state)
	}
	history := historyOf(t, l, "order-1", "line-1")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	if history[0].State != impl.PromiseStateActive {
		t.Fatalf("version 1 state = %q, want active", history[0].State)
	}
	if history[1].Version != 2 || history[1].State != impl.PromiseStateDraft {
		t.Fatalf("version 2 = %+v, want draft", history[1])
	}
	if !history[1].PromisedAt.After(history[0].PromisedAt) {
		t.Fatalf("new promise date %v is not after old date %v", history[1].PromisedAt, history[0].PromisedAt)
	}
}

func TestHandoverWatermarkAndUnknownLine(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")

	if _, err := l.RecordHandover("order-1", "line-9", promiseBase); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("unknown line handover error = %v, want ErrLineNotFound", err)
	}
	if _, err := l.RecordHandover("order-1", "line-1", promiseBase.Add(time.Hour)); err != nil {
		t.Fatalf("RecordHandover failed: %v", err)
	}
	watermark, ok := l.HandoverAt("order-1", "line-1")
	if !ok || !watermark.Equal(promiseBase.Add(time.Hour)) {
		t.Fatalf("watermark = %v, want %v", watermark, promiseBase.Add(time.Hour))
	}
	repeat, err := l.RecordHandover("order-1", "line-1", promiseBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("repeat RecordHandover failed: %v", err)
	}
	if !repeat.At.Equal(promiseBase.Add(time.Hour)) {
		t.Fatalf("repeat handover at = %v", repeat.At)
	}
	if _, ok := l.HandoverAt("order-2", "line-1"); ok {
		t.Fatal("HandoverAt on unknown order line = found")
	}
}

func TestMarkFulfilledThenRiskOnlyAnnotates(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")

	risky, err := l.MarkAtRisk("p-1", "carrier delay")
	if err != nil {
		t.Fatalf("MarkAtRisk failed: %v", err)
	}
	if risky.State != impl.PromiseStateAtRisk {
		t.Fatalf("at risk state = %q, want %q", risky.State, impl.PromiseStateAtRisk)
	}
	if len(risky.RiskNotes) != 1 || risky.RiskNotes[0] != "carrier delay" {
		t.Fatalf("risk notes = %v", risky.RiskNotes)
	}
	fulfilled, err := l.MarkFulfilled("p-1")
	if err != nil {
		t.Fatalf("MarkFulfilled failed: %v", err)
	}
	if fulfilled.State != impl.PromiseStateFulfilled {
		t.Fatalf("fulfilled state = %q, want %q", fulfilled.State, impl.PromiseStateFulfilled)
	}

	annotated, err := l.MarkAtRisk("p-1", "post delivery note")
	if err != nil {
		t.Fatalf("MarkAtRisk after fulfillment failed: %v", err)
	}
	if annotated.State != impl.PromiseStateFulfilled {
		t.Fatalf("state after risk annotation = %q, want fulfilled", annotated.State)
	}
	if len(annotated.RiskNotes) != 2 {
		t.Fatalf("risk notes after annotation = %v, want 2", annotated.RiskNotes)
	}
	if _, err := l.MarkBreached("p-1", "late"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("breach after fulfillment error = %v, want ErrStateConflict", err)
	}
	if state := promiseOf(t, l, "p-1").State; state != impl.PromiseStateFulfilled {
		t.Fatalf("final state = %q, want fulfilled", state)
	}
}

func TestDraftPromiseRejectsOutcomeMarks(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")

	if _, err := l.MarkFulfilled("p-1"); !errors.Is(err, impl.ErrPromiseNotActive) {
		t.Fatalf("draft fulfillment error = %v, want ErrPromiseNotActive", err)
	}
	if _, err := l.MarkAtRisk("p-1", "note"); !errors.Is(err, impl.ErrPromiseNotActive) {
		t.Fatalf("draft risk error = %v, want ErrPromiseNotActive", err)
	}
	if _, err := l.MarkBreached("p-1", "late"); !errors.Is(err, impl.ErrPromiseNotActive) {
		t.Fatalf("draft breach error = %v, want ErrPromiseNotActive", err)
	}
	if state := promiseOf(t, l, "p-1").State; state != impl.PromiseStateDraft {
		t.Fatalf("draft state = %q, want draft", state)
	}
}

func TestConcurrentActivateSingleWinner(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	createPromise(t, l, "p-2", "order-1", "line-2", "wh-1", "batch-1")

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.ActivateBatch("batch-1")
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	successes := 0
	conflicts := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrBatchActive):
			conflicts++
		default:
			t.Fatalf("unexpected activation error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("activation successes=%d conflicts=%d, want 1 and 1", successes, conflicts)
	}
	if state := batchOf(t, l, "batch-1").State; state != impl.BatchStateActive {
		t.Fatalf("batch state = %q, want active", state)
	}
	for _, promiseID := range []string{"p-1", "p-2"} {
		if state := promiseOf(t, l, promiseID).State; state != impl.PromiseStateActive {
			t.Fatalf("%s state = %q, want active", promiseID, state)
		}
	}
}

func TestExportRestorePreservesHandoverAndHistory(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")
	activateBatch(t, l, "batch-1")
	if _, err := l.RecordHandover("order-1", "line-1", promiseBase.Add(time.Hour)); err != nil {
		t.Fatalf("RecordHandover failed: %v", err)
	}
	l.SetNow(promiseBase.Add(12 * time.Hour))
	if _, err := l.Recalculate("batch-1"); err != nil {
		t.Fatalf("Recalculate failed: %v", err)
	}

	data, err := l.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newPromiseLedger()
	restored.SetNow(promiseBase.Add(12 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	watermark, ok := restored.HandoverAt("order-1", "line-1")
	if !ok || !watermark.Equal(promiseBase.Add(time.Hour)) {
		t.Fatalf("restored watermark = %v, want %v", watermark, promiseBase.Add(time.Hour))
	}
	if history := historyOf(t, restored, "order-1", "line-1"); len(history) != 1 {
		t.Fatalf("restored history = %+v, want one version", history)
	}
	if state := promiseOf(t, restored, "p-1").State; state != impl.PromiseStateActive {
		t.Fatalf("restored promise state = %q, want active", state)
	}
	recalc, err := restored.Recalculate("batch-1")
	if err != nil {
		t.Fatalf("restored Recalculate failed: %v", err)
	}
	if recalc.Skipped != 1 || recalc.Created != 0 {
		t.Fatalf("restored recalculation skipped=%d created=%d, want 1 and 0", recalc.Skipped, recalc.Created)
	}
}

func TestRestoreMalformedKeepsContent(t *testing.T) {
	l := newPromiseLedger()
	l.SetNow(promiseBase)
	createPromise(t, l, "p-1", "order-1", "line-1", "wh-1", "batch-1")

	if err := l.Restore([]byte(`{"promises":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state := promiseOf(t, l, "p-1").State; state != impl.PromiseStateDraft {
		t.Fatalf("promise state after malformed restore = %q, want draft", state)
	}
	if history := historyOf(t, l, "order-1", "line-1"); len(history) != 1 {
		t.Fatalf("history after malformed restore = %+v, want one version", history)
	}
}
