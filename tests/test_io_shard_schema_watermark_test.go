package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-09"
)

var shardBaseTime = time.Date(2026, 9, 7, 23, 0, 0, 0, time.UTC)

func newShardWriter() *impl.ImportExportShardWatermark {
	w := impl.NewImportExportShardWatermark(impl.ShardConfig{})
	w.SetNow(shardBaseTime)
	return w
}

func mustSchema(t *testing.T, w *impl.ImportExportShardWatermark, columns ...string) impl.SchemaVersion {
	t.Helper()
	version, err := w.RegisterSchemaVersion(columns)
	if err != nil {
		t.Fatalf("RegisterSchemaVersion(%v) failed: %v", columns, err)
	}
	return version
}

func mustStartExport(t *testing.T, w *impl.ImportExportShardWatermark, exportID string, shardCount int) impl.ExportRun {
	t.Helper()
	run, err := w.StartExport(exportID, shardCount)
	if err != nil {
		t.Fatalf("StartExport(%q,%d) failed: %v", exportID, shardCount, err)
	}
	return run
}

func mustSealShard(t *testing.T, w *impl.ImportExportShardWatermark, exportID string, shard int) impl.ShardRecord {
	t.Helper()
	if _, err := w.RecordShardStart(exportID, shard); err != nil {
		t.Fatalf("RecordShardStart(%q,%d) failed: %v", exportID, shard, err)
	}
	record, err := w.SealShard(exportID, shard, []string{"order_id", "amount"})
	if err != nil {
		t.Fatalf("SealShard(%q,%d) failed: %v", exportID, shard, err)
	}
	return record
}

func shardRecord(t *testing.T, w *impl.ImportExportShardWatermark, exportID string, shard int) impl.ShardRecord {
	t.Helper()
	record, ok := w.ShardState(exportID, shard)
	if !ok {
		t.Fatalf("ShardState(%q,%d) not found", exportID, shard)
	}
	return record
}

func TestRegisterSchemaVersionAdvancesWatermark(t *testing.T) {
	w := newShardWriter()

	first := mustSchema(t, w, "order_id", "amount")
	if first.Watermark != 1 {
		t.Fatalf("first watermark = %d, want 1", first.Watermark)
	}
	if !first.Changed {
		t.Fatal("first registration must report a change")
	}
	if !first.RegisteredAt.Equal(shardBaseTime) {
		t.Fatalf("registration time = %v, want %v", first.RegisteredAt, shardBaseTime)
	}
	if got := w.SchemaWatermark(); got != 1 {
		t.Fatalf("SchemaWatermark = %d, want 1", got)
	}

	second := mustSchema(t, w, "amount", "order_id", "currency")
	if second.Watermark != 2 {
		t.Fatalf("second watermark = %d, want 2", second.Watermark)
	}
	if !second.Changed {
		t.Fatal("new column set must report a change")
	}
	versions := w.SchemaVersions()
	if len(versions) != 2 {
		t.Fatalf("retained versions = %d, want 2", len(versions))
	}
	if versions[0].Watermark != 1 || versions[1].Watermark != 2 {
		t.Fatalf("retained watermarks = %d/%d, want 1/2", versions[0].Watermark, versions[1].Watermark)
	}
}

func TestRegisterSchemaVersionRejectsEmptyColumns(t *testing.T) {
	w := newShardWriter()

	if _, err := w.RegisterSchemaVersion(nil); !errors.Is(err, impl.ErrInvalidColumns) {
		t.Fatalf("nil columns error = %v, want ErrInvalidColumns", err)
	}
	if _, err := w.RegisterSchemaVersion([]string{"  "}); !errors.Is(err, impl.ErrInvalidColumns) {
		t.Fatalf("blank column error = %v, want ErrInvalidColumns", err)
	}
	if _, err := w.RegisterSchemaVersion([]string{"order_id", " "}); !errors.Is(err, impl.ErrInvalidColumns) {
		t.Fatalf("partially blank columns error = %v, want ErrInvalidColumns", err)
	}
	if got := w.SchemaWatermark(); got != 0 {
		t.Fatalf("watermark after refused registrations = %d, want 0", got)
	}
}

