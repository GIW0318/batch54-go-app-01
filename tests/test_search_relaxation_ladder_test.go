package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-search-08"
)

func newLadder() *impl.SearchRelaxationLadder {
	return impl.NewSearchRelaxationLadder(impl.LadderConfig{
		MaxItemsPerClass: 3,
		MaxCandidates:    10000,
		ResultLimit:      10,
	})
}

func loadCatalog(t *testing.T, l *impl.SearchRelaxationLadder) {
	t.Helper()
	items := []impl.Candidate{
		{ID: "c1", Price: 120, Brand: "acme", Size: "M", StockLocation: "east"},
		{ID: "c2", Price: 180, Brand: "acme", Size: "L", StockLocation: "east"},
		{ID: "c3", Price: 250, Brand: "acme", Size: "M", StockLocation: "west"},
		{ID: "c4", Price: 150, Brand: "other", Size: "M", StockLocation: "east"},
		{ID: "c5", Price: 300, Brand: "other", Size: "L", StockLocation: "west"},
		{ID: "c6", Price: 90, Brand: "other", Size: "S", StockLocation: "west"},
	}
	if err := l.LoadCandidates(items); err != nil {
		t.Fatalf("LoadCandidates failed: %v", err)
	}
}

func zeroQuery() impl.Query {
	return impl.Query{
		ID:             "q-zero",
		PriceBands:     []impl.PriceBand{{Min: 100, Max: 150}},
		Brands:         []string{"acme"},
		Sizes:          []string{"S"},
		StockLocations: []string{"west"},
	}
}

func submitQuery(t *testing.T, l *impl.SearchRelaxationLadder, q impl.Query) impl.QueryState {
	t.Helper()
	state, err := l.SubmitQuery(q)
	if err != nil {
		t.Fatalf("SubmitQuery(%q) failed: %v", q.ID, err)
	}
	return state
}

func relaxNext(t *testing.T, l *impl.SearchRelaxationLadder, queryID string) impl.RelaxResult {
	t.Helper()
	result, err := l.RelaxNext(queryID)
	if err != nil {
		t.Fatalf("RelaxNext(%q) failed: %v", queryID, err)
	}
	return result
}

func TestSubmitQueryValidationAndIdempotent(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)

	nonzero := impl.Query{ID: "q-nonzero", PriceBands: []impl.PriceBand{{Min: 100, Max: 200}}}
	state := submitQuery(t, l, nonzero)
	if state.State != impl.QueryStateRaw {
		t.Fatalf("query state = %q, want %q", state.State, impl.QueryStateRaw)
	}
	if state.OriginalCount != 3 || state.ResultCount != 3 {
		t.Fatalf("query counts = %+v, want 3/3", state)
	}
	again := submitQuery(t, l, nonzero)
	if again.OriginalCount != 3 || again.State != impl.QueryStateRaw {
		t.Fatalf("idempotent submit = %+v", again)
	}
	if _, err := l.SubmitQuery(impl.Query{ID: " "}); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank query error = %v, want ErrInvalidQuery", err)
	}
	tooMany := impl.Query{ID: "q-wide", Brands: []string{"a", "b", "c", "d"}}
	if _, err := l.SubmitQuery(tooMany); !errors.Is(err, impl.ErrTooManyItems) {
		t.Fatalf("too many brands error = %v, want ErrTooManyItems", err)
	}
}

func TestLoadCandidatesLimits(t *testing.T) {
	l := impl.NewSearchRelaxationLadder(impl.LadderConfig{MaxItemsPerClass: 3, MaxCandidates: 2, ResultLimit: 10})
	three := []impl.Candidate{
		{ID: "c1", Price: 10, Brand: "a", Size: "M", StockLocation: "east"},
		{ID: "c2", Price: 20, Brand: "b", Size: "M", StockLocation: "east"},
		{ID: "c3", Price: 30, Brand: "c", Size: "M", StockLocation: "east"},
	}
	if err := l.LoadCandidates(three); !errors.Is(err, impl.ErrCandidateLimit) {
		t.Fatalf("oversized candidate set error = %v, want ErrCandidateLimit", err)
	}
	if got := l.CandidateCount(); got != 0 {
		t.Fatalf("candidate count after rejected load = %d, want 0", got)
	}
	duplicate := []impl.Candidate{
		{ID: "c1", Price: 10, Brand: "a", Size: "M", StockLocation: "east"},
		{ID: "c1", Price: 20, Brand: "b", Size: "L", StockLocation: "west"},
	}
	if err := l.LoadCandidates(duplicate); !errors.Is(err, impl.ErrInvalidCandidate) {
		t.Fatalf("duplicate candidate error = %v, want ErrInvalidCandidate", err)
	}
	if err := l.LoadCandidates(three[:2]); err != nil {
		t.Fatalf("LoadCandidates failed: %v", err)
	}
	if got := l.CandidateCount(); got != 2 {
		t.Fatalf("candidate count = %d, want 2", got)
	}
}

