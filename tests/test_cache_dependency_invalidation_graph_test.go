package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-05"
)

var graphBaseTime = time.Date(2026, 7, 13, 10, 0, 0, 0, time.UTC)

func newGraph(cfg impl.DependencyConfig) *impl.CacheDependencyInvalidationGraph {
	if cfg.MaxDepth == 0 {
		cfg.MaxDepth = 8
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 64
	}
	if cfg.MaxDependencies == 0 {
		cfg.MaxDependencies = 8
	}
	g := impl.NewCacheDependencyInvalidationGraph(cfg)
	g.SetNow(graphBaseTime)
	return g
}

func putEntryOK(t *testing.T, g *impl.CacheDependencyInvalidationGraph, key, value string) impl.CacheEntry {
	t.Helper()
	entry, err := g.PutEntry(key, value)
	if err != nil {
		t.Fatalf("PutEntry(%q,%q) failed: %v", key, value, err)
	}
	return entry
}

func setDependenciesOK(t *testing.T, g *impl.CacheDependencyInvalidationGraph, key string, deps []string) impl.DependencyInfo {
	t.Helper()
	info, err := g.SetDependencies(key, deps)
	if err != nil {
		t.Fatalf("SetDependencies(%q,%v) failed: %v", key, deps, err)
	}
	return info
}

func invalidateOK(t *testing.T, g *impl.CacheDependencyInvalidationGraph, key string) impl.InvalidateResult {
	t.Helper()
	res, err := g.Invalidate(key)
	if err != nil {
		t.Fatalf("Invalidate(%q) failed: %v", key, err)
	}
	return res
}

func invalidateBatchOK(t *testing.T, g *impl.CacheDependencyInvalidationGraph, keys []string) impl.BatchResult {
	t.Helper()
	res, err := g.InvalidateBatch(keys)
	if err != nil {
		t.Fatalf("InvalidateBatch(%v) failed: %v", keys, err)
	}
	return res
}

func TestPutEntryStoresValidRecord(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})

	if _, err := g.PutEntry("   ", "value"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := g.PutEntry("k-1", "  "); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank value error = %v, want ErrInvalidValue", err)
	}

	putEntryOK(t, g, "k-2", "beta")
	entry := putEntryOK(t, g, "k-1", "alpha")
	if entry.State != impl.EntryValid || entry.Value != "alpha" {
		t.Fatalf("stored entry = %+v, want valid alpha", entry)
	}
	if !entry.StoredAt.Equal(graphBaseTime) {
		t.Fatalf("StoredAt = %v, want %v", entry.StoredAt, graphBaseTime)
	}
	if !entry.InvalidatedAt.IsZero() || entry.InvalidatedBy != "" {
		t.Fatalf("fresh entry carries invalidation data: %+v", entry)
	}
	if _, ok := g.Entry("k-1"); !ok {
		t.Fatal("Entry(k-1) missed a valid record")
	}
	if _, ok := g.Entry("k-missing"); ok {
		t.Fatal("Entry(k-missing) reported a record that was never stored")
	}
	if _, ok := g.EntryState("k-missing"); ok {
		t.Fatal("EntryState(k-missing) reported a record that was never stored")
	}
	entries := g.Entries()
	if len(entries) != 2 || entries[0].Key != "k-1" || entries[1].Key != "k-2" {
		t.Fatalf("Entries = %+v, want k-1 then k-2", entries)
	}
	if stats := g.Stats(); stats.ValidEntries != 2 || stats.InvalidEntries != 0 {
		t.Fatalf("stats after puts = %+v, want 2 valid entries", stats)
	}
}

func TestPutEntryEnforcesEntryLimit(t *testing.T) {
	g := newGraph(impl.DependencyConfig{MaxEntries: 2})
	putEntryOK(t, g, "k-1", "one")
	putEntryOK(t, g, "k-2", "two")

	if _, err := g.PutEntry("k-3", "three"); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("over entry limit error = %v, want ErrEntryLimit", err)
	}
	putEntryOK(t, g, "k-1", "one-updated")
	entries := g.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries after refused put = %d, want 2", len(entries))
	}
	if entry, ok := g.Entry("k-1"); !ok || entry.Value != "one-updated" {
		t.Fatalf("entry after replacement = %+v, want updated value", entry)
	}
}

