package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-cache-08"
)

func newPurgeManifest() *impl.CachePurgeManifest {
	return impl.NewCachePurgeManifest(impl.PurgeConfig{MaxKeys: 100, BatchSize: 2, MaxActivePlans: 4})
}

func writeKey(t *testing.T, m *impl.CachePurgeManifest, key, value string) int {
	t.Helper()
	version, err := m.Write(key, value)
	if err != nil {
		t.Fatalf("Write(%q) failed: %v", key, err)
	}
	return version
}

func frozenPlan(t *testing.T, m *impl.CachePurgeManifest, planID string, keys []string) impl.PurgePlan {
	t.Helper()
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: planID, Tag: "tenant-a", Keys: keys}); err != nil {
		t.Fatalf("CreatePlan(%q) failed: %v", planID, err)
	}
	plan, err := m.Freeze(planID)
	if err != nil {
		t.Fatalf("Freeze(%q) failed: %v", planID, err)
	}
	return plan
}

func TestWriteAndReadRoundTrip(t *testing.T) {
	m := newPurgeManifest()

	if _, err := m.Write("  ", "value"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("Write(blank key) error = %v, want ErrInvalidKey", err)
	}
	if _, err := m.Read("  "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("Read(blank key) error = %v, want ErrInvalidKey", err)
	}
	if version := writeKey(t, m, "cache:tenant-a", "one"); version != 1 {
		t.Fatalf("first write version = %d, want 1", version)
	}
	result, err := m.Read("cache:tenant-a")
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if result.Status != impl.ReadHit || result.Value != "one" || result.Version != 1 {
		t.Fatalf("first read = %+v, want hit/one/1", result)
	}
	if version := writeKey(t, m, "cache:tenant-a", "two"); version != 2 {
		t.Fatalf("second write version = %d, want 2", version)
	}
	result, _ = m.Read("cache:tenant-a")
	if result.Status != impl.ReadHit || result.Value != "two" || result.Version != 2 {
		t.Fatalf("second read = %+v, want hit/two/2", result)
	}
	missing, err := m.Read("cache:tenant-b")
	if err != nil {
		t.Fatalf("Read(missing) failed: %v", err)
	}
	if missing.Status != impl.ReadMiss {
		t.Fatalf("missing read status = %q, want %q", missing.Status, impl.ReadMiss)
	}
}

func TestCreatePlanValidation(t *testing.T) {
	m := newPurgeManifest()

	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "", Keys: []string{"a"}}); !errors.Is(err, impl.ErrInvalidPlanID) {
		t.Fatalf("CreatePlan(blank id) error = %v, want ErrInvalidPlanID", err)
	}
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1"}); !errors.Is(err, impl.ErrEmptyManifest) {
		t.Fatalf("CreatePlan(no keys) error = %v, want ErrEmptyManifest", err)
	}
	plan, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1", Tag: "tenant-a", Keys: []string{"a", "b"}})
	if err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if plan.State != impl.PlanDraft || plan.KeyCount != 2 || plan.Generation != 0 {
		t.Fatalf("new plan = %+v, want draft/2/0", plan)
	}
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1", Keys: []string{"c"}}); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate CreatePlan error = %v, want ErrPlanExists", err)
	}
}

func TestCreatePlanDeduplicatesAndLimitsKeys(t *testing.T) {
	m := impl.NewCachePurgeManifest(impl.PurgeConfig{MaxKeys: 2, BatchSize: 1, MaxActivePlans: 4})
	plan, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1", Keys: []string{"a", "a", "b"}})
	if err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if plan.KeyCount != 2 {
		t.Fatalf("deduplicated key count = %d, want 2", plan.KeyCount)
	}
	keys, err := m.Manifest("plan-1")
	if err != nil {
		t.Fatalf("Manifest failed: %v", err)
	}
	if len(keys) != 2 || keys[0] != "a" || keys[1] != "b" {
		t.Fatalf("manifest = %v, want [a b]", keys)
	}
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-2", Keys: []string{"a", "b", "c"}}); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("CreatePlan(over key limit) error = %v, want ErrKeyLimit", err)
	}
}

func TestActivePlanLimit(t *testing.T) {
	m := impl.NewCachePurgeManifest(impl.PurgeConfig{MaxKeys: 10, BatchSize: 2, MaxActivePlans: 1})
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1", Keys: []string{"a"}}); err != nil {
		t.Fatalf("CreatePlan(plan-1) failed: %v", err)
	}
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-2", Keys: []string{"b"}}); !errors.Is(err, impl.ErrActivePlanLimit) {
		t.Fatalf("CreatePlan(plan-2) error = %v, want ErrActivePlanLimit", err)
	}
	if _, err := m.Freeze("plan-1"); err != nil {
		t.Fatalf("Freeze(plan-1) failed: %v", err)
	}
	if _, err := m.Abort("plan-1"); err != nil {
		t.Fatalf("Abort(plan-1) failed: %v", err)
	}
	if got := m.ActivePlans(); got != 0 {
		t.Fatalf("active plans after abort = %d, want 0", got)
	}
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-2", Keys: []string{"b"}}); err != nil {
		t.Fatalf("CreatePlan after abort failed: %v", err)
	}
}

