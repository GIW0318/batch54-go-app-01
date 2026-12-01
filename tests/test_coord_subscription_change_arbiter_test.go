package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-10"
)

var coordBase = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newArbiter(t *testing.T) *impl.CoordSubscriptionChangeArbiter {
	t.Helper()
	a := impl.NewCoordSubscriptionChangeArbiter(impl.ArbiterConfig{
		MaxProposalsPerSubscription: 8,
		MaxTotalProposals:           32,
		MinLeadTime:                 time.Minute,
	})
	a.SetNow(coordBase)
	return a
}

func registerSubscription(t *testing.T, a *impl.CoordSubscriptionChangeArbiter, id, plan string) impl.Subscription {
	t.Helper()
	sub, err := a.RegisterSubscription(id, plan)
	if err != nil {
		t.Fatalf("RegisterSubscription(%q, %q) failed: %v", id, plan, err)
	}
	return sub
}

func proposeChange(t *testing.T, a *impl.CoordSubscriptionChangeArbiter, spec impl.ProposalSpec) impl.SubscriptionChangeProposal {
	t.Helper()
	proposal, err := a.Propose(spec)
	if err != nil {
		t.Fatalf("Propose(%+v) failed: %v", spec, err)
	}
	return proposal
}

func confirmBoth(t *testing.T, a *impl.CoordSubscriptionChangeArbiter, proposalID string) {
	t.Helper()
	if _, err := a.CustomerConfirm(proposalID); err != nil {
		t.Fatalf("CustomerConfirm(%q) failed: %v", proposalID, err)
	}
	if _, err := a.BillingConfirm(proposalID); err != nil {
		t.Fatalf("BillingConfirm(%q) failed: %v", proposalID, err)
	}
}

func TestRegisterSubscriptionValidation(t *testing.T) {
	a := newArbiter(t)

	sub := registerSubscription(t, a, "sub-1", "pro")
	if sub.Plan != "pro" || sub.State != impl.SubscriptionStateCurrent {
		t.Fatalf("new subscription = %+v, want plan pro state current", sub)
	}
	if sub.PendingProposalID != "" || sub.PendingSequence != 0 {
		t.Fatalf("new subscription pending = %q/%d, want empty", sub.PendingProposalID, sub.PendingSequence)
	}
	if _, err := a.RegisterSubscription("sub-1", "team"); !errors.Is(err, impl.ErrSubscriptionExists) {
		t.Fatalf("duplicate subscription error = %v, want ErrSubscriptionExists", err)
	}
	if _, err := a.RegisterSubscription("  ", "team"); !errors.Is(err, impl.ErrInvalidSubscription) {
		t.Fatalf("blank subscription error = %v, want ErrInvalidSubscription", err)
	}
	if _, err := a.RegisterSubscription("sub-2", " "); !errors.Is(err, impl.ErrInvalidSubscription) {
		t.Fatalf("blank plan error = %v, want ErrInvalidSubscription", err)
	}
}

func TestProposeValidatesInputs(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")

	base := impl.ProposalSpec{
		ProposalID:     "prop-1",
		SubscriptionID: "sub-1",
		Proposer:       impl.RoleCustomer,
		TargetPlan:     "max",
		EffectiveAt:    coordBase.Add(48 * time.Hour),
	}
	bad := base
	bad.ProposalID = " "
	if _, err := a.Propose(bad); !errors.Is(err, impl.ErrInvalidProposal) {
		t.Fatalf("blank proposal id error = %v, want ErrInvalidProposal", err)
	}
	bad = base
	bad.Proposer = "legal"
	if _, err := a.Propose(bad); !errors.Is(err, impl.ErrInvalidRole) {
		t.Fatalf("unknown proposer error = %v, want ErrInvalidRole", err)
	}
	bad = base
	bad.SubscriptionID = "sub-missing"
	if _, err := a.Propose(bad); !errors.Is(err, impl.ErrSubscriptionMissed) {
		t.Fatalf("unknown subscription error = %v, want ErrSubscriptionMissed", err)
	}
	bad = base
	bad.TargetPlan = "pro"
	if _, err := a.Propose(bad); !errors.Is(err, impl.ErrInvalidProposal) {
		t.Fatalf("same target plan error = %v, want ErrInvalidProposal", err)
	}

	proposal := proposeChange(t, a, base)
	if proposal.Sequence != 1 {
		t.Fatalf("first proposal sequence = %d, want 1", proposal.Sequence)
	}
	if proposal.State != impl.ProposalStatePending {
		t.Fatalf("first proposal state = %q, want %q", proposal.State, impl.ProposalStatePending)
	}
	if proposal.FromPlan != "pro" || proposal.TargetPlan != "max" {
		t.Fatalf("first proposal plans = %q->%q, want pro->max", proposal.FromPlan, proposal.TargetPlan)
	}
	if proposal.Approvals.Customer || proposal.Approvals.Billing {
		t.Fatalf("new proposal approvals = %+v, want none", proposal.Approvals)
	}
}

