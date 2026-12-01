package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-10"
)

var archiveBaseTime = time.Date(2026, 5, 12, 8, 30, 0, 0, time.UTC)

func newArchiveService(maxBytes int64, maxReplays int) *impl.EventArchiveReplay {
	return impl.NewEventArchiveReplay(impl.ArchiveConfig{
		MaxPackageBytes:      maxBytes,
		MaxConcurrentReplays: maxReplays,
		RetentionDays: map[string]int{
			"debug":    30,
			"business": 90,
			"audit":    365,
		},
	})
}

func createArchive(t *testing.T, a *impl.EventArchiveReplay, packageID, category string) impl.ArchivePackage {
	t.Helper()
	pkg, err := a.CreateArchive(packageID, category)
	if err != nil {
		t.Fatalf("CreateArchive(%q,%q) failed: %v", packageID, category, err)
	}
	return pkg
}

func appendArchiveEvent(t *testing.T, a *impl.EventArchiveReplay, packageID string, eventID, size int64) impl.ArchivePackage {
	t.Helper()
	pkg, err := a.AppendEvent(packageID, eventID, size)
	if err != nil {
		t.Fatalf("AppendEvent(%q,%d,%d) failed: %v", packageID, eventID, size, err)
	}
	return pkg
}

func sealArchive(t *testing.T, a *impl.EventArchiveReplay, packageID string) impl.ArchivePackage {
	t.Helper()
	pkg, err := a.SealArchive(packageID)
	if err != nil {
		t.Fatalf("SealArchive(%q) failed: %v", packageID, err)
	}
	return pkg
}

func requestArchiveReplay(t *testing.T, a *impl.EventArchiveReplay, packageID, handleID string) impl.ReplayHandle {
	t.Helper()
	handle, err := a.RequestReplay(packageID, handleID)
	if err != nil {
		t.Fatalf("RequestReplay(%q,%q) failed: %v", packageID, handleID, err)
	}
	return handle
}

func TestCreateArchiveStartsBuilding(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)

	pkg := createArchive(t, service, "pkg-1", "business")
	if pkg.PackageID != "pkg-1" || pkg.Category != "business" {
		t.Fatalf("package identity = %+v, want pkg-1/business", pkg)
	}
	if pkg.State != impl.ArchiveStateBuilding || pkg.EventCount != 0 {
		t.Fatalf("new package = %+v, want building with no events", pkg)
	}
	if _, err := service.CreateArchive("pkg-1", "business"); !errors.Is(err, impl.ErrPackageExists) {
		t.Fatalf("duplicate package error = %v, want ErrPackageExists", err)
	}
	if _, err := service.CreateArchive("   ", "business"); !errors.Is(err, impl.ErrInvalidPackageID) {
		t.Fatalf("blank package id error = %v, want ErrInvalidPackageID", err)
	}
}

func TestUnknownCategoryRejected(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)

	if _, err := service.CreateArchive("pkg-1", "unknown"); !errors.Is(err, impl.ErrInvalidCategory) {
		t.Fatalf("unknown category error = %v, want ErrInvalidCategory", err)
	}
	if _, ok := service.ArchiveState("pkg-1"); ok {
		t.Fatal("package with unknown category was created")
	}
}

