package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-01"
)

var leaseTestNow = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newLeaseRegistry() *impl.CoordTenantLeaseRegistry {
	r := impl.NewCoordTenantLeaseRegistry(impl.LeaseConfig{
		LeaseTTL:     time.Hour,
		GracePeriod:  30 * time.Minute,
		MaxResources: 8,
		MaxActive:    8,
	})
	r.SetNow(leaseTestNow)
	return r
}

func addResource(t *testing.T, r *impl.CoordTenantLeaseRegistry, id string) impl.Resource {
	t.Helper()
	res, err := r.RegisterResource(impl.ResourceSpec{ID: id, Name: "pool-" + id})
	if err != nil {
		t.Fatalf("RegisterResource(%q) failed: %v", id, err)
	}
	return res
}

func leaseOn(t *testing.T, r *impl.CoordTenantLeaseRegistry, resourceID, tenantID string) impl.TenantLease {
	t.Helper()
	lease, err := r.RequestLease(resourceID, tenantID)
	if err != nil {
		t.Fatalf("RequestLease(%q, %q) failed: %v", resourceID, tenantID, err)
	}
	return lease
}

func grantedLease(t *testing.T, r *impl.CoordTenantLeaseRegistry, resourceID, tenantID string) impl.TenantLease {
	t.Helper()
	lease := leaseOn(t, r, resourceID, tenantID)
	granted, err := r.GrantLease(resourceID, lease.LeaseID)
	if err != nil {
		t.Fatalf("GrantLease(%q, %q) failed: %v", resourceID, lease.LeaseID, err)
	}
	return granted
}

func mustLeaseState(t *testing.T, r *impl.CoordTenantLeaseRegistry, leaseID string) impl.TenantLease {
	t.Helper()
	lease, ok := r.LeaseState(leaseID)
	if !ok {
		t.Fatalf("LeaseState(%q) not found", leaseID)
	}
	return lease
}

func mustResourceState(t *testing.T, r *impl.CoordTenantLeaseRegistry, resourceID string) impl.Resource {
	t.Helper()
	res, ok := r.ResourceState(resourceID)
	if !ok {
		t.Fatalf("ResourceState(%q) not found", resourceID)
	}
	return res
}

func TestRegisterResourceValidation(t *testing.T) {
	r := newLeaseRegistry()

	res := addResource(t, r, "res-1")
	if res.State != impl.ResourceStateIdle || res.LeaseID != "" || res.TenantID != "" {
		t.Fatalf("new resource = %+v, want idle without lease", res)
	}
	if _, err := r.RegisterResource(impl.ResourceSpec{ID: "res-1"}); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
	if _, err := r.RegisterResource(impl.ResourceSpec{ID: "   "}); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}

	small := impl.NewCoordTenantLeaseRegistry(impl.LeaseConfig{LeaseTTL: time.Hour, MaxResources: 1})
	small.SetNow(leaseTestNow)
	addResource(t, small, "res-1")
	if _, err := small.RegisterResource(impl.ResourceSpec{ID: "res-2"}); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("resource over limit error = %v, want ErrResourceLimit", err)
	}
}

func TestRequestLeaseOnIdleResource(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")

	lease := leaseOn(t, r, "res-1", "tenant-a")
	if lease.LeaseID == "" {
		t.Fatal("requested lease has empty identifier")
	}
	if lease.State != impl.LeaseStateApplying {
		t.Fatalf("requested lease state = %q, want %q", lease.State, impl.LeaseStateApplying)
	}
	if lease.ResourceID != "res-1" || lease.TenantID != "tenant-a" {
		t.Fatalf("requested lease = %+v, want resource res-1 tenant tenant-a", lease)
	}
	if !lease.RequestedAt.Equal(leaseTestNow) {
		t.Fatalf("requested at = %v, want %v", lease.RequestedAt, leaseTestNow)
	}
	if !lease.GrantedAt.IsZero() || !lease.ExpiresAt.IsZero() {
		t.Fatalf("ungranted lease = %+v, want zero grant and expiry", lease)
	}
}

