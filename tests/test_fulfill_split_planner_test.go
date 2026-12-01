package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-01"
)

var fulfillBase = time.Date(2026, 5, 6, 8, 0, 0, 0, time.UTC)

func newPlanner(t *testing.T, capacities map[string]int) *impl.FulfillSplitPlanner {
	t.Helper()
	return impl.NewFulfillSplitPlanner(impl.FulfillConfig{
		MaxUnitsPerPlan:        32,
		WarehouseDailyCapacity: capacities,
	})
}

func newSmallPlanner(t *testing.T, capacities map[string]int, maxUnits int) *impl.FulfillSplitPlanner {
	t.Helper()
	return impl.NewFulfillSplitPlanner(impl.FulfillConfig{
		MaxUnitsPerPlan:        maxUnits,
		WarehouseDailyCapacity: capacities,
	})
}

func mustCreatePlan(t *testing.T, p *impl.FulfillSplitPlanner, orderID string) impl.SplitPlan {
	t.Helper()
	p.SetNow(fulfillBase)
	plan, err := p.CreatePlan(orderID)
	if err != nil {
		t.Fatalf("CreatePlan(%q) error: %v", orderID, err)
	}
	return plan
}

func mustAddUnit(t *testing.T, p *impl.FulfillSplitPlanner, orderID, sku, warehouse string) impl.FulfillUnit {
	t.Helper()
	unit, err := p.AddUnit(orderID, sku, 1, warehouse)
	if err != nil {
		t.Fatalf("AddUnit(%q, %q) error: %v", orderID, sku, err)
	}
	return unit
}

func mustFreeze(t *testing.T, p *impl.FulfillSplitPlanner, orderID string) impl.SplitPlan {
	t.Helper()
	plan, err := p.Freeze(orderID)
	if err != nil {
		t.Fatalf("Freeze(%q) error: %v", orderID, err)
	}
	return plan
}

func TestCreatePlanStartsDraft(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	plan := mustCreatePlan(t, p, "order-1")
	if plan.State != impl.PlanStateDraft {
		t.Fatalf("new plan state = %q, want %q", plan.State, impl.PlanStateDraft)
	}
	if plan.Generation != 1 || plan.ParentUnits != 0 {
		t.Fatalf("new plan generation=%d parentUnits=%d, want 1/0", plan.Generation, plan.ParentUnits)
	}
	if _, err := p.CreatePlan("order-1"); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate plan error = %v, want %v", err, impl.ErrPlanExists)
	}
}

func TestAddUnitAssignsSequence(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	first := mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	second := mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("unit sequences = %d and %d, want 1 and 2", first.Seq, second.Seq)
	}
	if first.State != impl.UnitStateAllocated || first.Generation != 1 {
		t.Fatalf("first unit = %+v, want allocated in generation 1", first)
	}
	plan, ok := p.PlanState("order-1")
	if !ok || plan.ParentUnits != 2 {
		t.Fatalf("plan after units = %+v ok=%v, want parent units 2", plan, ok)
	}
	if units := p.Units("order-1"); len(units) != 2 {
		t.Fatalf("unit count = %d, want 2", len(units))
	}
}

func TestFreezeLocksDraft(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	plan := mustFreeze(t, p, "order-1")
	if plan.State != impl.PlanStateFrozen {
		t.Fatalf("frozen plan state = %q, want %q", plan.State, impl.PlanStateFrozen)
	}
	if _, err := p.AddUnit("order-1", "sku-2", 1, "wh-a"); !errors.Is(err, impl.ErrPlanFrozen) {
		t.Fatalf("add after freeze error = %v, want %v", err, impl.ErrPlanFrozen)
	}
}

func TestWarehouseCapacityQueuesUnit(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 2})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	third := mustAddUnit(t, p, "order-1", "sku-3", "wh-a")
	if third.State != impl.UnitStateWaiting {
		t.Fatalf("third unit state = %q, want %q", third.State, impl.UnitStateWaiting)
	}
	if third.Warehouse != "wh-a" {
		t.Fatalf("waiting unit warehouse = %q, want wh-a (no switching)", third.Warehouse)
	}
	waiting := p.WaitingUnits("order-1")
	if len(waiting) != 1 || waiting[0].Seq != 3 {
		t.Fatalf("waiting units = %+v, want seq 3 only", waiting)
	}
}

