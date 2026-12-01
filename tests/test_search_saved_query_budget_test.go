package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-search-02"
)

func newBudget() *impl.SearchSavedQueryBudget {
	return impl.NewSearchSavedQueryBudget(impl.BudgetConfig{
		Tiers: [3]impl.BudgetTier{
			{ScanLimit: 1000, SortFields: 1, FacetCount: 1},
			{ScanLimit: 2000, SortFields: 2, FacetCount: 2},
			{ScanLimit: 4000, SortFields: 3, FacetCount: 3},
		},
		MaxResults: 10000,
		MaxQueries: 8,
	})
}

func addQuery(t *testing.T, budget *impl.SearchSavedQueryBudget, id string, scanRows int64, sortFields, facetCount int) impl.SavedQuery {
	t.Helper()
	query, err := budget.RegisterQuery(id, scanRows, sortFields, facetCount)
	if err != nil {
		t.Fatalf("RegisterQuery(%q) failed: %v", id, err)
	}
	return query
}

func beginEval(t *testing.T, budget *impl.SearchSavedQueryBudget, queryID string) impl.Evaluation {
	t.Helper()
	eval, err := budget.BeginEvaluation(queryID)
	if err != nil {
		t.Fatalf("BeginEvaluation(%q) failed: %v", queryID, err)
	}
	return eval
}

func allocate(t *testing.T, budget *impl.SearchSavedQueryBudget, evalID string) impl.EvalBudget {
	t.Helper()
	grant, err := budget.AllocateBudget(evalID)
	if err != nil {
		t.Fatalf("AllocateBudget(%q) failed: %v", evalID, err)
	}
	return grant
}

func execute(t *testing.T, budget *impl.SearchSavedQueryBudget, evalID string, rows []impl.SearchRow) impl.Execution {
	t.Helper()
	execution, err := budget.ExecuteQuery(evalID, rows)
	if err != nil {
		t.Fatalf("ExecuteQuery(%q) failed: %v", evalID, err)
	}
	return execution
}

func settle(t *testing.T, budget *impl.SearchSavedQueryBudget, evalID string, timedOut bool) impl.Evaluation {
	t.Helper()
	eval, err := budget.Settle(evalID, timedOut)
	if err != nil {
		t.Fatalf("Settle(%q) failed: %v", evalID, err)
	}
	return eval
}

func rowIDs(rows []impl.SearchRow) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func TestRegisterQueryValidation(t *testing.T) {
	budget := newBudget()

	query := addQuery(t, budget, "q-weekly", 500, 2, 1)
	if query.QueryID != "q-weekly" || query.ScanRows != 500 {
		t.Fatalf("registered query = %+v, want q-weekly with 500 scan rows", query)
	}
	if query.SortFields != 2 || query.FacetCount != 1 {
		t.Fatalf("registered needs = sort %d facets %d, want 2/1", query.SortFields, query.FacetCount)
	}

	if _, err := budget.RegisterQuery("  ", 100, 1, 1); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank query error = %v, want ErrInvalidQuery", err)
	}
	if _, err := budget.RegisterQuery("q-zero", 0, 1, 0); !errors.Is(err, impl.ErrInvalidNeed) {
		t.Fatalf("zero scan error = %v, want ErrInvalidNeed", err)
	}
	if _, err := budget.RegisterQuery("q-sort", 100, -1, 0); !errors.Is(err, impl.ErrInvalidNeed) {
		t.Fatalf("negative sort error = %v, want ErrInvalidNeed", err)
	}
	if _, err := budget.RegisterQuery("q-facet", 100, 1, -2); !errors.Is(err, impl.ErrInvalidNeed) {
		t.Fatalf("negative facet error = %v, want ErrInvalidNeed", err)
	}
	if _, err := budget.RegisterQuery("q-weekly", 100, 1, 1); !errors.Is(err, impl.ErrQueryExists) {
		t.Fatalf("duplicate query error = %v, want ErrQueryExists", err)
	}
}

