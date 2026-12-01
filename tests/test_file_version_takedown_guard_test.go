package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-09"
)

var takedownBaseTime = time.Date(2026, 7, 21, 14, 5, 0, 0, time.UTC)

func newTakedownTestGuard(cfg impl.TakedownConfig) *impl.FileVersionTakedownGuard {
	if cfg.MaxVersionsPerFile == 0 {
		cfg.MaxVersionsPerFile = 8
	}
	if cfg.MaxPendingReviews == 0 {
		cfg.MaxPendingReviews = 4
	}
	guard := impl.NewFileVersionTakedownGuard(cfg)
	guard.SetNow(takedownBaseTime)
	return guard
}

func mustRegisterVersion(t *testing.T, guard *impl.FileVersionTakedownGuard, fileID, versionID, digest string) impl.FileVersion {
	t.Helper()
	version, err := guard.RegisterVersion(fileID, versionID, digest)
	if err != nil {
		t.Fatalf("RegisterVersion(%q,%q) failed: %v", fileID, versionID, err)
	}
	return version
}

func mustIsolateByScrub(t *testing.T, guard *impl.FileVersionTakedownGuard, fileID, versionID string) impl.FileVersion {
	t.Helper()
	result, err := guard.InspectVersion(fileID, versionID, "observed-mismatch")
	if err != nil {
		t.Fatalf("InspectVersion(%q,%q) failed: %v", fileID, versionID, err)
	}
	if !result.Isolated {
		t.Fatalf("InspectVersion(%q,%q) did not isolate the version", fileID, versionID)
	}
	return result.Version
}

func mustVersionState(t *testing.T, guard *impl.FileVersionTakedownGuard, fileID, versionID string) impl.FileVersion {
	t.Helper()
	version, ok := guard.VersionState(fileID, versionID)
	if !ok {
		t.Fatalf("VersionState(%q,%q) not found", fileID, versionID)
	}
	return version
}

func mustPrepareDerivedCandidate(t *testing.T, guard *impl.FileVersionTakedownGuard, fileID, sourceID, derivedID string) impl.FileVersion {
	t.Helper()
	mustRegisterVersion(t, guard, fileID, sourceID, "digest-source")
	mustIsolateByScrub(t, guard, fileID, sourceID)
	if _, err := guard.NotifyStakeholder(fileID, sourceID, "email"); err != nil {
		t.Fatalf("NotifyStakeholder(%q,%q) failed: %v", fileID, sourceID, err)
	}
	derived, err := guard.CreateDerivedVersion(fileID, sourceID, derivedID, "redact", "digest-derived")
	if err != nil {
		t.Fatalf("CreateDerivedVersion(%q,%q) failed: %v", fileID, derivedID, err)
	}
	return derived
}

func TestRegisterVersionValidatesAndPublishes(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})

	first := mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	if first.State != impl.VersionStateVisible {
		t.Fatalf("first version state = %q, want %q", first.State, impl.VersionStateVisible)
	}
	if first.Order != 1 || !first.RegisteredAt.Equal(takedownBaseTime) {
		t.Fatalf("first version meta = %+v, want order 1 at base time", first)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || !downloadable {
		t.Fatalf("Downloadable(v1) = %v,%v want true", downloadable, err)
	}
	if current, err := guard.CurrentVersion("file-1"); err != nil || current != "v1" {
		t.Fatalf("CurrentVersion = %q,%v want v1", current, err)
	}
	mustRegisterVersion(t, guard, "file-1", "v2", "digest-b")
	if current, err := guard.CurrentVersion("file-1"); err != nil || current != "v2" {
		t.Fatalf("CurrentVersion after second version = %q,%v want v2", current, err)
	}
	if _, err := guard.RegisterVersion("  ", "v9", "digest"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank file error = %v, want ErrInvalidVersion", err)
	}
	if _, err := guard.RegisterVersion("file-1", " ", "digest"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := guard.RegisterVersion("file-1", "v9", " "); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank digest error = %v, want ErrInvalidVersion", err)
	}
	if _, ok := guard.VersionState("file-1", "missing"); ok {
		t.Fatal("VersionState(missing) found, want absent")
	}
	if _, err := guard.CurrentVersion("file-missing"); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("CurrentVersion(missing file) error = %v, want ErrFileNotFound", err)
	}
}

