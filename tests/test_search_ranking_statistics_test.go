package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-10"
)

var searchBaseTime = time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC)

func newSearchModule() *impl.SearchRankingStatistics {
	return impl.NewSearchRankingStatistics(impl.SearchConfig{
		MaxStatItems:  2000,
		MaxSnapshots:  3,
		SnapshotTTL:   time.Hour,
		MaxSortFields: 4,
	})
}

func newSearchModuleWithLimit(maxItems int) *impl.SearchRankingStatistics {
	return impl.NewSearchRankingStatistics(impl.SearchConfig{
		MaxStatItems:  maxItems,
		MaxSnapshots:  3,
		SnapshotTTL:   time.Hour,
		MaxSortFields: 4,
	})
}

func mustRegisterStat(t *testing.T, module *impl.SearchRankingStatistics, item impl.StatisticItem) impl.StatisticItem {
	t.Helper()
	got, err := module.RegisterStatistic(item)
	if err != nil {
		t.Fatalf("RegisterStatistic(%q) failed: %v", item.DocumentID, err)
	}
	return got
}

func mustBuildSnapshot(t *testing.T, module *impl.SearchRankingStatistics) impl.RankingSnapshot {
	t.Helper()
	snapshot, err := module.BuildSnapshot()
	if err != nil {
		t.Fatalf("BuildSnapshot failed: %v", err)
	}
	return snapshot
}

func mustExecuteQuery(t *testing.T, module *impl.SearchRankingStatistics, query impl.RankingQuery) impl.QueryResult {
	t.Helper()
	result, err := module.ExecuteQuery(query)
	if err != nil {
		t.Fatalf("ExecuteQuery(%q) failed: %v", query.ID, err)
	}
	return result
}

func hitIDs(result impl.QueryResult) []string {
	out := make([]string, 0, len(result.Hits))
	for _, hit := range result.Hits {
		out = append(out, hit.DocumentID)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRegisterStatisticInitialState(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)

	item := mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", FallbackKey: "cat-a", Sales: 10})
	if item.DocumentID != "doc-1" || item.Sales != 10 {
		t.Fatalf("registered item = %+v, want doc-1 sales 10", item)
	}
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", FallbackKey: "cat-a", Sales: 20})
	if module.StatisticCount() != 1 {
		t.Fatalf("statistic count = %d, want 1", module.StatisticCount())
	}
	if _, err := module.RegisterStatistic(impl.StatisticItem{DocumentID: "", Sales: 1}); !errors.Is(err, impl.ErrInvalidDocumentID) {
		t.Fatalf("blank document error = %v, want ErrInvalidDocumentID", err)
	}
}

func TestRegisterStatisticLimit(t *testing.T) {
	module := newSearchModuleWithLimit(2)
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1"})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2"})
	if _, err := module.RegisterStatistic(impl.StatisticItem{DocumentID: "doc-3"}); !errors.Is(err, impl.ErrStatisticLimit) {
		t.Fatalf("third statistic error = %v, want ErrStatisticLimit", err)
	}
	if _, err := module.RegisterStatistic(impl.StatisticItem{DocumentID: "doc-1", Sales: 99}); err != nil {
		t.Fatalf("update existing statistic failed: %v", err)
	}
	if module.StatisticCount() != 2 {
		t.Fatalf("statistic count = %d, want 2", module.StatisticCount())
	}
}

func TestRefreshStatisticsAdvancesGeneration(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})

	written, err := module.RefreshStatistics([]impl.StatisticItem{
		{DocumentID: "doc-2", Sales: 20},
		{DocumentID: "doc-1", Sales: 30},
	})
	if err != nil {
		t.Fatalf("RefreshStatistics failed: %v", err)
	}
	if written != 2 || module.StatisticCount() != 2 {
		t.Fatalf("refresh written/count = %d/%d, want 2/2", written, module.StatisticCount())
	}
	snapshot := mustBuildSnapshot(t, module)
	if snapshot.Generation != 2 || snapshot.ItemCount != 2 {
		t.Fatalf("snapshot generation/count = %d/%d, want 2/2", snapshot.Generation, snapshot.ItemCount)
	}
	if _, err := module.RefreshStatistics([]impl.StatisticItem{{DocumentID: ""}}); !errors.Is(err, impl.ErrInvalidDocumentID) {
		t.Fatalf("blank refresh error = %v, want ErrInvalidDocumentID", err)
	}
	after := mustBuildSnapshot(t, module)
	if after.Generation != 2 {
		t.Fatalf("generation after rejected refresh = %d, want 2", after.Generation)
	}
	if _, err := module.RefreshStatistics([]impl.StatisticItem{{DocumentID: "x"}, {DocumentID: "x"}}); !errors.Is(err, impl.ErrDuplicateDocument) {
		t.Fatalf("duplicate batch error = %v, want ErrDuplicateDocument", err)
	}
}