func TestRegisterQueryLimit(t *testing.T) {
	budget := impl.NewSearchSavedQueryBudget(impl.BudgetConfig{
		Tiers: [3]impl.BudgetTier{
			{ScanLimit: 1000, SortFields: 1, FacetCount: 1},
			{ScanLimit: 2000, SortFields: 2, FacetCount: 2},
			{ScanLimit: 4000, SortFields: 3, FacetCount: 3},
		},
		MaxResults: 10000,
		MaxQueries: 2,
	})
	addQuery(t, budget, "q-1", 100, 1, 1)
	addQuery(t, budget, "q-2", 100, 1, 1)
	if _, err := budget.RegisterQuery("q-3", 100, 1, 1); !errors.Is(err, impl.ErrQueryLimit) {
		t.Fatalf("third query error = %v, want ErrQueryLimit", err)
	}
	if _, ok := budget.Query("q-3"); ok {
		t.Fatalf("rejected query must not be registered")
	}
}

func TestBeginEvaluationLifecycle(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 500, 1, 1)

	if _, err := budget.BeginEvaluation("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("unknown query error = %v, want ErrQueryNotFound", err)
	}

	eval := beginEval(t, budget, "q-weekly")
	if eval.EvalID == "" {
		t.Fatalf("evaluation id must not be empty")
	}
	if eval.QueryID != "q-weekly" || eval.State != impl.EvalQueued {
		t.Fatalf("new evaluation = %+v, want queued for q-weekly", eval)
	}
	if _, err := budget.BeginEvaluation("q-weekly"); !errors.Is(err, impl.ErrEvalInFlight) {
		t.Fatalf("second in-flight evaluation error = %v, want ErrEvalInFlight", err)
	}
	if stored, ok := budget.EvalState(eval.EvalID); !ok || stored.State != impl.EvalQueued {
		t.Fatalf("stored evaluation = %+v ok=%v, want queued", stored, ok)
	}
}

func TestAllocateBudgetTiers(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-small", 500, 1, 1)
	addQuery(t, budget, "q-mid", 1500, 2, 2)
	addQuery(t, budget, "q-large", 3500, 3, 3)

	small := allocate(t, budget, beginEval(t, budget, "q-small").EvalID)
	if small.Tier != 1 || small.ScanLimit != 1000 {
		t.Fatalf("small grant = tier %d limit %d, want tier 1 limit 1000", small.Tier, small.ScanLimit)
	}
	mid := allocate(t, budget, beginEval(t, budget, "q-mid").EvalID)
	if mid.Tier != 2 || mid.ScanLimit != 2000 {
		t.Fatalf("mid grant = tier %d limit %d, want tier 2 limit 2000", mid.Tier, mid.ScanLimit)
	}
	large := allocate(t, budget, beginEval(t, budget, "q-large").EvalID)
	if large.Tier != 3 || large.ScanLimit != 4000 {
		t.Fatalf("large grant = tier %d limit %d, want tier 3 limit 4000", large.Tier, large.ScanLimit)
	}
}

func TestAllocateBudgetBoundaryTakesNextTier(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-edge", 1000, 1, 1)
	addQuery(t, budget, "q-top", 4000, 1, 1)

	edge := allocate(t, budget, beginEval(t, budget, "q-edge").EvalID)
	if edge.Tier != 2 {
		t.Fatalf("boundary grant tier = %d, want 2", edge.Tier)
	}
	top := beginEval(t, budget, "q-top")
	if _, err := budget.AllocateBudget(top.EvalID); !errors.Is(err, impl.ErrBudgetInsufficient) {
		t.Fatalf("top tier error = %v, want ErrBudgetInsufficient", err)
	}
	if stored, _ := budget.EvalState(top.EvalID); stored.Tier != 0 {
		t.Fatalf("failed allocation tier = %d, want 0", stored.Tier)
	}
}

