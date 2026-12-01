package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-05"
)

var rollbackBaseTime = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func newRollbackBook() *impl.TenantDomainRollback {
	return impl.NewTenantDomainRollback(impl.RollbackConfig{
		MaxDomains:          8,
		MaxPlanDomains:      8,
		MaxObjectsPerDomain: 100,
	})
}

func registerDomain(t *testing.T, s *impl.TenantDomainRollback, domainID string, retention time.Duration) impl.DataDomain {
	t.Helper()
	domain, err := s.RegisterDomain(impl.DomainSpec{DomainID: domainID, Retention: retention})
	if err != nil {
		t.Fatalf("RegisterDomain(%q) failed: %v", domainID, err)
	}
	return domain
}

func addDependency(t *testing.T, s *impl.TenantDomainRollback, domainID, dependsOn string) {
	t.Helper()
	if err := s.AddDependency(domainID, dependsOn); err != nil {
		t.Fatalf("AddDependency(%q,%q) failed: %v", domainID, dependsOn, err)
	}
}

func createPlan(t *testing.T, s *impl.TenantDomainRollback, planID, tenantID string) impl.RollbackPlan {
	t.Helper()
	plan, err := s.CreatePlan(planID, tenantID)
	if err != nil {
		t.Fatalf("CreatePlan(%q,%q) failed: %v", planID, tenantID, err)
	}
	return plan
}

func selectDomain(t *testing.T, s *impl.TenantDomainRollback, planID, domainID string, target time.Time) impl.PlanDomain {
	t.Helper()
	selected, err := s.SelectDomain(planID, domainID, target)
	if err != nil {
		t.Fatalf("SelectDomain(%q,%q) failed: %v", planID, domainID, err)
	}
	return selected
}

func putObject(t *testing.T, s *impl.TenantDomainRollback, tenantID, domainID, objectID string) impl.DomainObject {
	t.Helper()
	object, err := s.PutObject(tenantID, domainID, objectID)
	if err != nil {
		t.Fatalf("PutObject(%q,%q,%q) failed: %v", tenantID, domainID, objectID, err)
	}
	return object
}

func liveObjectIDs(objects []impl.DomainObject) map[string]bool {
	live := make(map[string]bool, len(objects))
	for _, object := range objects {
		if object.Live {
			live[object.ObjectID] = true
		}
	}
	return live
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestRegisterDomainValidation(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)

	domain, err := s.RegisterDomain(impl.DomainSpec{DomainID: "billing", Retention: 48 * time.Hour})
	if err != nil {
		t.Fatalf("RegisterDomain(billing) failed: %v", err)
	}
	if domain.State != impl.DomainStateCurrent || domain.Retention != 48*time.Hour || domain.ObjectCount != 0 {
		t.Fatalf("registered domain = %+v, want current with 48h retention", domain)
	}
	if _, err := s.RegisterDomain(impl.DomainSpec{DomainID: "  ", Retention: time.Hour}); !errors.Is(err, impl.ErrInvalidDomainID) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomainID", err)
	}
	if _, err := s.RegisterDomain(impl.DomainSpec{DomainID: "orders", Retention: 0}); !errors.Is(err, impl.ErrInvalidRetention) {
		t.Fatalf("zero retention error = %v, want ErrInvalidRetention", err)
	}
	if _, err := s.RegisterDomain(impl.DomainSpec{DomainID: "billing", Retention: time.Hour}); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate domain error = %v, want ErrDomainExists", err)
	}
}

