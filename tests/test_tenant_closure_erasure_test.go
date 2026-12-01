package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-01"
)

var closureTestNow = time.Date(2026, 2, 9, 8, 0, 0, 0, time.UTC)

func newClosureModule() *impl.TenantClosureErasure {
	m := impl.NewTenantClosureErasure(impl.ClosureConfig{MaxTenants: 4, MaxDomains: 8})
	m.SetNow(closureTestNow)
	return m
}

func addTenant(t *testing.T, m *impl.TenantClosureErasure, tenantID string) impl.TenantRecord {
	t.Helper()
	record, err := m.RegisterTenant(tenantID)
	if err != nil {
		t.Fatalf("RegisterTenant(%q) failed: %v", tenantID, err)
	}
	return record
}

func addDomain(t *testing.T, m *impl.TenantClosureErasure, tenantID string, spec impl.DomainSpec) impl.DomainState {
	t.Helper()
	domain, err := m.RegisterDomain(tenantID, spec)
	if err != nil {
		t.Fatalf("RegisterDomain(%q, %q) failed: %v", tenantID, spec.Name, err)
	}
	return domain
}

func tenantRecord(t *testing.T, m *impl.TenantClosureErasure, tenantID string) impl.TenantRecord {
	t.Helper()
	record, ok := m.ClosureState(tenantID)
	if !ok {
		t.Fatalf("ClosureState(%q) not found", tenantID)
	}
	return record
}

func domainRecord(t *testing.T, m *impl.TenantClosureErasure, tenantID, name string) impl.DomainState {
	t.Helper()
	states, err := m.DomainStates(tenantID)
	if err != nil {
		t.Fatalf("DomainStates(%q) failed: %v", tenantID, err)
	}
	for _, state := range states {
		if state.Name == name {
			return state
		}
	}
	t.Fatalf("domain %q not present in %v", name, states)
	return impl.DomainState{}
}

func TestRegisterTenantValidation(t *testing.T) {
	m := newClosureModule()

	if _, err := m.RegisterTenant("   "); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	record := addTenant(t, m, "tenant-a")
	if record.State != impl.TenantStateActive || record.Frozen {
		t.Fatalf("new tenant = %+v, want active and not frozen", record)
	}
	if !record.ClosureAt.IsZero() {
		t.Fatalf("new tenant closure time = %v, want zero", record.ClosureAt)
	}
	writable, err := m.TenantWritable("tenant-a")
	if err != nil {
		t.Fatalf("TenantWritable failed: %v", err)
	}
	if !writable {
		t.Fatal("new tenant not writable")
	}
	if _, err := m.RegisterTenant("tenant-a"); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant error = %v, want ErrTenantExists", err)
	}
	if _, err := m.TenantWritable("tenant-missing"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant writable error = %v, want ErrTenantNotFound", err)
	}

	limited := impl.NewTenantClosureErasure(impl.ClosureConfig{MaxTenants: 1, MaxDomains: 4})
	limited.SetNow(closureTestNow)
	addTenant(t, limited, "tenant-a")
	if _, err := limited.RegisterTenant("tenant-b"); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("tenant over limit error = %v, want ErrTenantLimit", err)
	}
}