func TestFreezeFreezesManifest(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:a", "1")
	writeKey(t, m, "cache:b", "2")
	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-1", Keys: []string{"cache:a", "cache:b"}}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}

	plan, err := m.Freeze("plan-1")
	if err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if plan.State != impl.PlanFrozen || plan.Generation != 1 {
		t.Fatalf("frozen plan = %+v, want frozen/1", plan)
	}
	keys, err := m.Manifest("plan-1")
	if err != nil {
		t.Fatalf("Manifest failed: %v", err)
	}
	if len(keys) != 2 || keys[0] != "cache:a" || keys[1] != "cache:b" {
		t.Fatalf("manifest = %v, want [cache:a cache:b]", keys)
	}
	if _, err := m.AppendKeys("plan-1", []string{"cache:c"}); !errors.Is(err, impl.ErrManifestFrozen) {
		t.Fatalf("AppendKeys(frozen) error = %v, want ErrManifestFrozen", err)
	}
	if _, err := m.Freeze("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Freeze error = %v, want ErrStateConflict", err)
	}
}

func TestFrozenManifestIgnoresLaterWrites(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:a", "old")
	frozenPlan(t, m, "plan-1", []string{"cache:a"})
	writeKey(t, m, "cache:a", "new")

	outcome, err := m.MarkBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}
	if outcome.Marked != 0 || outcome.Skipped != 1 {
		t.Fatalf("mark outcome = %+v, want marked 0 skipped 1", outcome)
	}
	deleted, err := m.DeleteBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if deleted.Deleted != 0 {
		t.Fatalf("deleted count = %d, want 0", deleted.Deleted)
	}
	result, err := m.Read("cache:a")
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if result.Status != impl.ReadHit || result.Value != "new" {
		t.Fatalf("read after purge = %+v, want hit/new", result)
	}
	progress, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Deleted != 0 {
		t.Fatalf("progress deleted = %d, want 0", progress.Deleted)
	}
}

func TestMarkThenReadReturnsPurging(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:a", "old")
	frozenPlan(t, m, "plan-1", []string{"cache:a"})

	outcome, err := m.MarkBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}
	if outcome.Marked != 1 {
		t.Fatalf("marked count = %d, want 1", outcome.Marked)
	}
	result, err := m.Read("cache:a")
	if err != nil {
		t.Fatalf("Read(marked key) failed: %v", err)
	}
	if result.Status != impl.ReadPurging {
		t.Fatalf("read status = %q, want %q", result.Status, impl.ReadPurging)
	}
	if result.Value != "" {
		t.Fatalf("read value = %q, want empty while purging", result.Value)
	}
	status, ok := m.KeyState("cache:a")
	if !ok || status.State != impl.KeyMarked || status.PlanID != "plan-1" {
		t.Fatalf("key state = %+v/%v, want marked by plan-1", status, ok)
	}

	deleted, err := m.DeleteBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if deleted.Deleted != 1 {
		t.Fatalf("deleted count = %d, want 1", deleted.Deleted)
	}
	after, err := m.Read("cache:a")
	if err != nil {
		t.Fatalf("Read(deleted key) failed: %v", err)
	}
	if after.Status != impl.ReadMiss {
		t.Fatalf("read status after delete = %q, want %q", after.Status, impl.ReadMiss)
	}
}

func TestBatchOutOfRangeRejected(t *testing.T) {
	m := newPurgeManifest()
	frozenPlan(t, m, "plan-1", []string{"a", "b", "c"})

	if _, err := m.MarkBatch("plan-1", 2); !errors.Is(err, impl.ErrBatchOutOfRange) {
		t.Fatalf("MarkBatch(batch 2) error = %v, want ErrBatchOutOfRange", err)
	}
	if _, err := m.MarkBatch("plan-1", -1); !errors.Is(err, impl.ErrBatchOutOfRange) {
		t.Fatalf("MarkBatch(batch -1) error = %v, want ErrBatchOutOfRange", err)
	}
	if _, err := m.DeleteBatch("plan-1", 2); !errors.Is(err, impl.ErrBatchOutOfRange) {
		t.Fatalf("DeleteBatch(batch 2) error = %v, want ErrBatchOutOfRange", err)
	}
}