func TestAddDependencyRules(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	registerDomain(t, s, "orders", 48*time.Hour)

	addDependency(t, s, "orders", "billing")
	domain, err := s.RegisterDomain(impl.DomainSpec{DomainID: "audit", Retention: time.Hour})
	if err != nil {
		t.Fatalf("RegisterDomain(audit) failed: %v", err)
	}
	if domain.DomainID != "audit" || len(domain.DependsOn) != 0 {
		t.Fatalf("unrelated domain = %+v, want no dependency", domain)
	}
	if err := s.AddDependency("orders", "billing"); !errors.Is(err, impl.ErrDependencyExists) {
		t.Fatalf("duplicate dependency error = %v, want ErrDependencyExists", err)
	}
	if err := s.AddDependency("billing", "billing"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("self dependency error = %v, want ErrDependencyCycle", err)
	}
	if err := s.AddDependency("billing", "orders"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("cyclic dependency error = %v, want ErrDependencyCycle", err)
	}
	if err := s.AddDependency("orders", "ghost"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown dependency error = %v, want ErrDomainNotFound", err)
	}
}

func TestCreatePlanStartsDraft(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)

	plan := createPlan(t, s, "plan-1", "tenant-1")
	if plan.State != impl.PlanStateDraft {
		t.Fatalf("new plan state = %q, want %q", plan.State, impl.PlanStateDraft)
	}
	if len(plan.Domains) != 0 {
		t.Fatalf("new plan domains = %v, want none", plan.Domains)
	}
	if _, err := s.CreatePlan("plan-1", "tenant-1"); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate plan error = %v, want ErrPlanExists", err)
	}
	if _, err := s.CreatePlan("   ", "tenant-1"); !errors.Is(err, impl.ErrInvalidPlanID) {
		t.Fatalf("blank plan id error = %v, want ErrInvalidPlanID", err)
	}
	if _, err := s.CreatePlan("plan-2", "   "); !errors.Is(err, impl.ErrInvalidTenantID) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenantID", err)
	}
}

func TestSelectDomainRecordsTarget(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "billing", 48*time.Hour)
	createPlan(t, s, "plan-1", "tenant-1")

	target := rollbackBaseTime.Add(-2 * time.Hour)
	selected := selectDomain(t, s, "plan-1", "billing", target)
	if selected.State != impl.DomainStateSelected || !selected.Target.Equal(target) {
		t.Fatalf("selected domain = %+v, want selected at %v", selected, target)
	}
	if _, err := s.SelectDomain("plan-1", "billing", target); !errors.Is(err, impl.ErrDuplicateSelection) {
		t.Fatalf("duplicate selection error = %v, want ErrDuplicateSelection", err)
	}
	if _, err := s.SelectDomain("plan-1", "ghost", target); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown domain selection error = %v, want ErrDomainNotFound", err)
	}
	if _, err := s.SelectDomain("plan-1", "billing", rollbackBaseTime.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidTargetTime) {
		t.Fatalf("future target error = %v, want ErrInvalidTargetTime", err)
	}
}

func TestPlanLocksAfterValidation(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	addDependency(t, s, "billing", "config")
	createPlan(t, s, "plan-1", "tenant-1")

	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "config", target)
	selectDomain(t, s, "plan-1", "billing", target)
	validation, err := s.ValidatePlan("plan-1")
	if err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}
	if !validation.Complete {
		t.Fatalf("validation = %+v, want complete", validation)
	}
	plan, ok := s.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStatePlanning {
		t.Fatalf("plan after validation = %+v, want planning", plan)
	}
	if _, err := s.SelectDomain("plan-1", "config", target); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("selection after validation error = %v, want ErrPlanState", err)
	}
	if _, err := s.ValidatePlan("plan-1"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("second validation error = %v, want ErrPlanState", err)
	}
}