func TestRegisterDomainValidation(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")

	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "  ", Retention: time.Hour}); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomain", err)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "content", Retention: 0}); !errors.Is(err, impl.ErrInvalidRetention) {
		t.Fatalf("zero retention error = %v, want ErrInvalidRetention", err)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "content", Retention: -time.Hour}); !errors.Is(err, impl.ErrInvalidRetention) {
		t.Fatalf("negative retention error = %v, want ErrInvalidRetention", err)
	}
	if _, err := m.RegisterDomain("tenant-missing", impl.DomainSpec{Name: "content", Retention: time.Hour}); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant domain error = %v, want ErrTenantNotFound", err)
	}

	content := addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if content.State != impl.DomainStateRetained {
		t.Fatalf("new domain state = %q, want %q", content.State, impl.DomainStateRetained)
	}
	if !content.EligibleAt.IsZero() {
		t.Fatalf("new domain eligible at = %v, want zero", content.EligibleAt)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour}); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate domain error = %v, want ErrDomainExists", err)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "audit", Retention: time.Hour, DependsOn: []string{"missing"}}); !errors.Is(err, impl.ErrUnknownDependency) {
		t.Fatalf("unknown dependency error = %v, want ErrUnknownDependency", err)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "loop", Retention: time.Hour, DependsOn: []string{"loop"}}); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("self dependency error = %v, want ErrDependencyCycle", err)
	}

	small := impl.NewTenantClosureErasure(impl.ClosureConfig{MaxTenants: 2, MaxDomains: 1})
	small.SetNow(closureTestNow)
	addTenant(t, small, "tenant-a")
	addDomain(t, small, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := small.RegisterDomain("tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour}); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("domain over limit error = %v, want ErrDomainLimit", err)
	}
}

func TestSubmitClosureFreezesWrites(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})

	record, err := m.SubmitClosure("tenant-a")
	if err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if record.State != impl.TenantStateClosing || !record.Frozen {
		t.Fatalf("tenant after submit = %+v, want closing and frozen", record)
	}
	if !record.ClosureAt.Equal(closureTestNow) {
		t.Fatalf("closure time = %v, want %v", record.ClosureAt, closureTestNow)
	}
	writable, err := m.TenantWritable("tenant-a")
	if err != nil {
		t.Fatalf("TenantWritable failed: %v", err)
	}
	if writable {
		t.Fatal("closing tenant still writable")
	}
	if _, err := m.SubmitClosure("tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second submit error = %v, want ErrStateConflict", err)
	}
	if _, err := m.RegisterDomain("tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("domain after submit error = %v, want ErrStateConflict", err)
	}
	if _, err := m.SubmitClosure("tenant-missing"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant submit error = %v, want ErrTenantNotFound", err)
	}
}

func TestRetentionGateHoldsErasure(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	domain := domainRecord(t, m, "tenant-a", "content")
	if want := closureTestNow.Add(time.Hour); !domain.EligibleAt.Equal(want) {
		t.Fatalf("eligible at = %v, want %v", domain.EligibleAt, want)
	}

	m.SetNow(closureTestNow.Add(30 * time.Minute))
	progress, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}
	if len(progress.Erased) != 0 {
		t.Fatalf("erased before retention = %v, want none", progress.Erased)
	}
	if progress.TenantState != impl.TenantStateRetention {
		t.Fatalf("tenant state before retention = %q, want %q", progress.TenantState, impl.TenantStateRetention)
	}
	if kept := domainRecord(t, m, "tenant-a", "content"); kept.State != impl.DomainStateRetained {
		t.Fatalf("domain state before retention = %q, want retained", kept.State)
	}
}

func TestAdvanceErasesInDependencyOrder(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "index", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "search", Retention: time.Hour, DependsOn: []string{"index"}})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "main", Retention: time.Hour, DependsOn: []string{"index", "search"}})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}

	m.SetNow(closureTestNow.Add(2 * time.Hour))
	progress, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}
	want := []string{"index", "search", "main"}
	if len(progress.Erased) != 3 {
		t.Fatalf("erased domains = %v, want %v", progress.Erased, want)
	}
	for i, name := range want {
		if progress.Erased[i] != name {
			t.Fatalf("erasure order = %v, want %v", progress.Erased, want)
		}
	}
	if progress.TenantState != impl.TenantStateClosed {
		t.Fatalf("tenant state after erase = %q, want closed", progress.TenantState)
	}
	for _, name := range want {
		domain := domainRecord(t, m, "tenant-a", name)
		if domain.State != impl.DomainStateErased {
			t.Fatalf("domain %q state = %q, want erased", name, domain.State)
		}
		if !domain.ErasedAt.Equal(closureTestNow.Add(2 * time.Hour)) {
			t.Fatalf("domain %q erased at = %v, want sweep time", name, domain.ErasedAt)
		}
	}
	erased, err := m.ErasedDomains("tenant-a")
	if err != nil {
		t.Fatalf("ErasedDomains failed: %v", err)
	}
	if len(erased) != 3 || erased[0] != "index" || erased[1] != "main" || erased[2] != "search" {
		t.Fatalf("erased domain list = %v, want [index main search]", erased)
	}
}

