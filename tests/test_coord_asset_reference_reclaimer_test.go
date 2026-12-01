package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-07"
)

func reclaimBaseTime() time.Time {
	return time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
}

func newReclaimer() *impl.CoordAssetReferenceReclaimer {
	r := impl.NewCoordAssetReferenceReclaimer(impl.ReclaimConfig{
		GracePeriod:           10 * time.Minute,
		TombstoneTTL:          time.Hour,
		MaxAssets:             4,
		MaxReferencesPerAsset: 3,
	})
	r.SetNow(reclaimBaseTime())
	return r
}

func mustRegisterAsset(t *testing.T, r *impl.CoordAssetReferenceReclaimer, assetID string) impl.AssetRecord {
	t.Helper()
	record, err := r.RegisterAsset(assetID)
	if err != nil {
		t.Fatalf("RegisterAsset(%q) failed: %v", assetID, err)
	}
	return record
}

func mustAddReference(t *testing.T, r *impl.CoordAssetReferenceReclaimer, assetID, contentID string) impl.AssetRecord {
	t.Helper()
	record, err := r.AddReference(assetID, contentID)
	if err != nil {
		t.Fatalf("AddReference(%q, %q) failed: %v", assetID, contentID, err)
	}
	return record
}

func TestRegisterAssetValidatesAndLimits(t *testing.T) {
	r := newReclaimer()
	record := mustRegisterAsset(t, r, "asset-a")
	if record.State != impl.AssetStateActive {
		t.Fatalf("new asset state = %q, want %q", record.State, impl.AssetStateActive)
	}
	if len(record.References) != 0 {
		t.Fatalf("new asset references = %v, want empty", record.References)
	}
	if _, err := r.RegisterAsset("asset-a"); !errors.Is(err, impl.ErrAssetExists) {
		t.Fatalf("duplicate asset error = %v, want ErrAssetExists", err)
	}
	if _, err := r.RegisterAsset("  "); !errors.Is(err, impl.ErrInvalidAssetID) {
		t.Fatalf("blank asset id error = %v, want ErrInvalidAssetID", err)
	}

	limited := impl.NewCoordAssetReferenceReclaimer(impl.ReclaimConfig{
		GracePeriod:           time.Minute,
		TombstoneTTL:          time.Hour,
		MaxAssets:             1,
		MaxReferencesPerAsset: 2,
	})
	if _, err := limited.RegisterAsset("asset-a"); err != nil {
		t.Fatalf("first asset on limited reclaimer failed: %v", err)
	}
	if _, err := limited.RegisterAsset("asset-b"); !errors.Is(err, impl.ErrAssetLimit) {
		t.Fatalf("second asset error = %v, want ErrAssetLimit", err)
	}
}

func TestAddReferenceNeedsKnownAsset(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.AddReference("asset-missing", "content-a"); !errors.Is(err, impl.ErrAssetNotFound) {
		t.Fatalf("unknown asset error = %v, want ErrAssetNotFound", err)
	}
	if _, err := r.AddReference("asset-a", " "); !errors.Is(err, impl.ErrInvalidContentID) {
		t.Fatalf("blank content id error = %v, want ErrInvalidContentID", err)
	}
	record := mustAddReference(t, r, "asset-a", "content-a")
	if len(record.References) != 1 || record.References[0] != "content-a" {
		t.Fatalf("references after add = %v, want [content-a]", record.References)
	}
}

func TestReleaseOneReferenceKeepsAssetActive(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	mustAddReference(t, r, "asset-a", "content-a")
	mustAddReference(t, r, "asset-a", "content-b")

	if _, err := r.ReleaseReference("asset-a", "content-a"); err != nil {
		t.Fatalf("ReleaseReference(content-a) failed: %v", err)
	}
	record, ok := r.AssetState("asset-a")
	if !ok {
		t.Fatal("asset-a disappeared after releasing one of two references")
	}
	if record.State != impl.AssetStateActive {
		t.Fatalf("asset state after one release = %q, want %q", record.State, impl.AssetStateActive)
	}
	set, err := r.ReferenceSet("asset-a")
	if err != nil {
		t.Fatalf("ReferenceSet failed: %v", err)
	}
	if got := strings.Join(set, ","); got != "content-b" {
		t.Fatalf("reference set after release = %q, want content-b", got)
	}
	if _, err := r.ReleaseReference("asset-a", "content-c"); !errors.Is(err, impl.ErrReferenceNotFound) {
		t.Fatalf("release of unknown reference error = %v, want ErrReferenceNotFound", err)
	}
}

