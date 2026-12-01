package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-tenant-08"
)

func newResizer(t *testing.T) *impl.TenantPlanResize {
	t.Helper()
	r := impl.NewTenantPlanResize(impl.ResizeConfig{MaxPlans: 4})
	plans := []impl.Plan{
		{Code: "A", IncludedUnits: 100, PriceCents: 3000, OverageCents: 10},
		{Code: "B", IncludedUnits: 50, PriceCents: 1000, OverageCents: 10},
		{Code: "C", IncludedUnits: 200, PriceCents: 5000, OverageCents: 10},
	}
	for _, plan := range plans {
		if err := r.RegisterPlan(plan); err != nil {
			t.Fatalf("RegisterPlan(%s) failed: %v", plan.Code, err)
		}
	}
	return r
}

func openAccount(t *testing.T, r *impl.TenantPlanResize, tenantID, planCode string, start, end int64) impl.Account {
	t.Helper()
	account, err := r.OpenAccount(tenantID, planCode, start, end)
	if err != nil {
		t.Fatalf("OpenAccount(%s) failed: %v", tenantID, err)
	}
	return account
}

func mustRecordUsage(t *testing.T, r *impl.TenantPlanResize, tenantID string, units int) impl.UsageSnapshot {
	t.Helper()
	snapshot, err := r.RecordUsage(tenantID, units)
	if err != nil {
		t.Fatalf("RecordUsage(%d) failed: %v", units, err)
	}
	return snapshot
}

func mustSelectPolicy(t *testing.T, r *impl.TenantPlanResize, tenantID string, policy impl.OveragePolicy) {
	t.Helper()
	if err := r.SelectOveragePolicy(tenantID, policy); err != nil {
		t.Fatalf("SelectOveragePolicy(%s) failed: %v", policy, err)
	}
}

func TestRegisterPlanValidation(t *testing.T) {
	r := impl.NewTenantPlanResize(impl.ResizeConfig{MaxPlans: 2})

	if err := r.RegisterPlan(impl.Plan{Code: "  ", IncludedUnits: 10, PriceCents: 100}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("RegisterPlan(blank code) error = %v, want ErrInvalidPlan", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "A", IncludedUnits: 0, PriceCents: 100}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("RegisterPlan(zero limit) error = %v, want ErrInvalidPlan", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "A", IncludedUnits: 10, PriceCents: -1}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("RegisterPlan(negative price) error = %v, want ErrInvalidPlan", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "A", IncludedUnits: 100, PriceCents: 3000}); err != nil {
		t.Fatalf("RegisterPlan(A) failed: %v", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "A", IncludedUnits: 100, PriceCents: 3000}); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("RegisterPlan(duplicate) error = %v, want ErrPlanExists", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "B", IncludedUnits: 50, PriceCents: 1000}); err != nil {
		t.Fatalf("RegisterPlan(B) failed: %v", err)
	}
	if err := r.RegisterPlan(impl.Plan{Code: "C", IncludedUnits: 200, PriceCents: 5000}); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("RegisterPlan(C) error = %v, want ErrPlanLimit", err)
	}
}

func TestOpenAccountValidation(t *testing.T) {
	r := newResizer(t)

	if _, err := r.OpenAccount("  ", "A", 0, 100); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("OpenAccount(blank tenant) error = %v, want ErrInvalidTenant", err)
	}
	if _, err := r.OpenAccount("tenant-1", "Z", 0, 100); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("OpenAccount(unknown plan) error = %v, want ErrPlanNotFound", err)
	}
	if _, err := r.OpenAccount("tenant-1", "A", 100, 100); !errors.Is(err, impl.ErrInvalidCycle) {
		t.Fatalf("OpenAccount(empty cycle) error = %v, want ErrInvalidCycle", err)
	}
	if _, err := r.OpenAccount("tenant-1", "A", 100, 0); !errors.Is(err, impl.ErrInvalidCycle) {
		t.Fatalf("OpenAccount(backwards cycle) error = %v, want ErrInvalidCycle", err)
	}
	account := openAccount(t, r, "tenant-1", "A", 0, 100)
	if account.PlanCode != "A" || account.UsageUnits != 0 {
		t.Fatalf("new account = %+v, want plan A usage 0", account)
	}
	if _, err := r.OpenAccount("tenant-1", "A", 0, 100); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate OpenAccount error = %v, want ErrAccountExists", err)
	}
	plan, ok := r.CurrentPlan("tenant-1")
	if !ok || plan.Code != "A" || plan.IncludedUnits != 100 {
		t.Fatalf("current plan = %+v/%v, want A/100", plan, ok)
	}
	usage, ok := r.Usage("tenant-1")
	if !ok || usage.Units != 0 || usage.Limit != 100 {
		t.Fatalf("usage = %+v/%v, want units 0 limit 100", usage, ok)
	}
}

