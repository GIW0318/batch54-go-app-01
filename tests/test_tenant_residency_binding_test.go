package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-06"
)

var residencyBaseTime = time.Date(2026, 6, 8, 9, 30, 0, 0, time.UTC)

func newResidency() *impl.TenantResidencyBinding {
	return impl.NewTenantResidencyBinding(impl.ResidencyConfig{
		MaxServices: 5,
		MaxBindings: 3,
	})
}

func registerService(t *testing.T, m *impl.TenantResidencyBinding, id string, regions, classes []string) impl.ServiceRegion {
	t.Helper()
	spec, err := m.RegisterService(impl.ServiceRegion{
		ServiceID:   id,
		Regions:     regions,
		DataClasses: classes,
	})
	if err != nil {
		t.Fatalf("RegisterService(%q) failed: %v", id, err)
	}
	return spec
}

func setPolicy(t *testing.T, m *impl.TenantResidencyBinding, tenant string, version int, allowed, forbidden []string) impl.ResidencyPolicy {
	t.Helper()
	policy, err := m.SetPolicy(impl.ResidencyPolicy{
		TenantID:             tenant,
		Version:              version,
		AllowedRegions:       allowed,
		ForbiddenDataClasses: forbidden,
	})
	if err != nil {
		t.Fatalf("SetPolicy(%q,v%d) failed: %v", tenant, version, err)
	}
	return policy
}

func enableBinding(t *testing.T, m *impl.TenantResidencyBinding, tenant, service, dataClass string) impl.ServiceBinding {
	t.Helper()
	if _, err := m.RequestBinding(tenant, service, dataClass); err != nil {
		t.Fatalf("RequestBinding(%q,%q) failed: %v", tenant, service, err)
	}
	if _, err := m.ValidateBinding(tenant, service); err != nil {
		t.Fatalf("ValidateBinding(%q,%q) failed: %v", tenant, service, err)
	}
	binding, err := m.EnableBinding(tenant, service)
	if err != nil {
		t.Fatalf("EnableBinding(%q,%q) failed: %v", tenant, service, err)
	}
	return binding
}

func TestRegisterServiceValidationAndDuplicate(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)

	if _, err := m.RegisterService(impl.ServiceRegion{ServiceID: "  ", Regions: []string{"cn-east"}, DataClasses: []string{"pii"}}); !errors.Is(err, impl.ErrInvalidService) {
		t.Fatalf("blank service error = %v, want ErrInvalidService", err)
	}
	if _, err := m.RegisterService(impl.ServiceRegion{ServiceID: "svc-a", DataClasses: []string{"pii"}}); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("empty regions error = %v, want ErrInvalidRegion", err)
	}
	if _, err := m.RegisterService(impl.ServiceRegion{ServiceID: "svc-a", Regions: []string{"cn-east"}}); !errors.Is(err, impl.ErrInvalidDataClass) {
		t.Fatalf("empty data classes error = %v, want ErrInvalidDataClass", err)
	}

	spec := registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii", "audit"})
	if len(spec.Regions) != 1 || spec.Regions[0] != "cn-east" {
		t.Fatalf("registered regions = %v, want [cn-east]", spec.Regions)
	}
	if _, ok := m.ServiceRegions("svc-a"); !ok {
		t.Fatal("ServiceRegions(svc-a) not found")
	}
	if _, err := m.RegisterService(impl.ServiceRegion{ServiceID: "svc-a", Regions: []string{"cn-east"}, DataClasses: []string{"pii"}}); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
}

func TestSetPolicyRequiresNewerVersion(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)

	if _, err := m.SetPolicy(impl.ResidencyPolicy{TenantID: "  ", Version: 1, AllowedRegions: []string{"cn-east"}}); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant policy error = %v, want ErrInvalidTenant", err)
	}
	if _, err := m.SetPolicy(impl.ResidencyPolicy{TenantID: "t-1", Version: 0, AllowedRegions: []string{"cn-east"}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("zero version policy error = %v, want ErrInvalidPolicy", err)
	}
	policy := setPolicy(t, m, "t-1", 1, []string{"cn-east"}, []string{"pii"})
	if policy.Version != 1 {
		t.Fatalf("policy version = %d, want 1", policy.Version)
	}
	if _, err := m.SetPolicy(impl.ResidencyPolicy{TenantID: "t-1", Version: 1, AllowedRegions: []string{"cn-north"}}); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("repeated policy version error = %v, want ErrStalePolicy", err)
	}
	if current, ok := m.Policy("t-1"); !ok || current.Version != 1 || current.AllowedRegions[0] != "cn-east" {
		t.Fatalf("Policy(t-1) = %+v, want version 1 allowing cn-east", current)
	}
}