func TestReferenceLimitPerAsset(t *testing.T) {
	r := impl.NewCoordAssetReferenceReclaimer(impl.ReclaimConfig{
		GracePeriod:           time.Minute,
		TombstoneTTL:          time.Hour,
		MaxAssets:             4,
		MaxReferencesPerAsset: 2,
	})
	r.SetNow(reclaimBaseTime())
	mustRegisterAsset(t, r, "asset-a")
	mustAddReference(t, r, "asset-a", "content-a")
	mustAddReference(t, r, "asset-a", "content-b")
	if _, err := r.AddReference("asset-a", "content-c"); !errors.Is(err, impl.ErrReferenceLimit) {
		t.Fatalf("third reference error = %v, want ErrReferenceLimit", err)
	}
	set, err := r.ReferenceSet("asset-a")
	if err != nil {
		t.Fatalf("ReferenceSet failed: %v", err)
	}
	if len(set) != 2 {
		t.Fatalf("reference count after rejected add = %d, want 2", len(set))
	}
}

func TestScheduleReclaimRequiresEmptyReferenceSet(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	mustAddReference(t, r, "asset-a", "content-a")

	if _, err := r.ScheduleReclaim("asset-a"); !errors.Is(err, impl.ErrAssetReferenced) {
		t.Fatalf("schedule with reference error = %v, want ErrAssetReferenced", err)
	}
	if _, err := r.ReleaseReference("asset-a", "content-a"); err != nil {
		t.Fatalf("ReleaseReference failed: %v", err)
	}
	record, err := r.ScheduleReclaim("asset-a")
	if err != nil {
		t.Fatalf("ScheduleReclaim after release failed: %v", err)
	}
	if record.State != impl.AssetStatePendingReclaim {
		t.Fatalf("scheduled state = %q, want %q", record.State, impl.AssetStatePendingReclaim)
	}
	wantDeadline := reclaimBaseTime().Add(10 * time.Minute)
	if !record.ReclaimDeadline.Equal(wantDeadline) {
		t.Fatalf("reclaim deadline = %v, want %v", record.ReclaimDeadline, wantDeadline)
	}
}

func TestScheduleReclaimTwiceConflicts(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("first ScheduleReclaim failed: %v", err)
	}
	if _, err := r.ScheduleReclaim("asset-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second ScheduleReclaim error = %v, want ErrStateConflict", err)
	}
}

func TestAddReferenceDuringGraceRevivesAsset(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	r.SetNow(reclaimBaseTime().Add(5 * time.Minute))
	record := mustAddReference(t, r, "asset-a", "content-c")
	if record.State != impl.AssetStateActive {
		t.Fatalf("state after reference during grace = %q, want %q", record.State, impl.AssetStateActive)
	}
	if !record.ReclaimDeadline.IsZero() {
		t.Fatalf("reclaim deadline after revival = %v, want zero", record.ReclaimDeadline)
	}
	set, err := r.ReferenceSet("asset-a")
	if err != nil {
		t.Fatalf("ReferenceSet failed: %v", err)
	}
	if got := strings.Join(set, ","); got != "content-c" {
		t.Fatalf("reference set after revival = %q, want content-c", got)
	}
}

func TestReviveOnlyWorksWithinGrace(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.Revive("asset-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("revive active asset error = %v, want ErrStateConflict", err)
	}
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	r.SetNow(reclaimBaseTime().Add(5 * time.Minute))
	record, err := r.Revive("asset-a")
	if err != nil {
		t.Fatalf("Revive within grace failed: %v", err)
	}
	if record.State != impl.AssetStateActive {
		t.Fatalf("revived state = %q, want %q", record.State, impl.AssetStateActive)
	}

	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("second ScheduleReclaim failed: %v", err)
	}
	r.SetNow(reclaimBaseTime().Add(20 * time.Minute))
	if _, err := r.Revive("asset-a"); !errors.Is(err, impl.ErrGraceExpired) {
		t.Fatalf("revive after grace error = %v, want ErrGraceExpired", err)
	}
}

func TestReclaimDueCreatesTombstone(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	due := reclaimBaseTime().Add(10 * time.Minute)
	count, err := r.ReclaimDue(due)
	if err != nil {
		t.Fatalf("ReclaimDue failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("reclaimed count = %d, want 1", count)
	}
	record, ok := r.AssetState("asset-a")
	if !ok {
		t.Fatal("asset-a vanished after reclaim")
	}
	if record.State != impl.AssetStateReclaimed {
		t.Fatalf("state after reclaim = %q, want %q", record.State, impl.AssetStateReclaimed)
	}
	tombstone, ok := r.Tombstone("asset-a")
	if !ok {
		t.Fatal("tombstone missing after reclaim")
	}
	if tombstone.State != impl.TombstoneStateActive {
		t.Fatalf("tombstone state = %q, want %q", tombstone.State, impl.TombstoneStateActive)
	}
	wantExpiry := due.Add(time.Hour)
	if !tombstone.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("tombstone expiry = %v, want %v", tombstone.ExpiresAt, wantExpiry)
	}
}

