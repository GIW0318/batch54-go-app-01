package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-file-01"
)

func newRegistry(t *testing.T) *impl.FileDigestScanRegistry {
	t.Helper()
	return impl.NewFileDigestScanRegistry(impl.ScanConfig{
		MaxQuarantineBytes: 1 << 20,
		ScannerVersion:     1,
	})
}

func mustRegister(t *testing.T, r *impl.FileDigestScanRegistry, digest, tenant, declaredType string, size int64) impl.DigestEntry {
	t.Helper()
	entry, err := r.RegisterUpload(impl.UploadRequest{
		Digest:       digest,
		TenantID:     tenant,
		DeclaredType: declaredType,
		SizeBytes:    size,
	})
	if err != nil {
		t.Fatalf("RegisterUpload(%q, %q) error: %v", digest, tenant, err)
	}
	return entry
}

func mustReportClean(t *testing.T, r *impl.FileDigestScanRegistry, digest string, version int) impl.DigestEntry {
	t.Helper()
	entry, err := r.ReportVerdict(digest, version, impl.VerdictClean)
	if err != nil {
		t.Fatalf("ReportVerdict(%q, %d, clean) error: %v", digest, version, err)
	}
	return entry
}

func TestRegisterUploadCreatesSharedEntry(t *testing.T) {
	r := newRegistry(t)
	entry := mustRegister(t, r, "sha256:aaa", "tenant-a", "image", 120)
	if entry.State != impl.DigestStateUnscanned {
		t.Fatalf("new entry state = %q, want %q", entry.State, impl.DigestStateUnscanned)
	}
	if entry.RefCount != 1 || entry.SizeBytes != 120 || entry.Risk != impl.RiskLow {
		t.Fatalf("new entry = %+v, want ref=1 size=120 risk=low", entry)
	}
	if got := r.QuarantineBytes(); got != 120 {
		t.Fatalf("quarantine bytes = %d, want 120", got)
	}
}

func TestDuplicateUploadSharesCapacity(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:same", "tenant-a", "document", 100)
	second := mustRegister(t, r, "sha256:same", "tenant-b", "document", 100)
	if second.RefCount != 2 {
		t.Fatalf("ref count after duplicate upload = %d, want 2", second.RefCount)
	}
	if got := r.QuarantineBytes(); got != 100 {
		t.Fatalf("quarantine bytes after duplicate upload = %d, want 100", got)
	}
	if refs := r.Refs("sha256:same"); len(refs) != 2 {
		t.Fatalf("reference count = %d, want 2", len(refs))
	}
}

func TestStartScanMergesSameDigestVersion(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:scan", "tenant-a", "document", 64)
	first, err := r.StartScan("sha256:scan")
	if err != nil {
		t.Fatalf("first StartScan error: %v", err)
	}
	second, err := r.StartScan("sha256:scan")
	if err != nil {
		t.Fatalf("second StartScan error: %v", err)
	}
	if first.TaskID == "" || first.TaskID != second.TaskID {
		t.Fatalf("scan task ids = %q and %q, want one shared id", first.TaskID, second.TaskID)
	}
	if first.Version != 1 || first.Digest != "sha256:scan" {
		t.Fatalf("scan task = %+v, want digest sha256:scan version 1", first)
	}
	entry, ok := r.EntryState("sha256:scan")
	if !ok || entry.State != impl.DigestStateScanning {
		t.Fatalf("entry after scan start = %+v ok=%v, want scanning", entry, ok)
	}
	task, ok := r.ScanTaskFor("sha256:scan", 1)
	if !ok || task.TaskID != first.TaskID {
		t.Fatalf("ScanTaskFor = %+v ok=%v, want task %q", task, ok, first.TaskID)
	}
}

func TestDifferentDigestsKeepOwnCapacityAndTask(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:one", "tenant-a", "image", 100)
	mustRegister(t, r, "sha256:two", "tenant-a", "image", 50)
	if got := r.QuarantineBytes(); got != 150 {
		t.Fatalf("quarantine bytes = %d, want 150", got)
	}
	one, err := r.StartScan("sha256:one")
	if err != nil {
		t.Fatalf("StartScan one error: %v", err)
	}
	two, err := r.StartScan("sha256:two")
	if err != nil {
		t.Fatalf("StartScan two error: %v", err)
	}
	if one.TaskID == two.TaskID {
		t.Fatalf("different digests share one scan task %q", one.TaskID)
	}
}

