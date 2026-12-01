package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-09"
)

func newIndexRouter() *impl.SearchIndexRouter {
	return impl.NewSearchIndexRouter(impl.RouterConfig{
		MaxIndexes:   16,
		MaxTargets:   16,
		IndexTimeout: 2 * time.Second,
		MaxResults:   10000,
	})
}

func mustRegisterIndex(t *testing.T, r *impl.SearchIndexRouter, name string, fields []string, cost int) {
	t.Helper()
	if err := r.RegisterIndex(impl.IndexSpec{Name: name, Fields: fields, Cost: cost}); err != nil {
		t.Fatalf("RegisterIndex(%q) failed: %v", name, err)
	}
}

func mustPlanRoute(t *testing.T, r *impl.SearchIndexRouter, queryID string, fields []string) impl.RoutePlan {
	t.Helper()
	plan, err := r.PlanRoute(queryID, fields)
	if err != nil {
		t.Fatalf("PlanRoute(%q) failed: %v", queryID, err)
	}
	return plan
}

func mustFreezePlan(t *testing.T, r *impl.SearchIndexRouter, queryID string) impl.RoutePlan {
	t.Helper()
	plan, err := r.FreezePlan(queryID)
	if err != nil {
		t.Fatalf("FreezePlan(%q) failed: %v", queryID, err)
	}
	return plan
}

func mustReportIndex(t *testing.T, r *impl.SearchIndexRouter, queryID, indexName string, docs []impl.SearchDoc) impl.IndexResult {
	t.Helper()
	result, err := r.ReportIndex(queryID, indexName, impl.IndexOutcome{Docs: docs})
	if err != nil {
		t.Fatalf("ReportIndex(%q, %q) failed: %v", queryID, indexName, err)
	}
	return result
}

func docKeys(docs []impl.SearchDoc) []string {
	keys := make([]string, 0, len(docs))
	for _, doc := range docs {
		keys = append(keys, doc.Key)
	}
	return keys
}

func TestRegisterIndexValidationsAndLimit(t *testing.T) {
	r := newIndexRouter()
	if err := r.RegisterIndex(impl.IndexSpec{Name: " ", Fields: []string{"f1"}, Cost: 1}); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("blank index error = %v, want ErrInvalidIndex", err)
	}
	if err := r.RegisterIndex(impl.IndexSpec{Name: "idx-a", Cost: 1}); !errors.Is(err, impl.ErrInvalidFields) {
		t.Fatalf("empty fields error = %v, want ErrInvalidFields", err)
	}
	if err := r.RegisterIndex(impl.IndexSpec{Name: "idx-a", Fields: []string{"f1"}, Cost: -1}); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("negative cost error = %v, want ErrInvalidCost", err)
	}
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	if err := r.RegisterIndex(impl.IndexSpec{Name: "idx-a", Fields: []string{"f2"}, Cost: 2}); !errors.Is(err, impl.ErrIndexExists) {
		t.Fatalf("duplicate index error = %v, want ErrIndexExists", err)
	}

	limited := impl.NewSearchIndexRouter(impl.RouterConfig{
		MaxIndexes:   2,
		MaxTargets:   2,
		IndexTimeout: time.Second,
		MaxResults:   10,
	})
	mustRegisterIndex(t, limited, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, limited, "idx-b", []string{"f2"}, 1)
	if err := limited.RegisterIndex(impl.IndexSpec{Name: "idx-c", Fields: []string{"f3"}, Cost: 1}); !errors.Is(err, impl.ErrIndexLimit) {
		t.Fatalf("index limit error = %v, want ErrIndexLimit", err)
	}
}

func TestCoverageUnion(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1", "f2"}, 5)
	mustRegisterIndex(t, r, "idx-b", []string{"f2", "f3"}, 3)

	got := r.Coverage([]string{"f1", "f3"})
	if len(got) != 2 || got[0] != "idx-a" || got[1] != "idx-b" {
		t.Fatalf("coverage = %v, want [idx-a idx-b]", got)
	}
	if missing := r.Coverage([]string{"f9"}); len(missing) != 0 {
		t.Fatalf("coverage for unknown field = %v, want empty", missing)
	}
}

func TestPlanRouteSelectsCheapestCoveringSet(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 5)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 3)
	mustRegisterIndex(t, r, "idx-c", []string{"f1", "f2"}, 10)

	plan := mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	if plan.State != impl.PlanStatePending {
		t.Fatalf("new plan state = %q, want %q", plan.State, impl.PlanStatePending)
	}
	if len(plan.Indexes) != 2 || plan.Indexes[0] != "idx-b" || plan.Indexes[1] != "idx-a" {
		t.Fatalf("planned indexes = %v, want [idx-b idx-a]", plan.Indexes)
	}
}