func TestUnitLimitEnforced(t *testing.T) {
	p := newSmallPlanner(t, map[string]int{"wh-a": 10}, 3)
	mustCreatePlan(t, p, "order-1")
	for i := 1; i <= 3; i++ {
		mustAddUnit(t, p, "order-1", "sku", "wh-a")
	}
	if _, err := p.AddUnit("order-1", "sku-over", 1, "wh-a"); !errors.Is(err, impl.ErrUnitLimit) {
		t.Fatalf("unit over limit error = %v, want %v", err, impl.ErrUnitLimit)
	}
}

func TestOldGenerationReceiptRejected(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	plan, err := p.Rebuild("order-1")
	if err != nil {
		t.Fatalf("Rebuild error: %v", err)
	}
	if plan.Generation != 2 {
		t.Fatalf("generation after rebuild = %d, want 2", plan.Generation)
	}
	if _, err := p.ApplyReceipt("order-1", 1, 2, impl.Receipt{Kind: impl.ReceiptKindConfirm}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation receipt error = %v, want %v", err, impl.ErrStaleGeneration)
	}
	old := p.UnitsByGeneration("order-1", 1)
	if len(old) != 2 || old[1].State != impl.UnitStateAllocated {
		t.Fatalf("old generation units = %+v, want second unit unchanged allocated", old)
	}
}

func TestRebuildInheritsConfirmedReadonly(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-3", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	plan, err := p.Rebuild("order-1")
	if err != nil {
		t.Fatalf("Rebuild error: %v", err)
	}
	if plan.Generation != 2 {
		t.Fatalf("generation = %d, want 2", plan.Generation)
	}
	units := p.Units("order-1")
	if len(units) != 3 {
		t.Fatalf("child generation unit count = %d, want 3", len(units))
	}
	if units[0].Seq != 1 || units[0].State != impl.UnitStateConfirmed || !units[0].ReadOnly {
		t.Fatalf("inherited unit = %+v, want seq 1 confirmed readonly", units[0])
	}
	if units[1].ReadOnly || units[1].State != impl.UnitStateAllocated {
		t.Fatalf("unconfirmed unit = %+v, want allocated and writable", units[1])
	}
	if units[2].ReadOnly || units[2].State != impl.UnitStateAllocated {
		t.Fatalf("unconfirmed unit = %+v, want allocated and writable", units[2])
	}
}

func TestReconcileKeepsUnitCountConserved(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-3", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	if _, err := p.Rebuild("order-1"); err != nil {
		t.Fatalf("Rebuild error: %v", err)
	}
	report, err := p.Reconcile("order-1")
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if report.ParentUnits != 3 || report.EffectiveTotal != 3 || report.Aborted != 0 {
		t.Fatalf("reconcile counts = parent %d effective %d aborted %d, want 3/3/0", report.ParentUnits, report.EffectiveTotal, report.Aborted)
	}
	if !report.Balanced {
		t.Fatalf("reconcile report not balanced: %+v", report)
	}
	if len(report.Generations) != 2 {
		t.Fatalf("generation count = %d, want 2", len(report.Generations))
	}
	if report.Generations[1].Generation != 2 || report.Generations[1].Effective != 3 {
		t.Fatalf("child generation count = %+v, want generation 2 effective 3", report.Generations[1])
	}
}

func TestCancelPlanStopsUnconfirmedUnits(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustFreeze(t, p, "order-1")
	plan, err := p.CancelPlan("order-1", "customer-canceled")
	if err != nil {
		t.Fatalf("CancelPlan error: %v", err)
	}
	if plan.State != impl.PlanStateAborted {
		t.Fatalf("plan state after cancel = %q, want %q", plan.State, impl.PlanStateAborted)
	}
	units := p.Units("order-1")
	if len(units) != 2 {
		t.Fatalf("unit count = %d, want 2", len(units))
	}
	for _, unit := range units {
		if unit.State != impl.UnitStateCanceled {
			t.Fatalf("unit %d state = %q, want %q", unit.Seq, unit.State, impl.UnitStateCanceled)
		}
	}
}

func TestLateReceiptAfterCancelGoesPending(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm, Carrier: "c1", TrackingNo: "t1"}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	if _, err := p.CancelPlan("order-1", "customer-canceled"); err != nil {
		t.Fatalf("CancelPlan error: %v", err)
	}
	result, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindDispatch, Carrier: "c1", TrackingNo: "t2"})
	if err != nil {
		t.Fatalf("late receipt error: %v", err)
	}
	if result.Applied {
		t.Fatalf("late receipt was applied: %+v", result)
	}
	if result.Unit.State != impl.UnitStateCancelPending {
		t.Fatalf("late receipt unit state = %q, want %q", result.Unit.State, impl.UnitStateCancelPending)
	}
	if result.Reason == "" {
		t.Fatalf("late receipt has no reason")
	}
}

