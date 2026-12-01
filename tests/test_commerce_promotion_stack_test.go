package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-04"
)

var promoBaseTime = time.Date(2026, 6, 18, 14, 0, 0, 0, time.UTC)

func newStack(layers int) *impl.CommercePromotionStack {
	s := impl.NewCommercePromotionStack(impl.PromotionConfig{MaxStackLayers: layers})
	s.SetNow(promoBaseTime)
	return s
}

func registerCampaign(t *testing.T, s *impl.CommercePromotionStack, spec impl.CampaignSpec) {
	t.Helper()
	if err := s.RegisterCampaign(spec); err != nil {
		t.Fatalf("RegisterCampaign(%q) failed: %v", spec.ID, err)
	}
}

func orderOf(orderID string, lines ...impl.OrderLine) impl.Order {
	return impl.Order{OrderID: orderID, Lines: lines}
}

func line(lineID string, amount int) impl.OrderLine {
	return impl.OrderLine{LineID: lineID, AmountCents: amount}
}

func allocationByLine(allocations []impl.LineAllocation) map[string]int {
	out := make(map[string]int, len(allocations))
	for _, item := range allocations {
		out[item.LineID] = item.DiscountCents
	}
	return out
}

func allocationSum(allocations []impl.LineAllocation) int {
	total := 0
	for _, item := range allocations {
		total += item.DiscountCents
	}
	return total
}

func TestRegisterCampaignValidatesSpec(t *testing.T) {
	s := newStack(2)

	if err := s.RegisterCampaign(impl.CampaignSpec{ID: "  ", Group: "g1", DiscountCents: 100, Quota: 1}); !errors.Is(err, impl.ErrInvalidCampaign) {
		t.Fatalf("blank id error = %v, want ErrInvalidCampaign", err)
	}
	if err := s.RegisterCampaign(impl.CampaignSpec{ID: "c1", Group: "", DiscountCents: 100, Quota: 1}); !errors.Is(err, impl.ErrInvalidGroup) {
		t.Fatalf("blank group error = %v, want ErrInvalidGroup", err)
	}
	if err := s.RegisterCampaign(impl.CampaignSpec{ID: "c1", Group: "g1", DiscountCents: 0, Quota: 1}); !errors.Is(err, impl.ErrInvalidDiscount) {
		t.Fatalf("zero discount error = %v, want ErrInvalidDiscount", err)
	}
	if err := s.RegisterCampaign(impl.CampaignSpec{ID: "c1", Group: "g1", DiscountCents: 100, Quota: 0}); !errors.Is(err, impl.ErrInvalidQuota) {
		t.Fatalf("zero quota error = %v, want ErrInvalidQuota", err)
	}

	registerCampaign(t, s, impl.CampaignSpec{ID: "c1", Group: "g1", DiscountCents: 100, Quota: 3})
	balance, err := s.CampaignBalance("c1")
	if err != nil {
		t.Fatalf("CampaignBalance(c1) failed: %v", err)
	}
	if balance.Used != 0 || balance.Quota != 3 || balance.Remaining != 3 {
		t.Fatalf("initial balance = %+v, want used 0 quota 3 remaining 3", balance)
	}
	if err := s.RegisterCampaign(impl.CampaignSpec{ID: "c1", Group: "g2", DiscountCents: 200, Quota: 1}); !errors.Is(err, impl.ErrCampaignExists) {
		t.Fatalf("duplicate campaign error = %v, want ErrCampaignExists", err)
	}
	if _, err := s.CampaignBalance("ghost"); !errors.Is(err, impl.ErrCampaignNotFound) {
		t.Fatalf("unknown balance error = %v, want ErrCampaignNotFound", err)
	}
}

func TestEligibleCampaignsFiltersByMinSpend(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c-low", Group: "g1", DiscountCents: 100, MinSpendCents: 1000, Quota: 2})
	registerCampaign(t, s, impl.CampaignSpec{ID: "c-high", Group: "g2", DiscountCents: 200, MinSpendCents: 6000, Quota: 2})

	cheap := orderOf("order-1", line("l1", 5000))
	eligible, err := s.EligibleCampaigns(cheap)
	if err != nil {
		t.Fatalf("EligibleCampaigns(5000) failed: %v", err)
	}
	if len(eligible) != 1 || eligible[0] != "c-low" {
		t.Fatalf("eligible for 5000 = %v, want [c-low]", eligible)
	}
	rich := orderOf("order-2", line("l1", 6000))
	eligible, err = s.EligibleCampaigns(rich)
	if err != nil {
		t.Fatalf("EligibleCampaigns(6000) failed: %v", err)
	}
	if len(eligible) != 2 || eligible[0] != "c-high" || eligible[1] != "c-low" {
		t.Fatalf("eligible for 6000 = %v, want [c-high c-low]", eligible)
	}
}