func TestRecordUsageValidation(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)

	if _, err := r.RecordUsage("tenant-1", -1); !errors.Is(err, impl.ErrInvalidUnits) {
		t.Fatalf("RecordUsage(-1) error = %v, want ErrInvalidUnits", err)
	}
	if _, err := r.RecordUsage("tenant-1", 0); !errors.Is(err, impl.ErrInvalidUnits) {
		t.Fatalf("RecordUsage(0) error = %v, want ErrInvalidUnits", err)
	}
	snapshot := mustRecordUsage(t, r, "tenant-1", 10)
	if snapshot.Units != 10 || snapshot.Limit != 100 || snapshot.Blocked {
		t.Fatalf("usage snapshot = %+v, want units 10 limit 100 unblocked", snapshot)
	}
}

func TestPreviewDeltaDoesNotMutate(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)

	preview, err := r.PreviewDelta("tenant-1", "B", 60)
	if err != nil {
		t.Fatalf("PreviewDelta failed: %v", err)
	}
	if preview.FromPlan != "A" || preview.ToPlan != "B" {
		t.Fatalf("preview plans = %s->%s, want A->B", preview.FromPlan, preview.ToPlan)
	}
	if preview.DeltaCents != -800 {
		t.Fatalf("preview delta = %d, want -800", preview.DeltaCents)
	}
	if preview.OverageUnits != 30 {
		t.Fatalf("preview overage units = %d, want 30", preview.OverageUnits)
	}
	plan, _ := r.CurrentPlan("tenant-1")
	if plan.Code != "A" {
		t.Fatalf("plan after preview = %s, want A", plan.Code)
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 0 {
		t.Fatalf("overage records after preview = %d, want 0", len(records))
	}
	if _, err := r.PreviewDelta("tenant-1", "Z", 60); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("PreviewDelta(unknown plan) error = %v, want ErrPlanNotFound", err)
	}
}

func TestDowngradeAppliesQuotaImmediately(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)

	receipt, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60})
	if err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	if receipt.State != impl.ChangeApplied {
		t.Fatalf("change state = %q, want %q", receipt.State, impl.ChangeApplied)
	}
	if receipt.FromPlan != "A" || receipt.ToPlan != "B" {
		t.Fatalf("change plans = %s->%s, want A->B", receipt.FromPlan, receipt.ToPlan)
	}
	if receipt.DeltaCents != -800 {
		t.Fatalf("downgrade delta = %d, want -800 (credit)", receipt.DeltaCents)
	}
	if receipt.OverageUnits != 30 || receipt.OverageStatus != impl.OverageStatusBilled {
		t.Fatalf("receipt overage = %d/%q, want 30/%q", receipt.OverageUnits, receipt.OverageStatus, impl.OverageStatusBilled)
	}
	plan, ok := r.CurrentPlan("tenant-1")
	if !ok || plan.Code != "B" || plan.IncludedUnits != 50 {
		t.Fatalf("current plan after downgrade = %+v/%v, want B/50", plan, ok)
	}
	usage, ok := r.Usage("tenant-1")
	if !ok || usage.Units != 80 || usage.Limit != 50 || usage.PlanCode != "B" {
		t.Fatalf("usage after downgrade = %+v/%v, want units 80 limit 50 plan B", usage, ok)
	}
	records := r.OverageRecords("tenant-1")
	if len(records) != 1 {
		t.Fatalf("overage records = %d, want 1", len(records))
	}
	if records[0].Units != 30 || records[0].AmountCents != 300 || records[0].Status != impl.OverageStatusBilled {
		t.Fatalf("overage record = %+v, want units 30 amount 300 billed", records[0])
	}
}

func TestDowngradeKeepsUsageAndBlocksNew(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBlock)

	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}); err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	if _, err := r.RecordUsage("tenant-1", 1); !errors.Is(err, impl.ErrUsageBlocked) {
		t.Fatalf("RecordUsage(blocked) error = %v, want ErrUsageBlocked", err)
	}
	usage, _ := r.Usage("tenant-1")
	if usage.Units != 80 {
		t.Fatalf("usage after blocked write = %d, want 80 (existing data kept)", usage.Units)
	}
	if !usage.Blocked {
		t.Fatal("usage blocked flag = false, want true")
	}
	records := r.OverageRecords("tenant-1")
	if len(records) != 1 || records[0].Status != impl.OverageStatusBlocked || records[0].AmountCents != 0 {
		t.Fatalf("blocked overage record = %+v, want one blocked record without charge", records)
	}
}

