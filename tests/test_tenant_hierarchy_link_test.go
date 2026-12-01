package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-07"
)

func tenantBaseTime() time.Time {
	return time.Date(2026, 2, 16, 10, 0, 0, 0, time.UTC)
}

func newLinker() *impl.TenantHierarchyLink {
	h := impl.NewTenantHierarchyLink(impl.TenantLinkConfig{
		MaxDirectChildren: 2,
		MaxLocalOverrides: 2,
		MaxTenants:        8,
		MaxPolicyKeys:     8,
	})
	h.SetNow(tenantBaseTime())
	return h
}

func mustRegisterTenant(t *testing.T, h *impl.TenantHierarchyLink, tenantID string) impl.TenantNode {
	t.Helper()
	node, err := h.RegisterTenant(tenantID)
	if err != nil {
		t.Fatalf("RegisterTenant(%q) failed: %v", tenantID, err)
	}
	return node
}

func linkTenant(t *testing.T, h *impl.TenantHierarchyLink, tenantID, parentID string) impl.TenantLink {
	t.Helper()
	if _, err := h.RequestLink(tenantID, parentID); err != nil {
		t.Fatalf("RequestLink(%q, %q) failed: %v", tenantID, parentID, err)
	}
	link, err := h.ApproveLink(tenantID, true)
	if err != nil {
		t.Fatalf("ApproveLink(%q) failed: %v", tenantID, err)
	}
	return link
}

func publishPolicy(t *testing.T, h *impl.TenantHierarchyLink, tenantID string, policy map[string]string) impl.PolicyVersion {
	t.Helper()
	version, err := h.PublishPolicy(tenantID, policy)
	if err != nil {
		t.Fatalf("PublishPolicy(%q) failed: %v", tenantID, err)
	}
	return version
}

func TestRegisterTenantValidation(t *testing.T) {
	h := newLinker()
	node := mustRegisterTenant(t, h, "tenant-a")
	if node.State != impl.TenantStateUnlinked {
		t.Fatalf("new tenant state = %q, want %q", node.State, impl.TenantStateUnlinked)
	}
	if _, err := h.RegisterTenant("tenant-a"); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant error = %v, want ErrTenantExists", err)
	}
	if _, err := h.RegisterTenant("  "); !errors.Is(err, impl.ErrInvalidTenantID) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenantID", err)
	}

	limited := impl.NewTenantHierarchyLink(impl.TenantLinkConfig{
		MaxDirectChildren: 2,
		MaxLocalOverrides: 2,
		MaxTenants:        1,
		MaxPolicyKeys:     8,
	})
	if _, err := limited.RegisterTenant("tenant-a"); err != nil {
		t.Fatalf("first tenant on limited hierarchy failed: %v", err)
	}
	if _, err := limited.RegisterTenant("tenant-b"); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("second tenant error = %v, want ErrTenantLimit", err)
	}
}

func TestRequestLinkRequiresKnownTenants(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-a")
	if _, err := h.RequestLink("tenant-missing", "tenant-a"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("request with unknown child error = %v, want ErrTenantNotFound", err)
	}
	if _, err := h.RequestLink("tenant-a", "tenant-missing"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("request with unknown parent error = %v, want ErrTenantNotFound", err)
	}
}

func TestRequestLinkSelfCycle(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-a")
	if _, err := h.RequestLink("tenant-a", "tenant-a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("self link error = %v, want ErrCycle", err)
	}
	cycle, err := h.WouldCycle("tenant-a", "tenant-a")
	if err != nil {
		t.Fatalf("WouldCycle failed: %v", err)
	}
	if !cycle {
		t.Fatal("WouldCycle(tenant-a, tenant-a) = false, want true")
	}
}

func TestRequestLinkDeepCycleRejected(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	mustRegisterTenant(t, h, "tenant-g")
	linkTenant(t, h, "tenant-c", "tenant-p")
	linkTenant(t, h, "tenant-g", "tenant-c")

	if _, err := h.RequestLink("tenant-p", "tenant-g"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("deep cycle request error = %v, want ErrCycle", err)
	}
	state, ok := h.TenantState("tenant-p")
	if !ok {
		t.Fatal("tenant-p missing after rejected request")
	}
	if state.State != impl.TenantStateUnlinked {
		t.Fatalf("tenant-p state after rejected request = %q, want %q", state.State, impl.TenantStateUnlinked)
	}
}

