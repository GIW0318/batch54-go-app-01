// 复跑场景一：并发重复提议，同一订阅只有一个提议进入待确认。
package main

import (
	"errors"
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

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = a.Propose(task.ProposalSpec{
				ProposalID:     fmt.Sprintf("prop-%c", 'a'+i),
				SubscriptionID: "sub-1",
				Proposer:       task.RoleSales,
				TargetPlan:     "max",
				EffectiveAt:    base.Add(24 * time.Hour),
			})
		}(i)
	}
	close(start)
	wg.Wait()

	accepted, pending := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, task.ErrProposalPending):
			pending++
		default:
			fmt.Println("unexpected error:", err)
		}
	}
	fmt.Printf("accepted=%d pending-rejected=%d stored=%d\n", accepted, pending, len(a.Proposals("sub-1")))
	for _, p := range a.Proposals("sub-1") {
		fmt.Printf("queued proposal=%s sequence=%d state=%s\n", p.ProposalID, p.Sequence, p.State)
	}
}
