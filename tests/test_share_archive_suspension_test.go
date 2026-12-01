package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-06"
)

var shareBaseTime = time.Date(2026, 9, 22, 11, 0, 0, 0, time.UTC)

func newShareRegistry() *impl.ShareArchiveSuspension {
	return impl.NewShareArchiveSuspension(impl.ShareConfig{
		MaxSharesPerResource: 5,
		MaxArchiveDuration:   180 * 24 * time.Hour,
	})
}

func createShare(t *testing.T, g *impl.ShareArchiveSuspension, resourceID, shareID, ownerID string) impl.ShareRecord {
	t.Helper()
	share, err := g.CreateShare(resourceID, shareID, ownerID)
	if err != nil {
		t.Fatalf("CreateShare(%q, %q) failed: %v", resourceID, shareID, err)
	}
	return share
}

func archiveResource(t *testing.T, g *impl.ShareArchiveSuspension, resourceID string) impl.SuspensionSet {
	t.Helper()
	set, err := g.ArchiveResource(resourceID)
	if err != nil {
		t.Fatalf("ArchiveResource(%q) failed: %v", resourceID, err)
	}
	return set
}

func restoreResource(t *testing.T, g *impl.ShareArchiveSuspension, resourceID string) impl.RestoreReport {
	t.Helper()
	report, err := g.RestoreResource(resourceID)
	if err != nil {
		t.Fatalf("RestoreResource(%q) failed: %v", resourceID, err)
	}
	return report
}

func TestCreateShareInitialState(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)

	if _, err := g.CreateShare("", "s1", "owner"); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("blank resource error = %v, want ErrInvalidShare", err)
	}
	if _, err := g.CreateShare("r1", "", "owner"); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("blank share error = %v, want ErrInvalidShare", err)
	}
	if _, err := g.CreateShare("r1", "s1", ""); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("blank owner error = %v, want ErrInvalidShare", err)
	}
	share := createShare(t, g, "r1", "s1", "owner-1")
	if share.State != impl.ShareEffective || share.SuspendedGen != 0 {
		t.Fatalf("new share = %+v, want effective generation 0", share)
	}
	if !share.CreatedAt.Equal(shareBaseTime) || share.OwnerID != "owner-1" {
		t.Fatalf("new share metadata = %+v, want owner and base time", share)
	}
	if _, err := g.CreateShare("r1", "s1", "owner-1"); !errors.Is(err, impl.ErrShareExists) {
		t.Fatalf("duplicate share error = %v, want ErrShareExists", err)
	}
	shares := g.Shares("r1")
	if len(shares) != 1 || shares[0].ID != "s1" {
		t.Fatalf("shares = %+v, want one s1", shares)
	}
	resource, ok := g.ResourceState("r1")
	if !ok || resource.State != impl.ResourceActive || resource.Generation != 0 {
		t.Fatalf("resource = %+v, %v; want active generation 0", resource, ok)
	}
}

func TestShareLimitPerResource(t *testing.T) {
	g := impl.NewShareArchiveSuspension(impl.ShareConfig{
		MaxSharesPerResource: 2,
		MaxArchiveDuration:   180 * 24 * time.Hour,
	})
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")

	if _, err := g.CreateShare("r1", "s3", "owner"); !errors.Is(err, impl.ErrShareLimit) {
		t.Fatalf("third share error = %v, want ErrShareLimit", err)
	}
	shares := g.Shares("r1")
	if len(shares) != 2 {
		t.Fatalf("shares after limit = %d, want 2", len(shares))
	}
	for _, share := range shares {
		if share.State != impl.ShareEffective {
			t.Fatalf("share state after limit = %+v, want effective", share)
		}
	}
}

func TestArchiveSuspendsEveryShare(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	createShare(t, g, "r1", "s3", "owner")

	set := archiveResource(t, g, "r1")
	if set.Generation != 1 || !set.ArchivedAt.Equal(shareBaseTime) || len(set.Shares) != 3 {
		t.Fatalf("suspension set = %+v, want generation 1 with three shares", set)
	}
	resource, ok := g.ResourceState("r1")
	if !ok || resource.State != impl.ResourceArchived || resource.Generation != 1 {
		t.Fatalf("resource after archive = %+v, want archived generation 1", resource)
	}
	for _, share := range g.Shares("r1") {
		if share.State != impl.ShareSuspended || share.SuspendedGen != 1 || !share.SuspendedAt.Equal(shareBaseTime) {
			t.Fatalf("suspended share = %+v, want suspended generation 1", share)
		}
	}
	if _, ok := g.Suspension("r1"); !ok {
		t.Fatal("Suspension(r1) not found after archive")
	}
	if _, err := g.RedeemShare("r1", "s1"); !errors.Is(err, impl.ErrResourceArchived) {
		t.Fatalf("redeem archived share error = %v, want ErrResourceArchived", err)
	}
	if _, err := g.ArchiveResource("r1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second archive error = %v, want ErrStateConflict", err)
	}
}

