package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-01"
)

func scratchModule(maxRows, maxPlans int, ttl time.Duration) *impl.ImportExportPlanPreview {
	p := impl.NewImportExportPlanPreview(impl.ImportConfig{MaxRows: maxRows, PlanTTL: ttl, MaxPlans: maxPlans})
	p.SetNow(importTestNow)
	return p
}

func TestScratchDuplicateAndAllRejectReasons(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	body := "p01,Keyboard,100\n" +
		"p02,Mouse,50\n" +
		"p01,Duplicate,99\n" +
		"p03,Desk,200\n" +
		"  ,BlankID,10\n" +
		"p04,Neg,-5\n" +
		"p05,Float,1.5\n" +
		"two,cols\n" +
		"a,b,c,d\n"
	ref := uploadSource(t, p, "dup.csv", body)
	plan := previewSource(t, p, ref.SourceID, 1)
	if plan.InsertCount != 3 || plan.RejectCount != 6 {
		t.Fatalf("counts = insert %d reject %d, want 3/6; rows=%+v", plan.InsertCount, plan.RejectCount, plan.Rows)
	}
	ledger, err := p.RejectedRows(plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{
		3: "duplicate_id", 5: "empty_id", 6: "bad_amount", 7: "bad_amount",
		8: "field_count", 9: "field_count",
	}
	if len(ledger) != 6 {
		t.Fatalf("ledger len = %d want 6: %+v", len(ledger), ledger)
	}
	for _, r := range ledger {
		if reason, ok := want[r.Line]; !ok || r.Reason != reason {
			t.Fatalf("ledger line %d = %+v, want reason %v", r.Line, r, want[r.Line])
		}
	}
	if ledger[0].TargetID != "p01" {
		t.Fatalf("duplicate ledger target = %q want p01", ledger[0].TargetID)
	}
	res, err := p.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 3 || res.Rejected != 6 {
		t.Fatalf("result = %+v", res)
	}
	rows := p.TargetRows()
	if len(rows) != 3 {
		t.Fatalf("target len = %d want 3: %+v", len(rows), rows)
	}
	byID := map[string]impl.TargetRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if byID["p01"].Name != "Keyboard" || byID["p01"].Amount != 100 {
		t.Fatalf("first occurrence must win: %+v", byID["p01"])
	}
}

func TestScratchDuplicateAfterBadAmountNotDuplicate(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "x.csv", "p01,Bad,abc\np01,Good,10\n")
	plan := previewSource(t, p, ref.SourceID, 1)
	if plan.InsertCount != 1 || plan.RejectCount != 1 {
		t.Fatalf("counts = %d/%d want 1/1", plan.InsertCount, plan.RejectCount)
	}
	ledger, _ := p.RejectedRows(plan.PlanID)
	if ledger[0].Reason != impl.RejectReasonBadAmount || ledger[0].Line != 1 {
		t.Fatalf("ledger = %+v", ledger)
	}
}

func TestScratchMaxPlansBoundary(t *testing.T) {
	p := scratchModule(500, 2, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "a.csv", "p01,A,1\n")
	plan1 := previewSource(t, p, ref.SourceID, 1)
	previewSource(t, p, ref.SourceID, 1)
	if _, err := p.Preview(ref.SourceID, 1); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("third ready preview err = %v want ErrPlanLimit", err)
	}
	if _, err := p.CancelPlan(plan1.PlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Preview(ref.SourceID, 1); err != nil {
		t.Fatalf("preview after cancel should free slot: %v", err)
	}

	p2 := scratchModule(500, 1, 24*time.Hour)
	registerMapping(t, p2, 1, []string{"id", "name", "amount"})
	ref2 := uploadSource(t, p2, "b.csv", "q01,B,2\n")
	c1 := previewSource(t, p2, ref2.SourceID, 1)
	if _, err := p2.Preview(ref2.SourceID, 1); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("second ready with MaxPlans=1 err = %v want ErrPlanLimit", err)
	}
	if _, err := p2.CommitPlan(c1.PlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Preview(ref2.SourceID, 1); err != nil {
		t.Fatalf("preview after commit should free slot: %v", err)
	}
}