func TestRequestBindingNeedsPolicyAndService(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)

	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("RequestBinding without policy error = %v, want ErrPolicyNotFound", err)
	}
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	if _, err := m.RequestBinding("t-1", "svc-missing", "pii"); !errors.Is(err, impl.ErrServiceNotFound) {
		t.Fatalf("RequestBinding unknown service error = %v, want ErrServiceNotFound", err)
	}
	if _, ok := m.BindingState("t-1", "svc-missing"); ok {
		t.Fatal("binding recorded for unknown service")
	}
}

func TestRequestBindingRejectsRegionConflict(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-north"}, nil)

	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); !errors.Is(err, impl.ErrRegionNotAllowed) {
		t.Fatalf("RequestBinding in disallowed region error = %v, want ErrRegionNotAllowed", err)
	}
	if _, ok := m.BindingState("t-1", "svc-a"); ok {
		t.Fatal("binding created despite region conflict")
	}

	setPolicy(t, m, "t-1", 2, []string{"cn-east"}, nil)
	binding, err := m.RequestBinding("t-1", "svc-a", "pii")
	if err != nil {
		t.Fatalf("RequestBinding after policy widened failed: %v", err)
	}
	if binding.State != impl.BindingStateRequested {
		t.Fatalf("new binding state = %q, want %q", binding.State, impl.BindingStateRequested)
	}
	if binding.Region != "cn-east" {
		t.Fatalf("binding region = %q, want cn-east", binding.Region)
	}
	if binding.PolicyVersion != 2 {
		t.Fatalf("binding policy version = %d, want 2", binding.PolicyVersion)
	}
	if binding.HasData || binding.WritesBlocked {
		t.Fatalf("new binding flags = %+v, want no data and writes open", binding)
	}
}

func TestRequestBindingChecksDataClass(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-b", []string{"cn-east"}, []string{"pii", "audit"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, []string{"pii"})

	if _, err := m.RequestBinding("t-1", "svc-b", "pii"); !errors.Is(err, impl.ErrDataClassForbidden) {
		t.Fatalf("forbidden data class error = %v, want ErrDataClassForbidden", err)
	}
	if _, err := m.RequestBinding("t-1", "svc-b", "billing"); !errors.Is(err, impl.ErrDataClassUnsupported) {
		t.Fatalf("unsupported data class error = %v, want ErrDataClassUnsupported", err)
	}
	if _, ok := m.BindingState("t-1", "svc-b"); ok {
		t.Fatal("binding created for rejected data class")
	}
}

func TestBindingDuplicateAndLimit(t *testing.T) {
	m := impl.NewTenantResidencyBinding(impl.ResidencyConfig{MaxServices: 5, MaxBindings: 1})
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	registerService(t, m, "svc-b", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)

	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); err != nil {
		t.Fatalf("first binding failed: %v", err)
	}
	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); !errors.Is(err, impl.ErrBindingExists) {
		t.Fatalf("duplicate binding error = %v, want ErrBindingExists", err)
	}
	if _, err := m.RequestBinding("t-1", "svc-b", "pii"); !errors.Is(err, impl.ErrBindingLimit) {
		t.Fatalf("binding beyond limit error = %v, want ErrBindingLimit", err)
	}
	if got := len(m.Bindings("t-1")); got != 1 {
		t.Fatalf("Bindings(t-1) = %d, want 1", got)
	}
}

func TestEnableBindingRequiresValidatedState(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)

	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); err != nil {
		t.Fatalf("RequestBinding failed: %v", err)
	}
	if _, err := m.EnableBinding("t-1", "svc-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("enable before validation error = %v, want ErrStateConflict", err)
	}
	if _, err := m.ValidateBinding("t-1", "svc-a"); err != nil {
		t.Fatalf("ValidateBinding failed: %v", err)
	}
	enabled, err := m.EnableBinding("t-1", "svc-a")
	if err != nil {
		t.Fatalf("EnableBinding failed: %v", err)
	}
	if enabled.State != impl.BindingStateEnabled {
		t.Fatalf("enabled binding state = %q, want %q", enabled.State, impl.BindingStateEnabled)
	}
	if _, err := m.EnableBinding("t-1", "svc-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeated enable error = %v, want ErrStateConflict", err)
	}
}