func TestDependencyClosureIncludesUpstream(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	registerDomain(t, s, "orders", 48*time.Hour)
	registerDomain(t, s, "audit", 48*time.Hour)
	addDependency(t, s, "billing", "config")
	addDependency(t, s, "orders", "billing")
	createPlan(t, s, "plan-1", "tenant-1")

	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "billing", target)
	closure, err := s.DependencyClosure("plan-1")
	if err != nil {
		t.Fatalf("DependencyClosure failed: %v", err)
	}
	if !containsString(closure, "billing") || !containsString(closure, "config") {
		t.Fatalf("closure = %v, want billing and its upstream config", closure)
	}
	if containsString(closure, "audit") {
		t.Fatalf("closure = %v, must not contain the unrelated audit domain", closure)
	}
	seen := make(map[string]bool, len(closure))
	for _, domainID := range closure {
		if seen[domainID] {
			t.Fatalf("closure = %v, contains %q twice", closure, domainID)
		}
		seen[domainID] = true
	}
}

func TestValidateRejectsMissingDependency(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	addDependency(t, s, "billing", "config")
	createPlan(t, s, "plan-1", "tenant-1")

	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "billing", target)
	validation, err := s.ValidatePlan("plan-1")
	if !errors.Is(err, impl.ErrClosureIncomplete) {
		t.Fatalf("ValidatePlan error = %v, want ErrClosureIncomplete", err)
	}
	if validation.Complete {
		t.Fatalf("validation = %+v, want incomplete", validation)
	}
	if !containsString(validation.Missing, "config") {
		t.Fatalf("missing domains = %v, want config", validation.Missing)
	}
	plan, ok := s.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateDraft {
		t.Fatalf("plan after failed validation = %+v, want draft", plan)
	}
	if len(plan.Domains) != 1 || plan.Domains[0].State != impl.DomainStateSelected {
		t.Fatalf("plan domains after failed validation = %+v, want only the selected domain", plan.Domains)
	}
}

func TestValidateRejectsOutsideRetention(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	addDependency(t, s, "billing", "config")
	createPlan(t, s, "plan-1", "tenant-1")

	selectDomain(t, s, "plan-1", "config", rollbackBaseTime.Add(-time.Hour))
	selectDomain(t, s, "plan-1", "billing", rollbackBaseTime.Add(-49*time.Hour))
	validation, err := s.ValidatePlan("plan-1")
	if !errors.Is(err, impl.ErrOutsideRetention) {
		t.Fatalf("ValidatePlan error = %v, want ErrOutsideRetention", err)
	}
	if validation.Complete {
		t.Fatalf("validation = %+v, want rejected", validation)
	}
	if !containsString(validation.OutsideRetention, "billing") {
		t.Fatalf("outside retention = %v, want billing", validation.OutsideRetention)
	}
	if containsString(validation.OutsideRetention, "config") {
		t.Fatalf("outside retention = %v, must not contain config", validation.OutsideRetention)
	}
	plan, ok := s.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateDraft {
		t.Fatalf("plan after retention failure = %+v, want draft", plan)
	}
}

func TestExecuteRestoresSelectedDomainsOnly(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	registerDomain(t, s, "billing", 48*time.Hour)
	registerDomain(t, s, "audit", 48*time.Hour)

	s.SetNow(rollbackBaseTime.Add(-10 * time.Hour))
	putObject(t, s, "tenant-1", "config", "cfg-old")
	putObject(t, s, "tenant-1", "billing", "bill-old")
	putObject(t, s, "tenant-1", "audit", "audit-old")
	s.SetNow(rollbackBaseTime.Add(-time.Hour))
	putObject(t, s, "tenant-1", "billing", "bill-new")

	s.SetNow(rollbackBaseTime)
	createPlan(t, s, "plan-1", "tenant-1")
	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "config", target)
	selectDomain(t, s, "plan-1", "billing", target)
	if _, err := s.ValidatePlan("plan-1"); err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}

	plan, err := s.Execute("plan-1")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if plan.State != impl.PlanStateApplied {
		t.Fatalf("plan state after execute = %q, want %q", plan.State, impl.PlanStateApplied)
	}
	if !plan.AppliedAt.Equal(rollbackBaseTime) {
		t.Fatalf("plan applied at = %v, want %v", plan.AppliedAt, rollbackBaseTime)
	}

	billing := liveObjectIDs(s.Objects("tenant-1", "billing"))
	if !billing["bill-old"] || billing["bill-new"] {
		t.Fatalf("billing live objects = %v, want only bill-old", billing)
	}
	config := liveObjectIDs(s.Objects("tenant-1", "config"))
	if !config["cfg-old"] {
		t.Fatalf("config live objects = %v, want cfg-old kept", config)
	}
	audit := liveObjectIDs(s.Objects("tenant-1", "audit"))
	if !audit["audit-old"] {
		t.Fatalf("audit live objects = %v, want the unselected domain untouched", audit)
	}
	for _, domain := range plan.Domains {
		if domain.State != impl.DomainStateRestored {
			t.Fatalf("plan domain %q state = %q, want %q", domain.DomainID, domain.State, impl.DomainStateRestored)
		}
	}
}