func TestRepeatedAdvanceIsIdempotent(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("first AdvanceErasure failed: %v", err)
	}
	first := domainRecord(t, m, "tenant-a", "content")

	again, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("second AdvanceErasure failed: %v", err)
	}
	if len(again.Erased) != 0 {
		t.Fatalf("second advance erased = %v, want none", again.Erased)
	}
	if again.TenantState != impl.TenantStateClosed {
		t.Fatalf("tenant state = %q, want closed", again.TenantState)
	}
	second := domainRecord(t, m, "tenant-a", "content")
	if !second.ErasedAt.Equal(first.ErasedAt) {
		t.Fatalf("erased at moved from %v to %v", first.ErasedAt, second.ErasedAt)
	}
	if names, err := m.ErasedDomains("tenant-a"); err != nil || len(names) != 1 || names[0] != "content" {
		t.Fatalf("erased domain list = %v, %v; want [content]", names, err)
	}
}

func TestLegalHoldBlocksOnlyItsDomain(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	held, err := m.AddLegalHold("tenant-a", "billing", "invoice audit")
	if err != nil {
		t.Fatalf("AddLegalHold failed: %v", err)
	}
	if held.State != impl.DomainStateHeld || held.HoldReason != "invoice audit" {
		t.Fatalf("held domain = %+v, want held with reason", held)
	}

	m.SetNow(closureTestNow.Add(2 * time.Hour))
	progress, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}
	if len(progress.Erased) != 1 || progress.Erased[0] != "content" {
		t.Fatalf("erased domains = %v, want [content]", progress.Erased)
	}
	if len(progress.Held) != 1 || progress.Held[0] != "billing" {
		t.Fatalf("held domains = %v, want [billing]", progress.Held)
	}
	if progress.TenantState != impl.TenantStateErasing {
		t.Fatalf("tenant state = %q, want erasing", progress.TenantState)
	}
	if billing := domainRecord(t, m, "tenant-a", "billing"); billing.State != impl.DomainStateHeld {
		t.Fatalf("billing state = %q, want held", billing.State)
	}
}

func TestReleaseHoldResumesErasure(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "billing", "invoice audit"); err != nil {
		t.Fatalf("AddLegalHold failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("first AdvanceErasure failed: %v", err)
	}

	released, err := m.ReleaseLegalHold("tenant-a", "billing")
	if err != nil {
		t.Fatalf("ReleaseLegalHold failed: %v", err)
	}
	if released.State != impl.DomainStateRetained || released.HoldReason != "" {
		t.Fatalf("released domain = %+v, want retained without reason", released)
	}
	if _, err := m.ReleaseLegalHold("tenant-a", "billing"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second release error = %v, want ErrStateConflict", err)
	}
	progress, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("second AdvanceErasure failed: %v", err)
	}
	if len(progress.Erased) != 1 || progress.Erased[0] != "billing" {
		t.Fatalf("erased after release = %v, want [billing]", progress.Erased)
	}
	if progress.TenantState != impl.TenantStateClosed {
		t.Fatalf("tenant state after release = %q, want closed", progress.TenantState)
	}
}

func TestLegalHoldOnErasedDomainRejected(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "content", "   "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReason", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "missing", "audit"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown domain error = %v, want ErrDomainNotFound", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "content", "audit"); err != nil {
		t.Fatalf("AddLegalHold failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "content", "second audit"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second hold error = %v, want ErrStateConflict", err)
	}
	if _, err := m.ReleaseLegalHold("tenant-a", "content"); err != nil {
		t.Fatalf("ReleaseLegalHold failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "content", "late audit"); !errors.Is(err, impl.ErrDomainErased) {
		t.Fatalf("hold after erase error = %v, want ErrDomainErased", err)
	}
}