func TestSetDependenciesRejectsCycles(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	setDependenciesOK(t, g, "b", []string{"a"})
	setDependenciesOK(t, g, "c", []string{"b"})

	if _, err := g.SetDependencies("a", []string{"c"}); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("cross-key cycle error = %v, want ErrDependencyCycle", err)
	}
	deps, err := g.Dependencies("a")
	if err != nil {
		t.Fatalf("Dependencies(a) failed after rejected cycle: %v", err)
	}
	if len(deps) != 0 {
		t.Fatalf("dependencies of a after rejected cycle = %v, want none", deps)
	}
	if depth, err := g.Depth("a"); err != nil || depth != 0 {
		t.Fatalf("Depth(a) = %d/%v after rejected cycle, want 0", depth, err)
	}
	if _, err := g.SetDependencies("a", []string{"a"}); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("self dependency error = %v, want ErrDependencyCycle", err)
	}
	if stats := g.Stats(); stats.Edges != 2 {
		t.Fatalf("edges after rejected cycles = %d, want 2", stats.Edges)
	}
}

func TestSetDependenciesEnforcesDepthLimit(t *testing.T) {
	g := newGraph(impl.DependencyConfig{MaxDepth: 2})
	setDependenciesOK(t, g, "b", []string{"a"})
	setDependenciesOK(t, g, "c", []string{"b"})

	if depth, err := g.Depth("b"); err != nil || depth != 1 {
		t.Fatalf("Depth(b) = %d/%v, want 1", depth, err)
	}
	if depth, err := g.Depth("c"); err != nil || depth != 2 {
		t.Fatalf("Depth(c) = %d/%v, want 2", depth, err)
	}
	if _, err := g.SetDependencies("d", []string{"c"}); !errors.Is(err, impl.ErrDependencyDepthExceeded) {
		t.Fatalf("over depth error = %v, want ErrDependencyDepthExceeded", err)
	}
	if stats := g.Stats(); stats.Nodes != 3 || stats.Edges != 2 {
		t.Fatalf("graph after rejected depth = %+v, want 3 nodes and 2 edges", stats)
	}
	if depth, err := g.Depth("c"); err != nil || depth != 2 {
		t.Fatalf("Depth(c) after rejected deep edge = %d/%v, want 2", depth, err)
	}
}

func TestSetDependenciesEnforcesDependencyLimit(t *testing.T) {
	g := newGraph(impl.DependencyConfig{MaxDependencies: 2})
	setDependenciesOK(t, g, "k", []string{"a", "b"})

	if _, err := g.SetDependencies("k", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrDependencyLimitExceeded) {
		t.Fatalf("over dependency limit error = %v, want ErrDependencyLimitExceeded", err)
	}
	if _, err := g.SetDependencies("k", []string{"a", "  "}); !errors.Is(err, impl.ErrInvalidDependency) {
		t.Fatalf("blank dependency error = %v, want ErrInvalidDependency", err)
	}
	info := setDependenciesOK(t, g, "k", []string{"b", "a", "a"})
	if len(info.Dependencies) != 2 || info.Dependencies[0] != "a" || info.Dependencies[1] != "b" {
		t.Fatalf("deduplicated dependencies = %v, want [a b]", info.Dependencies)
	}
}

func TestDependenciesAndDependentsAreSorted(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	info := setDependenciesOK(t, g, "x", []string{"c", "a", "b"})
	if info.Key != "x" || info.Depth != 1 {
		t.Fatalf("dependency info = %+v, want key x depth 1", info)
	}
	if len(info.Dependencies) != 3 || info.Dependencies[0] != "a" || info.Dependencies[1] != "b" || info.Dependencies[2] != "c" {
		t.Fatalf("dependencies = %v, want [a b c]", info.Dependencies)
	}
	for _, dep := range []string{"a", "b", "c"} {
		dependents, err := g.Dependents(dep)
		if err != nil {
			t.Fatalf("Dependents(%q) failed: %v", dep, err)
		}
		if len(dependents) != 1 || dependents[0] != "x" {
			t.Fatalf("Dependents(%q) = %v, want [x]", dep, dependents)
		}
	}
	dependents, err := g.Dependents("x")
	if err != nil {
		t.Fatalf("Dependents(x) failed: %v", err)
	}
	if len(dependents) != 0 {
		t.Fatalf("Dependents(x) = %v, want none", dependents)
	}
	if _, err := g.Dependencies("ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Dependencies(ghost) error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Dependents("ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Dependents(ghost) error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Depth("ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Depth(ghost) error = %v, want ErrKeyNotFound", err)
	}
}