func TestBuildSnapshotInitialState(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2", Sales: 20})

	snapshot := mustBuildSnapshot(t, module)
	if snapshot.ID != "snap-1" {
		t.Fatalf("snapshot id = %q, want snap-1", snapshot.ID)
	}
	if snapshot.State != impl.SnapshotStateActive || snapshot.Generation != 1 || snapshot.ItemCount != 2 {
		t.Fatalf("snapshot = %+v, want active generation 1 with 2 items", snapshot)
	}
	if !snapshot.BuiltAt.Equal(searchBaseTime) {
		t.Fatalf("built time = %v, want %v", snapshot.BuiltAt, searchBaseTime)
	}
	if !snapshot.ExpiresAt.Equal(searchBaseTime.Add(time.Hour)) {
		t.Fatalf("expires time = %v, want %v", snapshot.ExpiresAt, searchBaseTime.Add(time.Hour))
	}

	empty := newSearchModule()
	empty.SetNow(searchBaseTime)
	if _, err := empty.BuildSnapshot(); !errors.Is(err, impl.ErrNoStatistics) {
		t.Fatalf("empty snapshot error = %v, want ErrNoStatistics", err)
	}
}

func TestSnapshotRetentionKeepsNewest(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})

	for i := 0; i < 4; i++ {
		mustBuildSnapshot(t, module)
	}
	if _, ok := module.SnapshotInfo("snap-1"); ok {
		t.Fatal("oldest snapshot snap-1 still retained")
	}
	for i := 2; i <= 4; i++ {
		if _, ok := module.SnapshotInfo(fmt.Sprintf("snap-%d", i)); !ok {
			t.Fatalf("snapshot snap-%d not retained", i)
		}
	}
	current, ok := module.CurrentSnapshot()
	if !ok || current.ID != "snap-4" {
		t.Fatalf("current snapshot = %+v, want snap-4", current)
	}
}

func TestExecuteQueryStatisticsOrder(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10, Stock: 1})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2", Sales: 30, Stock: 5})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-3", Sales: 30, Stock: 3})
	snapshot := mustBuildSnapshot(t, module)

	result := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 2})
	if result.SnapshotID != snapshot.ID || result.Source != impl.RankingSourceStatistics || !result.Optimal {
		t.Fatalf("result metadata = %+v, want statistics source on snap-1", result)
	}
	if !equalStrings(hitIDs(result), []string{"doc-2", "doc-3"}) {
		t.Fatalf("sales order = %v, want [doc-2 doc-3]", hitIDs(result))
	}
	if len(result.Hits) != 2 || result.Hits[0].Rank != 1 || result.Hits[1].Rank != 2 {
		t.Fatalf("ranks = %+v, want 1,2", result.Hits)
	}
	if !result.FixedAt.Equal(searchBaseTime) {
		t.Fatalf("fixed time = %v, want %v", result.FixedAt, searchBaseTime)
	}

	stock := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-2", SortField: impl.SortByStock, Limit: 10})
	if !equalStrings(hitIDs(stock), []string{"doc-2", "doc-3", "doc-1"}) {
		t.Fatalf("stock order = %v, want [doc-2 doc-3 doc-1]", hitIDs(stock))
	}
}

func TestExecuteQueryValidation(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	mustBuildSnapshot(t, module)

	if _, err := module.ExecuteQuery(impl.RankingQuery{ID: "", SortField: impl.SortBySales, Limit: 1}); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank query error = %v, want ErrInvalidQuery", err)
	}
	if _, err := module.ExecuteQuery(impl.RankingQuery{ID: "q-bad", SortField: "price", Limit: 1}); !errors.Is(err, impl.ErrInvalidSortField) {
		t.Fatalf("bad sort field error = %v, want ErrInvalidSortField", err)
	}
	if _, err := module.ExecuteQuery(impl.RankingQuery{ID: "q-zero", SortField: impl.SortBySales, Limit: 0}); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero limit error = %v, want ErrInvalidLimit", err)
	}
	mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 1})
	if _, err := module.ExecuteQuery(impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 1}); !errors.Is(err, impl.ErrQueryExists) {
		t.Fatalf("duplicate query error = %v, want ErrQueryExists", err)
	}

	noSnapshot := newSearchModule()
	noSnapshot.SetNow(searchBaseTime)
	mustRegisterStat(t, noSnapshot, impl.StatisticItem{DocumentID: "doc-1"})
	if _, err := noSnapshot.ExecuteQuery(impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 1}); !errors.Is(err, impl.ErrNoSnapshot) {
		t.Fatalf("no snapshot error = %v, want ErrNoSnapshot", err)
	}
}