func TestAppendEventsBuildsRangeAndOrder(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")

	appendArchiveEvent(t, service, "pkg-1", 100, 10)
	pkg := appendArchiveEvent(t, service, "pkg-1", 104, 12)
	if pkg.FromEventID != 100 || pkg.ToEventID != 104 || pkg.EventCount != 2 {
		t.Fatalf("range after two events = %+v, want 100..104 count 2", pkg)
	}
	pkg = appendArchiveEvent(t, service, "pkg-1", 109, 8)
	if pkg.FromEventID != 100 || pkg.ToEventID != 109 || pkg.EventCount != 3 || pkg.TotalBytes != 30 {
		t.Fatalf("range after three events = %+v, want 100..109 count 3 bytes 30", pkg)
	}
	if _, err := service.AppendEvent("pkg-1", 99, 5); !errors.Is(err, impl.ErrEventOutOfOrder) {
		t.Fatalf("out of order append error = %v, want ErrEventOutOfOrder", err)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.EventCount != 3 || state.ToEventID != 109 {
		t.Fatalf("package after rejected append = %+v, want unchanged range", state)
	}
}

func TestAppendAfterSealRejected(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 100, 10)
	sealArchive(t, service, "pkg-1")

	if _, err := service.AppendEvent("pkg-1", 101, 10); !errors.Is(err, impl.ErrPackageSealed) {
		t.Fatalf("append after seal error = %v, want ErrPackageSealed", err)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.EventCount != 1 || state.ToEventID != 100 {
		t.Fatalf("sealed package after append = %+v, want immutable range", state)
	}
}

func TestEmptySealRejected(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "debug")

	if _, err := service.SealArchive("pkg-1"); !errors.Is(err, impl.ErrPackageEmpty) {
		t.Fatalf("empty seal error = %v, want ErrPackageEmpty", err)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.State != impl.ArchiveStateBuilding {
		t.Fatalf("package after empty seal = %+v, want still building", state)
	}
}

func TestSealComputesDigestAndRetention(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 200, 100)
	appendArchiveEvent(t, service, "pkg-1", 201, 200)

	pkg := sealArchive(t, service, "pkg-1")
	if pkg.State != impl.ArchiveStateSealed {
		t.Fatalf("sealed state = %q, want %q", pkg.State, impl.ArchiveStateSealed)
	}
	if pkg.Digest == "" {
		t.Fatal("sealed package has empty digest")
	}
	if pkg.RetentionDays != 90 {
		t.Fatalf("retention days = %d, want 90", pkg.RetentionDays)
	}
	if !pkg.SealedAt.Equal(archiveBaseTime) {
		t.Fatalf("sealed at = %v, want %v", pkg.SealedAt, archiveBaseTime)
	}
	wantExpiry := archiveBaseTime.Add(90 * 24 * time.Hour)
	if !pkg.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("expires at = %v, want %v", pkg.ExpiresAt, wantExpiry)
	}

	report, err := service.VerifyDigest("pkg-1")
	if err != nil {
		t.Fatalf("VerifyDigest failed: %v", err)
	}
	if !report.Valid || report.Digest != pkg.Digest || report.FromEventID != 200 || report.ToEventID != 201 || report.EventCount != 2 {
		t.Fatalf("digest report = %+v, want valid 200..201 count 2", report)
	}
	retention, err := service.Retention("pkg-1")
	if err != nil {
		t.Fatalf("Retention failed: %v", err)
	}
	if retention.RetentionDays != 90 || retention.Expired || !retention.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("retention info = %+v, want 90 days not expired", retention)
	}
}