func TestStartExportRecordsManifestWatermark(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id", "amount")

	run := mustStartExport(t, w, "exp-1", 4)
	if run.ManifestWatermark != 1 {
		t.Fatalf("manifest watermark = %d, want 1", run.ManifestWatermark)
	}
	if run.ShardCount != 4 {
		t.Fatalf("shard count = %d, want 4", run.ShardCount)
	}
	if run.State != impl.ExportStateOpen {
		t.Fatalf("export state = %q, want %q", run.State, impl.ExportStateOpen)
	}
	stored, ok := w.ExportState("exp-1")
	if !ok || stored.ManifestWatermark != 1 {
		t.Fatalf("ExportState = %+v, want manifest watermark 1", stored)
	}
	pending := shardRecord(t, w, "exp-1", 0)
	if pending.State != impl.ShardStatePending || pending.Attempt != 0 {
		t.Fatalf("initial shard = %+v, want pending attempt 0", pending)
	}
}

func TestStartExportValidatesShardCount(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")

	if _, err := w.StartExport("exp-1", 0); !errors.Is(err, impl.ErrInvalidShardCount) {
		t.Fatalf("zero shards error = %v, want ErrInvalidShardCount", err)
	}
	if _, err := w.StartExport("exp-1", 65); !errors.Is(err, impl.ErrInvalidShardCount) {
		t.Fatalf("too many shards error = %v, want ErrInvalidShardCount", err)
	}
	if _, err := w.StartExport("  ", 2); !errors.Is(err, impl.ErrInvalidExportID) {
		t.Fatalf("blank export id error = %v, want ErrInvalidExportID", err)
	}
	mustStartExport(t, w, "exp-1", 2)
	if _, err := w.StartExport("exp-1", 2); !errors.Is(err, impl.ErrExportExists) {
		t.Fatalf("duplicate export error = %v, want ErrExportExists", err)
	}
}

func TestRecordShardStartRequiresOpenExport(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)

	if _, err := w.RecordShardStart("exp-1", 2); !errors.Is(err, impl.ErrShardOutOfRange) {
		t.Fatalf("out of range shard error = %v, want ErrShardOutOfRange", err)
	}
	if _, err := w.RecordShardStart("exp-missing", 0); !errors.Is(err, impl.ErrExportNotFound) {
		t.Fatalf("unknown export error = %v, want ErrExportNotFound", err)
	}
	started, err := w.RecordShardStart("exp-1", 0)
	if err != nil {
		t.Fatalf("RecordShardStart(exp-1,0) failed: %v", err)
	}
	if started.State != impl.ShardStateScanning {
		t.Fatalf("started shard state = %q, want %q", started.State, impl.ShardStateScanning)
	}
	if started.StartWatermark != 1 || started.Attempt != 1 {
		t.Fatalf("started shard = %+v, want watermark 1 attempt 1", started)
	}
	if _, err := w.RecordShardStart("exp-1", 0); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("second start error = %v, want ErrShardState", err)
	}
}

func TestSealShardWithStableWatermark(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id", "amount")
	mustStartExport(t, w, "exp-1", 2)

	if _, err := w.RecordShardStart("exp-1", 1); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}
	sealed, err := w.SealShard("exp-1", 1, []string{"amount", "order_id"})
	if err != nil {
		t.Fatalf("SealShard failed: %v", err)
	}
	if sealed.State != impl.ShardStateSealed {
		t.Fatalf("sealed shard state = %q, want %q", sealed.State, impl.ShardStateSealed)
	}
	if sealed.StartWatermark != 1 || sealed.SealWatermark != 1 {
		t.Fatalf("sealed watermarks = %d/%d, want 1/1", sealed.StartWatermark, sealed.SealWatermark)
	}
	if _, err := w.SealShard("exp-1", 1, []string{"order_id"}); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("second seal error = %v, want ErrShardState", err)
	}
	if _, err := w.SealShard("exp-1", 0, []string{"order_id"}); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("seal pending shard error = %v, want ErrShardState", err)
	}
}

func TestSealShardVoidsOnWatermarkDrift(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)
	if _, err := w.RecordShardStart("exp-1", 0); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}
	mustSchema(t, w, "order_id", "currency")

	drifted, err := w.SealShard("exp-1", 0, []string{"order_id"})
	if !errors.Is(err, impl.ErrWatermarkDrift) {
		t.Fatalf("drifted seal error = %v, want ErrWatermarkDrift", err)
	}
	if drifted.State != impl.ShardStateVoided {
		t.Fatalf("drifted shard state = %q, want %q", drifted.State, impl.ShardStateVoided)
	}
	if drifted.StartWatermark != 1 || drifted.SealWatermark != 2 {
		t.Fatalf("drifted watermarks = %d/%d, want 1/2", drifted.StartWatermark, drifted.SealWatermark)
	}
	if stored := shardRecord(t, w, "exp-1", 0); stored.State != impl.ShardStateVoided {
		t.Fatalf("stored shard state = %q, want voided", stored.State)
	}
}