func TestExpiredSnapshotFallsBack(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", FallbackKey: "b", Sales: 100})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2", FallbackKey: "a", Sales: 10})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-3", FallbackKey: "a", Sales: 20})
	mustBuildSnapshot(t, module)

	module.SetNow(searchBaseTime.Add(2 * time.Hour))
	result := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-expired", SortField: impl.SortBySales, Limit: 10})
	if result.Source != impl.RankingSourceFallback || result.Optimal {
		t.Fatalf("expired source/optimal = %q/%v, want fallback/false", result.Source, result.Optimal)
	}
	if !equalStrings(hitIDs(result), []string{"doc-2", "doc-3", "doc-1"}) {
		t.Fatalf("fallback order = %v, want [doc-2 doc-3 doc-1]", hitIDs(result))
	}
	snapshot, ok := module.SnapshotInfo(result.SnapshotID)
	if !ok || snapshot.State != impl.SnapshotStateExpired {
		t.Fatalf("snapshot after expiry = %+v, want expired", snapshot)
	}
}

func TestFallbackOrderIsStable(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-c", FallbackKey: "z", Sales: 5})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-b", FallbackKey: "a", Sales: 9})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-a", FallbackKey: "a", Sales: 1})
	mustBuildSnapshot(t, module)
	module.SetNow(searchBaseTime.Add(90 * time.Minute))

	first := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-first", SortField: impl.SortBySales, Limit: 10})
	second := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-second", SortField: impl.SortBySales, Limit: 10})
	if first.SnapshotID != second.SnapshotID {
		t.Fatalf("snapshots = %q/%q, want same", first.SnapshotID, second.SnapshotID)
	}
	if !equalStrings(hitIDs(first), hitIDs(second)) {
		t.Fatalf("fallback orders differ: %v vs %v", hitIDs(first), hitIDs(second))
	}
	if !equalStrings(hitIDs(first), []string{"doc-a", "doc-b", "doc-c"}) {
		t.Fatalf("fallback order = %v, want [doc-a doc-b doc-c]", hitIDs(first))
	}
}

func TestRefreshDoesNotAffectExistingQuery(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 100})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2", Sales: 10})
	firstSnapshot := mustBuildSnapshot(t, module)
	first := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 2})

	if _, err := module.RefreshStatistics([]impl.StatisticItem{
		{DocumentID: "doc-1", Sales: 1},
		{DocumentID: "doc-2", Sales: 200},
	}); err != nil {
		t.Fatalf("RefreshStatistics failed: %v", err)
	}
	secondSnapshot := mustBuildSnapshot(t, module)
	second := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-2", SortField: impl.SortBySales, Limit: 2})

	if !equalStrings(hitIDs(first), []string{"doc-1", "doc-2"}) {
		t.Fatalf("existing query order = %v, want [doc-1 doc-2]", hitIDs(first))
	}
	if first.SnapshotID != firstSnapshot.ID || first.Source != impl.RankingSourceStatistics {
		t.Fatalf("existing query metadata = %+v, want snap-1 statistics", first)
	}
	if !equalStrings(hitIDs(second), []string{"doc-2", "doc-1"}) {
		t.Fatalf("new query order = %v, want [doc-2 doc-1]", hitIDs(second))
	}
	if second.SnapshotID != secondSnapshot.ID || secondSnapshot.ID == firstSnapshot.ID {
		t.Fatalf("new snapshot = %q, first = %q; want different", secondSnapshot.ID, firstSnapshot.ID)
	}
	info, ok := module.SnapshotInfo(firstSnapshot.ID)
	if !ok || info.State != impl.SnapshotStateActive {
		t.Fatalf("old snapshot after refresh = %+v, want active", info)
	}
}

func TestMarkFallback(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	snapshot := mustBuildSnapshot(t, module)

	marked, err := module.MarkFallback(snapshot.ID, "manual override")
	if err != nil {
		t.Fatalf("MarkFallback failed: %v", err)
	}
	if marked.State != impl.SnapshotStateExpired || marked.FallbackReason != "manual override" {
		t.Fatalf("marked snapshot = %+v, want expired with reason", marked)
	}
	result := mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 5})
	if result.Source != impl.RankingSourceFallback || result.Optimal {
		t.Fatalf("query after mark = %+v, want fallback", result)
	}
	if _, err := module.MarkFallback(snapshot.ID, "again"); !errors.Is(err, impl.ErrSnapshotState) {
		t.Fatalf("repeat mark error = %v, want ErrSnapshotState", err)
	}
	if _, err := module.MarkFallback("missing", "x"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown snapshot error = %v, want ErrSnapshotNotFound", err)
	}
}