func TestAppendSizeLimitEnforced(t *testing.T) {
	service := newArchiveService(100, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")

	appendArchiveEvent(t, service, "pkg-1", 1, 60)
	appendArchiveEvent(t, service, "pkg-1", 2, 30)
	if _, err := service.AppendEvent("pkg-1", 3, 20); !errors.Is(err, impl.ErrPackageSizeLimit) {
		t.Fatalf("size limit error = %v, want ErrPackageSizeLimit", err)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.TotalBytes != 90 || state.EventCount != 2 {
		t.Fatalf("package after rejected append = %+v, want 90 bytes and 2 events", state)
	}
}

func TestSealRejectsOverlappingRange(t *testing.T) {
	service := newArchiveService(4096, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 100, 10)
	appendArchiveEvent(t, service, "pkg-1", 110, 10)
	sealArchive(t, service, "pkg-1")

	createArchive(t, service, "pkg-2", "business")
	appendArchiveEvent(t, service, "pkg-2", 102, 10)
	appendArchiveEvent(t, service, "pkg-2", 108, 10)
	if _, err := service.SealArchive("pkg-2"); !errors.Is(err, impl.ErrArchiveOverlap) {
		t.Fatalf("overlapping seal error = %v, want ErrArchiveOverlap", err)
	}
	state, ok := service.ArchiveState("pkg-2")
	if !ok || state.State != impl.ArchiveStateBuilding {
		t.Fatalf("overlapping package after seal = %+v, want building", state)
	}
}

func TestRequestReplayRejectsTamperedDigest(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "audit")
	appendArchiveEvent(t, service, "pkg-1", 500, 50)
	pkg := sealArchive(t, service, "pkg-1")

	report, err := service.VerifyDigest("pkg-1")
	if err != nil || !report.Valid {
		t.Fatalf("VerifyDigest before tamper = %+v, %v", report, err)
	}
	data, err := service.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	raw := string(data)
	if !strings.Contains(raw, pkg.Digest) {
		t.Fatalf("snapshot does not contain digest %q", pkg.Digest)
	}
	tampered := strings.ReplaceAll(raw, pkg.Digest, strings.Repeat("0", len(pkg.Digest)))
	restored := newArchiveService(1024, 4)
	restored.SetNow(archiveBaseTime)
	if err := restored.Restore([]byte(tampered)); err != nil {
		t.Fatalf("Restore(tampered) failed: %v", err)
	}

	if _, err := restored.RequestReplay("pkg-1", "h-1"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("replay with tampered digest error = %v, want ErrDigestMismatch", err)
	}
	if _, ok := restored.ReplayState("h-1"); ok {
		t.Fatal("replay handle created despite digest mismatch")
	}
}

func TestRequestReplayRejectsExpiredRetention(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "debug")
	appendArchiveEvent(t, service, "pkg-1", 1, 10)
	pkg := sealArchive(t, service, "pkg-1")

	service.SetNow(pkg.ExpiresAt.Add(-time.Second))
	handle := requestArchiveReplay(t, service, "pkg-1", "h-early")
	if handle.State != impl.ReplayStateExecuting {
		t.Fatalf("early replay state = %q, want executing", handle.State)
	}
	if _, err := service.ReleaseReplay("h-early"); err != nil {
		t.Fatalf("ReleaseReplay failed: %v", err)
	}

	service.SetNow(pkg.ExpiresAt)
	if _, err := service.RequestReplay("pkg-1", "h-late"); !errors.Is(err, impl.ErrRetentionExpired) {
		t.Fatalf("expired replay error = %v, want ErrRetentionExpired", err)
	}
}

func TestConcurrentReplayLimitEnforced(t *testing.T) {
	service := newArchiveService(1024, 2)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 1, 10)
	sealArchive(t, service, "pkg-1")

	requestArchiveReplay(t, service, "pkg-1", "h-1")
	requestArchiveReplay(t, service, "pkg-1", "h-2")
	if _, err := service.RequestReplay("pkg-1", "h-3"); !errors.Is(err, impl.ErrReplayLimit) {
		t.Fatalf("third replay error = %v, want ErrReplayLimit", err)
	}
	if _, err := service.ReleaseReplay("h-1"); err != nil {
		t.Fatalf("ReleaseReplay(h-1) failed: %v", err)
	}
	requestArchiveReplay(t, service, "pkg-1", "h-3")
}

func TestReleaseReplayCompletesAndRejectsSecondRelease(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 1, 10)
	sealArchive(t, service, "pkg-1")

	handle := requestArchiveReplay(t, service, "pkg-1", "h-1")
	if handle.State != impl.ReplayStateExecuting || !handle.RequestedAt.Equal(archiveBaseTime) {
		t.Fatalf("requested handle = %+v, want executing at base time", handle)
	}
	released, err := service.ReleaseReplay("h-1")
	if err != nil {
		t.Fatalf("ReleaseReplay failed: %v", err)
	}
	if released.State != impl.ReplayStateCompleted {
		t.Fatalf("released state = %q, want completed", released.State)
	}
	if !released.FinishedAt.Equal(archiveBaseTime) {
		t.Fatalf("finished at = %v, want %v", released.FinishedAt, archiveBaseTime)
	}
	if _, err := service.ReleaseReplay("h-1"); !errors.Is(err, impl.ErrReplayState) {
		t.Fatalf("second release error = %v, want ErrReplayState", err)
	}
	if _, err := service.ReleaseReplay("missing"); !errors.Is(err, impl.ErrReplayNotFound) {
		t.Fatalf("unknown release error = %v, want ErrReplayNotFound", err)
	}
}