func TestVoidShardStopsShard(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)

	if _, err := w.VoidShard("exp-1", 1, "too-early"); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("void pending shard error = %v, want ErrShardState", err)
	}
	if _, err := w.RecordShardStart("exp-1", 0); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}
	voided, err := w.VoidShard("exp-1", 0, "operator-abort")
	if err != nil {
		t.Fatalf("VoidShard failed: %v", err)
	}
	if voided.State != impl.ShardStateVoided {
		t.Fatalf("voided shard state = %q, want %q", voided.State, impl.ShardStateVoided)
	}
	if voided.Reason != "operator-abort" {
		t.Fatalf("voided reason = %q, want operator-abort", voided.Reason)
	}
	if _, err := w.SealShard("exp-1", 0, []string{"order_id"}); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("seal voided shard error = %v, want ErrShardState", err)
	}
}

func TestReexportShardResetsAttempt(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)
	if _, err := w.RecordShardStart("exp-1", 0); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}
	mustSchema(t, w, "order_id", "currency")
	if _, err := w.SealShard("exp-1", 0, []string{"order_id"}); !errors.Is(err, impl.ErrWatermarkDrift) {
		t.Fatalf("drifted seal error = %v, want ErrWatermarkDrift", err)
	}

	reset, err := w.ReexportShard("exp-1", 0)
	if err != nil {
		t.Fatalf("ReexportShard failed: %v", err)
	}
	if reset.State != impl.ShardStatePending {
		t.Fatalf("re-exported shard state = %q, want %q", reset.State, impl.ShardStatePending)
	}
	if reset.StartWatermark != 0 || reset.SealWatermark != 0 {
		t.Fatalf("re-exported watermarks = %d/%d, want 0/0", reset.StartWatermark, reset.SealWatermark)
	}
	if other := shardRecord(t, w, "exp-1", 1); other.Attempt != 0 || other.State != impl.ShardStatePending {
		t.Fatalf("sibling shard = %+v, want untouched pending", other)
	}

	restarted, err := w.RecordShardStart("exp-1", 0)
	if err != nil {
		t.Fatalf("RecordShardStart after re-export failed: %v", err)
	}
	if restarted.Attempt != 2 || restarted.StartWatermark != 2 {
		t.Fatalf("restarted shard = %+v, want attempt 2 at watermark 2", restarted)
	}
	sealed, err := w.SealShard("exp-1", 0, []string{"order_id", "currency"})
	if err != nil {
		t.Fatalf("SealShard after re-export failed: %v", err)
	}
	if sealed.State != impl.ShardStateSealed || sealed.SealWatermark != 2 {
		t.Fatalf("re-sealed shard = %+v, want sealed at watermark 2", sealed)
	}
}

func TestAssembleArtifactRejectsUnsealed(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)
	mustSealShard(t, w, "exp-1", 0)
	if _, err := w.RecordShardStart("exp-1", 1); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}

	if _, err := w.AssembleArtifact("exp-1", []int{0, 1}); !errors.Is(err, impl.ErrShardNotSealed) {
		t.Fatalf("assemble with scanning shard error = %v, want ErrShardNotSealed", err)
	}
	if _, ok := w.GetArtifact("exp-1"); ok {
		t.Fatal("artifact must not exist after refused assembly")
	}
	if _, err := w.AssembleArtifact("exp-1", []int{0, 5}); !errors.Is(err, impl.ErrShardOutOfRange) {
		t.Fatalf("assemble with unknown shard error = %v, want ErrShardOutOfRange", err)
	}
}

func TestAssembleArtifactRequiresSameWatermark(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)
	mustSealShard(t, w, "exp-1", 0)
	mustSchema(t, w, "order_id", "currency")
	mustSealShard(t, w, "exp-1", 1)

	artifact, err := w.AssembleArtifact("exp-1", []int{1, 0})
	if !errors.Is(err, impl.ErrWatermarkMismatch) {
		t.Fatalf("mixed watermark assembly error = %v, want ErrWatermarkMismatch", err)
	}
	if artifact.State != "" {
		t.Fatalf("artifact after refused assembly = %+v, want empty", artifact)
	}

	if _, err := w.VoidShard("exp-1", 1, "restart-at-manifest"); err != nil {
		t.Fatalf("VoidShard failed: %v", err)
	}
	if _, err := w.ReexportShard("exp-1", 1); err != nil {
		t.Fatalf("ReexportShard failed: %v", err)
	}
	if sibling := shardRecord(t, w, "exp-1", 0); sibling.State != impl.ShardStateSealed {
		t.Fatalf("sibling shard after re-export = %+v, want sealed", sibling)
	}
	if reset := shardRecord(t, w, "exp-1", 1); reset.State != impl.ShardStatePending {
		t.Fatalf("re-exported shard = %+v, want pending", reset)
	}
}