func TestBatchRetryDoesNotDoubleCount(t *testing.T) {
	m := newPurgeManifest()
	frozenPlan(t, m, "plan-1", []string{"a", "b", "c", "d"})

	firstMark, err := m.MarkBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}
	if firstMark.Marked != 2 {
		t.Fatalf("first mark count = %d, want 2", firstMark.Marked)
	}
	repeatMark, err := m.MarkBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("repeated MarkBatch failed: %v", err)
	}
	if repeatMark.Marked != 0 || repeatMark.Skipped != 2 {
		t.Fatalf("repeated mark = %+v, want marked 0 skipped 2", repeatMark)
	}
	firstDelete, err := m.DeleteBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if firstDelete.Deleted != 2 {
		t.Fatalf("first delete count = %d, want 2", firstDelete.Deleted)
	}
	repeatDelete, err := m.DeleteBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("repeated DeleteBatch failed: %v", err)
	}
	if repeatDelete.Deleted != 0 {
		t.Fatalf("repeated delete count = %d, want 0", repeatDelete.Deleted)
	}
	progress, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if progress.Marked != 2 || progress.Deleted != 2 {
		t.Fatalf("progress = %+v, want marked 2 deleted 2", progress)
	}
}

func TestProgressAndResumeContinue(t *testing.T) {
	m := newPurgeManifest()
	frozenPlan(t, m, "plan-1", []string{"a", "b", "c", "d"})

	initial, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if initial.Total != 4 || initial.Batches != 2 || initial.NextBatch != 0 {
		t.Fatalf("initial progress = %+v, want total 4 batches 2 next 0", initial)
	}
	resumed, err := m.Resume("plan-1")
	if err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if resumed.State != impl.PlanPurging || resumed.NextBatch != 0 {
		t.Fatalf("resumed = %+v, want purging/next 0", resumed)
	}
	if _, err := m.MarkBatch("plan-1", 0); err != nil {
		t.Fatalf("MarkBatch(batch 0) failed: %v", err)
	}
	if _, err := m.DeleteBatch("plan-1", 0); err != nil {
		t.Fatalf("DeleteBatch(batch 0) failed: %v", err)
	}
	after, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress after batch 0 failed: %v", err)
	}
	if after.NextBatch != 1 || after.Deleted != 2 || after.Marked != 2 {
		t.Fatalf("progress after batch 0 = %+v, want next 1 deleted 2 marked 2", after)
	}
	again, err := m.Resume("plan-1")
	if err != nil {
		t.Fatalf("second Resume failed: %v", err)
	}
	if again.NextBatch != 1 {
		t.Fatalf("second resume next batch = %d, want 1 (must not reset)", again.NextBatch)
	}
}

func TestAbortKeepsManifestReadOnly(t *testing.T) {
	m := newPurgeManifest()
	frozenPlan(t, m, "plan-1", []string{"a", "b"})
	if _, err := m.MarkBatch("plan-1", 0); err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}

	plan, err := m.Abort("plan-1")
	if err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if plan.State != impl.PlanAborted {
		t.Fatalf("aborted plan state = %q, want %q", plan.State, impl.PlanAborted)
	}
	keys, err := m.Manifest("plan-1")
	if err != nil {
		t.Fatalf("Manifest after abort failed: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("manifest after abort = %v, want 2 keys", keys)
	}
	if _, err := m.MarkBatch("plan-1", 1); !errors.Is(err, impl.ErrPlanAborted) {
		t.Fatalf("MarkBatch(aborted) error = %v, want ErrPlanAborted", err)
	}
	if _, err := m.DeleteBatch("plan-1", 0); !errors.Is(err, impl.ErrPlanAborted) {
		t.Fatalf("DeleteBatch(aborted) error = %v, want ErrPlanAborted", err)
	}
	if _, err := m.Resume("plan-1"); !errors.Is(err, impl.ErrPlanAborted) {
		t.Fatalf("Resume(aborted) error = %v, want ErrPlanAborted", err)
	}
}