func TestReclaimedAssetRejectsNewReference(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	if _, err := r.ReclaimDue(reclaimBaseTime().Add(10 * time.Minute)); err != nil {
		t.Fatalf("ReclaimDue failed: %v", err)
	}
	if _, err := r.AddReference("asset-a", "content-new"); !errors.Is(err, impl.ErrAssetTombstoned) {
		t.Fatalf("reference on reclaimed asset error = %v, want ErrAssetTombstoned", err)
	}
}

func TestTombstoneExpiryAndSweep(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	reclaimedAt := reclaimBaseTime().Add(10 * time.Minute)
	if _, err := r.ReclaimDue(reclaimedAt); err != nil {
		t.Fatalf("ReclaimDue failed: %v", err)
	}
	removed, err := r.SweepTombstones(reclaimedAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("SweepTombstones failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("swept tombstones = %d, want 1", removed)
	}
	if _, ok := r.Tombstone("asset-a"); ok {
		t.Fatal("tombstone still present after its retention ended")
	}
}

func TestRestoreContentAcceptsActiveAsset(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	report, err := r.RestoreContent("content-old", []string{"asset-a"})
	if err != nil {
		t.Fatalf("RestoreContent failed: %v", err)
	}
	if len(report.Accepted) != 1 || report.Accepted[0] != "asset-a" {
		t.Fatalf("accepted = %v, want [asset-a]", report.Accepted)
	}
	if len(report.Rejected) != 0 {
		t.Fatalf("rejected = %v, want empty", report.Rejected)
	}
	set, err := r.ReferenceSet("asset-a")
	if err != nil {
		t.Fatalf("ReferenceSet failed: %v", err)
	}
	if got := strings.Join(set, ","); got != "content-old" {
		t.Fatalf("reference set after restore = %q, want content-old", got)
	}
}

func TestRestoreContentRejectsTombstonedAsset(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	if _, err := r.ReclaimDue(reclaimBaseTime().Add(10 * time.Minute)); err != nil {
		t.Fatalf("ReclaimDue failed: %v", err)
	}
	report, err := r.RestoreContent("content-old", []string{"asset-a"})
	if err != nil {
		t.Fatalf("RestoreContent failed: %v", err)
	}
	if len(report.Accepted) != 0 {
		t.Fatalf("accepted = %v, want empty", report.Accepted)
	}
	if len(report.Rejected) != 1 || report.Rejected[0] != "asset-a" {
		t.Fatalf("rejected = %v, want [asset-a]", report.Rejected)
	}
	if report.Reasons["asset-a"] == "" {
		t.Fatal("rejection reason for tombstoned asset is empty")
	}
	if record, ok := r.AssetState("asset-a"); !ok || record.State != impl.AssetStateReclaimed {
		t.Fatalf("asset state after rejected restore = %+v, want reclaimed", record)
	}
}

func TestRestoreContentRevivesPendingAsset(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	if _, err := r.ScheduleReclaim("asset-a"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	r.SetNow(reclaimBaseTime().Add(3 * time.Minute))
	report, err := r.RestoreContent("content-old", []string{"asset-a"})
	if err != nil {
		t.Fatalf("RestoreContent failed: %v", err)
	}
	if len(report.Accepted) != 1 {
		t.Fatalf("accepted = %v, want one asset", report.Accepted)
	}
	record, ok := r.AssetState("asset-a")
	if !ok {
		t.Fatal("asset-a missing after restore")
	}
	if record.State != impl.AssetStateActive {
		t.Fatalf("state after restore during grace = %q, want %q", record.State, impl.AssetStateActive)
	}
}

func TestLedgerExportRestoreRoundTrip(t *testing.T) {
	r := newReclaimer()
	mustRegisterAsset(t, r, "asset-a")
	mustRegisterAsset(t, r, "asset-b")
	mustAddReference(t, r, "asset-a", "content-a")
	if _, err := r.ScheduleReclaim("asset-b"); err != nil {
		t.Fatalf("ScheduleReclaim failed: %v", err)
	}
	if _, err := r.ReclaimDue(reclaimBaseTime().Add(10 * time.Minute)); err != nil {
		t.Fatalf("ReclaimDue failed: %v", err)
	}
	payload, err := r.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}

	restored := newReclaimer()
	if err := restored.RestoreLedger(payload); err != nil {
		t.Fatalf("RestoreLedger failed: %v", err)
	}
	record, ok := restored.AssetState("asset-a")
	if !ok || record.State != impl.AssetStateActive {
		t.Fatalf("restored asset-a = %+v, want active", record)
	}
	set, err := restored.ReferenceSet("asset-a")
	if err != nil {
		t.Fatalf("restored ReferenceSet failed: %v", err)
	}
	if got := strings.Join(set, ","); got != "content-a" {
		t.Fatalf("restored references = %q, want content-a", got)
	}
	if _, ok := restored.Tombstone("asset-b"); !ok {
		t.Fatal("restored tombstone for asset-b missing")
	}
	if err := restored.RestoreLedger([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed ledger error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.AssetState("asset-a"); !ok {
		t.Fatal("existing assets lost after malformed ledger")
	}
}