func TestPublishValidatesEveryShardWatermark(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 1)
	mustSealShard(t, w, "exp-1", 0)

	artifact, err := w.AssembleArtifact("exp-1", []int{0})
	if err != nil {
		t.Fatalf("AssembleArtifact failed: %v", err)
	}
	if artifact.State != impl.ArtifactStateAssembled {
		t.Fatalf("assembled artifact state = %q, want %q", artifact.State, impl.ArtifactStateAssembled)
	}
	if artifact.Watermark != 1 || len(artifact.Shards) != 1 || artifact.Shards[0] != 0 {
		t.Fatalf("assembled artifact = %+v, want watermark 1 with shard 0", artifact)
	}

	if _, err := w.ReexportShard("exp-1", 0); err != nil {
		t.Fatalf("ReexportShard failed: %v", err)
	}
	if _, err := w.PublishArtifact("exp-1"); !errors.Is(err, impl.ErrWatermarkMismatch) {
		t.Fatalf("publish after re-export error = %v, want ErrWatermarkMismatch", err)
	}
}

func TestPublishRejectsSecondPublish(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 1)
	mustSealShard(t, w, "exp-1", 0)
	if _, err := w.AssembleArtifact("exp-1", []int{0}); err != nil {
		t.Fatalf("AssembleArtifact failed: %v", err)
	}

	published, err := w.PublishArtifact("exp-1")
	if err != nil {
		t.Fatalf("PublishArtifact failed: %v", err)
	}
	if published.State != impl.ArtifactStatePublished {
		t.Fatalf("published artifact state = %q, want %q", published.State, impl.ArtifactStatePublished)
	}
	if !published.PublishedAt.Equal(shardBaseTime) {
		t.Fatalf("published at = %v, want %v", published.PublishedAt, shardBaseTime)
	}
	run, ok := w.ExportState("exp-1")
	if !ok || run.State != impl.ExportStatePublished {
		t.Fatalf("export after publish = %+v, want published", run)
	}
	if _, err := w.PublishArtifact("exp-1"); !errors.Is(err, impl.ErrArtifactPublished) {
		t.Fatalf("second publish error = %v, want ErrArtifactPublished", err)
	}
	if _, err := w.RecordShardStart("exp-1", 0); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("start shard on published export error = %v, want ErrShardState", err)
	}
}

func TestPublishRequiresAssembly(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 1)
	mustSealShard(t, w, "exp-1", 0)

	if _, err := w.PublishArtifact("exp-1"); !errors.Is(err, impl.ErrArtifactNotAssembled) {
		t.Fatalf("publish without assembly error = %v, want ErrArtifactNotAssembled", err)
	}
	if _, err := w.PublishArtifact("exp-missing"); !errors.Is(err, impl.ErrExportNotFound) {
		t.Fatalf("publish unknown export error = %v, want ErrExportNotFound", err)
	}
	run, ok := w.ExportState("exp-1")
	if !ok || run.State != impl.ExportStateOpen {
		t.Fatalf("export after refused publish = %+v, want open", run)
	}
}

func TestSnapshotRestoreKeepsWatermarkAndShards(t *testing.T) {
	w := newShardWriter()
	mustSchema(t, w, "order_id")
	mustStartExport(t, w, "exp-1", 2)
	mustSealShard(t, w, "exp-1", 0)
	if _, err := w.RecordShardStart("exp-1", 1); err != nil {
		t.Fatalf("RecordShardStart failed: %v", err)
	}

	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShardWriter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SchemaWatermark(); got != 1 {
		t.Fatalf("restored watermark = %d, want 1", got)
	}
	sealed := shardRecord(t, restored, "exp-1", 0)
	if sealed.State != impl.ShardStateSealed || sealed.SealWatermark != 1 {
		t.Fatalf("restored sealed shard = %+v, want sealed at 1", sealed)
	}
	scanning := shardRecord(t, restored, "exp-1", 1)
	if scanning.State != impl.ShardStateScanning {
		t.Fatalf("restored scanning shard = %+v, want scanning", scanning)
	}
	if _, err := restored.SealShard("exp-1", 1, []string{"order_id"}); err != nil {
		t.Fatalf("seal after restore failed: %v", err)
	}
	if _, err := restored.AssembleArtifact("exp-1", []int{0, 1}); err != nil {
		t.Fatalf("assemble after restore failed: %v", err)
	}

	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.ExportState("exp-1"); !ok {
		t.Fatal("export lost after malformed restore")
	}
}