func TestProposeSequencesAfterSettlement(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")

	first := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleSales,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	if _, err := a.Withdraw(first.ProposalID, "customer changed mind"); err != nil {
		t.Fatalf("Withdraw(%q) failed: %v", first.ProposalID, err)
	}
	second := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-2", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(72 * time.Hour),
	})
	if second.Sequence != 2 {
		t.Fatalf("second proposal sequence = %d, want 2", second.Sequence)
	}

	history := a.Proposals("sub-1")
	if len(history) != 2 {
		t.Fatalf("proposal history length = %d, want 2", len(history))
	}
	if history[0].ProposalID != "prop-1" || history[0].Sequence != 1 || history[0].State != impl.ProposalStateWithdrawn {
		t.Fatalf("history[0] = %+v, want prop-1 sequence 1 withdrawn", history[0])
	}
	if history[1].ProposalID != "prop-2" || history[1].Sequence != 2 {
		t.Fatalf("history[1] = %+v, want prop-2 sequence 2", history[1])
	}
}

func TestProposalLimitPerSubscription(t *testing.T) {
	a := impl.NewCoordSubscriptionChangeArbiter(impl.ArbiterConfig{
		MaxProposalsPerSubscription: 2,
		MaxTotalProposals:           8,
		MinLeadTime:                 time.Minute,
	})
	a.SetNow(coordBase)
	registerSubscription(t, a, "sub-1", "pro")

	for i := 1; i <= 2; i++ {
		proposal := proposeChange(t, a, impl.ProposalSpec{
			ProposalID: "prop-" + string(rune('0'+i)), SubscriptionID: "sub-1",
			Proposer: impl.RoleCustomer, TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
		})
		if _, err := a.Withdraw(proposal.ProposalID, "cleanup"); err != nil {
			t.Fatalf("Withdraw(%q) failed: %v", proposal.ProposalID, err)
		}
	}
	if _, err := a.Propose(impl.ProposalSpec{
		ProposalID: "prop-3", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	}); !errors.Is(err, impl.ErrProposalLimit) {
		t.Fatalf("third proposal error = %v, want ErrProposalLimit", err)
	}
	if got := len(a.Proposals("sub-1")); got != 2 {
		t.Fatalf("stored proposals = %d, want 2", got)
	}
}

func TestSecondPendingProposalRejected(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")

	first := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "starter", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	blocked, err := a.Propose(impl.ProposalSpec{
		ProposalID: "prop-2", SubscriptionID: "sub-1", Proposer: impl.RoleSales,
		TargetPlan: "max", EffectiveAt: coordBase.Add(48 * time.Hour),
	})
	if !errors.Is(err, impl.ErrProposalPending) {
		t.Fatalf("second proposal error = %v, want ErrProposalPending", err)
	}
	if blocked.ProposalID != first.ProposalID || blocked.Sequence != first.Sequence {
		t.Fatalf("blocked view = %s/%d, want pending %s/%d", blocked.ProposalID, blocked.Sequence, first.ProposalID, first.Sequence)
	}
	if got := len(a.Proposals("sub-1")); got != 1 {
		t.Fatalf("stored proposal count = %d, want 1", got)
	}
}

func TestCustomerConfirmOnlyOnPending(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})

	confirmed, err := a.CustomerConfirm(proposal.ProposalID)
	if err != nil {
		t.Fatalf("CustomerConfirm failed: %v", err)
	}
	if !confirmed.Approvals.Customer || confirmed.Approvals.Billing {
		t.Fatalf("approvals after customer confirm = %+v, want customer only", confirmed.Approvals)
	}
	if confirmed.State != impl.ProposalStatePending {
		t.Fatalf("state after customer confirm = %q, want pending", confirmed.State)
	}
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(48*time.Hour)); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("Schedule without billing error = %v, want ErrApprovalMissing", err)
	}
	sub, ok := a.SubscriptionPlan("sub-1")
	if !ok {
		t.Fatal("SubscriptionPlan(sub-1) missing")
	}
	if sub.Plan != "pro" || sub.State != impl.SubscriptionStateCurrent {
		t.Fatalf("subscription after missing approval = %+v, want current plan pro", sub)
	}
	if _, err := a.CustomerConfirm("prop-missing"); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("confirm unknown error = %v, want ErrProposalNotFound", err)
	}
}