func TestRequestLeaseBusyKeepsCurrentLease(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	addResource(t, r, "res-2")

	applying := leaseOn(t, r, "res-2", "tenant-c")
	blocked, err := r.RequestLease("res-2", "tenant-d")
	if !errors.Is(err, impl.ErrResourceBusy) {
		t.Fatalf("request during application error = %v, want ErrResourceBusy", err)
	}
	if blocked.LeaseID != applying.LeaseID || blocked.TenantID != "tenant-c" {
		t.Fatalf("blocked request returned %+v, want current lease %q", blocked, applying.LeaseID)
	}

	held := grantedLease(t, r, "res-1", "tenant-a")
	again, err := r.RequestLease("res-1", "tenant-b")
	if !errors.Is(err, impl.ErrResourceBusy) {
		t.Fatalf("request on leased resource error = %v, want ErrResourceBusy", err)
	}
	if again.LeaseID != held.LeaseID || again.TenantID != "tenant-a" {
		t.Fatalf("busy lease = %+v, want %q held by tenant-a", again, held.LeaseID)
	}
	if res := mustResourceState(t, r, "res-1"); res.LeaseID != held.LeaseID {
		t.Fatalf("resource lease = %q, want %q", res.LeaseID, held.LeaseID)
	}
}

func TestRequestLeaseValidationAndLimit(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	addResource(t, r, "res-2")

	if _, err := r.RequestLease("res-1", "  "); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := r.RequestLease("res-missing", "tenant-a"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown resource error = %v, want ErrResourceNotFound", err)
	}

	tiny := impl.NewCoordTenantLeaseRegistry(impl.LeaseConfig{
		LeaseTTL:     time.Hour,
		GracePeriod:  30 * time.Minute,
		MaxResources: 4,
		MaxActive:    1,
	})
	tiny.SetNow(leaseTestNow)
	addResource(t, tiny, "res-1")
	addResource(t, tiny, "res-2")
	grantedLease(t, tiny, "res-1", "tenant-a")
	if _, err := tiny.RequestLease("res-2", "tenant-b"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("active lease over limit error = %v, want ErrLeaseLimit", err)
	}
}

func TestGrantLeaseSwitchesResourceAtomically(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")

	lease := leaseOn(t, r, "res-1", "tenant-a")
	granted, err := r.GrantLease("res-1", lease.LeaseID)
	if err != nil {
		t.Fatalf("GrantLease failed: %v", err)
	}
	if granted.State != impl.LeaseStateGranted {
		t.Fatalf("granted state = %q, want %q", granted.State, impl.LeaseStateGranted)
	}
	if !granted.GrantedAt.Equal(leaseTestNow) {
		t.Fatalf("granted at = %v, want %v", granted.GrantedAt, leaseTestNow)
	}
	if want := leaseTestNow.Add(time.Hour); !granted.ExpiresAt.Equal(want) {
		t.Fatalf("granted expiry = %v, want %v", granted.ExpiresAt, want)
	}
	res := mustResourceState(t, r, "res-1")
	if res.State != impl.ResourceStateLeased || res.LeaseID != lease.LeaseID || res.TenantID != "tenant-a" {
		t.Fatalf("resource after grant = %+v, want leased by %q", res, lease.LeaseID)
	}
	if _, err := r.GrantLease("res-1", lease.LeaseID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second grant error = %v, want ErrStateConflict", err)
	}
	if _, err := r.GrantLease("res-1", "lease-999"); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("unknown lease grant error = %v, want ErrLeaseNotFound", err)
	}
}

func TestRenewBeforeExpiryExtendsLease(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")

	r.SetNow(leaseTestNow.Add(30 * time.Minute))
	renewed, err := r.RenewLease(lease.LeaseID, "tenant-a")
	if err != nil {
		t.Fatalf("RenewLease failed: %v", err)
	}
	if renewed.State != impl.LeaseStateRenewing {
		t.Fatalf("renewed state = %q, want %q", renewed.State, impl.LeaseStateRenewing)
	}
	if renewed.RenewCount != 1 {
		t.Fatalf("renew count = %d, want 1", renewed.RenewCount)
	}
	if want := leaseTestNow.Add(90 * time.Minute); !renewed.ExpiresAt.Equal(want) {
		t.Fatalf("renewed expiry = %v, want %v", renewed.ExpiresAt, want)
	}

	r.SetNow(leaseTestNow.Add(80 * time.Minute))
	renewed, err = r.RenewLease(lease.LeaseID, "tenant-a")
	if err != nil {
		t.Fatalf("second RenewLease failed: %v", err)
	}
	if renewed.RenewCount != 2 {
		t.Fatalf("second renew count = %d, want 2", renewed.RenewCount)
	}
	if want := leaseTestNow.Add(140 * time.Minute); !renewed.ExpiresAt.Equal(want) {
		t.Fatalf("second renewal expiry = %v, want %v", renewed.ExpiresAt, want)
	}
	if res := mustResourceState(t, r, "res-1"); res.State != impl.ResourceStateLeased {
		t.Fatalf("resource state after renew = %q, want leased", res.State)
	}
}

