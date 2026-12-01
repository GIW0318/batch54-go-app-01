package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-06"
)

var reindexBaseTime = time.Date(2026, 6, 3, 9, 40, 0, 0, time.UTC)

func newReindex() *impl.SearchReindexDivergence {
	return impl.NewSearchReindexDivergence(impl.ReindexConfig{
		MaxDivergence:   100,
		RequiredSamples: 3,
		MaxConcurrency:  4,
		MaxCaptureQueue: 20,
	})
}

func startTask(t *testing.T, g *impl.SearchReindexDivergence, taskID string) impl.ReindexTask {
	t.Helper()
	task, err := g.StartTask(taskID)
	if err != nil {
		t.Fatalf("StartTask(%q) failed: %v", taskID, err)
	}
	return task
}

func captureChange(t *testing.T, g *impl.SearchReindexDivergence, taskID, docID string, version int, deleted bool) int {
	t.Helper()
	depth, err := g.CaptureChange(taskID, impl.DocChange{DocID: docID, Version: version, Deleted: deleted})
	if err != nil {
		t.Fatalf("CaptureChange(%q, %q) failed: %v", taskID, docID, err)
	}
	return depth
}

func reportIndexed(t *testing.T, g *impl.SearchReindexDivergence, taskID, docID string, version int, deleted bool) {
	t.Helper()
	if err := g.ReportIndexed(taskID, docID, version, deleted); err != nil {
		t.Fatalf("ReportIndexed(%q, %q) failed: %v", taskID, docID, err)
	}
}

func computeDivergence(t *testing.T, g *impl.SearchReindexDivergence, taskID string) impl.DivergenceReport {
	t.Helper()
	report, err := g.ComputeDivergence(taskID)
	if err != nil {
		t.Fatalf("ComputeDivergence(%q) failed: %v", taskID, err)
	}
	return report
}

func TestStartTaskInitialState(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)

	if _, err := g.StartTask(""); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("blank StartTask error = %v, want ErrInvalidTask", err)
	}
	task := startTask(t, g, "reindex-1")
	if task.State != impl.ReindexBuilding {
		t.Fatalf("new task state = %q, want building", task.State)
	}
	if task.EmptySamples != 0 || task.DivergenceCount != 0 || task.Captured != 0 || task.Rewritten != 0 {
		t.Fatalf("new task counters = %+v, want all zero", task)
	}
	if _, err := g.StartTask("reindex-1"); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate StartTask error = %v, want ErrTaskExists", err)
	}
	stored, ok := g.TaskState("reindex-1")
	if !ok || stored.ID != "reindex-1" {
		t.Fatalf("TaskState = %+v, %v; want reindex-1", stored, ok)
	}
	if _, ok := g.TaskState("missing"); ok {
		t.Fatal("TaskState(unknown) found a task")
	}
}

func TestConcurrencyLimitAndRelease(t *testing.T) {
	g := impl.NewSearchReindexDivergence(impl.ReindexConfig{
		MaxDivergence:   100,
		RequiredSamples: 3,
		MaxConcurrency:  1,
		MaxCaptureQueue: 20,
	})
	g.SetNow(reindexBaseTime)

	startTask(t, g, "reindex-1")
	if _, err := g.StartTask("reindex-2"); !errors.Is(err, impl.ErrConcurrencyLimit) {
		t.Fatalf("second task error = %v, want ErrConcurrencyLimit", err)
	}
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty || report.Total != 0 {
		t.Fatalf("empty report = %+v, want empty", report)
	}
	for i := 0; i < 3; i++ {
		if _, err := g.SampleStability("reindex-1"); err != nil {
			t.Fatalf("SampleStability(%d) failed: %v", i, err)
		}
	}
	startTask(t, g, "reindex-2")
}

