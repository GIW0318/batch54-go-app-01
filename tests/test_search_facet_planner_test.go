package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch54-go-app-search-01"
)

func newPlanner(maxFacets, maxValues, retained int) *impl.SearchFacetPlanner {
	return impl.NewSearchFacetPlanner(impl.FacetConfig{
		MaxFacets:         maxFacets,
		MaxValuesPerFacet: maxValues,
		RetainedVersions:  retained,
	})
}

func catalogPlanner(t *testing.T) *impl.SearchFacetPlanner {
	t.Helper()
	p := newPlanner(8, 8, 5)
	mustRegisterFacet(t, p, "brand",
		impl.FacetValue{Value: "甲", ItemIDs: []string{"i1", "i2"}},
		impl.FacetValue{Value: "乙", ItemIDs: []string{"i2", "i3"}},
		impl.FacetValue{Value: "丙", ItemIDs: []string{"i2"}},
	)
	mustRegisterFacet(t, p, "price",
		impl.FacetValue{Value: "low", ItemIDs: []string{"i1", "i3"}},
		impl.FacetValue{Value: "high", ItemIDs: []string{"i2"}},
		impl.FacetValue{Value: "mid", ItemIDs: []string{"i3"}},
	)
	mustRegisterFacet(t, p, "color",
		impl.FacetValue{Value: "red", ItemIDs: []string{"i1"}},
		impl.FacetValue{Value: "blue", ItemIDs: []string{"i3"}},
	)
	return p
}

func mustRegisterFacet(t *testing.T, p *impl.SearchFacetPlanner, name string, values ...impl.FacetValue) impl.FacetInfo {
	t.Helper()
	info, err := p.RegisterFacet(impl.FacetSpec{Name: name, Values: values})
	if err != nil {
		t.Fatalf("RegisterFacet(%q) failed: %v", name, err)
	}
	return info
}

func mustSelect(t *testing.T, p *impl.SearchFacetPlanner, facet string, values ...string) impl.SelectionState {
	t.Helper()
	state, err := p.Select(facet, values)
	if err != nil {
		t.Fatalf("Select(%q, %v) failed: %v", facet, values, err)
	}
	return state
}

func mustCounts(t *testing.T, p *impl.SearchFacetPlanner) impl.FacetCounts {
	t.Helper()
	counts, err := p.ComputeCounts()
	if err != nil {
		t.Fatalf("ComputeCounts failed: %v", err)
	}
	return counts
}

func mustResult(t *testing.T, p *impl.SearchFacetPlanner) impl.SearchResult {
	t.Helper()
	result, err := p.Query()
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	return result
}

func countOf(t *testing.T, counts impl.FacetCounts, facet, value string) int {
	t.Helper()
	for _, entry := range counts.Entries {
		if entry.Facet == facet && entry.Value == value {
			return entry.Count
		}
	}
	t.Fatalf("count for %s/%s missing from %+v", facet, value, counts.Entries)
	return -1
}

func TestRegisterFacetValidation(t *testing.T) {
	p := newPlanner(2, 3, 5)

	info := mustRegisterFacet(t, p, "brand",
		impl.FacetValue{Value: "甲", ItemIDs: []string{"i1"}},
		impl.FacetValue{Value: "乙", ItemIDs: []string{"i2"}},
	)
	if info.Name != "brand" || len(info.Values) != 2 || info.Values[0] != "甲" || info.Values[1] != "乙" {
		t.Fatalf("registered facet info = %+v, want brand [甲 乙]", info)
	}
	if _, err := p.RegisterFacet(impl.FacetSpec{Name: "brand", Values: []impl.FacetValue{{Value: "甲"}}}); !errors.Is(err, impl.ErrFacetExists) {
		t.Fatalf("duplicate facet error = %v, want ErrFacetExists", err)
	}
	if _, err := p.RegisterFacet(impl.FacetSpec{Name: "  ", Values: []impl.FacetValue{{Value: "甲"}}}); !errors.Is(err, impl.ErrInvalidFacet) {
		t.Fatalf("blank facet error = %v, want ErrInvalidFacet", err)
	}
	if _, err := p.RegisterFacet(impl.FacetSpec{Name: "dup", Values: []impl.FacetValue{{Value: "甲"}, {Value: "甲"}}}); !errors.Is(err, impl.ErrDuplicateValue) {
		t.Fatalf("duplicate value error = %v, want ErrDuplicateValue", err)
	}
	mustRegisterFacet(t, p, "price", impl.FacetValue{Value: "low", ItemIDs: []string{"i1"}})
	if _, err := p.RegisterFacet(impl.FacetSpec{Name: "color", Values: []impl.FacetValue{{Value: "red"}}}); !errors.Is(err, impl.ErrFacetLimit) {
		t.Fatalf("third facet error = %v, want ErrFacetLimit", err)
	}
}