func TestRenewRejectsExpiryAndWrongTenant(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	addResource(t, r, "res-2")
	lease := grantedLease(t, r, "res-1", "tenant-a")

	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	if _, err := r.RenewLease(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired renewal error = %v, want ErrLeaseExpired", err)
	}
	stale := mustLeaseState(t, r, lease.LeaseID)
	if stale.State != impl.LeaseStateGranted {
		t.Fatalf("lease state after rejected renewal = %q, want granted", stale.State)
	}
	if want := leaseTestNow.Add(time.Hour); !stale.ExpiresAt.Equal(want) {
		t.Fatalf("expiry after rejected renewal = %v, want %v", stale.ExpiresAt, want)
	}

	other := grantedLease(t, r, "res-2", "tenant-b")
	if _, err := r.RenewLease(other.LeaseID, "tenant-x"); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("wrong tenant renewal error = %v, want ErrTenantMismatch", err)
	}
	if _, err := r.RenewLease("lease-999", "tenant-b"); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("unknown lease renewal error = %v, want ErrLeaseNotFound", err)
	}
}

func TestSweepMovesExpiredToPendingReclaim(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")

	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	result, err := r.SweepExpired()
	if err != nil {
		t.Fatalf("SweepExpired failed: %v", err)
	}
	if result.Expired != 1 || result.Reclaimed != 0 {
		t.Fatalf("sweep result = %+v, want expired 1 reclaimed 0", result)
	}
	pending := mustLeaseState(t, r, lease.LeaseID)
	if pending.State != impl.LeaseStatePendingReclaim {
		t.Fatalf("swept lease state = %q, want %q", pending.State, impl.LeaseStatePendingReclaim)
	}
	if want := leaseTestNow.Add(2*time.Hour + 30*time.Minute); !pending.ReclaimDeadline.Equal(want) {
		t.Fatalf("reclaim deadline = %v, want %v", pending.ReclaimDeadline, want)
	}
	res := mustResourceState(t, r, "res-1")
	if res.State != impl.ResourceStatePendingReclaim || res.LeaseID != lease.LeaseID {
		t.Fatalf("resource after sweep = %+v, want pending reclaim with %q", res, lease.LeaseID)
	}
	if _, err := r.RenewLease(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew of pending lease error = %v, want ErrLeaseExpired", err)
	}
	if res := mustResourceState(t, r, "res-1"); res.State != impl.ResourceStatePendingReclaim {
		t.Fatalf("resource state after rejected renew = %q, want pending reclaim", res.State)
	}
}

func TestSweepIsIdempotent(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")

	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	if _, err := r.SweepExpired(); err != nil {
		t.Fatalf("first SweepExpired failed: %v", err)
	}
	first := mustLeaseState(t, r, lease.LeaseID)

	second, err := r.SweepExpired()
	if err != nil {
		t.Fatalf("second SweepExpired failed: %v", err)
	}
	if second.Expired != 0 || second.Reclaimed != 0 {
		t.Fatalf("second sweep result = %+v, want no transitions", second)
	}
	again := mustLeaseState(t, r, lease.LeaseID)
	if again.State != impl.LeaseStatePendingReclaim {
		t.Fatalf("lease state after second sweep = %q, want pending reclaim", again.State)
	}
	if !again.ReclaimDeadline.Equal(first.ReclaimDeadline) {
		t.Fatalf("reclaim deadline moved from %v to %v", first.ReclaimDeadline, again.ReclaimDeadline)
	}
}