func TestValidateBindingRechecksCurrentPolicy(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); err != nil {
		t.Fatalf("RequestBinding failed: %v", err)
	}

	setPolicy(t, m, "t-1", 2, []string{"cn-north"}, nil)
	if _, err := m.ValidateBinding("t-1", "svc-a"); !errors.Is(err, impl.ErrRegionNotAllowed) {
		t.Fatalf("validate under tightened policy error = %v, want ErrRegionNotAllowed", err)
	}
	if binding, ok := m.BindingState("t-1", "svc-a"); !ok || binding.State != impl.BindingStateRequested {
		t.Fatalf("binding after failed validation = %+v, want requested", binding)
	}

	setPolicy(t, m, "t-1", 3, []string{"cn-east"}, nil)
	validated, err := m.ValidateBinding("t-1", "svc-a")
	if err != nil {
		t.Fatalf("validate after policy widened failed: %v", err)
	}
	if validated.State != impl.BindingStateValidated || validated.PolicyVersion != 3 {
		t.Fatalf("validated binding = %+v, want validated at policy version 3", validated)
	}
}

func TestEnableRejectsPolicyChangedSinceValidation(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); err != nil {
		t.Fatalf("RequestBinding failed: %v", err)
	}
	if _, err := m.ValidateBinding("t-1", "svc-a"); err != nil {
		t.Fatalf("ValidateBinding failed: %v", err)
	}

	setPolicy(t, m, "t-1", 2, []string{"cn-east", "cn-north"}, nil)
	if _, err := m.EnableBinding("t-1", "svc-a"); !errors.Is(err, impl.ErrPolicyChanged) {
		t.Fatalf("enable after policy change error = %v, want ErrPolicyChanged", err)
	}
	revalidated, err := m.ValidateBinding("t-1", "svc-a")
	if err != nil {
		t.Fatalf("re-ValidateBinding failed: %v", err)
	}
	if revalidated.PolicyVersion != 2 {
		t.Fatalf("revalidated policy version = %d, want 2", revalidated.PolicyVersion)
	}
	if _, err := m.EnableBinding("t-1", "svc-a"); err != nil {
		t.Fatalf("EnableBinding after revalidation failed: %v", err)
	}
}

func TestPolicyTighteningRestrictsEnabledBinding(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	registerService(t, m, "svc-b", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	setPolicy(t, m, "t-2", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	enableBinding(t, m, "t-2", "svc-b", "pii")
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData before tightening failed: %v", err)
	}

	setPolicy(t, m, "t-1", 2, []string{"cn-north"}, nil)
	binding, ok := m.BindingState("t-1", "svc-a")
	if !ok || binding.State != impl.BindingStateRestricted {
		t.Fatalf("binding after tightening = %+v, want restricted", binding)
	}
	if !binding.WritesBlocked {
		t.Fatal("restricted binding did not block writes")
	}
	if !binding.HasData {
		t.Fatal("restricted binding lost its data")
	}
	if allowed, err := m.ReadData("t-1", "svc-a"); err != nil || !allowed {
		t.Fatalf("ReadData(restricted) = %v, %v, want allowed", allowed, err)
	}
	if _, err := m.WriteData("t-1", "svc-a"); !errors.Is(err, impl.ErrWritesBlocked) {
		t.Fatalf("WriteData(restricted) error = %v, want ErrWritesBlocked", err)
	}
	other, ok := m.BindingState("t-2", "svc-b")
	if !ok || other.State != impl.BindingStateEnabled {
		t.Fatalf("other tenant binding = %+v, want unaffected enabled", other)
	}
}

func TestPolicyRestoreReenablesBinding(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData failed: %v", err)
	}
	setPolicy(t, m, "t-1", 2, []string{"cn-north"}, nil)
	if binding, ok := m.BindingState("t-1", "svc-a"); !ok || binding.State != impl.BindingStateRestricted {
		t.Fatalf("binding after tightening = %+v, want restricted", binding)
	}

	setPolicy(t, m, "t-1", 3, []string{"cn-east"}, nil)
	binding, ok := m.BindingState("t-1", "svc-a")
	if !ok || binding.State != impl.BindingStateEnabled {
		t.Fatalf("binding after policy restore = %+v, want enabled", binding)
	}
	if binding.WritesBlocked {
		t.Fatal("binding still blocks writes after policy restore")
	}
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData after restore failed: %v", err)
	}
}