func TestReportCleanVerdictRecordsVersion(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:clean", "tenant-a", "image", 80)
	if _, err := r.StartScan("sha256:clean"); err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	entry := mustReportClean(t, r, "sha256:clean", 1)
	if entry.State != impl.DigestStateClean || entry.Verdict != impl.VerdictClean || entry.VerdictVersion != 1 {
		t.Fatalf("clean entry = %+v, want clean verdict at version 1", entry)
	}
	verdict, err := r.VerdictFor("sha256:clean")
	if err != nil {
		t.Fatalf("VerdictFor error: %v", err)
	}
	if verdict.State != impl.DigestStateClean || verdict.Verdict != impl.VerdictClean || verdict.Version != 1 {
		t.Fatalf("verdict = %+v, want clean at version 1", verdict)
	}
}

func TestHighRiskVerdictGoesStaleAfterVersionAdvance(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:exe", "tenant-a", "executable", 200)
	if _, err := r.StartScan("sha256:exe"); err != nil {
		t.Fatalf("StartScan v1 error: %v", err)
	}
	entry := mustReportClean(t, r, "sha256:exe", 1)
	if entry.Risk != impl.RiskHigh {
		t.Fatalf("risk = %q, want high", entry.Risk)
	}

	version, err := r.AdvanceScannerVersion()
	if err != nil {
		t.Fatalf("AdvanceScannerVersion error: %v", err)
	}
	if version != 2 {
		t.Fatalf("advanced version = %d, want 2", version)
	}
	verdict, err := r.VerdictFor("sha256:exe")
	if err != nil {
		t.Fatalf("VerdictFor after advance error: %v", err)
	}
	if verdict.State != impl.DigestStateStale || verdict.Version != 1 {
		t.Fatalf("verdict after advance = %+v, want stale with old version 1", verdict)
	}

	task, err := r.StartScan("sha256:exe")
	if err != nil {
		t.Fatalf("StartScan v2 error: %v", err)
	}
	if task.Version != 2 {
		t.Fatalf("rescan version = %d, want 2", task.Version)
	}
	entry = mustReportClean(t, r, "sha256:exe", 2)
	if entry.State != impl.DigestStateClean || entry.VerdictVersion != 2 {
		t.Fatalf("entry after rescan = %+v, want clean at version 2", entry)
	}
}

func TestReportInfectedVerdict(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:bad", "tenant-a", "archive", 300)
	if _, err := r.StartScan("sha256:bad"); err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	entry, err := r.ReportVerdict("sha256:bad", 1, impl.VerdictInfected)
	if err != nil {
		t.Fatalf("ReportVerdict infected error: %v", err)
	}
	if entry.State != impl.DigestStateInfected || entry.Verdict != impl.VerdictInfected {
		t.Fatalf("infected entry = %+v, want infected verdict", entry)
	}
	verdict, err := r.VerdictFor("sha256:bad")
	if err != nil {
		t.Fatalf("VerdictFor error: %v", err)
	}
	if verdict.State != impl.DigestStateInfected || verdict.Verdict != impl.VerdictInfected || verdict.Version != 1 {
		t.Fatalf("infected verdict = %+v, want infected at version 1", verdict)
	}
}

func TestReleaseOneRefKeepsCapacityAndVerdict(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:shared", "tenant-a", "document", 100)
	mustRegister(t, r, "sha256:shared", "tenant-b", "document", 100)
	if _, err := r.StartScan("sha256:shared"); err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	mustReportClean(t, r, "sha256:shared", 1)

	entry, err := r.ReleaseUpload("sha256:shared", "tenant-a")
	if err != nil {
		t.Fatalf("ReleaseUpload error: %v", err)
	}
	if entry.RefCount != 1 {
		t.Fatalf("ref count after one release = %d, want 1", entry.RefCount)
	}
	if got := r.QuarantineBytes(); got != 100 {
		t.Fatalf("quarantine bytes after one release = %d, want 100", got)
	}
	verdict, err := r.VerdictFor("sha256:shared")
	if err != nil {
		t.Fatalf("VerdictFor after one release error: %v", err)
	}
	if verdict.Verdict != impl.VerdictClean {
		t.Fatalf("verdict after one release = %+v, want clean", verdict)
	}
}

func TestLastReleaseReturnsCapacityAndAllowsEviction(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:gone", "tenant-a", "document", 100)
	mustRegister(t, r, "sha256:gone", "tenant-b", "document", 100)
	if _, err := r.ReleaseUpload("sha256:gone", "tenant-a"); err != nil {
		t.Fatalf("first ReleaseUpload error: %v", err)
	}
	entry, err := r.ReleaseUpload("sha256:gone", "tenant-b")
	if err != nil {
		t.Fatalf("last ReleaseUpload error: %v", err)
	}
	if entry.RefCount != 0 || entry.State != impl.DigestStateEvictable {
		t.Fatalf("entry after last release = %+v, want ref 0 and evictable", entry)
	}
	if got := r.QuarantineBytes(); got != 0 {
		t.Fatalf("quarantine bytes after last release = %d, want 0", got)
	}
	if err := r.Evict("sha256:gone"); err != nil {
		t.Fatalf("Evict error: %v", err)
	}
	if _, ok := r.EntryState("sha256:gone"); ok {
		t.Fatalf("entry still present after eviction")
	}
	if _, err := r.VerdictFor("sha256:gone"); !errors.Is(err, impl.ErrDigestNotFound) {
		t.Fatalf("VerdictFor evicted digest error = %v, want %v", err, impl.ErrDigestNotFound)
	}
}