func TestApproveLinkFreezesParentVersion(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d", "audit": "on"})
	link := linkTenant(t, h, "tenant-c", "tenant-p")
	if link.SnapshotVersion != 1 {
		t.Fatalf("link snapshot version = %d, want 1", link.SnapshotVersion)
	}
	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if view.Version != 1 || !view.Linked || view.ReadOnly {
		t.Fatalf("inherited view = %+v, want linked version 1", view)
	}
	if view.Policy["retention"] != "30d" {
		t.Fatalf("inherited retention = %q, want 30d", view.Policy["retention"])
	}
}

func TestParentPublishDoesNotPropagate(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "7d"})

	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if view.Version != 1 || view.Policy["retention"] != "30d" {
		t.Fatalf("child view after parent publish = version %d retention %q, want version 1 retention 30d", view.Version, view.Policy["retention"])
	}
}

func TestRefreshPicksLatestVersion(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "7d"})

	link, err := h.RefreshSnapshot("tenant-c")
	if err != nil {
		t.Fatalf("RefreshSnapshot failed: %v", err)
	}
	if link.SnapshotVersion != 2 {
		t.Fatalf("snapshot version after refresh = %d, want 2", link.SnapshotVersion)
	}
	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if view.Version != 2 || view.Policy["retention"] != "7d" {
		t.Fatalf("view after refresh = version %d retention %q, want version 2 retention 7d", view.Version, view.Policy["retention"])
	}
}

func TestLocalOverrideAppliedToView(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")

	if _, err := h.SetLocalOverride("tenant-c", "retention", "90d"); err != nil {
		t.Fatalf("SetLocalOverride failed: %v", err)
	}
	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if view.Policy["retention"] != "90d" || view.Version != 1 {
		t.Fatalf("view with override = version %d retention %q, want version 1 retention 90d", view.Version, view.Policy["retention"])
	}

	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "7d"})
	if _, err := h.RefreshSnapshot("tenant-c"); err != nil {
		t.Fatalf("RefreshSnapshot failed: %v", err)
	}
	view, err = h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy after refresh failed: %v", err)
	}
	if view.Policy["retention"] != "90d" || view.Version != 2 {
		t.Fatalf("view after refresh = version %d retention %q, want version 2 retention 90d", view.Version, view.Policy["retention"])
	}
}

func TestLocalOverrideUnknownKeyRejected(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")

	if _, err := h.SetLocalOverride("tenant-c", "missing", "on"); !errors.Is(err, impl.ErrUnknownPolicyKey) {
		t.Fatalf("unknown override key error = %v, want ErrUnknownPolicyKey", err)
	}
	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if _, ok := view.Policy["missing"]; ok {
		t.Fatal("unknown override key appeared in inherited policy")
	}
}

func TestDirectChildLimit(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c1")
	mustRegisterTenant(t, h, "tenant-c2")
	mustRegisterTenant(t, h, "tenant-c3")
	linkTenant(t, h, "tenant-c1", "tenant-p")
	linkTenant(t, h, "tenant-c2", "tenant-p")

	if _, err := h.RequestLink("tenant-c3", "tenant-p"); err != nil {
		t.Fatalf("RequestLink for third child failed: %v", err)
	}
	if _, err := h.ApproveLink("tenant-c3", true); !errors.Is(err, impl.ErrChildLimit) {
		t.Fatalf("approval over child limit error = %v, want ErrChildLimit", err)
	}
	state, ok := h.TenantState("tenant-c3")
	if !ok || state.State != impl.TenantStatePending {
		t.Fatalf("third child state after rejected approval = %+v, want pending", state)
	}
}