func TestEvaluatePicksBetterCampaignInExclusiveGroup(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c-weak", Group: "g1", DiscountCents: 500, Quota: 2})
	registerCampaign(t, s, impl.CampaignSpec{ID: "c-strong", Group: "g1", DiscountCents: 1000, Quota: 2})

	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 3000)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if len(plan.Campaigns) != 1 || plan.Campaigns[0] != "c-strong" {
		t.Fatalf("plan campaigns = %v, want [c-strong]", plan.Campaigns)
	}
	if plan.TotalDiscountCents != 1000 {
		t.Fatalf("plan total = %d, want 1000", plan.TotalDiscountCents)
	}
	if plan.OrderID != "order-1" || plan.PlanID == "" {
		t.Fatalf("plan identity = %+v", plan)
	}
}

func TestEvaluateLimitsStackLayers(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c400", Group: "g3", DiscountCents: 400, Quota: 2})
	registerCampaign(t, s, impl.CampaignSpec{ID: "c800", Group: "g1", DiscountCents: 800, Quota: 2})
	registerCampaign(t, s, impl.CampaignSpec{ID: "c600", Group: "g2", DiscountCents: 600, Quota: 2})

	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 3000)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if len(plan.Campaigns) != 2 || plan.Campaigns[0] != "c800" || plan.Campaigns[1] != "c600" {
		t.Fatalf("stacked campaigns = %v, want [c800 c600]", plan.Campaigns)
	}
	if plan.TotalDiscountCents != 1400 {
		t.Fatalf("stacked total = %d, want 1400", plan.TotalDiscountCents)
	}
}

func TestEvaluateCapsDiscountAtSubtotal(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c1000", Group: "g1", DiscountCents: 1000, Quota: 2})

	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 500)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if plan.TotalDiscountCents != 500 {
		t.Fatalf("capped total = %d, want 500", plan.TotalDiscountCents)
	}
	if got := allocationSum(plan.Allocations); got != 500 {
		t.Fatalf("allocation sum = %d, want 500", got)
	}
	if _, err := s.EvaluateOrder(orderOf("order-2")); !errors.Is(err, impl.ErrEmptyOrder) {
		t.Fatalf("empty order error = %v, want ErrEmptyOrder", err)
	}
}

func TestEvaluateAllocatesByLargestRemainder(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})

	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 100), line("l2", 200), line("l3", 300)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if plan.TotalDiscountCents != 100 {
		t.Fatalf("plan total = %d, want 100", plan.TotalDiscountCents)
	}
	if got := allocationSum(plan.Allocations); got != 100 {
		t.Fatalf("allocation sum = %d, want 100", got)
	}
	byLine := allocationByLine(plan.Allocations)
	want := map[string]int{"l1": 17, "l2": 33, "l3": 50}
	for lineID, amount := range want {
		if byLine[lineID] != amount {
			t.Fatalf("allocation for %s = %d, want %d", lineID, byLine[lineID], amount)
		}
	}
}

func TestApplyConsumesQuotaOnce(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})
	order := orderOf("order-1", line("l1", 1000))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}

	applied, err := s.ApplyPlan("order-1", plan.PlanID)
	if err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}
	if applied.TotalDiscountCents != 100 || applied.Reversed {
		t.Fatalf("applied = %+v, want active 100 cent discount", applied)
	}
	balance, err := s.CampaignBalance("c100")
	if err != nil {
		t.Fatalf("CampaignBalance failed: %v", err)
	}
	if balance.Used != 1 || balance.Remaining != 1 {
		t.Fatalf("balance after apply = %+v, want used 1 remaining 1", balance)
	}

	again, err := s.ApplyPlan("order-1", plan.PlanID)
	if err != nil {
		t.Fatalf("repeat ApplyPlan failed: %v", err)
	}
	if again.PlanID != applied.PlanID {
		t.Fatalf("repeat apply plan = %q, want %q", again.PlanID, applied.PlanID)
	}
	balance, err = s.CampaignBalance("c100")
	if err != nil {
		t.Fatalf("CampaignBalance after repeat failed: %v", err)
	}
	if balance.Used != 1 {
		t.Fatalf("repeat apply consumed quota again: used = %d, want 1", balance.Used)
	}
}