func TestNonZeroQueryNotRelaxable(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	q := impl.Query{ID: "q-nonzero", PriceBands: []impl.PriceBand{{Min: 100, Max: 200}}}
	submitQuery(t, l, q)

	zero, err := l.IsZeroResult("q-nonzero")
	if err != nil {
		t.Fatalf("IsZeroResult failed: %v", err)
	}
	if zero {
		t.Fatal("IsZeroResult = true, want false for a query with matches")
	}
	if _, err := l.RelaxNext("q-nonzero"); !errors.Is(err, impl.ErrNotZeroResult) {
		t.Fatalf("RelaxNext(non-zero) error = %v, want ErrNotZeroResult", err)
	}
	count, err := l.Count("q-nonzero")
	if err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("Count = %d, want 3", count)
	}
}

func TestZeroQueryLadderDefinition(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	state := submitQuery(t, l, zeroQuery())
	if state.State != impl.QueryStateZero || state.OriginalCount != 0 || state.ResultCount != 0 {
		t.Fatalf("zero query state = %+v", state)
	}
	zero, err := l.IsZeroResult("q-zero")
	if err != nil {
		t.Fatalf("IsZeroResult failed: %v", err)
	}
	if !zero {
		t.Fatal("IsZeroResult = false, want true")
	}

	steps, err := l.Ladder("q-zero")
	if err != nil {
		t.Fatalf("Ladder failed: %v", err)
	}
	if len(steps) != 4 {
		t.Fatalf("ladder length = %d, want 4", len(steps))
	}
	wantClasses := []string{impl.RelaxClassPrice, impl.RelaxClassBrand, impl.RelaxClassSize, impl.RelaxClassStock}
	for index, class := range wantClasses {
		if steps[index].Level != index+1 || steps[index].Class != class {
			t.Fatalf("step %d = %+v, want level %d class %s", index, steps[index], index+1, class)
		}
		if steps[index].State != impl.LevelStateUntried {
			t.Fatalf("step %d state = %q, want untried", index, steps[index].State)
		}
	}
}

func TestFirstLevelRelaxesOnlyPrice(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())

	result := relaxNext(t, l, "q-zero")
	if result.Level != 1 || result.Class != impl.RelaxClassPrice {
		t.Fatalf("first relaxation = level %d class %q, want 1/price", result.Level, result.Class)
	}
	if len(result.Items) != 1 || result.Items[0] != "100-150" {
		t.Fatalf("first relaxation items = %v, want [100-150]", result.Items)
	}
	if result.Hit {
		t.Fatal("first relaxation hit = true, want false")
	}
	if result.ResultCount != 0 || result.State != impl.QueryStateZero {
		t.Fatalf("first relaxation result = %+v", result)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != 1 || items[0].Class != impl.RelaxClassPrice || items[0].Level != 1 {
		t.Fatalf("relaxed items = %+v", items)
	}
}

func TestSecondLevelCumulativeAndHit(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())

	relaxNext(t, l, "q-zero")
	second := relaxNext(t, l, "q-zero")
	if second.Level != 2 || second.Class != impl.RelaxClassBrand {
		t.Fatalf("second relaxation = level %d class %q, want 2/brand", second.Level, second.Class)
	}
	if len(second.Items) != 1 || second.Items[0] != "acme" {
		t.Fatalf("second relaxation items = %v, want [acme]", second.Items)
	}
	if !second.Hit || second.ResultCount != 1 || second.State != impl.QueryStateRelaxed {
		t.Fatalf("second relaxation result = %+v", second)
	}
	count, err := l.Count("q-zero")
	if err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("Count = %d, want 1", count)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != 2 || items[0].Class != impl.RelaxClassPrice || items[1].Class != impl.RelaxClassBrand {
		t.Fatalf("relaxed items = %+v", items)
	}
	if _, err := l.RelaxNext("q-zero"); !errors.Is(err, impl.ErrLadderStopped) {
		t.Fatalf("relax after hit error = %v, want ErrLadderStopped", err)
	}
}

