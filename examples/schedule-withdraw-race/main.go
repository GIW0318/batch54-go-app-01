// 复跑场景二：排期后生效与撤回相撞，到点应用和撤回只有一个成立。
package main

import (
	"fmt"
	"sync"
	"time"

	task "gsb/batch54-go-app-coord-10"
)

func main() {
	base := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	a := task.NewCoordSubscriptionChangeArbiter(task.ArbiterConfig{
		MaxProposalsPerSubscription: 8,
		MaxTotalProposals:           32,
		MinLeadTime:                 time.Minute,
	})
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

	var applyErr, withdrawErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, applyErr = a.ApplyDue(base.Add(2 * time.Hour))
	}()
	go func() {
		defer wg.Done()
		_, withdrawErr = a.Withdraw(proposal.ProposalID, "race")
	}()
	wg.Wait()

	state, _ := a.ProposalState(proposal.ProposalID)
	sub, _ := a.SubscriptionPlan("sub-1")
	fmt.Printf("state=%s plan=%s applyErr=%v withdrawErr=%v\n",
		state.State, sub.Plan, applyErr, withdrawErr)
}