func TestApplyRejectsExhaustedCampaign(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c1", Group: "g1", DiscountCents: 100, Quota: 1})
	planA, err := s.EvaluateOrder(orderOf("order-a", line("l1", 1000)))
	if err != nil {
		t.Fatalf("EvaluateOrder(order-a) failed: %v", err)
	}
	planB, err := s.EvaluateOrder(orderOf("order-b", line("l1", 1000)))
	if err != nil {
		t.Fatalf("EvaluateOrder(order-b) failed: %v", err)
	}

	if _, err := s.ApplyPlan("order-a", planA.PlanID); err != nil {
		t.Fatalf("ApplyPlan(order-a) failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-b", planB.PlanID); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("ApplyPlan(order-b) error = %v, want ErrQuotaExhausted", err)
	}
	balance, err := s.CampaignBalance("c1")
	if err != nil {
		t.Fatalf("CampaignBalance failed: %v", err)
	}
	if balance.Used != 1 || balance.Remaining != 0 {
		t.Fatalf("balance after oversell attempt = %+v, want used 1 remaining 0", balance)
	}
	if _, ok := s.OrderState("order-b"); ok {
		t.Fatal("order-b reported applied although quota was exhausted")
	}
}

func TestApplyRejectsUnknownPlan(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c1", Group: "g1", DiscountCents: 100, Quota: 2})
	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 1000)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-1", "plan-ghost"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown plan error = %v, want ErrPlanNotFound", err)
	}
	if _, err := s.ApplyPlan("order-ghost", plan.PlanID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown order error = %v, want ErrPlanNotFound", err)
	}
	if _, ok := s.OrderState("order-1"); ok {
		t.Fatal("order-1 reported applied after rejected plan")
	}
}

func TestPartialRefundReallocatesRemainingLines(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c200", Group: "g1", DiscountCents: 200, Quota: 2})
	order := orderOf("order-1", line("l1", 100), line("l2", 300), line("l3", 600))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-1", plan.PlanID); err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}

	result, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"l3"}})
	if err != nil {
		t.Fatalf("RefundOrder failed: %v", err)
	}
	if result.Reversed {
		t.Fatal("partial refund reversed the whole order")
	}
	if result.TotalDiscountCents != 200 {
		t.Fatalf("remaining total = %d, want 200", result.TotalDiscountCents)
	}
	if len(result.RefundedLines) != 1 || result.RefundedLines[0] != "l3" {
		t.Fatalf("refunded lines = %v, want [l3]", result.RefundedLines)
	}
	if len(result.RemainingLines) != 2 || result.RemainingLines[0] != "l1" || result.RemainingLines[1] != "l2" {
		t.Fatalf("remaining lines = %v, want [l1 l2]", result.RemainingLines)
	}
	byLine := allocationByLine(result.Allocations)
	if len(byLine) != 2 || byLine["l1"] != 50 || byLine["l2"] != 150 {
		t.Fatalf("reallocated = %v, want l1:50 l2:150", byLine)
	}
	current, err := s.LineAllocations("order-1")
	if err != nil {
		t.Fatalf("LineAllocations failed: %v", err)
	}
	if len(current) != 2 || allocationSum(current) != 200 {
		t.Fatalf("stored allocations = %+v, want 2 lines summing 200", current)
	}
}

func TestFullRefundReturnsQuota(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})
	order := orderOf("order-1", line("l1", 500), line("l2", 500))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-1", plan.PlanID); err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}

	result, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"l1", "l2"}})
	if err != nil {
		t.Fatalf("RefundOrder failed: %v", err)
	}
	if !result.Reversed || !result.ReturnedQuota {
		t.Fatalf("full refund result = %+v, want reversed with quota returned", result)
	}
	if result.TotalDiscountCents != 0 || len(result.Allocations) != 0 {
		t.Fatalf("full refund kept discount: %+v", result)
	}
	balance, err := s.CampaignBalance("c100")
	if err != nil {
		t.Fatalf("CampaignBalance failed: %v", err)
	}
	if balance.Used != 0 || balance.Remaining != 2 {
		t.Fatalf("balance after full refund = %+v, want used 0 remaining 2", balance)
	}
	state, ok := s.OrderState("order-1")
	if !ok || !state.Reversed {
		t.Fatalf("order state after full refund = %+v, want reversed", state)
	}
}

func TestRefundRejectsUnknownAndDuplicateLines(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})
	order := orderOf("order-1", line("l1", 500), line("l2", 500))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-1", plan.PlanID); err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}

	if _, err := s.RefundOrder("order-1", impl.RefundRequest{}); !errors.Is(err, impl.ErrNothingRefunded) {
		t.Fatalf("empty refund error = %v, want ErrNothingRefunded", err)
	}
	if _, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"ghost"}}); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("unknown line error = %v, want ErrLineNotFound", err)
	}
	if _, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"l1"}}); err != nil {
		t.Fatalf("first refund failed: %v", err)
	}
	if _, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"l1"}}); !errors.Is(err, impl.ErrLineAlreadyRefunded) {
		t.Fatalf("duplicate refund error = %v, want ErrLineAlreadyRefunded", err)
	}
	if _, err := s.RefundOrder("order-ghost", impl.RefundRequest{LineIDs: []string{"l1"}}); !errors.Is(err, impl.ErrOrderNotFound) {
		t.Fatalf("unknown order refund error = %v, want ErrOrderNotFound", err)
	}
}