func TestThirdLevelRelaxesSize(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	q := impl.Query{
		ID:             "q-third",
		PriceBands:     []impl.PriceBand{{Min: 100, Max: 150}},
		Brands:         []string{"acme"},
		Sizes:          []string{"S"},
		StockLocations: []string{"east"},
	}
	submitQuery(t, l, q)

	relaxNext(t, l, "q-third")
	relaxNext(t, l, "q-third")
	third := relaxNext(t, l, "q-third")
	if third.Level != 3 || third.Class != impl.RelaxClassSize {
		t.Fatalf("third relaxation = level %d class %q, want 3/size", third.Level, third.Class)
	}
	if !third.Hit || third.ResultCount != 3 {
		t.Fatalf("third relaxation result = %+v, want hit with 3 results", third)
	}
	explanation, err := l.Explain("q-third")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explanation.State != impl.QueryStateRelaxed || explanation.FinalCount != 3 {
		t.Fatalf("explanation = %+v", explanation)
	}
}

func TestFourthLevelRelaxesStockLocation(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	q := impl.Query{
		ID:             "q-fourth",
		PriceBands:     []impl.PriceBand{{Min: 100, Max: 150}},
		Brands:         []string{"acme"},
		Sizes:          []string{"XL"},
		StockLocations: []string{"north"},
	}
	submitQuery(t, l, q)

	for i := 0; i < 3; i++ {
		result := relaxNext(t, l, "q-fourth")
		if result.Hit {
			t.Fatalf("relaxation %d hit early: %+v", i+1, result)
		}
	}
	fourth := relaxNext(t, l, "q-fourth")
	if fourth.Level != 4 || fourth.Class != impl.RelaxClassStock {
		t.Fatalf("fourth relaxation = level %d class %q, want 4/stock_location", fourth.Level, fourth.Class)
	}
	if !fourth.Hit || fourth.ResultCount != 6 {
		t.Fatalf("fourth relaxation result = %+v, want hit with 6 results", fourth)
	}
}

func TestExhaustionOnEmptyCandidateSet(t *testing.T) {
	l := newLadder()
	if err := l.LoadCandidates(nil); err != nil {
		t.Fatalf("LoadCandidates(nil) failed: %v", err)
	}
	submitQuery(t, l, zeroQuery())

	var last impl.RelaxResult
	for i := 0; i < 4; i++ {
		last = relaxNext(t, l, "q-zero")
	}
	if last.Hit {
		t.Fatal("last relaxation hit = true, want false")
	}
	if last.State != impl.QueryStateExhausted || last.ResultCount != 0 {
		t.Fatalf("last relaxation = %+v, want exhausted with zero results", last)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("relaxed item count = %d, want 4", len(items))
	}
	explanation, err := l.Explain("q-zero")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explanation.State != impl.QueryStateExhausted || len(explanation.Steps) != 4 {
		t.Fatalf("explanation = %+v", explanation)
	}
	if _, err := l.RelaxNext("q-zero"); !errors.Is(err, impl.ErrLadderExhausted) {
		t.Fatalf("relax after exhaustion error = %v, want ErrLadderExhausted", err)
	}
}

func TestRevertLastLevel(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())
	relaxNext(t, l, "q-zero")

	state, err := l.RevertLevel("q-zero")
	if err != nil {
		t.Fatalf("RevertLevel failed: %v", err)
	}
	if state.State != impl.QueryStateZero {
		t.Fatalf("state after revert = %q, want zero", state.State)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("relaxed items after revert = %+v, want empty", items)
	}
	steps, err := l.Ladder("q-zero")
	if err != nil {
		t.Fatalf("Ladder failed: %v", err)
	}
	if steps[0].State != impl.LevelStateReverted {
		t.Fatalf("level one state = %q, want reverted", steps[0].State)
	}
	again := relaxNext(t, l, "q-zero")
	if again.Level != 1 || again.Class != impl.RelaxClassPrice {
		t.Fatalf("relax after revert = %+v, want level 1 price again", again)
	}
}