func TestInvalidateCascadesThroughDependents(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "base", "base-value")
	putEntryOK(t, g, "mid", "mid-value")
	putEntryOK(t, g, "leaf", "leaf-value")
	putEntryOK(t, g, "side", "side-value")
	setDependenciesOK(t, g, "mid", []string{"base"})
	setDependenciesOK(t, g, "leaf", []string{"mid"})
	setDependenciesOK(t, g, "side", []string{"base"})

	res := invalidateOK(t, g, "base")
	if res.Key != "base" {
		t.Fatalf("result key = %q, want base", res.Key)
	}
	want := []string{"base", "mid", "side", "leaf"}
	if len(res.Invalidated) != len(want) {
		t.Fatalf("invalidated = %v, want %v", res.Invalidated, want)
	}
	for i, key := range want {
		if res.Invalidated[i] != key {
			t.Fatalf("invalidated[%d] = %q, want %q (order %v)", i, res.Invalidated[i], key, res.Invalidated)
		}
	}
	if len(res.AlreadyInvalid) != 0 {
		t.Fatalf("already invalid = %v, want none", res.AlreadyInvalid)
	}
	if _, ok := g.Entry("mid"); ok {
		t.Fatal("Entry(mid) still hit after cascade")
	}
	entry, ok := g.EntryState("mid")
	if !ok || entry.State != impl.EntryInvalidated {
		t.Fatalf("EntryState(mid) = %+v/%v, want invalidated record", entry, ok)
	}
	if entry.InvalidatedBy != "base" || !entry.InvalidatedAt.Equal(graphBaseTime) {
		t.Fatalf("mid invalidation attribution = %+v, want base at %v", entry, graphBaseTime)
	}
	if stats := g.Stats(); stats.ValidEntries != 0 || stats.InvalidEntries != 4 {
		t.Fatalf("stats after cascade = %+v, want 4 invalid entries", stats)
	}
	log := g.InvalidationLog()
	if len(log) != 4 {
		t.Fatalf("invalidations logged = %d, want 4", len(log))
	}
	if log[0].Key != "base" || log[0].Cause != "base" || log[0].Distance != 0 {
		t.Fatalf("first log record = %+v, want base at distance 0", log[0])
	}
	if log[1].Key != "mid" || log[1].Distance != 1 || log[2].Key != "side" || log[2].Distance != 1 {
		t.Fatalf("distance one records = %+v/%+v, want mid then side", log[1], log[2])
	}
	if log[3].Key != "leaf" || log[3].Cause != "base" || log[3].Distance != 2 {
		t.Fatalf("last log record = %+v, want leaf at distance 2", log[3])
	}
}

func TestInvalidateLeavesUnrelatedEntries(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "a", "a-value")
	putEntryOK(t, g, "b", "b-value")
	putEntryOK(t, g, "x", "x-value")
	putEntryOK(t, g, "y", "y-value")
	setDependenciesOK(t, g, "b", []string{"a"})
	setDependenciesOK(t, g, "y", []string{"x"})

	res := invalidateOK(t, g, "a")
	if len(res.Invalidated) != 2 || res.Invalidated[0] != "a" || res.Invalidated[1] != "b" {
		t.Fatalf("invalidated = %v, want [a b]", res.Invalidated)
	}
	if _, ok := g.Entry("x"); !ok {
		t.Fatal("unrelated entry x was invalidated")
	}
	if _, ok := g.Entry("y"); !ok {
		t.Fatal("unrelated entry y was invalidated")
	}
	if stats := g.Stats(); stats.ValidEntries != 2 || stats.InvalidEntries != 2 {
		t.Fatalf("stats after partial cascade = %+v, want 2 valid / 2 invalid", stats)
	}
}

func TestInvalidateIsIdempotent(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "a", "a-value")
	putEntryOK(t, g, "b", "b-value")
	putEntryOK(t, g, "c", "c-value")
	setDependenciesOK(t, g, "b", []string{"a"})
	setDependenciesOK(t, g, "c", []string{"b"})

	invalidateOK(t, g, "a")
	g.SetNow(graphBaseTime.Add(time.Hour))
	again := invalidateOK(t, g, "a")
	if len(again.Invalidated) != 0 {
		t.Fatalf("second invalidation marked %v, want none", again.Invalidated)
	}
	want := []string{"a", "b", "c"}
	if len(again.AlreadyInvalid) != len(want) {
		t.Fatalf("already invalid = %v, want %v", again.AlreadyInvalid, want)
	}
	for i, key := range want {
		if again.AlreadyInvalid[i] != key {
			t.Fatalf("alreadyInvalid[%d] = %q, want %q", i, again.AlreadyInvalid[i], key)
		}
	}
	if log := g.InvalidationLog(); len(log) != 3 {
		t.Fatalf("log after repeated invalidation = %d records, want 3", len(log))
	}
	entry, ok := g.EntryState("b")
	if !ok || !entry.InvalidatedAt.Equal(graphBaseTime) {
		t.Fatalf("b invalidation time = %v, want original %v", entry.InvalidatedAt, graphBaseTime)
	}
}