func TestAcknowledgeReclaimFreesResource(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")
	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	if _, err := r.SweepExpired(); err != nil {
		t.Fatalf("SweepExpired failed: %v", err)
	}

	acked, err := r.AcknowledgeReclaim(lease.LeaseID, "tenant-a")
	if err != nil {
		t.Fatalf("AcknowledgeReclaim failed: %v", err)
	}
	if acked.State != impl.LeaseStateReclaimed {
		t.Fatalf("acknowledged state = %q, want %q", acked.State, impl.LeaseStateReclaimed)
	}
	if !acked.ReclaimedAt.Equal(leaseTestNow.Add(2 * time.Hour)) {
		t.Fatalf("reclaimed at = %v, want sweep time", acked.ReclaimedAt)
	}
	res := mustResourceState(t, r, "res-1")
	if res.State != impl.ResourceStateIdle || res.LeaseID != "" || res.TenantID != "" {
		t.Fatalf("resource after ack = %+v, want idle", res)
	}
	if _, err := r.AcknowledgeReclaim(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second ack error = %v, want ErrStateConflict", err)
	}

	next := grantedLease(t, r, "res-1", "tenant-b")
	if next.LeaseID == lease.LeaseID {
		t.Fatalf("new lease reused old identifier %q", next.LeaseID)
	}
}

func TestGraceEndFinalizesReclaim(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")
	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	if _, err := r.SweepExpired(); err != nil {
		t.Fatalf("SweepExpired failed: %v", err)
	}

	r.SetNow(leaseTestNow.Add(2*time.Hour + 31*time.Minute))
	result, err := r.SweepExpired()
	if err != nil {
		t.Fatalf("grace sweep failed: %v", err)
	}
	if result.Expired != 0 || result.Reclaimed != 1 {
		t.Fatalf("grace sweep result = %+v, want expired 0 reclaimed 1", result)
	}
	if res := mustResourceState(t, r, "res-1"); res.State != impl.ResourceStateIdle || res.LeaseID != "" {
		t.Fatalf("resource after grace = %+v, want idle", res)
	}
	if finalized := mustLeaseState(t, r, lease.LeaseID); finalized.State != impl.LeaseStateReclaimed {
		t.Fatalf("lease after grace = %q, want reclaimed", finalized.State)
	}
	if _, err := r.RenewLease(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew after grace error = %v, want ErrLeaseExpired", err)
	}
	grantedLease(t, r, "res-1", "tenant-b")
}

func TestReleaseActiveLease(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	lease := grantedLease(t, r, "res-1", "tenant-a")

	released, err := r.ReleaseLease(lease.LeaseID, "tenant-a")
	if err != nil {
		t.Fatalf("ReleaseLease failed: %v", err)
	}
	if released.State != impl.LeaseStateReleased {
		t.Fatalf("released state = %q, want %q", released.State, impl.LeaseStateReleased)
	}
	if res := mustResourceState(t, r, "res-1"); res.State != impl.ResourceStateIdle || res.LeaseID != "" {
		t.Fatalf("resource after release = %+v, want idle", res)
	}
	if _, err := r.ReleaseLease(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second release error = %v, want ErrStateConflict", err)
	}
	if _, err := r.AcknowledgeReclaim(lease.LeaseID, "tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ack after release error = %v, want ErrStateConflict", err)
	}
}

func TestLeaseAndResourceQueries(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	addResource(t, r, "res-2")
	first := grantedLease(t, r, "res-1", "tenant-a")
	second := leaseOn(t, r, "res-2", "tenant-b")

	leases := r.Leases()
	if len(leases) != 2 {
		t.Fatalf("lease count = %d, want 2", len(leases))
	}
	if leases[0].LeaseID != first.LeaseID || leases[1].LeaseID != second.LeaseID {
		t.Fatalf("lease order = [%q %q], want [%q %q]", leases[0].LeaseID, leases[1].LeaseID, first.LeaseID, second.LeaseID)
	}
	if leases[0].State != impl.LeaseStateGranted || leases[1].State != impl.LeaseStateApplying {
		t.Fatalf("lease states = [%q %q], want granted/applying", leases[0].State, leases[1].State)
	}
	active, ok := r.ActiveLease("res-1")
	if !ok || active.LeaseID != first.LeaseID {
		t.Fatalf("ActiveLease(res-1) = %+v ok=%v, want %q", active, ok, first.LeaseID)
	}
	if _, ok := r.LeaseState("lease-999"); ok {
		t.Fatal("LeaseState(lease-999) reported found")
	}
	if _, ok := r.ResourceState("res-999"); ok {
		t.Fatal("ResourceState(res-999) reported found")
	}
	secondRes := mustResourceState(t, r, "res-2")
	if secondRes.State != impl.ResourceStateIdle || secondRes.LeaseID != "" {
		t.Fatalf("applying resource = %+v, want idle without effective lease", secondRes)
	}
}