func TestQuerySourceLookup(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	mustBuildSnapshot(t, module)
	mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-stats", SortField: impl.SortBySales, Limit: 1})

	source, ok := module.QuerySource("q-stats")
	if !ok || source != impl.RankingSourceStatistics {
		t.Fatalf("q-stats source = %q/%v, want statistics/true", source, ok)
	}
	if _, ok := module.QuerySource("missing"); ok {
		t.Fatal("unknown query reported a source")
	}

	module.SetNow(searchBaseTime.Add(3 * time.Hour))
	mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-fallback", SortField: impl.SortBySales, Limit: 1})
	source, ok = module.QuerySource("q-fallback")
	if !ok || source != impl.RankingSourceFallback {
		t.Fatalf("q-fallback source = %q/%v, want fallback/true", source, ok)
	}
}

func TestEvictSnapshots(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	first := mustBuildSnapshot(t, module)
	second := mustBuildSnapshot(t, module)
	if _, err := module.MarkFallback(first.ID, "stale"); err != nil {
		t.Fatalf("MarkFallback failed: %v", err)
	}

	evicted, err := module.EvictSnapshots()
	if err != nil {
		t.Fatalf("EvictSnapshots failed: %v", err)
	}
	if evicted != 1 {
		t.Fatalf("evicted = %d, want 1", evicted)
	}
	if _, ok := module.SnapshotInfo(first.ID); ok {
		t.Fatal("expired snapshot still present")
	}
	if _, ok := module.SnapshotInfo(second.ID); !ok {
		t.Fatal("active snapshot was evicted")
	}
	again, err := module.EvictSnapshots()
	if err != nil {
		t.Fatalf("second EvictSnapshots failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("second evicted = %d, want 0", again)
	}
}

func TestSnapshotRestoreRankingState(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-1", Sales: 10})
	mustRegisterStat(t, module, impl.StatisticItem{DocumentID: "doc-2", Sales: 20})
	snapshot := mustBuildSnapshot(t, module)
	mustExecuteQuery(t, module, impl.RankingQuery{ID: "q-1", SortField: impl.SortBySales, Limit: 2})

	data, err := module.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSearchModule()
	restored.SetNow(searchBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.StatisticCount() != 2 {
		t.Fatalf("restored statistic count = %d, want 2", restored.StatisticCount())
	}
	info, ok := restored.SnapshotInfo(snapshot.ID)
	if !ok || info.State != impl.SnapshotStateActive {
		t.Fatalf("restored snapshot = %+v, want active", info)
	}
	source, ok := restored.QuerySource("q-1")
	if !ok || source != impl.RankingSourceStatistics {
		t.Fatalf("restored query source = %q/%v, want statistics/true", source, ok)
	}
	next := mustExecuteQuery(t, restored, impl.RankingQuery{ID: "q-2", SortField: impl.SortBySales, Limit: 2})
	if next.SnapshotID != snapshot.ID || !equalStrings(hitIDs(next), []string{"doc-2", "doc-1"}) {
		t.Fatalf("restored query = %+v, want snap-1 order [doc-2 doc-1]", next)
	}
	if err := restored.Restore([]byte(`{"items":[{"document_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.SnapshotInfo(snapshot.ID); !ok {
		t.Fatal("snapshot lost after malformed restore")
	}
}

func TestConcurrentQueriesFixSameSnapshot(t *testing.T) {
	module := newSearchModule()
	module.SetNow(searchBaseTime)
	for i := 0; i < 20; i++ {
		mustRegisterStat(t, module, impl.StatisticItem{
			DocumentID: fmt.Sprintf("doc-%02d", i),
			Sales:      int64(100 - i),
		})
	}
	snapshot := mustBuildSnapshot(t, module)

	const workers = 10
	results := make([]impl.QueryResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = module.ExecuteQuery(impl.RankingQuery{
				ID:        fmt.Sprintf("q-%02d", idx),
				SortField: impl.SortBySales,
				Limit:     5,
			})
		}(i)
	}
	wg.Wait()

	want := []string{"doc-00", "doc-01", "doc-02", "doc-03", "doc-04"}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("query %d failed: %v", i, errs[i])
		}
		if results[i].SnapshotID != snapshot.ID || results[i].Source != impl.RankingSourceStatistics {
			t.Fatalf("query %d metadata = %+v, want snap-1 statistics", i, results[i])
		}
		if !equalStrings(hitIDs(results[i]), want) {
			t.Fatalf("query %d order = %v, want %v", i, hitIDs(results[i]), want)
		}
	}
}
