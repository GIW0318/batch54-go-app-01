package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-io-08"
)

func newNormalizer() *impl.ImportExportAmountNormalizer {
	return impl.NewImportExportAmountNormalizer(impl.NormalizerConfig{MaxLines: 100})
}

func twoImportLines() []impl.ImportLine {
	return []impl.ImportLine{
		{LineID: "L1", SourceAmount: 5},
		{LineID: "L2", SourceAmount: 5},
	}
}

func threeImportLines() []impl.ImportLine {
	return []impl.ImportLine{
		{LineID: "L1", SourceAmount: 5},
		{LineID: "L2", SourceAmount: 5},
		{LineID: "L3", SourceAmount: 5},
	}
}

func registerRate(t *testing.T, n *impl.ImportExportAmountNormalizer, rate impl.RateSpec) {
	t.Helper()
	if err := n.RegisterRate(rate); err != nil {
		t.Fatalf("RegisterRate(%s) failed: %v", rate.ID, err)
	}
}

func createBatch(t *testing.T, n *impl.ImportExportAmountNormalizer, batchID string, lines []impl.ImportLine) impl.ImportBatch {
	t.Helper()
	batch, err := n.CreateBatch(batchID, lines)
	if err != nil {
		t.Fatalf("CreateBatch(%s) failed: %v", batchID, err)
	}
	return batch
}

func pinRate(t *testing.T, n *impl.ImportExportAmountNormalizer, batchID, rateID string) impl.ImportBatch {
	t.Helper()
	batch, err := n.PinRate(batchID, rateID)
	if err != nil {
		t.Fatalf("PinRate(%s,%s) failed: %v", batchID, rateID, err)
	}
	return batch
}

func buildPlan(t *testing.T, n *impl.ImportExportAmountNormalizer, batchID string) impl.AllocationPlan {
	t.Helper()
	plan, err := n.BuildPlan(batchID)
	if err != nil {
		t.Fatalf("BuildPlan(%s) failed: %v", batchID, err)
	}
	return plan
}

func planLine(t *testing.T, plan impl.AllocationPlan, lineID string) impl.PlanLine {
	t.Helper()
	for _, line := range plan.Lines {
		if line.LineID == lineID {
			return line
		}
	}
	t.Fatalf("line %q not present in plan %+v", lineID, plan.Lines)
	return impl.PlanLine{}
}

func TestCreateBatchValidation(t *testing.T) {
	n := newNormalizer()

	if _, err := n.CreateBatch("  ", twoImportLines()); !errors.Is(err, impl.ErrInvalidBatchID) {
		t.Fatalf("CreateBatch(blank id) error = %v, want ErrInvalidBatchID", err)
	}
	if _, err := n.CreateBatch("batch-1", nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("CreateBatch(no lines) error = %v, want ErrEmptyBatch", err)
	}
	if _, err := n.CreateBatch("batch-1", []impl.ImportLine{{LineID: "", SourceAmount: 5}}); !errors.Is(err, impl.ErrInvalidLineID) {
		t.Fatalf("CreateBatch(blank line) error = %v, want ErrInvalidLineID", err)
	}
	if _, err := n.CreateBatch("batch-1", []impl.ImportLine{{LineID: "L1", SourceAmount: 5}, {LineID: "L1", SourceAmount: 5}}); !errors.Is(err, impl.ErrDuplicateLine) {
		t.Fatalf("CreateBatch(duplicate line) error = %v, want ErrDuplicateLine", err)
	}
	if _, err := n.CreateBatch("batch-1", []impl.ImportLine{{LineID: "L1", SourceAmount: -1}}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("CreateBatch(negative amount) error = %v, want ErrInvalidAmount", err)
	}
	batch := createBatch(t, n, "batch-1", twoImportLines())
	if batch.State != impl.BatchReceived || batch.LineCount != 2 || batch.PlanVersion != 0 {
		t.Fatalf("new batch = %+v, want received/2/0", batch)
	}
	if _, err := n.CreateBatch("batch-1", twoImportLines()); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("duplicate CreateBatch error = %v, want ErrBatchExists", err)
	}
}