func TestScratchFailedPreviewDoesNotConsumeLimitOrRows(t *testing.T) {
	p := scratchModule(3, 1, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	big := uploadSource(t, p, "big.csv", "p01,A,1\np02,B,2\np03,C,3\np04,D,4\n")
	if _, err := p.Preview(big.SourceID, 1); !errors.Is(err, impl.ErrTooManyRows) {
		t.Fatalf("err = %v want ErrTooManyRows", err)
	}
	small := uploadSource(t, p, "small.csv", "s01,S,9\n")
	plan := previewSource(t, p, small.SourceID, 1)
	if plan.State != impl.PlanStateReady {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := p.Preview(small.SourceID, 1); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("second preview with MaxPlans=1 err = %v want ErrPlanLimit", err)
	}
}

func TestScratchConcurrentCommitIdempotent(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)

	const n = 32
	var wg sync.WaitGroup
	results := make([]impl.CommitResult, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = p.CommitPlan(plan.PlanID)
		}(i)
	}
	close(start)
	wg.Wait()

	var want *impl.CommitResult
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d commit error: %v", i, errs[i])
		}
		if want == nil {
			r := results[i]
			want = &r
		} else if results[i] != *want {
			t.Fatalf("result %d = %+v differs from first %+v", i, results[i], *want)
		}
	}
	if want.Inserted != 8 || want.Rejected != 2 || want.State != impl.PlanStateCommitted {
		t.Fatalf("shared result = %+v", *want)
	}
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target rows = %d want 8", len(rows))
	}
	ledger, err := p.RejectedRows(plan.PlanID)
	if err != nil || len(ledger) != 2 {
		t.Fatalf("ledger = %v %v", ledger, err)
	}
}

func TestScratchLedgerSurvivesSourceReplacement(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)
	if _, err := p.CommitPlan(plan.PlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ReplaceSource(ref.SourceID, []byte("totally\nnew\ncontent\n")); err != nil {
		t.Fatal(err)
	}
	ledger, err := p.RejectedRows(plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger) != 2 || ledger[0].Line != 9 || ledger[1].Line != 10 {
		t.Fatalf("ledger after replacement = %+v", ledger)
	}
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target = %d rows", len(rows))
	}
}

func TestScratchSnapshotCorruptionKeepsState(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)
	if _, err := p.CommitPlan(plan.PlanID); err != nil {
		t.Fatal(err)
	}
	good, err := p.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	corrupt := [][]byte{
		[]byte(`{"plans":[{"plan_id":"plan-1"`),
		[]byte("not json at all"),
		[]byte(`{"version":2}`),
		[]byte(`null`),
	}
	tampered := []byte(strings.Replace(string(good), ref.Fingerprint, strings.Repeat("a", 64), 1))
	if string(tampered) == string(good) {
		t.Fatal("fingerprint replacement did not apply")
	}
	corrupt = append(corrupt, tampered)

	for i, data := range corrupt {
		if err := p.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("corrupt payload %d err = %v want ErrBadSnapshot", i, err)
		}
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateCommitted {
		t.Fatalf("state after corrupt restores = %q want committed", state)
	}
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target after corrupt restores = %d want 8", len(rows))
	}
	res, err := p.CommitPlan(plan.PlanID)
	if err != nil || res.Inserted != 8 {
		t.Fatalf("idempotent commit after corruption attempts: %+v %v", res, err)
	}
}

func TestScratchSnapshotCommittedPlanIdempotentAcrossRestore(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)
	first, err := p.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	q := scratchModule(500, 8, 24*time.Hour)
	if err := q.Restore(data); err != nil {
		t.Fatal(err)
	}
	q.SetNow(importTestNow.Add(48 * time.Hour))
	got, err := q.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("committed plan after restore must short-circuit: %v", err)
	}
	if got != first {
		t.Fatalf("restored result %+v != first %+v", got, first)
	}
	if rows := q.TargetRows(); len(rows) != 8 {
		t.Fatalf("restored target = %d want 8", len(rows))
	}
	ledger, err := q.RejectedRows(plan.PlanID)
	if err != nil || len(ledger) != 2 {
		t.Fatalf("restored ledger = %v %v", ledger, err)
	}
}

func TestScratchSnapshotRemainingTTL(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)
	data, _ := p.Snapshot()

	ok := scratchModule(500, 8, 24*time.Hour)
	if err := ok.Restore(data); err != nil {
		t.Fatal(err)
	}
	ok.SetNow(importTestNow.Add(23 * time.Hour))
	if _, err := ok.CommitPlan(plan.PlanID); err != nil {
		t.Fatalf("commit at 23h should be valid: %v", err)
	}

	late := scratchModule(500, 8, 24*time.Hour)
	if err := late.Restore(data); err != nil {
		t.Fatal(err)
	}
	late.SetNow(importTestNow.Add(25 * time.Hour))
	if _, err := late.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrPlanExpired) {
		t.Fatalf("commit at 25h err = %v want ErrPlanExpired", err)
	}
	if state := planRecord(t, late, plan.PlanID).State; state != impl.PlanStateExpired {
		t.Fatalf("state = %q want expired", state)
	}
}