func TestFacetValueLimit(t *testing.T) {
	p := newPlanner(4, 2, 5)

	if _, err := p.RegisterFacet(impl.FacetSpec{Name: "price", Values: []impl.FacetValue{
		{Value: "low"}, {Value: "mid"}, {Value: "high"},
	}}); !errors.Is(err, impl.ErrValueLimit) {
		t.Fatalf("three value facet error = %v, want ErrValueLimit", err)
	}
	mustRegisterFacet(t, p, "price",
		impl.FacetValue{Value: "low", ItemIDs: []string{"i1"}},
		impl.FacetValue{Value: "high", ItemIDs: []string{"i2"}},
	)
	if got := len(p.Facets()); got != 1 {
		t.Fatalf("facet count = %d, want 1", got)
	}
}

func TestSelectVersionSemantics(t *testing.T) {
	p := catalogPlanner(t)
	if version := p.SelectionVersion(); version != 0 {
		t.Fatalf("initial version = %d, want 0", version)
	}

	state := mustSelect(t, p, "brand", "甲")
	if state.Version != 1 || len(state.Values) != 1 || state.Values[0] != "甲" {
		t.Fatalf("first selection state = %+v, want version 1 value 甲", state)
	}
	if version := p.SelectionVersion(); version != 1 {
		t.Fatalf("version after select = %d, want 1", version)
	}
	state = mustSelect(t, p, "brand", "甲")
	if state.Version != 1 || p.SelectionVersion() != 1 {
		t.Fatalf("repeated selection version = %d/%d, want 1/1", state.Version, p.SelectionVersion())
	}
	state = mustSelect(t, p, "brand", "甲", "乙")
	if state.Version != 2 || len(state.Values) != 2 {
		t.Fatalf("multi selection state = %+v, want version 2 with two values", state)
	}
	if _, err := p.Select("missing", []string{"甲"}); !errors.Is(err, impl.ErrFacetNotFound) {
		t.Fatalf("unknown facet error = %v, want ErrFacetNotFound", err)
	}
	if _, err := p.Select("brand", []string{"丙"}); !errors.Is(err, impl.ErrUnknownValue) {
		t.Fatalf("unknown value error = %v, want ErrUnknownValue", err)
	}
	if version := p.SelectionVersion(); version != 2 {
		t.Fatalf("version after rejected selections = %d, want 2", version)
	}
}

func TestWithinFacetUnion(t *testing.T) {
	p := catalogPlanner(t)

	mustSelect(t, p, "brand", "甲", "乙")
	result := mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i2", "i3"}) {
		t.Fatalf("brand union result = %v, want [i1 i2 i3]", result.ItemIDs)
	}
	mustSelect(t, p, "price", "low")
	result = mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i3"}) || result.Total != 2 {
		t.Fatalf("union plus price result = %v total %d, want [i1 i3] total 2", result.ItemIDs, result.Total)
	}
}

func TestAcrossFacetIntersection(t *testing.T) {
	p := catalogPlanner(t)

	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "high")
	result := mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i2"}) || result.Total != 1 {
		t.Fatalf("intersection result = %v total %d, want [i2] total 1", result.ItemIDs, result.Total)
	}
	mustSelect(t, p, "price", "high", "low")
	result = mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i2"}) {
		t.Fatalf("cross facet union result = %v, want [i1 i2]", result.ItemIDs)
	}
}

func TestFacetCountsExcludeSelf(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")

	counts := mustCounts(t, p)
	if got := countOf(t, counts, "brand", "甲"); got != 2 {
		t.Fatalf("brand/甲 count = %d, want 2 (self selection excluded)", got)
	}
	if got := countOf(t, counts, "brand", "乙"); got != 2 {
		t.Fatalf("brand/乙 count = %d, want 2", got)
	}
	if got := countOf(t, counts, "price", "low"); got != 1 {
		t.Fatalf("price/low count = %d, want 1", got)
	}
	if got := countOf(t, counts, "price", "high"); got != 1 {
		t.Fatalf("price/high count = %d, want 1", got)
	}
	if got := countOf(t, counts, "color", "red"); got != 1 {
		t.Fatalf("color/red count = %d, want 1", got)
	}
	if got := countOf(t, counts, "color", "blue"); got != 0 {
		t.Fatalf("color/blue count = %d, want 0", got)
	}
}