func TestRefundDropsCampaignBelowMinSpend(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, MinSpendCents: 800, Quota: 2})
	order := orderOf("order-1", line("l1", 500), line("l2", 500))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if plan.TotalDiscountCents != 100 {
		t.Fatalf("initial total = %d, want 100", plan.TotalDiscountCents)
	}
	if _, err := s.ApplyPlan("order-1", plan.PlanID); err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}

	result, err := s.RefundOrder("order-1", impl.RefundRequest{LineIDs: []string{"l2"}})
	if err != nil {
		t.Fatalf("RefundOrder failed: %v", err)
	}
	if result.TotalDiscountCents != 0 {
		t.Fatalf("total below min spend = %d, want 0", result.TotalDiscountCents)
	}
	if len(result.Allocations) != 0 {
		t.Fatalf("allocations below min spend = %+v, want none", result.Allocations)
	}
	if len(result.RemainingLines) != 1 || result.RemainingLines[0] != "l1" {
		t.Fatalf("remaining lines = %v, want [l1]", result.RemainingLines)
	}
}

func TestExportRestoreKeepsQuotaAndIdempotency(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})
	plan, err := s.EvaluateOrder(orderOf("order-1", line("l1", 1000)))
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	applied, err := s.ApplyPlan("order-1", plan.PlanID)
	if err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}
	blob, err := s.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}

	restored := newStack(2)
	if err := restored.RestoreState(blob); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	balance, err := restored.CampaignBalance("c100")
	if err != nil {
		t.Fatalf("restored CampaignBalance failed: %v", err)
	}
	if balance.Used != 1 || balance.Remaining != 1 {
		t.Fatalf("restored balance = %+v, want used 1 remaining 1", balance)
	}
	again, err := restored.ApplyPlan("order-1", plan.PlanID)
	if err != nil {
		t.Fatalf("restored ApplyPlan failed: %v", err)
	}
	if again.PlanID != applied.PlanID || again.TotalDiscountCents != applied.TotalDiscountCents {
		t.Fatalf("restored apply = %+v, want %+v", again, applied)
	}
	balance, err = restored.CampaignBalance("c100")
	if err != nil {
		t.Fatalf("CampaignBalance after restored apply failed: %v", err)
	}
	if balance.Used != 1 {
		t.Fatalf("restored repeat apply consumed quota again: %d", balance.Used)
	}
	if err := restored.RestoreState([]byte("broken-state")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("bad RestoreState error = %v, want ErrBadState", err)
	}
	if _, ok := restored.OrderState("order-1"); !ok {
		t.Fatal("bad RestoreState dropped applied orders")
	}
}

func TestOrderStateReportsAppliedAllocations(t *testing.T) {
	s := newStack(2)
	registerCampaign(t, s, impl.CampaignSpec{ID: "c100", Group: "g1", DiscountCents: 100, Quota: 2})

	if _, ok := s.OrderState("order-1"); ok {
		t.Fatal("OrderState(order-1) found before apply")
	}
	if _, err := s.LineAllocations("order-1"); !errors.Is(err, impl.ErrOrderNotFound) {
		t.Fatalf("unapplied LineAllocations error = %v, want ErrOrderNotFound", err)
	}

	order := orderOf("order-1", line("l1", 100), line("l2", 200), line("l3", 300))
	plan, err := s.EvaluateOrder(order)
	if err != nil {
		t.Fatalf("EvaluateOrder failed: %v", err)
	}
	if _, err := s.ApplyPlan("order-1", plan.PlanID); err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}
	state, ok := s.OrderState("order-1")
	if !ok {
		t.Fatal("OrderState(order-1) missing after apply")
	}
	if state.TotalDiscountCents != 100 || len(state.Campaigns) != 1 || state.Campaigns[0] != "c100" {
		t.Fatalf("order state = %+v, want 100 cents from c100", state)
	}
	allocations, err := s.LineAllocations("order-1")
	if err != nil {
		t.Fatalf("LineAllocations failed: %v", err)
	}
	if len(allocations) != 3 {
		t.Fatalf("allocations len = %d, want 3", len(allocations))
	}
	if allocations[0].LineID != "l1" || allocations[1].LineID != "l2" || allocations[2].LineID != "l3" {
		t.Fatalf("allocations order = %+v, want l1,l2,l3", allocations)
	}
	if got := allocationSum(allocations); got != 100 {
		t.Fatalf("allocation sum = %d, want 100", got)
	}
}