func TestLineLimit(t *testing.T) {
	n := impl.NewImportExportAmountNormalizer(impl.NormalizerConfig{MaxLines: 2})
	if _, err := n.CreateBatch("batch-1", threeImportLines()); !errors.Is(err, impl.ErrLineLimit) {
		t.Fatalf("CreateBatch(three lines) error = %v, want ErrLineLimit", err)
	}
	if _, ok := n.BatchState("batch-1"); ok {
		t.Fatal("batch created past line limit, want none")
	}
}

func TestRegisterRateValidationAndPinning(t *testing.T) {
	n := newNormalizer()

	if err := n.RegisterRate(impl.RateSpec{ID: "  ", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp}); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("RegisterRate(blank id) error = %v, want ErrInvalidRate", err)
	}
	if err := n.RegisterRate(impl.RateSpec{ID: "R1", Numerator: 0, Denominator: 10, Rounding: impl.RoundingHalfUp}); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("RegisterRate(zero numerator) error = %v, want ErrInvalidRate", err)
	}
	if err := n.RegisterRate(impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 0, Rounding: impl.RoundingHalfUp}); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("RegisterRate(zero denominator) error = %v, want ErrInvalidRate", err)
	}
	if err := n.RegisterRate(impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: "ceil"}); !errors.Is(err, impl.ErrInvalidRounding) {
		t.Fatalf("RegisterRate(bad rounding) error = %v, want ErrInvalidRounding", err)
	}
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	if err := n.RegisterRate(impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp}); !errors.Is(err, impl.ErrRateExists) {
		t.Fatalf("RegisterRate(duplicate) error = %v, want ErrRateExists", err)
	}

	createBatch(t, n, "batch-1", twoImportLines())
	if _, err := n.PinRate("batch-1", "R9"); !errors.Is(err, impl.ErrRateNotFound) {
		t.Fatalf("PinRate(unknown rate) error = %v, want ErrRateNotFound", err)
	}
	batch := pinRate(t, n, "batch-1", "R1")
	if batch.State != impl.BatchRatePinned || batch.RateID != "R1" {
		t.Fatalf("pinned batch = %+v, want rate_pinned/R1", batch)
	}
	if _, err := n.PinRate("batch-1", "R1"); err != nil {
		t.Fatalf("repeated same PinRate failed: %v", err)
	}
	registerRate(t, n, impl.RateSpec{ID: "R2", Numerator: 3, Denominator: 10, Rounding: impl.RoundingHalfUp})
	if _, err := n.PinRate("batch-1", "R2"); !errors.Is(err, impl.ErrRatePinned) {
		t.Fatalf("PinRate(different rate) error = %v, want ErrRatePinned", err)
	}
	pinned, ok := n.PinnedRate("batch-1")
	if !ok || pinned.ID != "R1" || pinned.Numerator != 1 || pinned.Denominator != 10 {
		t.Fatalf("pinned rate = %+v/%v, want R1 1/10", pinned, ok)
	}
}

func TestPlanRequiresPinnedRate(t *testing.T) {
	n := newNormalizer()
	createBatch(t, n, "batch-1", twoImportLines())
	if _, err := n.BuildPlan("batch-1"); !errors.Is(err, impl.ErrRateNotPinned) {
		t.Fatalf("BuildPlan(no rate) error = %v, want ErrRateNotPinned", err)
	}
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	pinRate(t, n, "batch-1", "R1")

	plan := buildPlan(t, n, "batch-1")
	if plan.Version != 1 || plan.RateID != "R1" || plan.Rounding != impl.RoundingHalfUp {
		t.Fatalf("plan = %+v, want version 1 R1 half_up", plan)
	}
	if plan.TotalTarget != 1 {
		t.Fatalf("plan total = %d, want 1", plan.TotalTarget)
	}
	batch, ok := n.BatchState("batch-1")
	if !ok || batch.State != impl.BatchPlanned || batch.PlanVersion != 1 {
		t.Fatalf("batch after plan = %+v/%v, want planned/1", batch, ok)
	}
}