func TestRevertWithoutRelaxedLevel(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())

	if _, err := l.RevertLevel("q-zero"); !errors.Is(err, impl.ErrNothingToRevert) {
		t.Fatalf("revert before relax error = %v, want ErrNothingToRevert", err)
	}
	steps, err := l.Ladder("q-zero")
	if err != nil {
		t.Fatalf("Ladder failed: %v", err)
	}
	if steps[0].State != impl.LevelStateUntried {
		t.Fatalf("level one state = %q, want untried", steps[0].State)
	}
}

func TestResetLadderAfterHit(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())
	relaxNext(t, l, "q-zero")
	if second := relaxNext(t, l, "q-zero"); !second.Hit {
		t.Fatalf("second relaxation = %+v, want hit", second)
	}

	state, err := l.ResetLadder("q-zero")
	if err != nil {
		t.Fatalf("ResetLadder failed: %v", err)
	}
	if state.State != impl.QueryStateZero || state.ResultCount != 0 {
		t.Fatalf("state after reset = %+v", state)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("relaxed items after reset = %+v, want empty", items)
	}
	steps, err := l.Ladder("q-zero")
	if err != nil {
		t.Fatalf("Ladder failed: %v", err)
	}
	for _, step := range steps {
		if step.State != impl.LevelStateUntried {
			t.Fatalf("step after reset = %+v, want untried", step)
		}
	}
}

func TestExplainMatchesLadder(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	submitQuery(t, l, zeroQuery())
	relaxNext(t, l, "q-zero")
	relaxNext(t, l, "q-zero")

	explanation, err := l.Explain("q-zero")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explanation.QueryID != "q-zero" || explanation.State != impl.QueryStateRelaxed {
		t.Fatalf("explanation = %+v", explanation)
	}
	if explanation.OriginalCount != 0 || explanation.FinalCount != 1 {
		t.Fatalf("explanation counts = %d/%d, want 0/1", explanation.OriginalCount, explanation.FinalCount)
	}
	if len(explanation.Steps) != 4 {
		t.Fatalf("explanation step count = %d, want 4", len(explanation.Steps))
	}
	if explanation.Steps[0].Class != impl.RelaxClassPrice || explanation.Steps[1].Class != impl.RelaxClassBrand {
		t.Fatalf("explanation step classes = %q/%q", explanation.Steps[0].Class, explanation.Steps[1].Class)
	}
	if explanation.Steps[2].State != impl.LevelStateUntried {
		t.Fatalf("third step state = %q, want untried", explanation.Steps[2].State)
	}
	if len(explanation.RelaxedItems) != 2 {
		t.Fatalf("explanation relaxed items = %+v", explanation.RelaxedItems)
	}
	items, err := l.RelaxedItems("q-zero")
	if err != nil {
		t.Fatalf("RelaxedItems failed: %v", err)
	}
	if len(items) != len(explanation.RelaxedItems) {
		t.Fatalf("relaxed items differ: %+v vs %+v", items, explanation.RelaxedItems)
	}
}

func TestResultsWithinLimit(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)
	q := impl.Query{
		ID:             "q-fourth",
		PriceBands:     []impl.PriceBand{{Min: 100, Max: 150}},
		Brands:         []string{"acme"},
		Sizes:          []string{"XL"},
		StockLocations: []string{"north"},
	}
	submitQuery(t, l, q)
	for i := 0; i < 4; i++ {
		relaxNext(t, l, "q-fourth")
	}

	count, err := l.Count("q-fourth")
	if err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if count != 6 {
		t.Fatalf("Count = %d, want 6", count)
	}
	results, err := l.Results("q-fourth")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}
	if len(results) != 6 {
		t.Fatalf("result length = %d, want 6", len(results))
	}
}

func TestUnknownQueryErrors(t *testing.T) {
	l := newLadder()
	loadCatalog(t, l)

	if _, err := l.Query("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("Query error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.IsZeroResult("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("IsZeroResult error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.Ladder("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("Ladder error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.RelaxNext("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("RelaxNext error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.RevertLevel("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("RevertLevel error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.Explain("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("Explain error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.Count("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("Count error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.Results("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("Results error = %v, want ErrQueryNotFound", err)
	}
	if _, err := l.ResetLadder("q-missing"); !errors.Is(err, impl.ErrQueryNotFound) {
		t.Fatalf("ResetLadder error = %v, want ErrQueryNotFound", err)
	}
}