func TestInvalidateUnknownKeyRejected(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "a", "a-value")

	if _, err := g.Invalidate("ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown invalidation error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Invalidate("   "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank invalidation error = %v, want ErrInvalidKey", err)
	}
	if _, ok := g.Entry("a"); !ok {
		t.Fatal("existing entry invalidated by a rejected call")
	}
	if log := g.InvalidationLog(); len(log) != 0 {
		t.Fatalf("log after rejected invalidations = %d, want 0", len(log))
	}
}

func TestInvalidateBatchOrdersAndDedupes(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "base", "base-value")
	putEntryOK(t, g, "mid", "mid-value")
	putEntryOK(t, g, "leaf", "leaf-value")
	setDependenciesOK(t, g, "mid", []string{"base"})
	setDependenciesOK(t, g, "leaf", []string{"mid"})

	res := invalidateBatchOK(t, g, []string{"mid", "base", "mid"})
	wantRequested := []string{"base", "mid"}
	if len(res.Requested) != 2 || res.Requested[0] != "base" || res.Requested[1] != "mid" {
		t.Fatalf("requested = %v, want %v", res.Requested, wantRequested)
	}
	want := []string{"base", "mid", "leaf"}
	if len(res.Invalidated) != len(want) {
		t.Fatalf("batch invalidated = %v, want %v", res.Invalidated, want)
	}
	for i, key := range want {
		if res.Invalidated[i] != key {
			t.Fatalf("batch invalidated[%d] = %q, want %q", i, res.Invalidated[i], key)
		}
	}
	if log := g.InvalidationLog(); len(log) != 3 {
		t.Fatalf("log after batch = %d, want 3", len(log))
	}

	again := invalidateBatchOK(t, g, []string{"leaf", "base"})
	if len(again.Invalidated) != 0 {
		t.Fatalf("second batch invalidated %v, want none", again.Invalidated)
	}
	wantAlready := []string{"base", "leaf", "mid"}
	if len(again.AlreadyInvalid) != len(wantAlready) {
		t.Fatalf("second batch already invalid = %v, want %v", again.AlreadyInvalid, wantAlready)
	}
	for i, key := range wantAlready {
		if again.AlreadyInvalid[i] != key {
			t.Fatalf("alreadyInvalid[%d] = %q, want %q", i, again.AlreadyInvalid[i], key)
		}
	}
	if log := g.InvalidationLog(); len(log) != 3 {
		t.Fatalf("log after second batch = %d, want 3", len(log))
	}
}

func TestInvalidateBatchAtomicOnUnknownKey(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "a", "a-value")
	putEntryOK(t, g, "b", "b-value")
	setDependenciesOK(t, g, "b", []string{"a"})

	if _, err := g.InvalidateBatch([]string{"a", "ghost"}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("batch with unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.InvalidateBatch([]string{"a", "  "}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("batch with blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := g.InvalidateBatch(nil); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty batch error = %v, want ErrInvalidKey", err)
	}
	for _, key := range []string{"a", "b"} {
		if _, ok := g.Entry(key); !ok {
			t.Fatalf("entry %q was invalidated by a rejected batch", key)
		}
	}
	if log := g.InvalidationLog(); len(log) != 0 {
		t.Fatalf("log after rejected batches = %d, want 0", len(log))
	}
	if stats := g.Stats(); stats.ValidEntries != 2 || stats.InvalidEntries != 0 {
		t.Fatalf("stats after rejected batches = %+v, want 2 valid entries", stats)
	}
}