func TestRemainderAllocatedToFirstLine(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")

	plan := buildPlan(t, n, "batch-1")
	if plan.TotalTarget != 2 {
		t.Fatalf("plan total = %d, want 2", plan.TotalTarget)
	}
	first := planLine(t, plan, "L1")
	if first.TargetAmount != 2 {
		t.Fatalf("L1 amount = %d, want 2 (whole remainder on first line)", first.TargetAmount)
	}
	if second := planLine(t, plan, "L2"); second.TargetAmount != 0 {
		t.Fatalf("L2 amount = %d, want 0", second.TargetAmount)
	}
	if third := planLine(t, plan, "L3"); third.TargetAmount != 0 {
		t.Fatalf("L3 amount = %d, want 0", third.TargetAmount)
	}
}

func TestPinnedRoundingControlsTotal(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingFloor})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")

	plan := buildPlan(t, n, "batch-1")
	if plan.TotalTarget != 1 {
		t.Fatalf("floor plan total = %d, want 1", plan.TotalTarget)
	}
	if first := planLine(t, plan, "L1"); first.TargetAmount != 1 {
		t.Fatalf("floor L1 amount = %d, want 1", first.TargetAmount)
	}
}

func TestSummaryMatchesLineSum(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	summary, err := n.Summary("batch-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.TotalTarget != 2 || summary.LinesTotal != 2 {
		t.Fatalf("summary = %+v, want total 2 lines total 2", summary)
	}
	if summary.LineCount != 3 || summary.Posted != 0 {
		t.Fatalf("summary counts = %+v, want lines 3 posted 0", summary)
	}
	if _, err := n.PostLine("batch-1", "L1"); err != nil {
		t.Fatalf("PostLine(L1) failed: %v", err)
	}
	summary, err = n.Summary("batch-1")
	if err != nil {
		t.Fatalf("Summary after post failed: %v", err)
	}
	if summary.Posted != 1 || summary.TotalTarget != summary.LinesTotal {
		t.Fatalf("summary after post = %+v, want posted 1 and conserved total", summary)
	}
}

func TestConvertLineReadsBoundAmount(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", twoImportLines())
	pinRate(t, n, "batch-1", "R1")

	if _, err := n.ConvertLine("batch-1", "L1"); !errors.Is(err, impl.ErrPlanNotReady) {
		t.Fatalf("ConvertLine(before plan) error = %v, want ErrPlanNotReady", err)
	}
	buildPlan(t, n, "batch-1")
	line, err := n.ConvertLine("batch-1", "L1")
	if err != nil {
		t.Fatalf("ConvertLine failed: %v", err)
	}
	if line.TargetAmount != 1 || line.State != impl.LineAllocated {
		t.Fatalf("converted line = %+v, want amount 1 allocated", line)
	}
	if _, err := n.ConvertLine("batch-1", "L9"); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("ConvertLine(unknown line) error = %v, want ErrLineNotFound", err)
	}
}

func TestPostLineRejectsRepeat(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	posted, err := n.PostLine("batch-1", "L1")
	if err != nil {
		t.Fatalf("PostLine failed: %v", err)
	}
	if posted.State != impl.LinePosted || posted.TargetAmount != 2 {
		t.Fatalf("posted line = %+v, want posted amount 2", posted)
	}
	if _, err := n.PostLine("batch-1", "L1"); !errors.Is(err, impl.ErrLinePosted) {
		t.Fatalf("repeated PostLine error = %v, want ErrLinePosted", err)
	}
	plan, ok := n.Plan("batch-1")
	if !ok {
		t.Fatal("plan missing after repeated post")
	}
	if line := planLine(t, plan, "L1"); line.TargetAmount != 2 {
		t.Fatalf("L1 amount after repeated post = %d, want 2", line.TargetAmount)
	}
	summary, err := n.Summary("batch-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.Posted != 1 {
		t.Fatalf("posted count after repeated post = %d, want 1", summary.Posted)
	}
}