func TestReuseManifestRules(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:a", "1")
	writeKey(t, m, "cache:b", "2")
	frozenPlan(t, m, "plan-1", []string{"cache:a", "cache:b"})
	if _, err := m.MarkBatch("plan-1", 0); err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}
	if _, err := m.DeleteBatch("plan-1", 0); err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	done, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress failed: %v", err)
	}
	if done.State != impl.PlanCompleted {
		t.Fatalf("plan state after full delete = %q, want %q", done.State, impl.PlanCompleted)
	}

	reused, err := m.ReuseManifest("plan-1", "plan-2")
	if err != nil {
		t.Fatalf("ReuseManifest failed: %v", err)
	}
	if reused.PlanID != "plan-2" || reused.State != impl.PlanDraft || reused.KeyCount != 2 || reused.Generation != 0 {
		t.Fatalf("reused plan = %+v, want plan-2/draft/2/0", reused)
	}
	keys, err := m.Manifest("plan-2")
	if err != nil {
		t.Fatalf("Manifest(plan-2) failed: %v", err)
	}
	if len(keys) != 2 || keys[0] != "cache:a" || keys[1] != "cache:b" {
		t.Fatalf("reused manifest = %v, want [cache:a cache:b]", keys)
	}
	if _, err := m.ReuseManifest("plan-2", "plan-3"); !errors.Is(err, impl.ErrPlanNotCompleted) {
		t.Fatalf("ReuseManifest(draft) error = %v, want ErrPlanNotCompleted", err)
	}

	if _, err := m.CreatePlan(impl.PurgeSpec{PlanID: "plan-4", Keys: []string{"cache:c"}}); err != nil {
		t.Fatalf("CreatePlan(plan-4) failed: %v", err)
	}
	if _, err := m.Freeze("plan-4"); err != nil {
		t.Fatalf("Freeze(plan-4) failed: %v", err)
	}
	if _, err := m.Abort("plan-4"); err != nil {
		t.Fatalf("Abort(plan-4) failed: %v", err)
	}
	if _, err := m.ReuseManifest("plan-4", "plan-5"); !errors.Is(err, impl.ErrManifestAborted) {
		t.Fatalf("ReuseManifest(aborted) error = %v, want ErrManifestAborted", err)
	}
}

func TestSnapshotRestoreProgress(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:a", "1")
	writeKey(t, m, "cache:b", "2")
	frozenPlan(t, m, "plan-1", []string{"cache:a", "cache:b"})
	if _, err := m.MarkBatch("plan-1", 0); err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPurgeManifest()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	progress, err := restored.Progress("plan-1")
	if err != nil {
		t.Fatalf("restored Progress failed: %v", err)
	}
	if progress.Total != 2 || progress.Marked != 2 || progress.State != impl.PlanPurging {
		t.Fatalf("restored progress = %+v, want total 2 marked 2 purging", progress)
	}
	result, err := restored.Read("cache:a")
	if err != nil {
		t.Fatalf("restored Read failed: %v", err)
	}
	if result.Status != impl.ReadPurging {
		t.Fatalf("restored read status = %q, want %q", result.Status, impl.ReadPurging)
	}
	deleted, err := restored.DeleteBatch("plan-1", 0)
	if err != nil {
		t.Fatalf("restored DeleteBatch failed: %v", err)
	}
	if deleted.Deleted != 2 {
		t.Fatalf("restored deleted count = %d, want 2", deleted.Deleted)
	}
	final, err := restored.Progress("plan-1")
	if err != nil {
		t.Fatalf("final Progress failed: %v", err)
	}
	if final.State != impl.PlanCompleted {
		t.Fatalf("final state = %q, want %q", final.State, impl.PlanCompleted)
	}
}

func TestDeleteOnlyManifestKeys(t *testing.T) {
	m := newPurgeManifest()
	writeKey(t, m, "cache:in", "keep")
	writeKey(t, m, "cache:out", "safe")
	frozenPlan(t, m, "plan-1", []string{"cache:in"})
	if _, err := m.MarkBatch("plan-1", 0); err != nil {
		t.Fatalf("MarkBatch failed: %v", err)
	}
	if _, err := m.DeleteBatch("plan-1", 0); err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}

	in, err := m.Read("cache:in")
	if err != nil {
		t.Fatalf("Read(cache:in) failed: %v", err)
	}
	if in.Status != impl.ReadMiss {
		t.Fatalf("cache:in status = %q, want %q", in.Status, impl.ReadMiss)
	}
	out, err := m.Read("cache:out")
	if err != nil {
		t.Fatalf("Read(cache:out) failed: %v", err)
	}
	if out.Status != impl.ReadHit || out.Value != "safe" {
		t.Fatalf("cache:out = %+v, want hit/safe", out)
	}
}

func TestRestoreMalformedSnapshot(t *testing.T) {
	m := newPurgeManifest()
	frozenPlan(t, m, "plan-1", []string{"a"})

	if err := m.Restore([]byte(`{"plans":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	keys, err := m.Manifest("plan-1")
	if err != nil {
		t.Fatalf("Manifest after malformed restore failed: %v", err)
	}
	if len(keys) != 1 {
		t.Fatalf("manifest after malformed restore = %v, want 1 key", keys)
	}
	progress, err := m.Progress("plan-1")
	if err != nil {
		t.Fatalf("Progress after malformed restore failed: %v", err)
	}
	if progress.Total != 1 || progress.State != impl.PlanFrozen {
		t.Fatalf("progress after malformed restore = %+v, want total 1 frozen", progress)
	}
}