func TestArchiveValidation(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)

	if _, err := g.ArchiveResource(""); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank archive error = %v, want ErrInvalidResource", err)
	}
	if _, err := g.ArchiveResource("missing"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown archive error = %v, want ErrResourceNotFound", err)
	}
	createShare(t, g, "r1", "s1", "owner")
	if _, err := g.DeleteResource("r1"); err != nil {
		t.Fatalf("DeleteResource(r1) failed: %v", err)
	}
	if _, err := g.ArchiveResource("r1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("archive deleted resource error = %v, want ErrResourceDeleted", err)
	}
}

func TestRestoreRevivesOnlyUnrevoked(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	createShare(t, g, "r1", "s3", "owner")
	archiveResource(t, g, "r1")

	revoked, err := g.RevokeShare("r1", "s2")
	if err != nil {
		t.Fatalf("RevokeShare during archive failed: %v", err)
	}
	if revoked.State != impl.ShareRevoked || !revoked.RevokedDuringArchive || !revoked.RevokedAt.Equal(shareBaseTime) {
		t.Fatalf("revoked during archive = %+v, want revoked with flag", revoked)
	}

	report := restoreResource(t, g, "r1")
	if report.RestoredCount != 2 || len(report.Restored) != 2 || report.Restored[0] != "s1" || report.Restored[1] != "s3" {
		t.Fatalf("restore report = %+v, want s1 and s3 restored", report)
	}
	if len(report.StillRevoked) != 1 || report.StillRevoked[0] != "s2" {
		t.Fatalf("still revoked = %v, want s2", report.StillRevoked)
	}
	if share, ok := g.ShareState("r1", "s1"); !ok || share.State != impl.ShareEffective || !share.RestoredAt.Equal(shareBaseTime) {
		t.Fatalf("restored share s1 = %+v, want effective", share)
	}
	if share, ok := g.ShareState("r1", "s2"); !ok || share.State != impl.ShareRevoked {
		t.Fatalf("revoked share s2 = %+v, want revoked", share)
	}
	if _, err := g.RedeemShare("r1", "s1"); err != nil {
		t.Fatalf("redeem restored share failed: %v", err)
	}
	if _, err := g.RedeemShare("r1", "s2"); !errors.Is(err, impl.ErrShareNotRedeemable) {
		t.Fatalf("redeem revoked share error = %v, want ErrShareNotRedeemable", err)
	}
}

func TestRevokedDuringArchiveNeverRevives(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	archiveResource(t, g, "r1")
	if _, err := g.RevokeShare("r1", "s1"); err != nil {
		t.Fatalf("RevokeShare failed: %v", err)
	}
	restoreResource(t, g, "r1")

	createShare(t, g, "r1", "s3", "owner")
	secondSet := archiveResource(t, g, "r1")
	if secondSet.Generation != 2 {
		t.Fatalf("second archive generation = %d, want 2", secondSet.Generation)
	}
	first, ok := g.ShareState("r1", "s1")
	if !ok || first.State != impl.ShareRevoked || !first.RevokedDuringArchive {
		t.Fatalf("s1 after second archive = %+v, want still revoked", first)
	}
	for _, id := range []string{"s2", "s3"} {
		share, ok := g.ShareState("r1", id)
		if !ok || share.State != impl.ShareSuspended || share.SuspendedGen != 2 {
			t.Fatalf("share %s after second archive = %+v, want suspended generation 2", id, share)
		}
	}
	report := restoreResource(t, g, "r1")
	if report.RestoredCount != 2 {
		t.Fatalf("second restore count = %d, want 2", report.RestoredCount)
	}
	if share, ok := g.ShareState("r1", "s1"); !ok || share.State != impl.ShareRevoked {
		t.Fatalf("s1 after second restore = %+v, want revoked", share)
	}
}

func TestRestoreValidation(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")

	if _, err := g.RestoreResource("r1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("restore active resource error = %v, want ErrStateConflict", err)
	}
	if _, err := g.RestoreResource("missing"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("restore unknown resource error = %v, want ErrResourceNotFound", err)
	}

	short := impl.NewShareArchiveSuspension(impl.ShareConfig{
		MaxSharesPerResource: 5,
		MaxArchiveDuration:   time.Hour,
	})
	short.SetNow(shareBaseTime)
	createShare(t, short, "r1", "s1", "owner")
	archiveResource(t, short, "r1")
	short.SetNow(shareBaseTime.Add(2 * time.Hour))
	if _, err := short.RestoreResource("r1"); !errors.Is(err, impl.ErrArchiveExpired) {
		t.Fatalf("expired archive restore error = %v, want ErrArchiveExpired", err)
	}
	if resource, ok := short.ResourceState("r1"); !ok || resource.State != impl.ResourceArchived {
		t.Fatalf("resource after expired restore = %+v, want archived", resource)
	}
}