func TestRevalidateKeepsConsistentBindings(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	registerService(t, m, "svc-b", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	enableBinding(t, m, "t-1", "svc-b", "pii")

	result, err := m.Revalidate("t-1")
	if err != nil {
		t.Fatalf("Revalidate failed: %v", err)
	}
	if result.PolicyVersion != 1 {
		t.Fatalf("revalidation policy version = %d, want 1", result.PolicyVersion)
	}
	if len(result.Restricted) != 0 || len(result.Enabled) != 0 {
		t.Fatalf("revalidation transitions = %+v, want none", result)
	}
	if result.Unchanged != 2 {
		t.Fatalf("revalidation unchanged = %d, want 2", result.Unchanged)
	}
	for _, service := range []string{"svc-a", "svc-b"} {
		if binding, ok := m.BindingState("t-1", service); !ok || binding.State != impl.BindingStateEnabled {
			t.Fatalf("binding %q after revalidation = %+v, want enabled", service, binding)
		}
	}
}

func TestMigrateDataRejectsForbiddenRegion(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east", "cn-south"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData failed: %v", err)
	}

	if _, err := m.MigrateData("t-1", "svc-a", "cn-south"); !errors.Is(err, impl.ErrRegionNotAllowed) {
		t.Fatalf("migration to forbidden region error = %v, want ErrRegionNotAllowed", err)
	}
	if _, err := m.MigrateData("t-1", "svc-a", "us-west"); !errors.Is(err, impl.ErrInvalidRegion) {
		t.Fatalf("migration to unknown region error = %v, want ErrInvalidRegion", err)
	}
	binding, ok := m.BindingState("t-1", "svc-a")
	if !ok || binding.State != impl.BindingStateEnabled {
		t.Fatalf("binding after rejected migration = %+v, want enabled", binding)
	}
	if !binding.HasData {
		t.Fatal("binding lost its data after rejected migration")
	}
}

func TestDisableBindingKeepsDataAndBlocksTraffic(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData failed: %v", err)
	}

	disabled, err := m.DisableBinding("t-1", "svc-a")
	if err != nil {
		t.Fatalf("DisableBinding failed: %v", err)
	}
	if disabled.State != impl.BindingStateDisabled || !disabled.HasData {
		t.Fatalf("disabled binding = %+v, want disabled with data kept", disabled)
	}
	if allowed, err := m.ReadData("t-1", "svc-a"); !errors.Is(err, impl.ErrStateConflict) || allowed {
		t.Fatalf("ReadData(disabled) = %v, %v, want state conflict", allowed, err)
	}
	if _, err := m.WriteData("t-1", "svc-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("WriteData(disabled) error = %v, want ErrStateConflict", err)
	}
	if _, err := m.RequestBinding("t-1", "svc-a", "pii"); !errors.Is(err, impl.ErrBindingExists) {
		t.Fatalf("re-request after disable error = %v, want ErrBindingExists", err)
	}
}

func TestSnapshotRestoreKeepsRestrictedBinding(t *testing.T) {
	m := newResidency()
	m.SetNow(residencyBaseTime)
	registerService(t, m, "svc-a", []string{"cn-east"}, []string{"pii"})
	setPolicy(t, m, "t-1", 1, []string{"cn-east"}, nil)
	enableBinding(t, m, "t-1", "svc-a", "pii")
	if _, err := m.WriteData("t-1", "svc-a"); err != nil {
		t.Fatalf("WriteData failed: %v", err)
	}
	setPolicy(t, m, "t-1", 2, []string{"cn-north"}, nil)

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResidency()
	restored.SetNow(residencyBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	policy, ok := restored.Policy("t-1")
	if !ok || policy.Version != 2 || policy.AllowedRegions[0] != "cn-north" {
		t.Fatalf("restored policy = %+v, want version 2 allowing cn-north", policy)
	}
	binding, ok := restored.BindingState("t-1", "svc-a")
	if !ok || binding.State != impl.BindingStateRestricted {
		t.Fatalf("restored binding = %+v, want restricted", binding)
	}
	if !binding.WritesBlocked || !binding.HasData {
		t.Fatalf("restored binding flags = %+v, want writes blocked with data kept", binding)
	}
	if _, err := restored.WriteData("t-1", "svc-a"); !errors.Is(err, impl.ErrWritesBlocked) {
		t.Fatalf("WriteData after restore error = %v, want ErrWritesBlocked", err)
	}

	if err := restored.Restore([]byte(`{"policies":[{"tenant_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if binding, ok := restored.BindingState("t-1", "svc-a"); !ok || binding.State != impl.BindingStateRestricted {
		t.Fatalf("binding after malformed restore = %+v, want restricted unchanged", binding)
	}
}