func TestDowngradeRequiresPolicyChoice(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)

	if err := r.SelectOveragePolicy("tenant-1", impl.OveragePolicy("later")); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("SelectOveragePolicy(later) error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}); !errors.Is(err, impl.ErrPolicyRequired) {
		t.Fatalf("SubmitChange(no policy) error = %v, want ErrPolicyRequired", err)
	}
	plan, _ := r.CurrentPlan("tenant-1")
	if plan.Code != "A" {
		t.Fatalf("plan after refused change = %s, want A", plan.Code)
	}
	usage, _ := r.Usage("tenant-1")
	if usage.Units != 80 {
		t.Fatalf("usage after refused change = %d, want 80", usage.Units)
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 0 {
		t.Fatalf("overage records after refused change = %d, want 0", len(records))
	}
}

func TestUpgradeChargesPositiveDelta(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "B", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 40)

	receipt, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "A", At: 60})
	if err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	if receipt.FromPlan != "B" || receipt.ToPlan != "A" {
		t.Fatalf("change plans = %s->%s, want B->A", receipt.FromPlan, receipt.ToPlan)
	}
	if receipt.DeltaCents != 800 {
		t.Fatalf("upgrade delta = %d, want 800 (charge)", receipt.DeltaCents)
	}
	if receipt.OverageUnits != 0 {
		t.Fatalf("upgrade overage units = %d, want 0", receipt.OverageUnits)
	}
	plan, _ := r.CurrentPlan("tenant-1")
	if plan.Code != "A" {
		t.Fatalf("current plan after upgrade = %s, want A", plan.Code)
	}
	usage, _ := r.Usage("tenant-1")
	if usage.Units != 40 || usage.Limit != 100 {
		t.Fatalf("usage after upgrade = %+v, want units 40 limit 100", usage)
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 0 {
		t.Fatalf("overage records after upgrade = %d, want 0", len(records))
	}
}

func TestProrationRoundsDownWithFixedOwner(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 3)
	mustRecordUsage(t, r, "tenant-1", 10)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)

	receipt, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 2})
	if err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	if receipt.DeltaCents != -666 {
		t.Fatalf("prorated delta = %d, want -666 (remainder stays with provider)", receipt.DeltaCents)
	}
	plan, _ := r.CurrentPlan("tenant-1")
	if plan.Code != "B" {
		t.Fatalf("current plan = %s, want B", plan.Code)
	}
}

func TestSubmitChangeIsIdempotent(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)

	request := impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}
	first, err := r.SubmitChange(request)
	if err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	second, err := r.SubmitChange(request)
	if err != nil {
		t.Fatalf("repeated SubmitChange failed: %v", err)
	}
	if second.DeltaCents != first.DeltaCents || second.ToPlan != first.ToPlan || second.OverageUnits != first.OverageUnits {
		t.Fatalf("repeated receipt = %+v, want %+v", second, first)
	}
	confirmed, err := r.ConfirmChange("chg-1")
	if err != nil {
		t.Fatalf("ConfirmChange failed: %v", err)
	}
	if confirmed.DeltaCents != first.DeltaCents {
		t.Fatalf("confirmed delta = %d, want %d", confirmed.DeltaCents, first.DeltaCents)
	}
	usage, _ := r.Usage("tenant-1")
	if usage.Units != 80 || usage.Limit != 50 {
		t.Fatalf("usage after repeated submits = %+v, want units 80 limit 50", usage)
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 1 {
		t.Fatalf("overage records after repeated submits = %d, want 1", len(records))
	}
}

func TestSubmitChangeConflictRejected(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)
	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}); err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}

	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "C", At: 70}); !errors.Is(err, impl.ErrChangeConflict) {
		t.Fatalf("conflicting SubmitChange error = %v, want ErrChangeConflict", err)
	}
	plan, _ := r.CurrentPlan("tenant-1")
	if plan.Code != "B" {
		t.Fatalf("plan after conflict = %s, want B", plan.Code)
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 1 {
		t.Fatalf("overage records after conflict = %d, want 1", len(records))
	}
	if _, err := r.ConfirmChange("chg-missing"); !errors.Is(err, impl.ErrChangeNotFound) {
		t.Fatalf("ConfirmChange(unknown) error = %v, want ErrChangeNotFound", err)
	}
	if _, ok := r.ChangeState("chg-missing"); ok {
		t.Fatal("ChangeState(unknown) found an entry, want false")
	}
}