func TestBillingConfirmRecordsApproval(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleBilling,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})

	if _, err := a.BillingConfirm(proposal.ProposalID); err != nil {
		t.Fatalf("BillingConfirm failed: %v", err)
	}
	confirmed, err := a.CustomerConfirm(proposal.ProposalID)
	if err != nil {
		t.Fatalf("CustomerConfirm failed: %v", err)
	}
	if !confirmed.Approvals.Customer || !confirmed.Approvals.Billing {
		t.Fatalf("approvals = %+v, want both confirmations", confirmed.Approvals)
	}
	if confirmed.Approvals.CustomerAt.IsZero() || confirmed.Approvals.BillingAt.IsZero() {
		t.Fatalf("approval timestamps = %v/%v, want both recorded", confirmed.Approvals.CustomerAt, confirmed.Approvals.BillingAt)
	}
	again, err := a.CustomerConfirm(proposal.ProposalID)
	if err != nil {
		t.Fatalf("repeat CustomerConfirm failed: %v", err)
	}
	if !again.Approvals.Customer || !again.Approvals.Billing {
		t.Fatalf("approvals after repeat = %+v, want both kept", again.Approvals)
	}
	set, ok := a.Approvals(proposal.ProposalID)
	if !ok {
		t.Fatalf("Approvals(%q) missing", proposal.ProposalID)
	}
	if !set.Customer || !set.Billing {
		t.Fatalf("Approvals(%q) = %+v, want both", proposal.ProposalID, set)
	}
}

func TestScheduleValidatesBoundary(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleSales,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	confirmBoth(t, a, proposal.ProposalID)

	if _, err := a.Schedule(proposal.ProposalID, coordBase); !errors.Is(err, impl.ErrInvalidEffective) {
		t.Fatalf("Schedule at now error = %v, want ErrInvalidEffective", err)
	}
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(-time.Minute)); !errors.Is(err, impl.ErrInvalidEffective) {
		t.Fatalf("Schedule in past error = %v, want ErrInvalidEffective", err)
	}
	scheduled, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if scheduled.State != impl.ProposalStateScheduled {
		t.Fatalf("scheduled state = %q, want %q", scheduled.State, impl.ProposalStateScheduled)
	}
	sub, _ := a.SubscriptionPlan("sub-1")
	if sub.State != impl.SubscriptionStateScheduled || sub.PendingProposalID != proposal.ProposalID || sub.PendingSequence != 1 {
		t.Fatalf("subscription after schedule = %+v, want scheduled prop-1/1", sub)
	}
	if sub.Plan != "pro" {
		t.Fatalf("plan before boundary = %q, want pro", sub.Plan)
	}
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(2*time.Hour)); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Schedule error = %v, want ErrStateConflict", err)
	}
}

func TestApplyDueWaitsForBoundary(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	confirmBoth(t, a, proposal.ProposalID)
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}

	early, err := a.ApplyDue(coordBase.Add(30 * time.Minute))
	if err != nil {
		t.Fatalf("ApplyDue before boundary failed: %v", err)
	}
	if len(early) != 0 {
		t.Fatalf("early ApplyDue changes = %v, want none", early)
	}
	if sub, _ := a.SubscriptionPlan("sub-1"); sub.Plan != "pro" || sub.State != impl.SubscriptionStateScheduled {
		t.Fatalf("subscription before boundary = %+v, want pro scheduled", sub)
	}

	applied, err := a.ApplyDue(coordBase.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("ApplyDue at boundary failed: %v", err)
	}
	if len(applied) != 1 {
		t.Fatalf("applied changes = %v, want exactly one", applied)
	}
	change := applied[0]
	if change.SubscriptionID != "sub-1" || change.ProposalID != proposal.ProposalID || change.Sequence != 1 {
		t.Fatalf("applied change = %+v, want sub-1 prop-1 sequence 1", change)
	}
	if change.FromPlan != "pro" || change.ToPlan != "max" {
		t.Fatalf("applied plans = %q->%q, want pro->max", change.FromPlan, change.ToPlan)
	}
	sub, _ := a.SubscriptionPlan("sub-1")
	if sub.Plan != "max" || sub.State != impl.SubscriptionStateCurrent || sub.PendingProposalID != "" {
		t.Fatalf("subscription after apply = %+v, want current plan max", sub)
	}
	state, ok := a.ProposalState(proposal.ProposalID)
	if !ok || state.State != impl.ProposalStateApplied || state.AppliedAt.IsZero() {
		t.Fatalf("proposal after apply = %+v, want applied with time", state)
	}
	repeated, err := a.ApplyDue(coordBase.Add(3 * time.Hour))
	if err != nil {
		t.Fatalf("repeat ApplyDue failed: %v", err)
	}
	if len(repeated) != 0 {
		t.Fatalf("repeat ApplyDue changes = %v, want none", repeated)
	}
	if sub, _ := a.SubscriptionPlan("sub-1"); sub.Plan != "max" {
		t.Fatalf("repeat apply changed plan to %q, want max", sub.Plan)
	}
}