func TestDestroyRequiresExpiredRetention(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 1, 10)
	pkg := sealArchive(t, service, "pkg-1")

	if _, err := service.DestroyArchive("pkg-1"); !errors.Is(err, impl.ErrRetentionActive) {
		t.Fatalf("destroy before expiry error = %v, want ErrRetentionActive", err)
	}
	service.SetNow(pkg.ExpiresAt.Add(time.Hour))
	result, err := service.DestroyArchive("pkg-1")
	if err != nil {
		t.Fatalf("destroy after expiry failed: %v", err)
	}
	if !result.Destroyed || result.At.IsZero() {
		t.Fatalf("destroy result = %+v, want destroyed with timestamp", result)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.State != impl.ArchiveStateDestroyed || state.DestroyedAt.IsZero() {
		t.Fatalf("destroyed package = %+v, want destroyed state", state)
	}
}

func TestDestroyBlockedByActiveReplay(t *testing.T) {
	service := newArchiveService(1024, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 1, 10)
	pkg := sealArchive(t, service, "pkg-1")
	requestArchiveReplay(t, service, "pkg-1", "h-1")

	service.SetNow(pkg.ExpiresAt.Add(time.Hour))
	result, err := service.DestroyArchive("pkg-1")
	if !errors.Is(err, impl.ErrReplayActive) {
		t.Fatalf("destroy with active replay error = %v, want ErrReplayActive", err)
	}
	if result.Destroyed || result.ActiveReplays != 1 || result.Reason == "" {
		t.Fatalf("blocked destroy result = %+v, want active replay reason", result)
	}
	state, ok := service.ArchiveState("pkg-1")
	if !ok || state.State != impl.ArchiveStateSealed {
		t.Fatalf("package after blocked destroy = %+v, want still sealed", state)
	}

	if _, err := service.ReleaseReplay("h-1"); err != nil {
		t.Fatalf("ReleaseReplay failed: %v", err)
	}
	result, err = service.DestroyArchive("pkg-1")
	if err != nil || !result.Destroyed {
		t.Fatalf("destroy after release = %+v, %v", result, err)
	}
}

func TestSnapshotRestorePreservesPackagesAndHandles(t *testing.T) {
	service := newArchiveService(4096, 4)
	service.SetNow(archiveBaseTime)
	createArchive(t, service, "pkg-1", "business")
	appendArchiveEvent(t, service, "pkg-1", 10, 100)
	pkg := sealArchive(t, service, "pkg-1")
	createArchive(t, service, "pkg-2", "business")
	appendArchiveEvent(t, service, "pkg-2", 20, 50)
	requestArchiveReplay(t, service, "pkg-1", "h-1")

	data, err := service.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArchiveService(4096, 4)
	restored.SetNow(archiveBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first, ok := restored.ArchiveState("pkg-1")
	if !ok || first.State != impl.ArchiveStateSealed || first.Digest != pkg.Digest {
		t.Fatalf("restored pkg-1 = %+v, want sealed with original digest", first)
	}
	second, ok := restored.ArchiveState("pkg-2")
	if !ok || second.State != impl.ArchiveStateBuilding || second.FromEventID != 20 || second.EventCount != 1 {
		t.Fatalf("restored pkg-2 = %+v, want building 20..20", second)
	}
	handle, ok := restored.ReplayState("h-1")
	if !ok || handle.State != impl.ReplayStateExecuting || handle.PackageID != "pkg-1" {
		t.Fatalf("restored replay handle = %+v, want executing on pkg-1", handle)
	}
	archives := restored.ListArchives("business")
	if len(archives) != 2 || archives[0].PackageID != "pkg-1" || archives[1].PackageID != "pkg-2" {
		t.Fatalf("restored archives = %+v, want pkg-1 then pkg-2", archives)
	}

	if err := restored.Restore([]byte("{\"packages\":[")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := restored.ArchiveState("pkg-1"); !ok || state.State != impl.ArchiveStateSealed {
		t.Fatalf("pkg-1 after malformed restore = %+v, want unchanged", state)
	}
}