func TestExecuteRequiresPlanningState(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	createPlan(t, s, "plan-1", "tenant-1")

	if _, err := s.Execute("plan-1"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("execute draft plan error = %v, want ErrPlanState", err)
	}
	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "config", target)
	if _, err := s.ValidatePlan("plan-1"); err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}
	if _, err := s.Execute("plan-1"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if _, err := s.Execute("plan-1"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("second execute error = %v, want ErrPlanState", err)
	}
	plan, ok := s.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateApplied {
		t.Fatalf("plan after second execute = %+v, want applied", plan)
	}
}

func TestExecuteAbortsOnBrokenReference(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "billing", 48*time.Hour)
	registerDomain(t, s, "orders", 48*time.Hour)
	addDependency(t, s, "orders", "billing")

	s.SetNow(rollbackBaseTime.Add(-10 * time.Hour))
	putObject(t, s, "tenant-1", "billing", "bill-old")
	putObject(t, s, "tenant-1", "orders", "order-old")
	s.SetNow(rollbackBaseTime.Add(-time.Hour))
	putObject(t, s, "tenant-1", "billing", "bill-new")
	if err := s.RecordReference("tenant-1", "orders", "order-old", "billing", "bill-new"); err != nil {
		t.Fatalf("RecordReference failed: %v", err)
	}

	s.SetNow(rollbackBaseTime)
	createPlan(t, s, "plan-1", "tenant-1")
	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "billing", target)
	selectDomain(t, s, "plan-1", "orders", target)
	if _, err := s.ValidatePlan("plan-1"); err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}

	plan, err := s.Execute("plan-1")
	if !errors.Is(err, impl.ErrReferenceBroken) {
		t.Fatalf("Execute error = %v, want ErrReferenceBroken", err)
	}
	if plan.State != impl.PlanStateAborted {
		t.Fatalf("plan state = %q, want %q", plan.State, impl.PlanStateAborted)
	}
	if plan.AbortReason == "" {
		t.Fatal("aborted plan must record a reason")
	}
	for _, domain := range plan.Domains {
		if domain.State != impl.DomainStateUndone {
			t.Fatalf("plan domain %q state = %q, want %q", domain.DomainID, domain.State, impl.DomainStateUndone)
		}
	}
	billing := liveObjectIDs(s.Objects("tenant-1", "billing"))
	if !billing["bill-old"] || !billing["bill-new"] {
		t.Fatalf("billing live objects after undo = %v, want both objects back", billing)
	}
}

func TestAbortPlanManual(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	createPlan(t, s, "plan-1", "tenant-1")
	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "config", target)
	if _, err := s.ValidatePlan("plan-1"); err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}

	plan, err := s.AbortPlan("plan-1", "operator-cancelled")
	if err != nil {
		t.Fatalf("AbortPlan failed: %v", err)
	}
	if plan.State != impl.PlanStateAborted || plan.AbortReason != "operator-cancelled" {
		t.Fatalf("aborted plan = %+v, want aborted with reason", plan)
	}
	if _, err := s.Execute("plan-1"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("execute aborted plan error = %v, want ErrPlanState", err)
	}
	if _, err := s.AbortPlan("plan-1", "again"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("second abort error = %v, want ErrPlanState", err)
	}
}