func TestPlanRouteRejectsUncoveredField(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)

	if _, err := r.PlanRoute("q1", []string{"f2"}); !errors.Is(err, impl.ErrUncoveredField) {
		t.Fatalf("uncovered field error = %v, want ErrUncoveredField", err)
	}
}

func TestPlanRouteTargetLimit(t *testing.T) {
	r := impl.NewSearchIndexRouter(impl.RouterConfig{
		MaxIndexes:   32,
		MaxTargets:   16,
		IndexTimeout: 2 * time.Second,
		MaxResults:   10000,
	})
	fields := make([]string, 0, 17)
	for i := 1; i <= 17; i++ {
		field := "f" + twoDigits(i)
		fields = append(fields, field)
		mustRegisterIndex(t, r, "idx-"+twoDigits(i), []string{field}, i)
	}
	if _, err := r.PlanRoute("q1", fields); !errors.Is(err, impl.ErrIndexLimit) {
		t.Fatalf("17 target fields error = %v, want ErrIndexLimit", err)
	}
	if _, err := r.PlanRoute("q2", fields[:16]); err != nil {
		t.Fatalf("16 target fields rejected: %v", err)
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func TestPlanFrozenIgnoresLaterIndexes(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 5)
	plan := mustPlanRoute(t, r, "q1", []string{"f1"})
	if len(plan.Indexes) != 1 || plan.Indexes[0] != "idx-a" {
		t.Fatalf("initial plan indexes = %v, want [idx-a]", plan.Indexes)
	}
	frozen := mustFreezePlan(t, r, "q1")
	if frozen.State != impl.PlanStateFrozen {
		t.Fatalf("frozen plan state = %q, want %q", frozen.State, impl.PlanStateFrozen)
	}

	mustRegisterIndex(t, r, "idx-cheap", []string{"f1"}, 1)
	again := mustPlanRoute(t, r, "q1", []string{"f1"})
	if len(again.Indexes) != 1 || again.Indexes[0] != "idx-a" {
		t.Fatalf("plan after registering cheaper index = %v, want [idx-a]", again.Indexes)
	}
}

func TestReportRequiresFrozenAndPlanned(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})

	if _, err := r.ReportIndex("q1", "idx-a", impl.IndexOutcome{}); !errors.Is(err, impl.ErrPlanNotFrozen) {
		t.Fatalf("report before freeze error = %v, want ErrPlanNotFrozen", err)
	}
	mustFreezePlan(t, r, "q1")
	if _, err := r.ReportIndex("q1", "idx-c", impl.IndexOutcome{}); !errors.Is(err, impl.ErrIndexNotPlanned) {
		t.Fatalf("report unplanned index error = %v, want ErrIndexNotPlanned", err)
	}
	if _, err := r.ReportIndex("q-unknown", "idx-a", impl.IndexOutcome{}); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("report unknown query error = %v, want ErrPlanNotFound", err)
	}
}

func TestReportDuplicateRejected(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-1", Score: 5}})
	mustReportIndex(t, r, "q1", "idx-b", nil)

	if _, err := r.ReportIndex("q1", "idx-a", impl.IndexOutcome{Docs: []impl.SearchDoc{{Key: "doc-1", Score: 5}}}); !errors.Is(err, impl.ErrIndexAlreadyReported) {
		t.Fatalf("duplicate report error = %v, want ErrIndexAlreadyReported", err)
	}
	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if len(summary.Docs) != 1 {
		t.Fatalf("summary docs = %v, want exactly one copy", summary.Docs)
	}
}

func TestTimeoutMarksGap(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustRegisterIndex(t, r, "idx-c", []string{"f3"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2", "f3"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-a", Score: 9}})
	mustReportIndex(t, r, "q1", "idx-b", []impl.SearchDoc{{Key: "doc-b", Score: 7}})
	if _, err := r.MarkTimeout("q1", "idx-c"); err != nil {
		t.Fatalf("MarkTimeout failed: %v", err)
	}

	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if summary.State != impl.QueryStatePartial {
		t.Fatalf("summary state = %q, want %q", summary.State, impl.QueryStatePartial)
	}
	if len(summary.Gaps) != 1 || summary.Gaps[0] != "idx-c" {
		t.Fatalf("summary gaps = %v, want [idx-c]", summary.Gaps)
	}
	if len(summary.Docs) != 2 {
		t.Fatalf("summary docs = %d, want 2", len(summary.Docs))
	}
}