func TestWithdrawBeforeErasureRestoresAll(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}

	result, err := m.WithdrawClosure("tenant-a")
	if err != nil {
		t.Fatalf("WithdrawClosure failed: %v", err)
	}
	if !result.Full {
		t.Fatalf("withdraw result = %+v, want full restore", result)
	}
	if len(result.RestoredDomains) != 2 || result.RestoredDomains[0] != "billing" || result.RestoredDomains[1] != "content" {
		t.Fatalf("restored domains = %v, want [billing content]", result.RestoredDomains)
	}
	record := tenantRecord(t, m, "tenant-a")
	if record.State != impl.TenantStateActive || record.Frozen {
		t.Fatalf("tenant after withdraw = %+v, want active and writable", record)
	}
	if !record.ClosureAt.IsZero() {
		t.Fatalf("closure time after withdraw = %v, want zero", record.ClosureAt)
	}
	for _, name := range []string{"content", "billing"} {
		domain := domainRecord(t, m, "tenant-a", name)
		if domain.State != impl.DomainStateRetained || !domain.EligibleAt.IsZero() {
			t.Fatalf("domain %q after withdraw = %+v, want retained without eligibility", name, domain)
		}
	}
	if _, err := m.AdvanceErasure("tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("advance on active tenant error = %v, want ErrStateConflict", err)
	}
	if _, err := m.WithdrawClosure("tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second withdraw error = %v, want ErrStateConflict", err)
	}
}

func TestWithdrawAfterPartialErasure(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "billing", "invoice audit"); err != nil {
		t.Fatalf("AddLegalHold failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}

	result, err := m.WithdrawClosure("tenant-a")
	if err != nil {
		t.Fatalf("WithdrawClosure failed: %v", err)
	}
	if result.Full {
		t.Fatalf("withdraw result = %+v, want partial restore", result)
	}
	if len(result.RestoredDomains) != 1 || result.RestoredDomains[0] != "billing" {
		t.Fatalf("restored domains = %v, want [billing]", result.RestoredDomains)
	}
	record := tenantRecord(t, m, "tenant-a")
	if record.State != impl.TenantStatePartiallyHeld || record.Frozen {
		t.Fatalf("tenant after partial withdraw = %+v, want partially_held and writable", record)
	}
	writable, err := m.TenantWritable("tenant-a")
	if err != nil {
		t.Fatalf("TenantWritable failed: %v", err)
	}
	if !writable {
		t.Fatal("partially held tenant not writable")
	}
	if content := domainRecord(t, m, "tenant-a", "content"); content.State != impl.DomainStateErased {
		t.Fatalf("content state = %q, want erased", content.State)
	}
	if billing := domainRecord(t, m, "tenant-a", "billing"); billing.State != impl.DomainStateHeld {
		t.Fatalf("billing state = %q, want held", billing.State)
	}
	if names, err := m.ErasedDomains("tenant-a"); err != nil || len(names) != 1 || names[0] != "content" {
		t.Fatalf("erased list = %v, %v; want [content]", names, err)
	}
}

func TestWithdrawAfterAllErasedRejected(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}

	if _, err := m.WithdrawClosure("tenant-a"); !errors.Is(err, impl.ErrClosureComplete) {
		t.Fatalf("withdraw after full erase error = %v, want ErrClosureComplete", err)
	}
	record := tenantRecord(t, m, "tenant-a")
	if record.State != impl.TenantStateClosed {
		t.Fatalf("tenant state = %q, want closed", record.State)
	}
}