func TestDuplicateVersionAndLimit(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{MaxVersionsPerFile: 2})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	mustRegisterVersion(t, guard, "file-1", "v2", "digest-b")

	if _, err := guard.RegisterVersion("file-1", "v3", "digest-c"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("third version error = %v, want ErrVersionLimit", err)
	}
	if _, err := guard.RegisterVersion("file-1", "v1", "digest-a"); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}
	if current, err := guard.CurrentVersion("file-1"); err != nil || current != "v2" {
		t.Fatalf("CurrentVersion = %q,%v want v2", current, err)
	}
}

func TestInspectMatchKeepsVisible(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	result, err := guard.InspectVersion("file-1", "v1", "digest-a")
	if err != nil {
		t.Fatalf("InspectVersion failed: %v", err)
	}
	if !result.Matched || result.Isolated {
		t.Fatalf("inspection result = %+v, want matched and not isolated", result)
	}
	if result.Version.State != impl.VersionStateVisible {
		t.Fatalf("inspected version state = %q, want visible", result.Version.State)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || !downloadable {
		t.Fatalf("Downloadable after match = %v,%v want true", downloadable, err)
	}
	if _, err := guard.InspectVersion("file-1", "missing", "digest-a"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("inspection of unknown version error = %v, want ErrVersionNotFound", err)
	}
	if _, err := guard.InspectVersion("file-1", "v1", "   "); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank observed digest error = %v, want ErrInvalidVersion", err)
	}
}