func TestAllocateBudgetState(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 500, 1, 1)
	eval := beginEval(t, budget, "q-weekly")

	if _, err := budget.ExecuteQuery(eval.EvalID, nil); !errors.Is(err, impl.ErrEvalState) {
		t.Fatalf("execute before allocation error = %v, want ErrEvalState", err)
	}
	allocate(t, budget, eval.EvalID)
	if _, err := budget.AllocateBudget(eval.EvalID); !errors.Is(err, impl.ErrBudgetAllocated) {
		t.Fatalf("second allocation error = %v, want ErrBudgetAllocated", err)
	}
	if stored, _ := budget.EvalState(eval.EvalID); stored.State != impl.EvalAllocated || stored.Tier != 1 {
		t.Fatalf("stored evaluation = state %q tier %d, want allocated/1", stored.State, stored.Tier)
	}
}

func TestExecuteFullResultLevelZero(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 1500, 2, 1)
	eval := beginEval(t, budget, "q-weekly")
	allocate(t, budget, eval.EvalID)

	rows := []impl.SearchRow{
		{ID: "b", Score: 10, Freshness: 5, Bucket: "music"},
		{ID: "a", Score: 10, Freshness: 9, Bucket: "books"},
		{ID: "c", Score: 30, Freshness: 1, Bucket: "books"},
	}
	execution := execute(t, budget, eval.EvalID, rows)
	if execution.Level != impl.LevelFull {
		t.Fatalf("level = %d, want %d", execution.Level, impl.LevelFull)
	}
	if execution.Truncated {
		t.Fatalf("full result must not be truncated")
	}
	got := rowIDs(execution.Rows)
	want := []string{"c", "a", "b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row order = %v, want %v", got, want)
		}
	}
	if execution.Facets["books"] != 2 || execution.Facets["music"] != 1 {
		t.Fatalf("facets = %v, want books 2 music 1", execution.Facets)
	}
	if stored, _ := budget.EvalState(eval.EvalID); stored.State != impl.EvalExecuted || stored.RowCount != 3 {
		t.Fatalf("stored evaluation = state %q rows %d, want executed/3", stored.State, stored.RowCount)
	}
}

func TestExecuteFacetShortageLevelOne(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-facets", 1500, 2, 3)
	eval := beginEval(t, budget, "q-facets")
	allocate(t, budget, eval.EvalID)

	rows := []impl.SearchRow{
		{ID: "a", Score: 10, Freshness: 1, Bucket: "books"},
		{ID: "b", Score: 10, Freshness: 9, Bucket: "music"},
	}
	execution := execute(t, budget, eval.EvalID, rows)
	if execution.Level != impl.LevelNoFacets {
		t.Fatalf("level = %d, want %d", execution.Level, impl.LevelNoFacets)
	}
	if len(execution.Facets) != 0 {
		t.Fatalf("facets = %v, want empty at level 1", execution.Facets)
	}
	got := rowIDs(execution.Rows)
	if got[0] != "b" || got[1] != "a" {
		t.Fatalf("row order = %v, want score desc then freshness desc", got)
	}
	if stored, _ := budget.EvalState(eval.EvalID); stored.Level != impl.LevelNoFacets {
		t.Fatalf("stored level = %d, want %d", stored.Level, impl.LevelNoFacets)
	}
}

func TestExecuteSortShortageLevelTwo(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-sorted", 1500, 3, 1)
	eval := beginEval(t, budget, "q-sorted")
	allocate(t, budget, eval.EvalID)

	rows := []impl.SearchRow{
		{ID: "b", Score: 10, Freshness: 9, Bucket: "music"},
		{ID: "a", Score: 10, Freshness: 1, Bucket: "books"},
		{ID: "c", Score: 5, Freshness: 4, Bucket: "books"},
	}
	execution := execute(t, budget, eval.EvalID, rows)
	if execution.Level != impl.LevelReduced {
		t.Fatalf("level = %d, want %d", execution.Level, impl.LevelReduced)
	}
	if len(execution.Facets) != 0 {
		t.Fatalf("facets = %v, want empty at level 2", execution.Facets)
	}
	got := rowIDs(execution.Rows)
	want := []string{"a", "b", "c"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row order = %v, want %v (single field sort by score then id)", got, want)
		}
	}
	if stored, _ := budget.EvalState(eval.EvalID); stored.Level != impl.LevelReduced {
		t.Fatalf("stored level = %d, want %d", stored.Level, impl.LevelReduced)
	}
}