func TestCancelUnitChecksConfirmation(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	if _, err := p.CancelUnit("order-1", 1, "late-cancel"); !errors.Is(err, impl.ErrUnitConfirmed) {
		t.Fatalf("cancel confirmed unit error = %v, want %v", err, impl.ErrUnitConfirmed)
	}
	canceled, err := p.CancelUnit("order-1", 2, "customer-canceled")
	if err != nil {
		t.Fatalf("cancel allocated unit error: %v", err)
	}
	if canceled.State != impl.UnitStateCanceled {
		t.Fatalf("cancelled unit state = %q, want %q", canceled.State, impl.UnitStateCanceled)
	}
}

func TestConfirmReceiptAdvancesPlan(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustFreeze(t, p, "order-1")
	result, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm, Carrier: "carrier-a", TrackingNo: "track-1"})
	if err != nil {
		t.Fatalf("ApplyReceipt error: %v", err)
	}
	if !result.Applied {
		t.Fatalf("confirm receipt not applied: %+v", result)
	}
	if result.Unit.State != impl.UnitStateConfirmed || result.Unit.Carrier != "carrier-a" || result.Unit.TrackingNo != "track-1" {
		t.Fatalf("confirmed unit = %+v, want confirmed with carrier and tracking", result.Unit)
	}
	plan, ok := p.PlanState("order-1")
	if !ok || plan.State != impl.PlanStateExecuting {
		t.Fatalf("plan after first receipt = %+v ok=%v, want executing", plan, ok)
	}
}

func TestConcurrentRebuildDerivesOneChild(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-3", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}

	const workers = 2
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Rebuild("order-1"); err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if failures != 0 {
		t.Fatalf("concurrent rebuild failures = %d, want 0", failures)
	}
	plan, ok := p.PlanState("order-1")
	if !ok || plan.Generation != 2 {
		t.Fatalf("plan after concurrent rebuild = %+v ok=%v, want generation 2", plan, ok)
	}
	if units := p.UnitsByGeneration("order-1", 2); len(units) != 3 {
		t.Fatalf("child generation unit count = %d, want 3", len(units))
	}
	if units := p.UnitsByGeneration("order-1", 3); len(units) != 0 {
		t.Fatalf("unexpected third generation with %d units", len(units))
	}
}

func TestSnapshotRestoreKeepsGenerations(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	mustAddUnit(t, p, "order-1", "sku-1", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-2", "wh-a")
	mustAddUnit(t, p, "order-1", "sku-3", "wh-a")
	mustFreeze(t, p, "order-1")
	if _, err := p.ApplyReceipt("order-1", 1, 1, impl.Receipt{Kind: impl.ReceiptKindConfirm}); err != nil {
		t.Fatalf("confirm receipt error: %v", err)
	}
	if _, err := p.Rebuild("order-1"); err != nil {
		t.Fatalf("Rebuild error: %v", err)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	restored := newPlanner(t, map[string]int{"wh-a": 10})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	plan, ok := restored.PlanState("order-1")
	if !ok || plan.Generation != 2 {
		t.Fatalf("restored plan = %+v ok=%v, want generation 2", plan, ok)
	}
	units := restored.Units("order-1")
	if len(units) != 3 {
		t.Fatalf("restored child unit count = %d, want 3", len(units))
	}
	if units[0].State != impl.UnitStateConfirmed || !units[0].ReadOnly {
		t.Fatalf("restored inherited unit = %+v, want confirmed readonly", units[0])
	}
	report, err := restored.Reconcile("order-1")
	if err != nil {
		t.Fatalf("restored Reconcile error: %v", err)
	}
	if !report.Balanced || report.EffectiveTotal != 3 {
		t.Fatalf("restored reconcile = %+v, want balanced with 3 effective units", report)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	p := newPlanner(t, map[string]int{"wh-a": 10})
	mustCreatePlan(t, p, "order-1")
	if _, err := p.Snapshot(); err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	if err := p.Restore([]byte("not-a-planner-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore corrupt error = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if _, ok := p.PlanState("order-1"); !ok {
		t.Fatalf("plan disappeared after rejected restore")
	}
}