func TestResubmitAfterWithdrawRecalculatesRetention(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if _, err := m.WithdrawClosure("tenant-a"); err != nil {
		t.Fatalf("WithdrawClosure failed: %v", err)
	}

	m.SetNow(closureTestNow.Add(10 * time.Hour))
	record, err := m.SubmitClosure("tenant-a")
	if err != nil {
		t.Fatalf("second SubmitClosure failed: %v", err)
	}
	if record.State != impl.TenantStateClosing {
		t.Fatalf("second closure state = %q, want closing", record.State)
	}
	domain := domainRecord(t, m, "tenant-a", "content")
	if want := closureTestNow.Add(11 * time.Hour); !domain.EligibleAt.Equal(want) {
		t.Fatalf("recalculated eligible at = %v, want %v", domain.EligibleAt, want)
	}

	m.SetNow(closureTestNow.Add(10*time.Hour + 30*time.Minute))
	if progress, err := m.AdvanceErasure("tenant-a"); err != nil || len(progress.Erased) != 0 {
		t.Fatalf("advance before retention = %v, %v; want none", progress.Erased, err)
	}
	m.SetNow(closureTestNow.Add(12 * time.Hour))
	progress, err := m.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("advance after retention failed: %v", err)
	}
	if len(progress.Erased) != 1 || progress.Erased[0] != "content" {
		t.Fatalf("erased domains = %v, want [content]", progress.Erased)
	}
}

func TestSnapshotRestoreMidErasure(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "billing", Retention: time.Hour, DependsOn: []string{"content"}})
	if _, err := m.SubmitClosure("tenant-a"); err != nil {
		t.Fatalf("SubmitClosure failed: %v", err)
	}
	if _, err := m.AddLegalHold("tenant-a", "billing", "invoice audit"); err != nil {
		t.Fatalf("AddLegalHold failed: %v", err)
	}
	m.SetNow(closureTestNow.Add(2 * time.Hour))
	if _, err := m.AdvanceErasure("tenant-a"); err != nil {
		t.Fatalf("AdvanceErasure failed: %v", err)
	}

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTenantClosureErasure(impl.ClosureConfig{MaxTenants: 4, MaxDomains: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(closureTestNow.Add(2 * time.Hour))

	record := tenantRecord(t, restored, "tenant-a")
	if record.State != impl.TenantStateErasing || !record.Frozen {
		t.Fatalf("restored tenant = %+v, want erasing and frozen", record)
	}
	content := domainRecord(t, restored, "tenant-a", "content")
	if content.State != impl.DomainStateErased {
		t.Fatalf("restored content = %q, want erased", content.State)
	}
	if want := closureTestNow.Add(2 * time.Hour); !content.ErasedAt.Equal(want) {
		t.Fatalf("restored erased at = %v, want %v", content.ErasedAt, want)
	}
	billing := domainRecord(t, restored, "tenant-a", "billing")
	if billing.State != impl.DomainStateHeld || billing.HoldReason != "invoice audit" {
		t.Fatalf("restored billing = %+v, want held with reason", billing)
	}
	if want := closureTestNow.Add(time.Hour); !billing.EligibleAt.Equal(want) {
		t.Fatalf("restored eligible at = %v, want %v", billing.EligibleAt, want)
	}

	if _, err := restored.ReleaseLegalHold("tenant-a", "billing"); err != nil {
		t.Fatalf("ReleaseLegalHold after restore failed: %v", err)
	}
	progress, err := restored.AdvanceErasure("tenant-a")
	if err != nil {
		t.Fatalf("AdvanceErasure after restore failed: %v", err)
	}
	if len(progress.Erased) != 1 || progress.Erased[0] != "billing" {
		t.Fatalf("erased after restore = %v, want [billing]", progress.Erased)
	}
	if progress.TenantState != impl.TenantStateClosed {
		t.Fatalf("tenant state after restore erase = %q, want closed", progress.TenantState)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	m := newClosureModule()
	addTenant(t, m, "tenant-a")
	addDomain(t, m, "tenant-a", impl.DomainSpec{Name: "content", Retention: time.Hour})

	if err := m.Restore([]byte(`{"tenants":[{"tenant_id":"tenant-a"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	record := tenantRecord(t, m, "tenant-a")
	if record.State != impl.TenantStateActive {
		t.Fatalf("tenant state after malformed restore = %q, want active", record.State)
	}
	if domain := domainRecord(t, m, "tenant-a", "content"); domain.State != impl.DomainStateRetained {
		t.Fatalf("domain state after malformed restore = %q, want retained", domain.State)
	}
}