func TestRestoreEligibleDoesNotMutate(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	createShare(t, g, "r1", "s3", "owner")
	archiveResource(t, g, "r1")
	if _, err := g.RevokeShare("r1", "s3"); err != nil {
		t.Fatalf("RevokeShare failed: %v", err)
	}

	eligible := g.RestoreEligible("r1")
	if len(eligible) != 2 || eligible[0].ID != "s1" || eligible[1].ID != "s2" {
		t.Fatalf("eligible shares = %+v, want s1 and s2", eligible)
	}
	for _, id := range []string{"s1", "s2"} {
		share, ok := g.ShareState("r1", id)
		if !ok || share.State != impl.ShareSuspended {
			t.Fatalf("eligible share %s = %+v, want still suspended", id, share)
		}
	}
	report := restoreResource(t, g, "r1")
	if report.RestoredCount != 2 {
		t.Fatalf("restored count = %d, want 2", report.RestoredCount)
	}
}

func TestDeleteArchivedResourceVoidsShares(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	createShare(t, g, "r1", "s3", "owner")
	archiveResource(t, g, "r1")
	if _, err := g.RevokeShare("r1", "s3"); err != nil {
		t.Fatalf("RevokeShare failed: %v", err)
	}

	count, err := g.DeleteResource("r1")
	if err != nil {
		t.Fatalf("DeleteResource failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("voided count = %d, want 2", count)
	}
	for _, id := range []string{"s1", "s2"} {
		share, ok := g.ShareState("r1", id)
		if !ok || share.State != impl.ShareVoided {
			t.Fatalf("share %s after delete = %+v, want voided", id, share)
		}
	}
	if share, ok := g.ShareState("r1", "s3"); !ok || share.State != impl.ShareRevoked {
		t.Fatalf("revoked share after delete = %+v, want revoked", share)
	}
	if _, ok := g.Suspension("r1"); ok {
		t.Fatal("Suspension(r1) still present after delete")
	}
	if _, err := g.RestoreResource("r1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("restore deleted resource error = %v, want ErrResourceDeleted", err)
	}
	if _, err := g.RedeemShare("r1", "s1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("redeem deleted resource error = %v, want ErrResourceDeleted", err)
	}
}

func TestDeleteActiveResourceVoidsShares(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")

	count, err := g.DeleteResource("r1")
	if err != nil {
		t.Fatalf("DeleteResource failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("voided count = %d, want 2", count)
	}
	for _, share := range g.Shares("r1") {
		if share.State != impl.ShareVoided {
			t.Fatalf("share after delete = %+v, want voided", share)
		}
	}
	if _, err := g.RedeemShare("r1", "s1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("redeem after delete error = %v, want ErrResourceDeleted", err)
	}
	if _, err := g.DeleteResource("r1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("second delete error = %v, want ErrResourceDeleted", err)
	}
}

func TestDeletedResourceRejectsShareOperations(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	if _, err := g.DeleteResource("r1"); err != nil {
		t.Fatalf("DeleteResource failed: %v", err)
	}

	if _, err := g.CreateShare("r1", "s2", "owner"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("create on deleted resource error = %v, want ErrResourceDeleted", err)
	}
	if _, err := g.ArchiveResource("r1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("archive deleted resource error = %v, want ErrResourceDeleted", err)
	}
	if _, err := g.RevokeShare("r1", "s1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("revoke on deleted resource error = %v, want ErrResourceDeleted", err)
	}
	if _, err := g.RestoreResource("r1"); !errors.Is(err, impl.ErrResourceDeleted) {
		t.Fatalf("restore deleted resource error = %v, want ErrResourceDeleted", err)
	}
}

func TestShareSuspensionTimestamps(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")

	archiveTime := shareBaseTime.Add(10 * time.Minute)
	g.SetNow(archiveTime)
	archiveResource(t, g, "r1")
	share, ok := g.ShareState("r1", "s1")
	if !ok || share.SuspendedGen != 1 || !share.SuspendedAt.Equal(archiveTime) {
		t.Fatalf("suspended share = %+v, want generation 1 at archive time", share)
	}

	restoreTime := shareBaseTime.Add(20 * time.Minute)
	g.SetNow(restoreTime)
	restoreResource(t, g, "r1")
	share, ok = g.ShareState("r1", "s1")
	if !ok || share.State != impl.ShareEffective || !share.RestoredAt.Equal(restoreTime) {
		t.Fatalf("restored share = %+v, want effective at restore time", share)
	}
	if share.SuspendedGen != 0 || !share.SuspendedAt.IsZero() {
		t.Fatalf("restored suspension fields = generation %d at %v, want cleared", share.SuspendedGen, share.SuspendedAt)
	}
	resource, ok := g.ResourceState("r1")
	if !ok || !resource.RestoredAt.Equal(restoreTime) || resource.State != impl.ResourceActive {
		t.Fatalf("resource after restore = %+v, want active at restore time", resource)
	}
}

func TestSnapshotRestoreSuspensions(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r2", "s2", "owner")
	createShare(t, g, "r2", "s3", "owner")
	archiveResource(t, g, "r2")
	if _, err := g.RevokeShare("r2", "s3"); err != nil {
		t.Fatalf("RevokeShare failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShareRegistry()
	restored.SetNow(shareBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.ResourceState("r1")
	if !ok || active.State != impl.ResourceActive {
		t.Fatalf("restored r1 = %+v, want active", active)
	}
	if share, ok := restored.ShareState("r1", "s1"); !ok || share.State != impl.ShareEffective {
		t.Fatalf("restored s1 = %+v, want effective", share)
	}
	archived, ok := restored.ResourceState("r2")
	if !ok || archived.State != impl.ResourceArchived || archived.Generation != 1 {
		t.Fatalf("restored r2 = %+v, want archived generation 1", archived)
	}
	revoked, ok := restored.ShareState("r2", "s3")
	if !ok || revoked.State != impl.ShareRevoked || !revoked.RevokedDuringArchive {
		t.Fatalf("restored s3 = %+v, want permanently revoked", revoked)
	}
	eligible := restored.RestoreEligible("r2")
	if len(eligible) != 1 || eligible[0].ID != "s2" {
		t.Fatalf("restored eligible = %+v, want s2", eligible)
	}
	report := restoreResource(t, restored, "r2")
	if report.RestoredCount != 1 || report.Restored[0] != "s2" {
		t.Fatalf("restored report = %+v, want s2 revived", report)
	}
	if share, ok := restored.ShareState("r2", "s3"); !ok || share.State != impl.ShareRevoked {
		t.Fatalf("s3 after restore = %+v, want revoked", share)
	}
}

func TestMalformedSnapshotKeepsShares(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	archiveResource(t, g, "r1")

	if err := g.Restore([]byte(`{"resources":[{"resource":{"id":"r1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	resource, ok := g.ResourceState("r1")
	if !ok || resource.State != impl.ResourceArchived || resource.Generation != 1 {
		t.Fatalf("resource after malformed restore = %+v, want archived generation 1", resource)
	}
	if share, ok := g.ShareState("r1", "s1"); !ok || share.State != impl.ShareSuspended || share.SuspendedGen != 1 {
		t.Fatalf("share after malformed restore = %+v, want suspended generation 1", share)
	}
}

func TestArchiveAndRestoreAllRevokedShares(t *testing.T) {
	g := newShareRegistry()
	g.SetNow(shareBaseTime)
	createShare(t, g, "r1", "s1", "owner")
	createShare(t, g, "r1", "s2", "owner")
	if _, err := g.RevokeShare("r1", "s1"); err != nil {
		t.Fatalf("RevokeShare(s1) failed: %v", err)
	}
	if _, err := g.RevokeShare("r1", "s2"); err != nil {
		t.Fatalf("RevokeShare(s2) failed: %v", err)
	}

	set := archiveResource(t, g, "r1")
	if set.Generation != 1 {
		t.Fatalf("archive generation = %d, want 1", set.Generation)
	}
	if eligible := g.RestoreEligible("r1"); len(eligible) != 0 {
		t.Fatalf("eligible shares = %+v, want none", eligible)
	}
	report := restoreResource(t, g, "r1")
	if report.RestoredCount != 0 || len(report.StillRevoked) != 2 {
		t.Fatalf("restore report = %+v, want zero restored and two revoked", report)
	}
	for _, id := range []string{"s1", "s2"} {
		if share, ok := g.ShareState("r1", id); !ok || share.State != impl.ShareRevoked {
			t.Fatalf("share %s after restore = %+v, want revoked", id, share)
		}
	}
	createShare(t, g, "r1", "s3", "owner")
	if share, ok := g.ShareState("r1", "s3"); !ok || share.State != impl.ShareEffective {
		t.Fatalf("new share after restore = %+v, want effective", share)
	}
}