func TestResultSortedAndTotal(t *testing.T) {
	p := catalogPlanner(t)

	result := mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i2", "i3"}) || result.Total != 3 {
		t.Fatalf("unfiltered result = %v total %d, want [i1 i2 i3] total 3", result.ItemIDs, result.Total)
	}
	if result.Version != 0 {
		t.Fatalf("unfiltered result version = %d, want 0", result.Version)
	}
	mustSelect(t, p, "brand", "乙")
	result = mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i2", "i3"}) || result.Total != 2 {
		t.Fatalf("brand 乙 result = %v total %d, want [i2 i3] total 2", result.ItemIDs, result.Total)
	}
}

func TestQueryWithCountsSameVersion(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "low")

	view, err := p.QueryWithCounts()
	if err != nil {
		t.Fatalf("QueryWithCounts failed: %v", err)
	}
	if view.Version != 2 || view.Result.Version != 2 || view.Counts.Version != 2 {
		t.Fatalf("view versions = %d/%d/%d, want 2/2/2", view.Version, view.Result.Version, view.Counts.Version)
	}
	if len(view.Counts.Entries) != 8 {
		t.Fatalf("count entries = %d, want 8", len(view.Counts.Entries))
	}
	wantOrder := []struct{ facet, value string }{
		{"brand", "甲"}, {"brand", "乙"}, {"brand", "丙"},
		{"price", "low"}, {"price", "high"}, {"price", "mid"},
		{"color", "red"}, {"color", "blue"},
	}
	for i, want := range wantOrder {
		entry := view.Counts.Entries[i]
		if entry.Facet != want.facet || entry.Value != want.value {
			t.Fatalf("entry %d = %s/%s, want %s/%s", i, entry.Facet, entry.Value, want.facet, want.value)
		}
	}
	if countOf(t, view.Counts, "brand", "甲") != 1 || countOf(t, view.Counts, "price", "low") != 1 {
		t.Fatalf("selected facet counts = %+v, want brand/甲 1 and price/low 1", view.Counts.Entries)
	}
}

func TestJoinVersionConflict(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	staleCounts := mustCounts(t, p)
	mustSelect(t, p, "price", "low")

	result := mustResult(t, p)
	if result.Version != 2 {
		t.Fatalf("result version = %d, want 2", result.Version)
	}
	if _, err := p.Join(result, staleCounts); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("cross version join error = %v, want ErrVersionConflict", err)
	}
	view, err := p.QueryWithCounts()
	if err != nil {
		t.Fatalf("QueryWithCounts failed: %v", err)
	}
	joined, err := p.Join(view.Result, view.Counts)
	if err != nil {
		t.Fatalf("same version join failed: %v", err)
	}
	if joined.Version != 2 || !reflect.DeepEqual(joined.Result.ItemIDs, []string{"i1"}) {
		t.Fatalf("joined view = %+v, want version 2 result [i1]", joined)
	}
}

func TestCountSnapshotRetention(t *testing.T) {
	p := newPlanner(8, 8, 2)
	mustRegisterFacet(t, p, "brand",
		impl.FacetValue{Value: "甲", ItemIDs: []string{"i1"}},
		impl.FacetValue{Value: "乙", ItemIDs: []string{"i2"}},
		impl.FacetValue{Value: "丙", ItemIDs: []string{"i3"}},
	)
	mustSelect(t, p, "brand", "甲")
	mustCounts(t, p)
	mustSelect(t, p, "brand", "乙")
	mustCounts(t, p)
	mustSelect(t, p, "brand", "甲")
	mustCounts(t, p)
	mustSelect(t, p, "brand", "甲", "乙")
	mustCounts(t, p)

	versions := p.CountVersions()
	if !reflect.DeepEqual(versions, []int{4, 3}) {
		t.Fatalf("retained versions = %v, want [4 3]", versions)
	}
	if _, ok := p.CountsAt(3); !ok {
		t.Fatal("counts at version 3 not retained")
	}
	if _, ok := p.CountsAt(1); ok {
		t.Fatal("counts at version 1 still retained")
	}
}