func TestRecordReferenceValidation(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "billing", 48*time.Hour)
	registerDomain(t, s, "orders", 48*time.Hour)
	putObject(t, s, "tenant-1", "billing", "bill-1")
	putObject(t, s, "tenant-1", "orders", "order-1")

	if err := s.RecordReference("tenant-1", "orders", "order-1", "billing", "bill-1"); err != nil {
		t.Fatalf("RecordReference failed: %v", err)
	}
	references := s.References("tenant-1")
	if len(references) != 1 {
		t.Fatalf("references = %v, want one entry", references)
	}
	if references[0].FromDomain != "orders" || references[0].ToObjectID != "bill-1" {
		t.Fatalf("reference = %+v, want orders to bill-1", references[0])
	}
	if err := s.RecordReference("tenant-1", "ghost", "order-1", "billing", "bill-1"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown source domain error = %v, want ErrDomainNotFound", err)
	}
	if err := s.RecordReference("tenant-1", "orders", "order-1", "billing", "bill-missing"); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("unknown target object error = %v, want ErrObjectNotFound", err)
	}
	if err := s.RecordReference("tenant-1", "orders", "   ", "billing", "bill-1"); !errors.Is(err, impl.ErrInvalidObjectID) {
		t.Fatalf("blank source object error = %v, want ErrInvalidObjectID", err)
	}
}

func TestPutObjectValidation(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)

	object := putObject(t, s, "tenant-1", "config", "cfg-1")
	if !object.Live || object.DomainID != "config" {
		t.Fatalf("stored object = %+v, want a live object in config", object)
	}
	if !object.CreatedAt.Equal(rollbackBaseTime) {
		t.Fatalf("object created at = %v, want %v", object.CreatedAt, rollbackBaseTime)
	}
	if got := len(s.Objects("tenant-1", "config")); got != 1 {
		t.Fatalf("object count = %d, want 1", got)
	}
	if _, err := s.PutObject("tenant-1", "ghost", "obj-1"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown domain error = %v, want ErrDomainNotFound", err)
	}
	if _, err := s.PutObject("tenant-1", "config", "   "); !errors.Is(err, impl.ErrInvalidObjectID) {
		t.Fatalf("blank object error = %v, want ErrInvalidObjectID", err)
	}
	if _, err := s.PutObject("tenant-1", "config", "cfg-1"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object error = %v, want ErrObjectExists", err)
	}
}

func TestSnapshotRestoreKeepsPlans(t *testing.T) {
	s := newRollbackBook()
	s.SetNow(rollbackBaseTime)
	registerDomain(t, s, "config", 48*time.Hour)
	s.SetNow(rollbackBaseTime.Add(-10 * time.Hour))
	putObject(t, s, "tenant-1", "config", "cfg-old")
	s.SetNow(rollbackBaseTime)
	createPlan(t, s, "plan-1", "tenant-1")
	target := rollbackBaseTime.Add(-2 * time.Hour)
	selectDomain(t, s, "plan-1", "config", target)
	if _, err := s.ValidatePlan("plan-1"); err != nil {
		t.Fatalf("ValidatePlan failed: %v", err)
	}
	if _, err := s.Execute("plan-1"); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRollbackBook()
	restored.SetNow(rollbackBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateApplied {
		t.Fatalf("restored plan = %+v, want applied", plan)
	}
	config := liveObjectIDs(restored.Objects("tenant-1", "config"))
	if !config["cfg-old"] {
		t.Fatalf("restored objects = %v, want cfg-old live", config)
	}
	if err := restored.Restore([]byte(`{"plans":[{"plan_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	plan, ok = restored.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateApplied {
		t.Fatalf("plan after malformed restore = %+v, want applied", plan)
	}
}