func TestExecuteRejectsRowsOverScanLimit(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 500, 1, 0)
	eval := beginEval(t, budget, "q-weekly")
	allocate(t, budget, eval.EvalID)

	rows := make([]impl.SearchRow, 1001)
	for i := range rows {
		rows[i] = impl.SearchRow{ID: "row", Score: i, Bucket: "all"}
	}
	if _, err := budget.ExecuteQuery(eval.EvalID, rows); !errors.Is(err, impl.ErrScanOverBudget) {
		t.Fatalf("over budget scan error = %v, want ErrScanOverBudget", err)
	}
	if stored, _ := budget.EvalState(eval.EvalID); stored.State != impl.EvalAllocated {
		t.Fatalf("evaluation state = %q, want still allocated", stored.State)
	}
}

func TestRecordDegradationNoSkip(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 500, 1, 1)
	eval := beginEval(t, budget, "q-weekly")
	allocate(t, budget, eval.EvalID)
	execute(t, budget, eval.EvalID, []impl.SearchRow{{ID: "a", Score: 1, Bucket: "all"}})

	if _, err := budget.RecordDegradation(eval.EvalID, 2); !errors.Is(err, impl.ErrLevelSkip) {
		t.Fatalf("skip level error = %v, want ErrLevelSkip", err)
	}
	degraded, err := budget.RecordDegradation(eval.EvalID, 1)
	if err != nil {
		t.Fatalf("RecordDegradation(1) failed: %v", err)
	}
	if degraded.Level != impl.LevelNoFacets {
		t.Fatalf("level after one step = %d, want 1", degraded.Level)
	}
	if _, err := budget.RecordDegradation(eval.EvalID, 1); !errors.Is(err, impl.ErrLevelConflict) {
		t.Fatalf("repeat level error = %v, want ErrLevelConflict", err)
	}
	if _, err := budget.RecordDegradation(eval.EvalID, 0); !errors.Is(err, impl.ErrLevelRegression) {
		t.Fatalf("regression error = %v, want ErrLevelRegression", err)
	}
	if step, ok := budget.Level(eval.EvalID); !ok || step != impl.LevelNoFacets {
		t.Fatalf("Level() = %d ok=%v, want 1", step, ok)
	}
}

func TestCompareDifferentLevelsIncomparable(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-full", 500, 1, 1)
	addQuery(t, budget, "q-dropped", 400, 1, 2)
	rows := []impl.SearchRow{{ID: "a", Score: 3, Freshness: 1, Bucket: "books"}}

	full := beginEval(t, budget, "q-full")
	allocate(t, budget, full.EvalID)
	execute(t, budget, full.EvalID, rows)
	settle(t, budget, full.EvalID, false)

	dropped := beginEval(t, budget, "q-dropped")
	allocate(t, budget, dropped.EvalID)
	execute(t, budget, dropped.EvalID, rows)
	settle(t, budget, dropped.EvalID, false)

	comparison, err := budget.Compare(full.EvalID, dropped.EvalID)
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	if comparison.Comparable {
		t.Fatalf("comparison across levels must not be comparable")
	}
	if comparison.Reason == "" {
		t.Fatalf("incomparable result must carry a reason")
	}
	if comparison.Equal {
		t.Fatalf("incomparable result must not be equal")
	}
}