func TestCaptureAndComputeMissingDocument(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")

	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	if depth := captureChange(t, g, "reindex-1", "doc-b", 2, false); depth != 2 {
		t.Fatalf("capture depth = %d, want 2", depth)
	}
	if pending := g.PendingChanges("reindex-1"); pending != 2 {
		t.Fatalf("pending changes = %d, want 2", pending)
	}

	report := computeDivergence(t, g, "reindex-1")
	if report.Missing != 1 || report.VersionLag != 0 || report.Conflict != 0 || report.Total != 1 || report.Empty {
		t.Fatalf("report = %+v, want one missing divergence", report)
	}
	list := g.ListDivergences("reindex-1")
	if len(list) != 1 {
		t.Fatalf("divergence count = %d, want 1", len(list))
	}
	got := list[0]
	if got.DocID != "doc-b" || got.Kind != impl.DivergenceMissing || got.SourceVersion != 2 || got.IndexVersion != 0 || got.State != impl.DivergenceOpen {
		t.Fatalf("divergence = %+v, want missing doc-b source 2", got)
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.State != impl.ReindexConverging || task.DivergenceCount != 1 || task.Captured != 2 {
		t.Fatalf("task after compute = %+v, want converging with one divergence", task)
	}
	if pending := g.PendingChanges("reindex-1"); pending != 0 {
		t.Fatalf("pending after compute = %d, want 0", pending)
	}
}

func TestVersionLagRewriteConverges(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 3, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)

	report := computeDivergence(t, g, "reindex-1")
	if report.VersionLag != 1 || report.Total != 1 {
		t.Fatalf("report = %+v, want one version lag", report)
	}
	list := g.ListDivergences("reindex-1")
	if len(list) != 1 || list[0].Kind != impl.DivergenceVersionLag || list[0].SourceVersion != 3 || list[0].IndexVersion != 1 {
		t.Fatalf("divergences = %+v, want version lag 3 over 1", list)
	}

	rewritten, err := g.RewriteDocument("reindex-1", "doc-a")
	if err != nil {
		t.Fatalf("RewriteDocument failed: %v", err)
	}
	if rewritten.State != impl.DivergenceRewritten || rewritten.IndexVersion != 3 || rewritten.Deleted {
		t.Fatalf("rewritten divergence = %+v, want rewritten index 3", rewritten)
	}
	if len(g.ListDivergences("reindex-1")) != 0 {
		t.Fatalf("divergence list after rewrite = %+v, want empty", g.ListDivergences("reindex-1"))
	}
	report = computeDivergence(t, g, "reindex-1")
	if !report.Empty || report.Total != 0 {
		t.Fatalf("report after rewrite = %+v, want empty", report)
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.Rewritten != 1 {
		t.Fatalf("task rewritten count = %+v, want 1", task)
	}
}

func TestDeletedDocumentMissingThenRewritten(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 2, true)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)

	report := computeDivergence(t, g, "reindex-1")
	if report.Missing != 1 || report.Total != 1 {
		t.Fatalf("report = %+v, want one missing deletion", report)
	}
	list := g.ListDivergences("reindex-1")
	if len(list) != 1 || !list[0].Deleted || list[0].SourceVersion != 2 {
		t.Fatalf("deletion divergence = %+v, want deleted source 2", list)
	}

	rewritten, err := g.RewriteDocument("reindex-1", "doc-a")
	if err != nil {
		t.Fatalf("RewriteDocument failed: %v", err)
	}
	if !rewritten.Deleted || rewritten.IndexVersion != 2 {
		t.Fatalf("rewritten deletion = %+v, want deleted index 2", rewritten)
	}
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("report after delete rewrite = %+v, want empty", report)
	}
}

func TestIndexAheadConflictThenRewrite(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 2, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 4, false)

	report := computeDivergence(t, g, "reindex-1")
	if report.Conflict != 1 || report.Total != 1 {
		t.Fatalf("report = %+v, want one conflict", report)
	}
	list := g.ListDivergences("reindex-1")
	if len(list) != 1 || list[0].Kind != impl.DivergenceConflict || list[0].SourceVersion != 2 || list[0].IndexVersion != 4 {
		t.Fatalf("divergences = %+v, want conflict 2 over 4", list)
	}

	rewritten, err := g.RewriteDocument("reindex-1", "doc-a")
	if err != nil {
		t.Fatalf("RewriteDocument failed: %v", err)
	}
	if rewritten.IndexVersion != 2 || rewritten.State != impl.DivergenceRewritten {
		t.Fatalf("rewritten conflict = %+v, want source version 2 applied", rewritten)
	}
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("report after conflict rewrite = %+v, want empty", report)
	}
}

func TestMarkConflictPersistsUntilRewrite(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("baseline report = %+v, want empty", report)
	}

	marked, err := g.MarkConflict("reindex-1", "doc-a", "manual review")
	if err != nil {
		t.Fatalf("MarkConflict failed: %v", err)
	}
	if marked.Kind != impl.DivergenceConflict || marked.Reason != "manual review" {
		t.Fatalf("marked conflict = %+v, want conflict with reason", marked)
	}
	if _, err := g.MarkConflict("reindex-1", "doc-a", "again"); !errors.Is(err, impl.ErrConflictExists) {
		t.Fatalf("duplicate MarkConflict error = %v, want ErrConflictExists", err)
	}
	report := computeDivergence(t, g, "reindex-1")
	if report.Conflict != 1 || report.Total != 1 {
		t.Fatalf("report with marked conflict = %+v, want one conflict", report)
	}
	if _, err := g.RewriteDocument("reindex-1", "doc-a"); err != nil {
		t.Fatalf("RewriteDocument failed: %v", err)
	}
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("report after resolving conflict = %+v, want empty", report)
	}
}