func TestTimeoutDropsDocs(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-ok", Score: 4}})

	result, err := r.ReportIndex("q1", "idx-b", impl.IndexOutcome{
		Docs:    []impl.SearchDoc{{Key: "doc-late", Score: 99}},
		Elapsed: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("timed out ReportIndex failed: %v", err)
	}
	if result.State != impl.IndexResultTimeout {
		t.Fatalf("index state = %q, want %q", result.State, impl.IndexResultTimeout)
	}

	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if len(summary.Docs) != 1 || summary.Docs[0].Key != "doc-ok" {
		t.Fatalf("summary docs = %v, want only doc-ok", summary.Docs)
	}
}

func TestAllSuccessComplete(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-a", Score: 3}})
	mustReportIndex(t, r, "q1", "idx-b", []impl.SearchDoc{{Key: "doc-b", Score: 8}})

	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if summary.State != impl.QueryStateComplete {
		t.Fatalf("summary state = %q, want %q", summary.State, impl.QueryStateComplete)
	}
	if len(summary.Gaps) != 0 {
		t.Fatalf("summary gaps = %v, want empty", summary.Gaps)
	}
	if keys := docKeys(summary.Docs); len(keys) != 2 || keys[0] != "doc-b" || keys[1] != "doc-a" {
		t.Fatalf("summary doc order = %v, want [doc-b doc-a]", keys)
	}
}

func TestDedupeKeepsHighestScore(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{
		{Key: "doc-x", Score: 7},
		{Key: "doc-y", Score: 4},
	})
	mustReportIndex(t, r, "q1", "idx-b", []impl.SearchDoc{
		{Key: "doc-x", Score: 12},
	})

	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if len(summary.Docs) != 2 {
		t.Fatalf("deduped docs = %v, want 2", summary.Docs)
	}
	if summary.Docs[0].Key != "doc-x" || summary.Docs[0].Score != 12 {
		t.Fatalf("first doc = %+v, want doc-x with score 12", summary.Docs[0])
	}
	if summary.Docs[1].Key != "doc-y" || summary.Docs[1].Score != 4 {
		t.Fatalf("second doc = %+v, want doc-y with score 4", summary.Docs[1])
	}
}

func TestPartialResultCap(t *testing.T) {
	r := impl.NewSearchIndexRouter(impl.RouterConfig{
		MaxIndexes:   4,
		MaxTargets:   4,
		IndexTimeout: 2 * time.Second,
		MaxResults:   3,
	})
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{
		{Key: "doc-1", Score: 10},
		{Key: "doc-2", Score: 9},
	})
	mustReportIndex(t, r, "q1", "idx-b", []impl.SearchDoc{
		{Key: "doc-3", Score: 8},
		{Key: "doc-4", Score: 7},
		{Key: "doc-5", Score: 6},
	})

	summary, err := r.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize failed: %v", err)
	}
	if len(summary.Docs) != 3 {
		t.Fatalf("capped docs = %d, want 3", len(summary.Docs))
	}
	if summary.Docs[0].Key != "doc-1" || summary.Docs[2].Key != "doc-3" {
		t.Fatalf("capped doc keys = %v, want [doc-1 doc-2 doc-3]", docKeys(summary.Docs))
	}
}

func TestSummarizeIncomplete(t *testing.T) {
	r := newIndexRouter()
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-a", Score: 1}})

	if _, err := r.Summarize("q1"); !errors.Is(err, impl.ErrQueryIncomplete) {
		t.Fatalf("incomplete summary error = %v, want ErrQueryIncomplete", err)
	}
}

func TestSnapshotRestoreAndBadData(t *testing.T) {
	cfg := impl.RouterConfig{
		MaxIndexes:   8,
		MaxTargets:   8,
		IndexTimeout: 2 * time.Second,
		MaxResults:   100,
	}
	r := impl.NewSearchIndexRouter(cfg)
	mustRegisterIndex(t, r, "idx-a", []string{"f1"}, 1)
	mustRegisterIndex(t, r, "idx-b", []string{"f2"}, 1)
	mustPlanRoute(t, r, "q1", []string{"f1", "f2"})
	mustFreezePlan(t, r, "q1")
	mustReportIndex(t, r, "q1", "idx-a", []impl.SearchDoc{{Key: "doc-a", Score: 6}})

	payload, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("snapshot payload is empty")
	}
	restored := impl.NewSearchIndexRouter(cfg)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.Plan("q1")
	if !ok {
		t.Fatal("q1 plan missing after Restore")
	}
	if plan.State != impl.PlanStateFrozen {
		t.Fatalf("restored plan state = %q, want %q", plan.State, impl.PlanStateFrozen)
	}
	mustReportIndex(t, restored, "q1", "idx-b", []impl.SearchDoc{{Key: "doc-b", Score: 2}})
	summary, err := restored.Summarize("q1")
	if err != nil {
		t.Fatalf("Summarize after Restore failed: %v", err)
	}
	if summary.State != impl.QueryStateComplete || len(summary.Docs) != 2 {
		t.Fatalf("restored summary = %+v, want complete with two docs", summary)
	}

	if err := restored.Restore([]byte("broken-router-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Plan("q1"); !ok {
		t.Fatal("plan lost after rejected Restore")
	}
}