func TestPutEntryRevivesInvalidatedEntry(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "base", "base-value")
	putEntryOK(t, g, "mid", "mid-value")
	putEntryOK(t, g, "leaf", "leaf-value")
	setDependenciesOK(t, g, "mid", []string{"base"})
	setDependenciesOK(t, g, "leaf", []string{"mid"})

	invalidateOK(t, g, "base")
	g.SetNow(graphBaseTime.Add(time.Hour))
	revived := putEntryOK(t, g, "mid", "mid-fresh")
	if revived.State != impl.EntryValid || revived.Value != "mid-fresh" {
		t.Fatalf("revived entry = %+v, want valid mid-fresh", revived)
	}
	if !revived.StoredAt.Equal(graphBaseTime.Add(time.Hour)) {
		t.Fatalf("revived StoredAt = %v, want %v", revived.StoredAt, graphBaseTime.Add(time.Hour))
	}
	if !revived.InvalidatedAt.IsZero() || revived.InvalidatedBy != "" {
		t.Fatalf("revived entry kept invalidation data: %+v", revived)
	}
	if entry, ok := g.Entry("mid"); !ok || entry.Value != "mid-fresh" {
		t.Fatalf("Entry(mid) after revival = %+v/%v, want fresh value", entry, ok)
	}
	if _, ok := g.Entry("leaf"); ok {
		t.Fatal("dependent leaf recovered without being written again")
	}
	if entry, ok := g.EntryState("leaf"); !ok || entry.State != impl.EntryInvalidated {
		t.Fatalf("leaf state after reviving mid = %+v/%v, want invalidated", entry, ok)
	}
	if stats := g.Stats(); stats.ValidEntries != 1 || stats.InvalidEntries != 2 {
		t.Fatalf("stats after revival = %+v, want 1 valid / 2 invalid", stats)
	}
}

func TestSnapshotRestoreKeepsGraphAndStates(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "base", "base-value")
	putEntryOK(t, g, "mid", "mid-value")
	putEntryOK(t, g, "leaf", "leaf-value")
	putEntryOK(t, g, "side", "side-value")
	setDependenciesOK(t, g, "mid", []string{"base"})
	setDependenciesOK(t, g, "leaf", []string{"mid"})
	invalidateOK(t, g, "base")

	blob, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGraph(impl.DependencyConfig{})
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	deps, err := restored.Dependencies("mid")
	if err != nil || len(deps) != 1 || deps[0] != "base" {
		t.Fatalf("restored dependencies of mid = %v/%v, want [base]", deps, err)
	}
	dependents, err := restored.Dependents("base")
	if err != nil || len(dependents) != 1 || dependents[0] != "mid" {
		t.Fatalf("restored dependents of base = %v/%v, want [mid]", dependents, err)
	}
	entry, ok := restored.EntryState("leaf")
	if !ok || entry.State != impl.EntryInvalidated || entry.InvalidatedBy != "base" {
		t.Fatalf("restored leaf = %+v/%v, want invalidated by base", entry, ok)
	}
	if _, ok := restored.Entry("mid"); ok {
		t.Fatal("restored invalidated entry mid still hits")
	}
	if log := restored.InvalidationLog(); len(log) != 3 {
		t.Fatalf("restored log = %d records, want 3", len(log))
	}
	res := invalidateOK(t, restored, "side")
	if len(res.Invalidated) != 1 || res.Invalidated[0] != "side" {
		t.Fatalf("invalidation after restore = %v, want [side]", res.Invalidated)
	}

	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if log := restored.InvalidationLog(); len(log) != 4 {
		t.Fatalf("log after malformed restore = %d, want 4", len(log))
	}
	if entry, ok := restored.EntryState("side"); !ok || entry.State != impl.EntryInvalidated {
		t.Fatalf("side after malformed restore = %+v/%v, want invalidated", entry, ok)
	}
}

func TestConcurrentInvalidateRecordsSingleTransition(t *testing.T) {
	g := newGraph(impl.DependencyConfig{})
	putEntryOK(t, g, "base", "base-value")
	putEntryOK(t, g, "mid", "mid-value")
	putEntryOK(t, g, "leaf", "leaf-value")
	setDependenciesOK(t, g, "mid", []string{"base"})
	setDependenciesOK(t, g, "leaf", []string{"mid"})

	const workers = 8
	results := make([]impl.InvalidateResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = g.Invalidate("base")
		}(i)
	}
	wg.Wait()

	totalInvalidated := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Invalidate[%d] error = %v", i, err)
		}
		totalInvalidated += len(results[i].Invalidated)
	}
	if totalInvalidated != 3 {
		t.Fatalf("total invalidated across workers = %d, want 3", totalInvalidated)
	}
	log := g.InvalidationLog()
	if len(log) != 3 {
		t.Fatalf("log after concurrent invalidation = %d records, want 3", len(log))
	}
	seen := map[string]int{}
	for _, record := range log {
		seen[record.Key]++
	}
	for _, key := range []string{"base", "mid", "leaf"} {
		if seen[key] != 1 {
			t.Fatalf("key %q recorded %d times, want 1", key, seen[key])
		}
	}
	for _, key := range []string{"base", "mid", "leaf"} {
		entry, ok := g.EntryState(key)
		if !ok || entry.State != impl.EntryInvalidated {
			t.Fatalf("entry %q after concurrent invalidation = %+v/%v, want invalidated", key, entry, ok)
		}
	}
}