func TestSnapshotRestoreKeepsDeadlines(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")
	addResource(t, r, "res-2")
	addResource(t, r, "res-3")
	expiringSoon := grantedLease(t, r, "res-1", "tenant-a")
	r.SetNow(leaseTestNow.Add(30 * time.Minute))
	expiringLater := grantedLease(t, r, "res-2", "tenant-b")
	r.SetNow(leaseTestNow.Add(2 * time.Hour))
	fresh := grantedLease(t, r, "res-3", "tenant-c")
	if _, err := r.SweepExpired(); err != nil {
		t.Fatalf("SweepExpired failed: %v", err)
	}

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCoordTenantLeaseRegistry(impl.LeaseConfig{
		LeaseTTL:     time.Hour,
		GracePeriod:  30 * time.Minute,
		MaxResources: 8,
		MaxActive:    8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	pending := mustLeaseState(t, restored, expiringSoon.LeaseID)
	if pending.State != impl.LeaseStatePendingReclaim {
		t.Fatalf("restored lease state = %q, want pending reclaim", pending.State)
	}
	if want := leaseTestNow.Add(2*time.Hour + 30*time.Minute); !pending.ReclaimDeadline.Equal(want) {
		t.Fatalf("restored reclaim deadline = %v, want %v", pending.ReclaimDeadline, want)
	}
	if res := mustResourceState(t, restored, "res-1"); res.State != impl.ResourceStatePendingReclaim {
		t.Fatalf("restored resource 1 = %q, want pending reclaim", res.State)
	}
	kept := mustLeaseState(t, restored, fresh.LeaseID)
	if kept.State != impl.LeaseStateGranted {
		t.Fatalf("restored fresh lease = %q, want granted", kept.State)
	}
	if want := leaseTestNow.Add(3 * time.Hour); !kept.ExpiresAt.Equal(want) {
		t.Fatalf("restored fresh expiry = %v, want %v", kept.ExpiresAt, want)
	}
	if other := mustLeaseState(t, restored, expiringLater.LeaseID); other.State != impl.LeaseStatePendingReclaim {
		t.Fatalf("restored later lease = %q, want pending reclaim", other.State)
	}

	restored.SetNow(leaseTestNow.Add(150 * time.Minute))
	renewed, err := restored.RenewLease(fresh.LeaseID, "tenant-c")
	if err != nil {
		t.Fatalf("renew after restore failed: %v", err)
	}
	if want := leaseTestNow.Add(210 * time.Minute); !renewed.ExpiresAt.Equal(want) {
		t.Fatalf("renewed expiry after restore = %v, want %v", renewed.ExpiresAt, want)
	}

	restored.SetNow(leaseTestNow.Add(2*time.Hour + 31*time.Minute))
	swept, err := restored.SweepExpired()
	if err != nil {
		t.Fatalf("sweep after restore failed: %v", err)
	}
	if swept.Expired != 0 || swept.Reclaimed != 2 {
		t.Fatalf("sweep after restore = %+v, want reclaimed 2", swept)
	}
	if res := mustResourceState(t, restored, "res-1"); res.State != impl.ResourceStateIdle {
		t.Fatalf("resource 1 after restored grace = %q, want idle", res.State)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	r := newLeaseRegistry()
	addResource(t, r, "res-1")

	if err := r.Restore([]byte(`{"leases":[{"lease_id":"lease-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	res := mustResourceState(t, r, "res-1")
	if res.State != impl.ResourceStateIdle {
		t.Fatalf("resource state after malformed restore = %q, want idle", res.State)
	}
	if leases := r.Leases(); len(leases) != 0 {
		t.Fatalf("lease count after malformed restore = %d, want 0", len(leases))
	}
}