func TestApprovalRejectedLeavesUnlinked(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	if _, err := h.RequestLink("tenant-c", "tenant-p"); err != nil {
		t.Fatalf("RequestLink failed: %v", err)
	}
	link, err := h.ApproveLink("tenant-c", false)
	if err != nil {
		t.Fatalf("ApproveLink(false) failed: %v", err)
	}
	if link.State != impl.TenantStateUnlinked || link.ParentID != "" {
		t.Fatalf("link after rejection = %+v, want unlinked without parent", link)
	}
	if _, err := h.ApproveLink("tenant-c", true); !errors.Is(err, impl.ErrNoPendingLink) {
		t.Fatalf("second approval error = %v, want ErrNoPendingLink", err)
	}
}

func TestUnlinkKeepsReadOnlySnapshot(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "7d"})

	link, err := h.Unlink("tenant-c")
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if link.State != impl.TenantStateUnlinked || !link.ReadOnly {
		t.Fatalf("link after unlink = %+v, want unlinked read-only copy", link)
	}
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "1d"})
	view, err := h.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("InheritedPolicy failed: %v", err)
	}
	if view.Version != 1 || view.Policy["retention"] != "30d" || !view.ReadOnly {
		t.Fatalf("frozen view = version %d retention %q readonly %v, want version 1 retention 30d read-only", view.Version, view.Policy["retention"], view.ReadOnly)
	}
}

func TestDescendantsListsSorted(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-root")
	mustRegisterTenant(t, h, "tenant-child-b")
	mustRegisterTenant(t, h, "tenant-child-a")
	linkTenant(t, h, "tenant-child-b", "tenant-root")
	linkTenant(t, h, "tenant-child-a", "tenant-root")

	got := strings.Join(h.Descendants("tenant-root"), ",")
	if got != "tenant-child-a,tenant-child-b" {
		t.Fatalf("descendants = %q, want tenant-child-a,tenant-child-b", got)
	}
}

func TestLocalOverrideLimit(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	publishPolicy(t, h, "tenant-p", map[string]string{"a": "1", "b": "2", "c": "3"})
	linkTenant(t, h, "tenant-c", "tenant-p")

	if _, err := h.SetLocalOverride("tenant-c", "a", "x"); err != nil {
		t.Fatalf("first override failed: %v", err)
	}
	if _, err := h.SetLocalOverride("tenant-c", "b", "y"); err != nil {
		t.Fatalf("second override failed: %v", err)
	}
	if _, err := h.SetLocalOverride("tenant-c", "c", "z"); !errors.Is(err, impl.ErrOverrideLimit) {
		t.Fatalf("third override error = %v, want ErrOverrideLimit", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	h := newLinker()
	mustRegisterTenant(t, h, "tenant-p")
	mustRegisterTenant(t, h, "tenant-c")
	mustRegisterTenant(t, h, "tenant-frozen")
	mustRegisterTenant(t, h, "tenant-pending")
	publishPolicy(t, h, "tenant-p", map[string]string{"retention": "30d"})
	linkTenant(t, h, "tenant-c", "tenant-p")
	linkTenant(t, h, "tenant-frozen", "tenant-p")
	if _, err := h.SetLocalOverride("tenant-c", "retention", "90d"); err != nil {
		t.Fatalf("SetLocalOverride failed: %v", err)
	}
	if _, err := h.Unlink("tenant-frozen"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if _, err := h.RequestLink("tenant-pending", "tenant-p"); err != nil {
		t.Fatalf("RequestLink failed: %v", err)
	}
	payload, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newLinker()
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.InheritedPolicy("tenant-c")
	if err != nil {
		t.Fatalf("restored InheritedPolicy failed: %v", err)
	}
	if view.Version != 1 || view.Policy["retention"] != "90d" || !view.Linked {
		t.Fatalf("restored linked view = %+v, want version 1 retention 90d", view)
	}
	frozen, err := restored.InheritedPolicy("tenant-frozen")
	if err != nil {
		t.Fatalf("restored frozen InheritedPolicy failed: %v", err)
	}
	if !frozen.ReadOnly || frozen.Policy["retention"] != "30d" {
		t.Fatalf("restored frozen view = %+v, want read-only retention 30d", frozen)
	}
	pending, ok := restored.TenantState("tenant-pending")
	if !ok || pending.State != impl.TenantStatePending {
		t.Fatalf("restored pending tenant = %+v, want pending", pending)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