func TestFailRetryKeepsOtherAmounts(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 5, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	posted, err := n.PostLine("batch-1", "L1")
	if err != nil {
		t.Fatalf("PostLine(L1) failed: %v", err)
	}
	if posted.TargetAmount != 1 {
		t.Fatalf("L1 amount = %d, want 1", posted.TargetAmount)
	}
	failed, err := n.FailLine("batch-1", "L2", "bank_reject")
	if err != nil {
		t.Fatalf("FailLine(L2) failed: %v", err)
	}
	if failed.State != impl.LineFailed || failed.FailReason != "bank_reject" {
		t.Fatalf("failed line = %+v, want failed/bank_reject", failed)
	}
	retried, err := n.RetryLine("batch-1", "L2")
	if err != nil {
		t.Fatalf("RetryLine(L2) failed: %v", err)
	}
	if retried.State != impl.LinePosted {
		t.Fatalf("retried line state = %q, want %q", retried.State, impl.LinePosted)
	}
	first, err := n.ConvertLine("batch-1", "L1")
	if err != nil {
		t.Fatalf("ConvertLine(L1) failed: %v", err)
	}
	if first.TargetAmount != 1 {
		t.Fatalf("L1 amount after retry = %d, want 1 (posted lines untouched)", first.TargetAmount)
	}
	summary, err := n.Summary("batch-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.Posted != 2 || summary.Failed != 0 {
		t.Fatalf("summary after retry = %+v, want posted 2 failed 0", summary)
	}
	if summary.TotalTarget != summary.LinesTotal {
		t.Fatalf("summary after retry = %+v, want conserved total", summary)
	}
}

func TestExpandOnlyNewLines(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", twoImportLines())
	pinRate(t, n, "batch-1", "R1")
	first := buildPlan(t, n, "batch-1")
	if first.TotalTarget != 1 {
		t.Fatalf("first plan total = %d, want 1", first.TotalTarget)
	}

	expanded, err := n.Expand("batch-1", []impl.ImportLine{{LineID: "L3", SourceAmount: 5}})
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if expanded.Version != 2 {
		t.Fatalf("expanded version = %d, want 2", expanded.Version)
	}
	if len(expanded.Lines) != 3 {
		t.Fatalf("expanded line count = %d, want 3", len(expanded.Lines))
	}
	if line := planLine(t, expanded, "L1"); line.TargetAmount != 1 {
		t.Fatalf("old L1 amount = %d, want 1 (unchanged)", line.TargetAmount)
	}
	if line := planLine(t, expanded, "L2"); line.TargetAmount != 0 {
		t.Fatalf("old L2 amount = %d, want 0 (unchanged)", line.TargetAmount)
	}
	if line := planLine(t, expanded, "L3"); line.TargetAmount != 1 {
		t.Fatalf("new L3 amount = %d, want 1", line.TargetAmount)
	}
	if expanded.TotalTarget != 2 {
		t.Fatalf("expanded total = %d, want 2", expanded.TotalTarget)
	}
	batch, ok := n.BatchState("batch-1")
	if !ok || batch.PlanVersion != 2 {
		t.Fatalf("batch after expansion = %+v/%v, want plan version 2", batch, ok)
	}
	summary, err := n.Summary("batch-1")
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if summary.TotalTarget != summary.LinesTotal {
		t.Fatalf("summary after expansion = %+v, want conserved total", summary)
	}
}

func TestExpandDuplicateRejected(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", twoImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	if _, err := n.Expand("batch-1", []impl.ImportLine{{LineID: "L1", SourceAmount: 5}}); !errors.Is(err, impl.ErrDuplicateLine) {
		t.Fatalf("Expand(existing line) error = %v, want ErrDuplicateLine", err)
	}
	if _, err := n.Expand("batch-1", nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("Expand(no lines) error = %v, want ErrEmptyBatch", err)
	}
	plan, ok := n.Plan("batch-1")
	if !ok || plan.Version != 1 {
		t.Fatalf("plan after refused expansion = %+v/%v, want version 1", plan, ok)
	}
}