func TestConcurrentDuplicateSubmitBillsOnce(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)

	request := impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}
	const workers = 8
	receipts := make([]impl.ChangeReceipt, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			receipts[index], errs[index] = r.SubmitChange(request)
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d SubmitChange failed: %v", i, errs[i])
		}
		if receipts[i].DeltaCents != -800 {
			t.Fatalf("worker %d delta = %d, want -800", i, receipts[i].DeltaCents)
		}
	}
	if records := r.OverageRecords("tenant-1"); len(records) != 1 {
		t.Fatalf("overage records after concurrent submits = %d, want 1", len(records))
	}
	usage, _ := r.Usage("tenant-1")
	if usage.Units != 80 || usage.Limit != 50 {
		t.Fatalf("usage after concurrent submits = %+v, want units 80 limit 50", usage)
	}
}

func TestSettlementBillsOverageOnce(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)
	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}); err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}

	settlement, err := r.SettleCycle("tenant-1", 100)
	if err != nil {
		t.Fatalf("SettleCycle failed: %v", err)
	}
	if settlement.DeltaCents != -800 {
		t.Fatalf("settled delta = %d, want -800", settlement.DeltaCents)
	}
	if settlement.OverageCents != 300 {
		t.Fatalf("settled overage = %d, want 300", settlement.OverageCents)
	}
	if _, err := r.SettleCycle("tenant-1", 100); !errors.Is(err, impl.ErrCycleSettled) {
		t.Fatalf("second SettleCycle error = %v, want ErrCycleSettled", err)
	}
	records := r.OverageRecords("tenant-1")
	if len(records) != 1 || !records[0].Settled {
		t.Fatalf("overage records after settlement = %+v, want one settled record", records)
	}
}

func TestSnapshotRestoreTenantState(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)
	mustRecordUsage(t, r, "tenant-1", 80)
	mustSelectPolicy(t, r, "tenant-1", impl.OverageBill)
	if _, err := r.SubmitChange(impl.ChangeRequest{ChangeID: "chg-1", TenantID: "tenant-1", TargetPlan: "B", At: 60}); err != nil {
		t.Fatalf("SubmitChange failed: %v", err)
	}
	if _, err := r.SettleCycle("tenant-1", 100); err != nil {
		t.Fatalf("SettleCycle failed: %v", err)
	}

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTenantPlanResize(impl.ResizeConfig{MaxPlans: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.CurrentPlan("tenant-1")
	if !ok || plan.Code != "B" || plan.IncludedUnits != 50 {
		t.Fatalf("restored plan = %+v/%v, want B/50", plan, ok)
	}
	usage, ok := restored.Usage("tenant-1")
	if !ok || usage.Units != 80 || usage.Limit != 50 {
		t.Fatalf("restored usage = %+v/%v, want units 80 limit 50", usage, ok)
	}
	policy, ok := restored.Policy("tenant-1")
	if !ok || policy != impl.OverageBill {
		t.Fatalf("restored policy = %q/%v, want bill", policy, ok)
	}
	receipt, ok := restored.ChangeState("chg-1")
	if !ok || receipt.DeltaCents != -800 {
		t.Fatalf("restored receipt = %+v/%v, want delta -800", receipt, ok)
	}
	if _, err := restored.SettleCycle("tenant-1", 100); !errors.Is(err, impl.ErrCycleSettled) {
		t.Fatalf("restored SettleCycle error = %v, want ErrCycleSettled", err)
	}
}

func TestRestoreMalformedSnapshot(t *testing.T) {
	r := newResizer(t)
	openAccount(t, r, "tenant-1", "A", 0, 100)

	if err := r.Restore([]byte(`{"plans":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	plan, ok := r.CurrentPlan("tenant-1")
	if !ok || plan.Code != "A" {
		t.Fatalf("plan after malformed restore = %+v/%v, want A", plan, ok)
	}
	usage, ok := r.Usage("tenant-1")
	if !ok || usage.Units != 0 {
		t.Fatalf("usage after malformed restore = %+v/%v, want units 0", usage, ok)
	}
}