func TestCompareSameLevelDiff(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-a", 500, 1, 1)
	addQuery(t, budget, "q-b", 500, 1, 1)

	left := beginEval(t, budget, "q-a")
	allocate(t, budget, left.EvalID)
	execute(t, budget, left.EvalID, []impl.SearchRow{
		{ID: "a", Score: 2, Bucket: "books"},
		{ID: "b", Score: 1, Bucket: "music"},
	})
	settle(t, budget, left.EvalID, false)

	right := beginEval(t, budget, "q-b")
	allocate(t, budget, right.EvalID)
	execute(t, budget, right.EvalID, []impl.SearchRow{
		{ID: "a", Score: 2, Bucket: "books"},
		{ID: "c", Score: 1, Bucket: "music"},
	})
	settle(t, budget, right.EvalID, false)

	comparison, err := budget.Compare(left.EvalID, right.EvalID)
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	if !comparison.Comparable {
		t.Fatalf("same level comparison must be comparable, reason=%q", comparison.Reason)
	}
	if comparison.Equal {
		t.Fatalf("different rows must not compare equal")
	}
	if comparison.Diff != 2 {
		t.Fatalf("diff = %d, want 2", comparison.Diff)
	}
}

func TestSettleTimeoutFails(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 500, 1, 1)
	eval := beginEval(t, budget, "q-weekly")
	allocate(t, budget, eval.EvalID)

	if _, err := budget.Settle(eval.EvalID, false); !errors.Is(err, impl.ErrEvalNotExecuted) {
		t.Fatalf("settle before execute error = %v, want ErrEvalNotExecuted", err)
	}
	execute(t, budget, eval.EvalID, []impl.SearchRow{{ID: "a", Score: 1, Bucket: "all"}})

	failed := settle(t, budget, eval.EvalID, true)
	if failed.State != impl.EvalFailed {
		t.Fatalf("timed out evaluation state = %q, want %q", failed.State, impl.EvalFailed)
	}
	if _, err := budget.Results(eval.EvalID); !errors.Is(err, impl.ErrEvalFailed) {
		t.Fatalf("results of failed evaluation error = %v, want ErrEvalFailed", err)
	}
	if _, err := budget.Settle(eval.EvalID, false); !errors.Is(err, impl.ErrEvalSettled) {
		t.Fatalf("second settle error = %v, want ErrEvalSettled", err)
	}

	other := beginEval(t, budget, "q-weekly")
	allocate(t, budget, other.EvalID)
	execute(t, budget, other.EvalID, []impl.SearchRow{{ID: "a", Score: 1, Bucket: "all"}})
	settle(t, budget, other.EvalID, false)
	if _, err := budget.Compare(eval.EvalID, other.EvalID); !errors.Is(err, impl.ErrEvalFailed) {
		t.Fatalf("compare against failed evaluation error = %v, want ErrEvalFailed", err)
	}
}

func TestSnapshotRestoreAndBudgetRemain(t *testing.T) {
	budget := newBudget()
	addQuery(t, budget, "q-weekly", 700, 1, 1)
	eval := beginEval(t, budget, "q-weekly")
	allocate(t, budget, eval.EvalID)
	execute(t, budget, eval.EvalID, []impl.SearchRow{
		{ID: "a", Score: 5, Bucket: "books"},
		{ID: "b", Score: 4, Bucket: "music"},
	})
	settle(t, budget, eval.EvalID, false)

	remain, err := budget.BudgetRemain(eval.EvalID)
	if err != nil {
		t.Fatalf("BudgetRemain failed: %v", err)
	}
	if remain != 300 {
		t.Fatalf("remaining scan budget = %d, want 300", remain)
	}

	data, err := budget.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBudget()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if level, ok := restored.Level(eval.EvalID); !ok || level != impl.LevelFull {
		t.Fatalf("restored level = %d ok=%v, want 0", level, ok)
	}
	rows, err := restored.Results(eval.EvalID)
	if err != nil {
		t.Fatalf("restored Results failed: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" {
		t.Fatalf("restored rows = %v, want a then b", rowIDs(rows))
	}
	if err := restored.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