func TestInspectMismatchIsolatesAndBlocksDownload(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	result, err := guard.InspectVersion("file-1", "v1", "digest-tampered")
	if err != nil {
		t.Fatalf("InspectVersion failed: %v", err)
	}
	if result.Matched || !result.Isolated {
		t.Fatalf("inspection result = %+v, want mismatch isolated", result)
	}
	version := mustVersionState(t, guard, "file-1", "v1")
	if version.State != impl.VersionStateIsolated || version.IsolatedBy != impl.IsolationScrub {
		t.Fatalf("isolated version = %+v, want scrub isolation", version)
	}
	if version.Reason != "digest_mismatch" {
		t.Fatalf("isolation reason = %q, want digest_mismatch", version.Reason)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || downloadable {
		t.Fatalf("Downloadable after mismatch = %v,%v want false", downloadable, err)
	}
	if _, err := guard.CurrentVersion("file-1"); !errors.Is(err, impl.ErrNoVisibleVersion) {
		t.Fatalf("CurrentVersion after isolation error = %v, want ErrNoVisibleVersion", err)
	}
	if _, err := guard.InspectVersion("file-1", "v1", "digest-a"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("second inspection error = %v, want ErrVersionState", err)
	}
}

func TestComplaintIsolatesAndDeduplicates(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	version, err := guard.FileComplaint("file-1", "v1", "complaint-1", "copyright")
	if err != nil {
		t.Fatalf("FileComplaint failed: %v", err)
	}
	if version.State != impl.VersionStateIsolated || version.IsolatedBy != impl.IsolationComplaint {
		t.Fatalf("complained version = %+v, want complaint isolation", version)
	}
	if version.Reason != "copyright" {
		t.Fatalf("complaint reason = %q, want copyright", version.Reason)
	}
	if _, err := guard.FileComplaint("file-1", "v1", "complaint-1", "copyright-second"); !errors.Is(err, impl.ErrComplaintExists) {
		t.Fatalf("duplicate complaint error = %v, want ErrComplaintExists", err)
	}
	version = mustVersionState(t, guard, "file-1", "v1")
	if version.Reason != "copyright" {
		t.Fatalf("reason after duplicate complaint = %q, want copyright", version.Reason)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || downloadable {
		t.Fatalf("Downloadable after complaint = %v,%v want false", downloadable, err)
	}
	if _, err := guard.FileComplaint("file-1", "v1", "  ", "copyright"); !errors.Is(err, impl.ErrInvalidComplaint) {
		t.Fatalf("blank complaint id error = %v, want ErrInvalidComplaint", err)
	}
}

func TestComplaintRequiresVisibleVersion(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	if _, err := guard.FileComplaint("file-1", "v1", "complaint-1", "copyright"); err != nil {
		t.Fatalf("first complaint failed: %v", err)
	}
	if _, err := guard.FileComplaint("file-1", "v1", "complaint-2", "copyright"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("complaint on isolated version error = %v, want ErrVersionState", err)
	}
	if _, err := guard.FileComplaint("file-1", "missing", "complaint-3", "copyright"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("complaint on unknown version error = %v, want ErrVersionNotFound", err)
	}
	if _, err := guard.FileComplaint("file-missing", "v1", "complaint-4", "copyright"); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("complaint on unknown file error = %v, want ErrFileNotFound", err)
	}
}

func TestDerivedVersionRequiresIsolatedSource(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	if _, err := guard.CreateDerivedVersion("file-1", "v1", "v2", "redact", "digest-r"); !errors.Is(err, impl.ErrDerivedSource) {
		t.Fatalf("derived from visible source error = %v, want ErrDerivedSource", err)
	}
	mustIsolateByScrub(t, guard, "file-1", "v1")
	if _, err := guard.CreateDerivedVersion("file-1", "v1", "v2", "  ", "digest-r"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank transform error = %v, want ErrInvalidVersion", err)
	}
	if _, err := guard.CreateDerivedVersion("file-1", "v1", "v1", "redact", "digest-r"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("derived reusing source id error = %v, want ErrInvalidVersion", err)
	}
	derived, err := guard.CreateDerivedVersion("file-1", "v1", "v2", "redact", "digest-r")
	if err != nil {
		t.Fatalf("CreateDerivedVersion failed: %v", err)
	}
	if derived.State != impl.VersionStateDerived || derived.DerivedFrom != "v1" || derived.Transform != "redact" {
		t.Fatalf("derived version = %+v, want derived from v1 by redact", derived)
	}
	if _, err := guard.CreateDerivedVersion("file-1", "v1", "v3", "redact", "digest-r2"); !errors.Is(err, impl.ErrDerivedExists) {
		t.Fatalf("second pending derived error = %v, want ErrDerivedExists", err)
	}
}

func TestDerivedVersionHiddenUntilApproved(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	mustIsolateByScrub(t, guard, "file-1", "v1")
	derived := mustRegisterDerived(t, guard, "v1", "v2")

	if derived.State != impl.VersionStateDerived {
		t.Fatalf("derived state = %q, want %q", derived.State, impl.VersionStateDerived)
	}
	if downloadable, err := guard.Downloadable("file-1", "v2"); err != nil || downloadable {
		t.Fatalf("Downloadable(derived) = %v,%v want false", downloadable, err)
	}
	if _, err := guard.CurrentVersion("file-1"); !errors.Is(err, impl.ErrNoVisibleVersion) {
		t.Fatalf("CurrentVersion with hidden derived error = %v, want ErrNoVisibleVersion", err)
	}
	if _, err := guard.InspectVersion("file-1", "v2", "digest-r"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("inspection of derived error = %v, want ErrVersionState", err)
	}
	if _, err := guard.ApproveReview("file-1", "v2"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("approve before review error = %v, want ErrVersionState", err)
	}
}

func mustRegisterDerived(t *testing.T, guard *impl.FileVersionTakedownGuard, sourceID, derivedID string) impl.FileVersion {
	t.Helper()
	derived, err := guard.CreateDerivedVersion("file-1", sourceID, derivedID, "redact", "digest-r")
	if err != nil {
		t.Fatalf("CreateDerivedVersion(%q) failed: %v", derivedID, err)
	}
	return derived
}

func TestStartReviewRequiresStakeholderNotice(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	mustIsolateByScrub(t, guard, "file-1", "v1")
	mustRegisterDerived(t, guard, "v1", "v2")

	if _, err := guard.StartReview("file-1", "v2", "alice"); !errors.Is(err, impl.ErrNoticeRequired) {
		t.Fatalf("review without notice error = %v, want ErrNoticeRequired", err)
	}
	notice, err := guard.NotifyStakeholder("file-1", "v1", "email")
	if err != nil {
		t.Fatalf("NotifyStakeholder failed: %v", err)
	}
	if notice.Count != 1 || notice.Channel != "email" {
		t.Fatalf("notice = %+v, want first email notice", notice)
	}
	if _, err := guard.StartReview("file-1", "v2", "   "); !errors.Is(err, impl.ErrInvalidReviewer) {
		t.Fatalf("blank reviewer error = %v, want ErrInvalidReviewer", err)
	}
	version, err := guard.StartReview("file-1", "v2", "alice")
	if err != nil {
		t.Fatalf("StartReview failed: %v", err)
	}
	if version.State != impl.VersionStateInReview || version.Reviewer != "alice" {
		t.Fatalf("reviewing version = %+v, want in_review by alice", version)
	}
	if _, err := guard.StartReview("file-1", "v2", "bob"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("second start review error = %v, want ErrVersionState", err)
	}
}

func TestStartReviewValidatesVersionState(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	if _, err := guard.StartReview("file-1", "v1", "alice"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("review of visible version error = %v, want ErrVersionState", err)
	}
	if _, err := guard.StartReview("file-1", "missing", "alice"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("review of unknown version error = %v, want ErrVersionNotFound", err)
	}
	mustIsolateByScrub(t, guard, "file-1", "v1")
	if _, err := guard.StartReview("file-1", "v1", "alice"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("review of isolated version error = %v, want ErrVersionState", err)
	}
}

func TestApproveDerivedRestoresVisibility(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	candidate := mustPrepareDerivedCandidate(t, guard, "file-1", "v1", "v2")
	if _, err := guard.StartReview("file-1", candidate.VersionID, "alice"); err != nil {
		t.Fatalf("StartReview failed: %v", err)
	}
	approved, err := guard.ApproveReview("file-1", "v2")
	if err != nil {
		t.Fatalf("ApproveReview failed: %v", err)
	}
	if approved.State != impl.VersionStateVisible {
		t.Fatalf("approved state = %q, want visible", approved.State)
	}
	if downloadable, err := guard.Downloadable("file-1", "v2"); err != nil || !downloadable {
		t.Fatalf("Downloadable(approved) = %v,%v want true", downloadable, err)
	}
	if current, err := guard.CurrentVersion("file-1"); err != nil || current != "v2" {
		t.Fatalf("CurrentVersion after approval = %q,%v want v2", current, err)
	}
	source := mustVersionState(t, guard, "file-1", "v1")
	if source.State != impl.VersionStateIsolated {
		t.Fatalf("source state after approval = %q, want isolated", source.State)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || downloadable {
		t.Fatalf("Downloadable(source) = %v,%v want false", downloadable, err)
	}
}

func TestRejectDerivedTakesDownPermanently(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustPrepareDerivedCandidate(t, guard, "file-1", "v1", "v2")
	if _, err := guard.StartReview("file-1", "v2", "alice"); err != nil {
		t.Fatalf("StartReview failed: %v", err)
	}
	if _, err := guard.RejectReview("file-1", "v2", "  "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank reject reason error = %v, want ErrInvalidReason", err)
	}
	rejected, err := guard.RejectReview("file-1", "v2", "still-infringing")
	if err != nil {
		t.Fatalf("RejectReview failed: %v", err)
	}
	if rejected.State != impl.VersionStateTakenDown || rejected.Reason != "still-infringing" {
		t.Fatalf("rejected version = %+v, want taken_down for still-infringing", rejected)
	}
	if downloadable, err := guard.Downloadable("file-1", "v2"); err != nil || downloadable {
		t.Fatalf("Downloadable(rejected) = %v,%v want false", downloadable, err)
	}
	if _, err := guard.CurrentVersion("file-1"); !errors.Is(err, impl.ErrNoVisibleVersion) {
		t.Fatalf("CurrentVersion after reject error = %v, want ErrNoVisibleVersion", err)
	}
	if _, err := guard.ApproveReview("file-1", "v2"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("approve after reject error = %v, want ErrVersionState", err)
	}
	if _, err := guard.TakeDownVersion("file-1", "v2", "again"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("takedown of taken_down version error = %v, want ErrVersionState", err)
	}
}

func TestReviewConcurrencyLimit(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{MaxPendingReviews: 1})
	mustPrepareDerivedCandidate(t, guard, "file-1", "v1", "v2")
	mustPrepareDerivedCandidate(t, guard, "file-2", "v1", "v2")

	if _, err := guard.StartReview("file-1", "v2", "alice"); err != nil {
		t.Fatalf("first StartReview failed: %v", err)
	}
	if _, err := guard.StartReview("file-2", "v2", "bob"); !errors.Is(err, impl.ErrReviewLimit) {
		t.Fatalf("second StartReview error = %v, want ErrReviewLimit", err)
	}
	if state := mustVersionState(t, guard, "file-2", "v2").State; state != impl.VersionStateDerived {
		t.Fatalf("file-2 candidate state = %q, want derived", state)
	}
}

func TestSnapshotRestoreKeepsVersionState(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")
	mustIsolateByScrub(t, guard, "file-1", "v1")
	if _, err := guard.NotifyStakeholder("file-1", "v1", "email"); err != nil {
		t.Fatalf("NotifyStakeholder failed: %v", err)
	}
	mustRegisterDerived(t, guard, "v1", "v2")

	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTakedownTestGuard(impl.TakedownConfig{})
	restored.SetNow(takedownBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	source := mustVersionState(t, restored, "file-1", "v1")
	if source.State != impl.VersionStateIsolated || source.NoticeCount != 1 {
		t.Fatalf("restored source = %+v, want isolated with one notice", source)
	}
	if downloadable, err := restored.Downloadable("file-1", "v2"); err != nil || downloadable {
		t.Fatalf("restored Downloadable(derived) = %v,%v want false", downloadable, err)
	}
	if _, err := restored.StartReview("file-1", "v2", "alice"); err != nil {
		t.Fatalf("restored StartReview failed: %v", err)
	}
	if _, err := restored.ApproveReview("file-1", "v2"); err != nil {
		t.Fatalf("restored ApproveReview failed: %v", err)
	}
	if current, err := restored.CurrentVersion("file-1"); err != nil || current != "v2" {
		t.Fatalf("restored CurrentVersion = %q,%v want v2", current, err)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	guard := newTakedownTestGuard(impl.TakedownConfig{})
	mustRegisterVersion(t, guard, "file-1", "v1", "digest-a")

	if err := guard.Restore([]byte(`{"files":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore malformed error = %v, want ErrBadSnapshot", err)
	}
	version := mustVersionState(t, guard, "file-1", "v1")
	if version.State != impl.VersionStateVisible {
		t.Fatalf("state after malformed restore = %q, want visible", version.State)
	}
	if downloadable, err := guard.Downloadable("file-1", "v1"); err != nil || !downloadable {
		t.Fatalf("Downloadable after malformed restore = %v,%v want true", downloadable, err)
	}
}