func TestClearFacetVersions(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	if version := p.SelectionVersion(); version != 1 {
		t.Fatalf("version after select = %d, want 1", version)
	}

	if err := p.ClearFacet("brand"); err != nil {
		t.Fatalf("ClearFacet failed: %v", err)
	}
	if version := p.SelectionVersion(); version != 2 {
		t.Fatalf("version after clear = %d, want 2", version)
	}
	if len(p.Selections()) != 0 {
		t.Fatalf("selections after clear = %+v, want empty", p.Selections())
	}
	if err := p.ClearFacet("brand"); err != nil {
		t.Fatalf("ClearFacet on empty facet failed: %v", err)
	}
	if version := p.SelectionVersion(); version != 2 {
		t.Fatalf("version after empty clear = %d, want 2", version)
	}
	if err := p.ClearFacet("missing"); !errors.Is(err, impl.ErrFacetNotFound) {
		t.Fatalf("ClearFacet unknown error = %v, want ErrFacetNotFound", err)
	}

	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "low")
	if version := p.SelectionVersion(); version != 4 {
		t.Fatalf("version before ClearAll = %d, want 4", version)
	}
	if err := p.ClearAll(); err != nil {
		t.Fatalf("ClearAll failed: %v", err)
	}
	if version := p.SelectionVersion(); version != 5 {
		t.Fatalf("version after ClearAll = %d, want 5", version)
	}
	if len(p.Selections()) != 0 {
		t.Fatalf("selections after ClearAll = %+v, want empty", p.Selections())
	}
}

func TestRetireFacet(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "low")

	if err := p.RetireFacet("price"); err != nil {
		t.Fatalf("RetireFacet failed: %v", err)
	}
	if version := p.SelectionVersion(); version != 3 {
		t.Fatalf("version after retire = %d, want 3", version)
	}
	var retired bool
	for _, info := range p.Facets() {
		if info.Name == "price" {
			retired = info.Retired
		}
	}
	if !retired {
		t.Fatal("retired facet still reported as active")
	}
	counts := mustCounts(t, p)
	for _, entry := range counts.Entries {
		if entry.Facet == "price" {
			t.Fatalf("retired facet still in counts: %+v", entry)
		}
	}
	result := mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i2"}) {
		t.Fatalf("result after retire = %v, want [i1 i2]", result.ItemIDs)
	}
	if err := p.RetireFacet("missing"); !errors.Is(err, impl.ErrFacetNotFound) {
		t.Fatalf("retire unknown facet error = %v, want ErrFacetNotFound", err)
	}
}

func TestExplainCounts(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "low")

	explanation, err := p.ExplainCounts("brand")
	if err != nil {
		t.Fatalf("ExplainCounts failed: %v", err)
	}
	if explanation.Facet != "brand" || explanation.Version != 2 {
		t.Fatalf("explanation = %+v, want facet brand version 2", explanation)
	}
	if explanation.Excluded != "brand" {
		t.Fatalf("explanation excluded = %q, want brand", explanation.Excluded)
	}
	if !reflect.DeepEqual(explanation.Kept, []string{"price"}) {
		t.Fatalf("explanation kept = %v, want [price]", explanation.Kept)
	}
	if len(explanation.Steps) == 0 {
		t.Fatal("explanation has no steps")
	}
	if _, err := p.ExplainCounts("missing"); !errors.Is(err, impl.ErrFacetNotFound) {
		t.Fatalf("explain unknown facet error = %v, want ErrFacetNotFound", err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")
	mustSelect(t, p, "price", "low")
	mustCounts(t, p)
	mustSelect(t, p, "color", "red")
	mustCounts(t, p)

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(8, 8, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.SelectionVersion() != p.SelectionVersion() {
		t.Fatalf("restored version = %d, want %d", restored.SelectionVersion(), p.SelectionVersion())
	}
	original := mustResult(t, p)
	after := mustResult(t, restored)
	if !reflect.DeepEqual(original, after) {
		t.Fatalf("restored result = %+v, want %+v", after, original)
	}
	originalCounts := mustCounts(t, p)
	afterCounts := mustCounts(t, restored)
	if !reflect.DeepEqual(originalCounts, afterCounts) {
		t.Fatalf("restored counts = %+v, want %+v", afterCounts, originalCounts)
	}
	state := mustSelect(t, restored, "brand", "乙")
	if state.Version != 4 {
		t.Fatalf("version after restore and select = %d, want 4", state.Version)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := catalogPlanner(t)
	mustSelect(t, p, "brand", "甲")

	if err := p.Restore([]byte(`{"facets":[{"name":"brand","values":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if version := p.SelectionVersion(); version != 1 {
		t.Fatalf("version after malformed restore = %d, want 1", version)
	}
	result := mustResult(t, p)
	if !reflect.DeepEqual(result.ItemIDs, []string{"i1", "i2"}) {
		t.Fatalf("result after malformed restore = %v, want [i1 i2]", result.ItemIDs)
	}
}