func TestApplyDueSkipsWithdrawnProposal(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleSales,
		TargetPlan: "starter", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	confirmBoth(t, a, proposal.ProposalID)
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	withdrawn, err := a.Withdraw(proposal.ProposalID, "customer retracted")
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if withdrawn.State != impl.ProposalStateWithdrawn || withdrawn.WithdrawReason != "customer retracted" {
		t.Fatalf("withdrawn proposal = %+v, want withdrawn with reason", withdrawn)
	}
	if sub, _ := a.SubscriptionPlan("sub-1"); sub.State != impl.SubscriptionStateCurrent || sub.PendingProposalID != "" {
		t.Fatalf("subscription after withdraw = %+v, want current with no pending", sub)
	}
	applied, err := a.ApplyDue(coordBase.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("ApplyDue after withdraw failed: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("withdrawn proposal applied: %v", applied)
	}
	if sub, _ := a.SubscriptionPlan("sub-1"); sub.Plan != "pro" {
		t.Fatalf("plan after withdrawn boundary = %q, want pro", sub.Plan)
	}
	if _, err := a.Withdraw(proposal.ProposalID, "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Withdraw error = %v, want ErrStateConflict", err)
	}
}

func TestWithdrawRejectsAppliedProposal(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	confirmBoth(t, a, proposal.ProposalID)
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if _, err := a.ApplyDue(coordBase.Add(2 * time.Hour)); err != nil {
		t.Fatalf("ApplyDue failed: %v", err)
	}

	if _, err := a.Withdraw(proposal.ProposalID, "too late"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Withdraw after apply error = %v, want ErrStateConflict", err)
	}
	state, ok := a.ProposalState(proposal.ProposalID)
	if !ok || state.State != impl.ProposalStateApplied {
		t.Fatalf("proposal after rejected withdraw = %+v, want applied", state)
	}
	if sub, _ := a.SubscriptionPlan("sub-1"); sub.Plan != "max" {
		t.Fatalf("plan after rejected withdraw = %q, want max", sub.Plan)
	}
}

func TestProposalHistoryScopedBySubscription(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	registerSubscription(t, a, "sub-2", "team")

	first := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "p1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	if _, err := a.Withdraw(first.ProposalID, "first try"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	second := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "p2", SubscriptionID: "sub-1", Proposer: impl.RoleSales,
		TargetPlan: "max", EffectiveAt: coordBase.Add(48 * time.Hour),
	})
	confirmBoth(t, a, second.ProposalID)
	if _, err := a.Schedule(second.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if _, err := a.ApplyDue(coordBase.Add(2 * time.Hour)); err != nil {
		t.Fatalf("ApplyDue failed: %v", err)
	}
	third := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "p3", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "pro", EffectiveAt: coordBase.Add(72 * time.Hour),
	})
	other := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "p4", SubscriptionID: "sub-2", Proposer: impl.RoleSales,
		TargetPlan: "pro", EffectiveAt: coordBase.Add(72 * time.Hour),
	})

	history := a.Proposals("sub-1")
	if len(history) != 3 {
		t.Fatalf("sub-1 history length = %d, want 3", len(history))
	}
	wantIDs := []string{"p1", "p2", "p3"}
	for i, want := range wantIDs {
		if history[i].ProposalID != want {
			t.Fatalf("sub-1 history[%d] = %q, want %q", i, history[i].ProposalID, want)
		}
		if history[i].Sequence != i+1 {
			t.Fatalf("sub-1 history[%d] sequence = %d, want %d", i, history[i].Sequence, i+1)
		}
	}
	if history[2].ProposalID != third.ProposalID || history[2].State != impl.ProposalStatePending {
		t.Fatalf("sub-1 latest = %+v, want pending p3", history[2])
	}
	if got := a.Proposals("sub-2"); len(got) != 1 || got[0].ProposalID != other.ProposalID || got[0].Sequence != 1 {
		t.Fatalf("sub-2 history = %+v, want only p4 sequence 1", got)
	}
}