func TestScratchRebuildStateGuardsAndCurrentMapping(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "a.csv", "p01,A,1\n")
	ready := previewSource(t, p, ref.SourceID, 1)
	if _, err := p.RebuildPlan(ready.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("rebuild ready err = %v want ErrStateConflict", err)
	}
	if _, err := p.RebuildPlan("plan-99999"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("rebuild unknown err = %v want ErrPlanNotFound", err)
	}
	committed := previewSource(t, p, ref.SourceID, 1)
	if _, err := p.CommitPlan(committed.PlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RebuildPlan(committed.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("rebuild committed err = %v want ErrStateConflict", err)
	}
	canceled := previewSource(t, p, ref.SourceID, 1)
	if _, err := p.CancelPlan(canceled.PlanID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RebuildPlan(canceled.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("rebuild canceled err = %v want ErrStateConflict", err)
	}

	// Mapping version advance invalidates the old plan; rebuild adopts v2.
	old := previewSource(t, p, ref.SourceID, 1)
	registerMapping(t, p, 2, []string{"id", "label", "amount"})
	if _, err := p.CommitPlan(old.PlanID); !errors.Is(err, impl.ErrPlanInvalidated) {
		t.Fatalf("commit after mapping bump err = %v want ErrPlanInvalidated", err)
	}
	rebuilt, err := p.RebuildPlan(old.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt.MappingVersion != 2 || rebuilt.State != impl.PlanStateReady || rebuilt.PlanID == old.PlanID {
		t.Fatalf("rebuilt = %+v want new ready plan bound to v2", rebuilt)
	}
	if oldState := planRecord(t, p, old.PlanID).State; oldState != impl.PlanStateInvalidated {
		t.Fatalf("old state = %q want invalidated", oldState)
	}
	if _, err := p.CommitPlan(rebuilt.PlanID); err != nil {
		t.Fatalf("commit rebuilt on v2 failed: %v", err)
	}
	if rows := p.TargetRows(); len(rows) != 1 || rows[0].ID != "p01" {
		t.Fatalf("target = %+v", rows)
	}
}

func TestScratchFingerprintContentOnlyAndLineNumbers(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	body := "p01,A,1\r\n\r\np02,B,2\r\n"
	r1 := uploadSource(t, p, "same-name.csv", body)
	r2 := uploadSource(t, p, "different-name.csv", body)
	if r1.Fingerprint != r2.Fingerprint {
		t.Fatalf("same content different names gave different fingerprints")
	}
	if r1.Bytes != len(body) || r1.Revision != 1 || r2.Revision != 1 {
		t.Fatalf("refs = %+v %+v", r1, r2)
	}
	plan := previewSource(t, p, r1.SourceID, 1)
	if len(plan.Rows) != 2 || plan.Rows[0].Line != 1 || plan.Rows[1].Line != 3 {
		t.Fatalf("CRLF/blank line numbering wrong: %+v", plan.Rows)
	}
}

func TestScratchConcurrentReadWriteRace(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "cat.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = p.TargetRows()
				_, _ = p.GetPlan(plan.PlanID)
				_, _ = p.RejectedRows(plan.PlanID)
				_, _ = p.CurrentMapping()
				_ = p.Config()
				_, _ = p.Snapshot()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			_, _ = p.CommitPlan(plan.PlanID)
		}
	}()
	wg.Wait()
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target rows = %d want 8", len(rows))
	}
}

func TestScratchRestoreReplacesState(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	r1 := uploadSource(t, p, "a.csv", "a1,A,1\n")
	pa := previewSource(t, p, r1.SourceID, 1)
	data, _ := p.Snapshot()

	// Restore into a fresh instance: snapshot state is fully loaded.
	q := scratchModule(500, 8, 24*time.Hour)
	if err := q.Restore(data); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.GetPlan(pa.PlanID); !ok {
		t.Fatal("snapshot plan missing after restore")
	}
	if rows := q.TargetRows(); len(rows) != 0 {
		t.Fatalf("target should be replaced by snapshot (empty): %+v", rows)
	}
	if _, ok := q.CurrentMapping(); !ok {
		t.Fatal("mapping missing after restore")
	}

	// Restore an older snapshot into the same live module replaces newer state.
	r2 := uploadSource(t, p, "b.csv", "b1,B,2\n")
	pb := previewSource(t, p, r2.SourceID, 1)
	if err := p.Restore(data); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.GetPlan(pb.PlanID); ok {
		t.Fatal("newer plan survived restoring older snapshot")
	}
	if _, ok := p.GetPlan(pa.PlanID); !ok {
		t.Fatal("older snapshot plan missing after restore")
	}
}

func TestScratchWhitespaceOnlyLineIsFieldCount(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "w.csv", "p01,A,1\n   \np02,B,2\n")
	plan := previewSource(t, p, ref.SourceID, 1)
	if len(plan.Rows) != 3 {
		t.Fatalf("rows = %d want 3 (whitespace line kept): %+v", len(plan.Rows), plan.Rows)
	}
	if plan.Rows[1].Line != 2 || plan.Rows[1].Reason != impl.RejectReasonFieldCount {
		t.Fatalf("whitespace line decision = %+v want line 2 field_count", plan.Rows[1])
	}
}

func TestScratchExactExpiryBoundary(t *testing.T) {
	p := scratchModule(500, 8, 24*time.Hour)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "e.csv", "p01,A,1\n")
	plan := previewSource(t, p, ref.SourceID, 1)
	p.SetNow(plan.ExpiresAt)
	if _, err := p.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrPlanExpired) {
		t.Fatalf("at exact expiry err = %v want ErrPlanExpired", err)
	}
}