func TestEmptyDivergenceNotYetPublishable(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("report = %+v, want empty", report)
	}

	sample, err := g.SampleStability("reindex-1")
	if err != nil {
		t.Fatalf("SampleStability failed: %v", err)
	}
	if !sample.Empty || sample.EmptySamples != 1 || sample.Required != 3 || sample.Publishable {
		t.Fatalf("first sample = %+v, want 1 of 3 empty", sample)
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.EmptySamples != 1 || task.State != impl.ReindexConverging {
		t.Fatalf("task after one sample = %+v, want converging sample 1", task)
	}
}

func TestThreeEmptySamplesPublish(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	if report := computeDivergence(t, g, "reindex-1"); !report.Empty {
		t.Fatalf("report = %+v, want empty", report)
	}

	for i := 1; i <= 3; i++ {
		sample, err := g.SampleStability("reindex-1")
		if err != nil {
			t.Fatalf("SampleStability(%d) failed: %v", i, err)
		}
		if sample.EmptySamples != i {
			t.Fatalf("sample %d empty samples = %d, want %d", i, sample.EmptySamples, i)
		}
		if sample.Publishable != (i == 3) {
			t.Fatalf("sample %d publishable = %v, want %v", i, sample.Publishable, i == 3)
		}
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.State != impl.ReindexPublished {
		t.Fatalf("task after three samples = %+v, want publishable", task)
	}
	if _, err := g.SampleStability("reindex-1"); !errors.Is(err, impl.ErrTaskPublished) {
		t.Fatalf("sample after publish error = %v, want ErrTaskPublished", err)
	}
	if _, err := g.CaptureChange("reindex-1", impl.DocChange{DocID: "doc-b", Version: 1}); !errors.Is(err, impl.ErrTaskPublished) {
		t.Fatalf("capture after publish error = %v, want ErrTaskPublished", err)
	}
	if _, err := g.RewriteDocument("reindex-1", "doc-a"); !errors.Is(err, impl.ErrTaskPublished) {
		t.Fatalf("rewrite after publish error = %v, want ErrTaskPublished", err)
	}
}

func TestNonEmptySampleResetsCounter(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	computeDivergence(t, g, "reindex-1")
	if _, err := g.SampleStability("reindex-1"); err != nil {
		t.Fatalf("first SampleStability failed: %v", err)
	}

	captureChange(t, g, "reindex-1", "doc-c", 1, false)
	task, ok := g.TaskState("reindex-1")
	if !ok || task.EmptySamples != 0 {
		t.Fatalf("samples after capture = %+v, want reset to 0", task)
	}
	if report := computeDivergence(t, g, "reindex-1"); report.Total != 1 {
		t.Fatalf("report with new change = %+v, want one divergence", report)
	}
	sample, err := g.SampleStability("reindex-1")
	if err != nil {
		t.Fatalf("non-empty SampleStability failed: %v", err)
	}
	if sample.Empty || sample.EmptySamples != 0 || sample.Publishable {
		t.Fatalf("non-empty sample = %+v, want reset and not publishable", sample)
	}
	if _, err := g.RewriteDocument("reindex-1", "doc-c"); err != nil {
		t.Fatalf("RewriteDocument(doc-c) failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		sample, err = g.SampleStability("reindex-1")
		if err != nil {
			t.Fatalf("SampleStability rebuild %d failed: %v", i, err)
		}
	}
	if !sample.Publishable {
		t.Fatalf("final sample = %+v, want publishable", sample)
	}
}

func TestRewriteRejectsMovedSource(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 2, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	computeDivergence(t, g, "reindex-1")

	captureChange(t, g, "reindex-1", "doc-a", 3, false)
	if _, err := g.RewriteDocument("reindex-1", "doc-a"); !errors.Is(err, impl.ErrSourceMoved) {
		t.Fatalf("rewrite with moved source error = %v, want ErrSourceMoved", err)
	}
	list := g.ListDivergences("reindex-1")
	if len(list) != 1 || list[0].SourceVersion != 2 {
		t.Fatalf("divergences after moved rewrite = %+v, want unchanged source 2", list)
	}
	report := computeDivergence(t, g, "reindex-1")
	if report.VersionLag != 1 || report.Total != 1 {
		t.Fatalf("recomputed report = %+v, want version lag", report)
	}
	if list := g.ListDivergences("reindex-1"); list[0].SourceVersion != 3 {
		t.Fatalf("recomputed divergence = %+v, want source 3", list)
	}
	if _, err := g.RewriteDocument("reindex-1", "doc-a"); err != nil {
		t.Fatalf("RewriteDocument after recompute failed: %v", err)
	}
}

func TestRewriteWithoutDivergence(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	computeDivergence(t, g, "reindex-1")

	if _, err := g.RewriteDocument("reindex-1", "doc-a"); !errors.Is(err, impl.ErrNoDivergence) {
		t.Fatalf("rewrite consistent doc error = %v, want ErrNoDivergence", err)
	}
	if _, err := g.RewriteDocument("reindex-1", "ghost"); !errors.Is(err, impl.ErrNoDivergence) {
		t.Fatalf("rewrite unknown doc error = %v, want ErrNoDivergence", err)
	}
	if _, err := g.RewriteDocument("missing", "doc-a"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("rewrite unknown task error = %v, want ErrTaskNotFound", err)
	}
}

func TestDivergenceLimitRejected(t *testing.T) {
	g := impl.NewSearchReindexDivergence(impl.ReindexConfig{
		MaxDivergence:   2,
		RequiredSamples: 3,
		MaxConcurrency:  4,
		MaxCaptureQueue: 20,
	})
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 1, false)
	captureChange(t, g, "reindex-1", "doc-b", 1, false)
	captureChange(t, g, "reindex-1", "doc-c", 1, false)

	if _, err := g.ComputeDivergence("reindex-1"); !errors.Is(err, impl.ErrDivergenceLimit) {
		t.Fatalf("compute over limit error = %v, want ErrDivergenceLimit", err)
	}
	if list := g.ListDivergences("reindex-1"); len(list) != 0 {
		t.Fatalf("divergences after limit error = %+v, want empty", list)
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.State != impl.ReindexBuilding || task.DivergenceCount != 0 {
		t.Fatalf("task after limit error = %+v, want building", task)
	}
	if pending := g.PendingChanges("reindex-1"); pending != 3 {
		t.Fatalf("pending after limit error = %d, want 3", pending)
	}
}

func TestSnapshotRestoreRebuilds(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 3, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	computeDivergence(t, g, "reindex-1")
	if _, err := g.SampleStability("reindex-1"); err != nil {
		t.Fatalf("SampleStability failed: %v", err)
	}

	startTask(t, g, "reindex-2")
	computeDivergence(t, g, "reindex-2")
	for i := 0; i < 3; i++ {
		if _, err := g.SampleStability("reindex-2"); err != nil {
			t.Fatalf("SampleStability(reindex-2) failed: %v", err)
		}
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReindex()
	restored.SetNow(reindexBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	task, ok := restored.TaskState("reindex-1")
	if !ok || task.State != impl.ReindexConverging || task.DivergenceCount != 1 || task.EmptySamples != 0 {
		t.Fatalf("restored task = %+v, want converging with one divergence", task)
	}
	list := restored.ListDivergences("reindex-1")
	if len(list) != 1 || list[0].DocID != "doc-a" || list[0].SourceVersion != 3 || list[0].IndexVersion != 1 {
		t.Fatalf("restored divergences = %+v, want lag 3 over 1", list)
	}
	if _, err := restored.RewriteDocument("reindex-1", "doc-a"); err != nil {
		t.Fatalf("RewriteDocument after restore failed: %v", err)
	}
	published, ok := restored.TaskState("reindex-2")
	if !ok || published.State != impl.ReindexPublished {
		t.Fatalf("restored published task = %+v, want publishable", published)
	}
	if _, err := restored.SampleStability("reindex-2"); !errors.Is(err, impl.ErrTaskPublished) {
		t.Fatalf("sample restored published task error = %v, want ErrTaskPublished", err)
	}
}

func TestMalformedSnapshotKeepsState(t *testing.T) {
	g := newReindex()
	g.SetNow(reindexBaseTime)
	startTask(t, g, "reindex-1")
	captureChange(t, g, "reindex-1", "doc-a", 2, false)
	reportIndexed(t, g, "reindex-1", "doc-a", 1, false)
	computeDivergence(t, g, "reindex-1")

	if err := g.Restore([]byte(`{"tasks":[{"task":{"id":"reindex-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	task, ok := g.TaskState("reindex-1")
	if !ok || task.State != impl.ReindexConverging || task.DivergenceCount != 1 {
		t.Fatalf("task after malformed restore = %+v, want unchanged converging", task)
	}
	if list := g.ListDivergences("reindex-1"); len(list) != 1 || list[0].DocID != "doc-a" {
		t.Fatalf("divergences after malformed restore = %+v, want doc-a", list)
	}
}