func TestRateUpdateOnlyAffectsNewPins(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 10, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", twoImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	if err := n.UpdateRate("R1", impl.RateSpec{ID: "R1", Numerator: 3, Denominator: 10, Rounding: impl.RoundingHalfUp}); err != nil {
		t.Fatalf("UpdateRate failed: %v", err)
	}
	replayed, err := n.Replay("batch-1")
	if err != nil {
		t.Fatalf("Replay failed: %v", err)
	}
	if replayed.TotalTarget != 1 {
		t.Fatalf("replayed total = %d, want 1 (pinned rate reused)", replayed.TotalTarget)
	}
	if line := planLine(t, replayed, "L1"); line.TargetAmount != 1 {
		t.Fatalf("replayed L1 = %d, want 1", line.TargetAmount)
	}

	expanded, err := n.Expand("batch-1", []impl.ImportLine{{LineID: "L3", SourceAmount: 5}})
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if line := planLine(t, expanded, "L3"); line.TargetAmount != 1 {
		t.Fatalf("new line amount = %d, want 1 (pinned 1/10, not updated 3/10)", line.TargetAmount)
	}

	createBatch(t, n, "batch-2", []impl.ImportLine{{LineID: "L1", SourceAmount: 5}})
	pinRate(t, n, "batch-2", "R1")
	fresh := buildPlan(t, n, "batch-2")
	if fresh.TotalTarget != 2 {
		t.Fatalf("fresh batch total = %d, want 2 (updated 3/10 rate)", fresh.TotalTarget)
	}
}

func TestCommitRequiresPostedLines(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 5, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", twoImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")

	if _, err := n.Commit("batch-1"); !errors.Is(err, impl.ErrUnpostedLines) {
		t.Fatalf("Commit(partial) error = %v, want ErrUnpostedLines", err)
	}
	for _, lineID := range []string{"L1", "L2"} {
		if _, err := n.PostLine("batch-1", lineID); err != nil {
			t.Fatalf("PostLine(%s) failed: %v", lineID, err)
		}
	}
	batch, err := n.Commit("batch-1")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if batch.State != impl.BatchCommitted {
		t.Fatalf("batch state = %q, want %q", batch.State, impl.BatchCommitted)
	}
	if _, err := n.Expand("batch-1", []impl.ImportLine{{LineID: "L3", SourceAmount: 5}}); !errors.Is(err, impl.ErrBatchCommitted) {
		t.Fatalf("Expand(committed) error = %v, want ErrBatchCommitted", err)
	}
	if _, err := n.PinRate("batch-1", "R1"); !errors.Is(err, impl.ErrBatchCommitted) {
		t.Fatalf("PinRate(committed) error = %v, want ErrBatchCommitted", err)
	}
}

func TestSnapshotRestorePlan(t *testing.T) {
	n := newNormalizer()
	registerRate(t, n, impl.RateSpec{ID: "R1", Numerator: 1, Denominator: 5, Rounding: impl.RoundingHalfUp})
	createBatch(t, n, "batch-1", threeImportLines())
	pinRate(t, n, "batch-1", "R1")
	buildPlan(t, n, "batch-1")
	if _, err := n.PostLine("batch-1", "L1"); err != nil {
		t.Fatalf("PostLine(L1) failed: %v", err)
	}
	if _, err := n.FailLine("batch-1", "L2", "bank_reject"); err != nil {
		t.Fatalf("FailLine(L2) failed: %v", err)
	}

	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNormalizer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.Plan("batch-1")
	if !ok || plan.Version != 1 || plan.TotalTarget != 3 {
		t.Fatalf("restored plan = %+v/%v, want version 1 total 3", plan, ok)
	}
	if line := planLine(t, plan, "L1"); line.State != impl.LinePosted || line.TargetAmount != 1 {
		t.Fatalf("restored L1 = %+v, want posted amount 1", line)
	}
	if line := planLine(t, plan, "L2"); line.State != impl.LineFailed {
		t.Fatalf("restored L2 = %+v, want failed", line)
	}
	if _, err := restored.RetryLine("batch-1", "L2"); err != nil {
		t.Fatalf("restored RetryLine failed: %v", err)
	}
	if err := restored.Restore([]byte(`{"batches":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	plan, ok = restored.Plan("batch-1")
	if !ok || len(plan.Lines) != 3 {
		t.Fatalf("plan after malformed restore = %+v/%v, want 3 lines", plan, ok)
	}
}