func TestEvictRejectedWhileReferencesRemain(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:busy", "tenant-a", "image", 10)
	if err := r.Evict("sha256:busy"); !errors.Is(err, impl.ErrDigestInUse) {
		t.Fatalf("Evict referenced digest error = %v, want %v", err, impl.ErrDigestInUse)
	}
}

func TestReportVerdictRejectsWrongVersion(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:ver", "tenant-a", "image", 10)
	if _, err := r.StartScan("sha256:ver"); err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	if _, err := r.ReportVerdict("sha256:ver", 2, impl.VerdictClean); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("wrong version verdict error = %v, want %v", err, impl.ErrVersionMismatch)
	}
}

func TestReportVerdictRequiresScanTask(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:notask", "tenant-a", "image", 10)
	if _, err := r.ReportVerdict("sha256:notask", 1, impl.VerdictClean); !errors.Is(err, impl.ErrScanTaskNotFound) {
		t.Fatalf("verdict without task error = %v, want %v", err, impl.ErrScanTaskNotFound)
	}
}

func TestConcurrentUploadsShareOneTaskAndCapacity(t *testing.T) {
	r := newRegistry(t)
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := r.RegisterUpload(impl.UploadRequest{
				Digest:       "sha256:concurrent",
				TenantID:     "tenant-" + string(rune('a'+n)),
				DeclaredType: "image",
				SizeBytes:    64,
			})
			if err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if failures != 0 {
		t.Fatalf("concurrent registrations failed: %d", failures)
	}
	entry, ok := r.EntryState("sha256:concurrent")
	if !ok || entry.RefCount != workers {
		t.Fatalf("concurrent entry = %+v ok=%v, want ref count %d", entry, ok, workers)
	}
	if got := r.QuarantineBytes(); got != 64 {
		t.Fatalf("quarantine bytes = %d, want 64", got)
	}
	if refs := r.Refs("sha256:concurrent"); len(refs) != workers {
		t.Fatalf("reference count = %d, want %d", len(refs), workers)
	}
	first, err := r.StartScan("sha256:concurrent")
	if err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	second, err := r.StartScan("sha256:concurrent")
	if err != nil {
		t.Fatalf("second StartScan error: %v", err)
	}
	if first.TaskID != second.TaskID {
		t.Fatalf("concurrent digest has two tasks: %q and %q", first.TaskID, second.TaskID)
	}
}

func TestSnapshotRestoreKeepsRefsAndVerdict(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:snap", "tenant-a", "document", 100)
	mustRegister(t, r, "sha256:snap", "tenant-b", "document", 100)
	if _, err := r.StartScan("sha256:snap"); err != nil {
		t.Fatalf("StartScan error: %v", err)
	}
	mustReportClean(t, r, "sha256:snap", 1)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	restored := newRegistry(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	entry, ok := restored.EntryState("sha256:snap")
	if !ok || entry.RefCount != 2 || entry.State != impl.DigestStateClean {
		t.Fatalf("restored entry = %+v ok=%v, want ref 2 clean", entry, ok)
	}
	if got := restored.QuarantineBytes(); got != 100 {
		t.Fatalf("restored quarantine bytes = %d, want 100", got)
	}
	verdict, err := restored.VerdictFor("sha256:snap")
	if err != nil {
		t.Fatalf("restored VerdictFor error: %v", err)
	}
	if verdict.Verdict != impl.VerdictClean || verdict.Version != 1 {
		t.Fatalf("restored verdict = %+v, want clean at version 1", verdict)
	}
	if refs := restored.Refs("sha256:snap"); len(refs) != 2 {
		t.Fatalf("restored reference count = %d, want 2", len(refs))
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	r := newRegistry(t)
	mustRegister(t, r, "sha256:keep", "tenant-a", "image", 10)
	if _, err := r.Snapshot(); err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	if err := r.Restore([]byte("not-a-registry-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore corrupt error = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if _, ok := r.EntryState("sha256:keep"); !ok {
		t.Fatalf("entry disappeared after rejected restore")
	}
}