func TestApprovalsUnknownProposal(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	if _, err := a.BillingConfirm(proposal.ProposalID); err != nil {
		t.Fatalf("BillingConfirm failed: %v", err)
	}
	set, ok := a.Approvals(proposal.ProposalID)
	if !ok || !set.Billing || set.Customer {
		t.Fatalf("Approvals(%q) = %+v/%v, want billing only", proposal.ProposalID, set, ok)
	}
	if _, ok := a.Approvals("prop-missing"); ok {
		t.Fatal("Approvals(unknown) reported present, want absent")
	}
	if _, ok := a.ProposalState("prop-missing"); ok {
		t.Fatal("ProposalState(unknown) reported present, want absent")
	}
}

func TestSnapshotRestoreScheduledBoundary(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")
	proposal := proposeChange(t, a, impl.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1", Proposer: impl.RoleCustomer,
		TargetPlan: "max", EffectiveAt: coordBase.Add(24 * time.Hour),
	})
	confirmBoth(t, a, proposal.ProposalID)
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}

	restored := newArbiter(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	applied, err := restored.ApplyDue(coordBase.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("restored ApplyDue failed: %v", err)
	}
	if len(applied) != 1 || applied[0].ToPlan != "max" {
		t.Fatalf("restored applied = %+v, want one change to max", applied)
	}
	if sub, _ := restored.SubscriptionPlan("sub-1"); sub.Plan != "max" {
		t.Fatalf("restored plan = %q, want max", sub.Plan)
	}
	if err := restored.Restore([]byte(`{"subscriptions":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if sub, _ := restored.SubscriptionPlan("sub-1"); sub.Plan != "max" {
		t.Fatalf("plan after malformed restore = %q, want max", sub.Plan)
	}
	if state, _ := restored.ProposalState("prop-1"); state.State != impl.ProposalStateApplied {
		t.Fatalf("proposal after malformed restore = %q, want applied", state.State)
	}
}

func TestConcurrentProposeAndBoundaryRace(t *testing.T) {
	a := newArbiter(t)
	registerSubscription(t, a, "sub-1", "pro")

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = a.Propose(impl.ProposalSpec{
				ProposalID:     "prop-" + string(rune('a'+i)),
				SubscriptionID: "sub-1",
				Proposer:       impl.RoleSales,
				TargetPlan:     "max",
				EffectiveAt:    coordBase.Add(24 * time.Hour),
			})
		}(i)
	}
	close(start)
	wg.Wait()

	accepted := 0
	pending := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrProposalPending):
			pending++
		default:
			t.Fatalf("concurrent Propose unexpected error = %v", err)
		}
	}
	if accepted != 1 || pending != workers-1 {
		t.Fatalf("concurrent Propose accepted/pending = %d/%d, want 1/%d", accepted, pending, workers-1)
	}
	history := a.Proposals("sub-1")
	if len(history) != 1 {
		t.Fatalf("stored proposals after concurrent propose = %d, want 1", len(history))
	}
	proposal := history[0]
	confirmBoth(t, a, proposal.ProposalID)
	if _, err := a.Schedule(proposal.ProposalID, coordBase.Add(time.Hour)); err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}

	var applyErr, withdrawErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, applyErr = a.ApplyDue(coordBase.Add(2 * time.Hour))
	}()
	go func() {
		defer wg.Done()
		_, withdrawErr = a.Withdraw(proposal.ProposalID, "race")
	}()
	wg.Wait()

	state, ok := a.ProposalState(proposal.ProposalID)
	if !ok {
		t.Fatalf("proposal %q missing after race", proposal.ProposalID)
	}
	sub, _ := a.SubscriptionPlan("sub-1")
	switch state.State {
	case impl.ProposalStateApplied:
		if withdrawErr == nil || !errors.Is(withdrawErr, impl.ErrStateConflict) {
			t.Fatalf("applied proposal withdraw error = %v, want ErrStateConflict", withdrawErr)
		}
		if applyErr != nil {
			t.Fatalf("apply error on applied outcome = %v", applyErr)
		}
		if sub.Plan != "max" {
			t.Fatalf("plan on applied outcome = %q, want max", sub.Plan)
		}
	case impl.ProposalStateWithdrawn:
		if withdrawErr != nil {
			t.Fatalf("withdraw error on withdrawn outcome = %v", withdrawErr)
		}
		if applyErr != nil {
			t.Fatalf("apply error on withdrawn outcome = %v", applyErr)
		}
		if sub.Plan != "pro" {
			t.Fatalf("plan on withdrawn outcome = %q, want pro", sub.Plan)
		}
	default:
		t.Fatalf("proposal state after race = %q, want applied or withdrawn", state.State)
	}
}
