// 复跑场景三：快照重启后再次到点，已生效提议不会被重复应用。
package main

import (
	"fmt"
	"time"

	task "gsb/batch54-go-app-coord-10"
)

func main() {
	base := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	cfg := task.ArbiterConfig{
		MaxProposalsPerSubscription: 8,
		MaxTotalProposals:           32,
		MinLeadTime:                 time.Minute,
	}
	a := task.NewCoordSubscriptionChangeArbiter(cfg)
	a.SetNow(base)
	if _, err := a.RegisterSubscription("sub-1", "pro"); err != nil {
		panic(err)
	}
	proposal, err := a.Propose(task.ProposalSpec{
		ProposalID: "prop-1", SubscriptionID: "sub-1",
		Proposer: task.RoleCustomer, TargetPlan: "max",
		EffectiveAt: base.Add(24 * time.Hour),
	})
	if err != nil {
		panic(err)
	}
	if _, err := a.CustomerConfirm(proposal.ProposalID); err != nil {
		panic(err)
	}
	if _, err := a.BillingConfirm(proposal.ProposalID); err != nil {
		panic(err)
	}
	if _, err := a.Schedule(proposal.ProposalID, base.Add(time.Hour)); err != nil {
		panic(err)
	}
	data, err := a.Snapshot()
	if err != nil {
		panic(err)
	}

	// 模拟重启：从快照恢复一个全新的仲裁器。
	restarted := task.NewCoordSubscriptionChangeArbiter(cfg)
	if err := restarted.Restore(data); err != nil {
		panic(err)
	}
	first, err := restarted.ApplyDue(base.Add(2 * time.Hour))
	if err != nil {
		panic(err)
	}
	second, err := restarted.ApplyDue(base.Add(3 * time.Hour))
	if err != nil {
		panic(err)
	}
	sub, _ := restarted.SubscriptionPlan("sub-1")
	state, _ := restarted.ProposalState(proposal.ProposalID)
	fmt.Printf("first-apply=%d second-apply=%d plan=%s proposal-state=%s\n",
		len(first), len(second), sub.Plan, state.State)
}
