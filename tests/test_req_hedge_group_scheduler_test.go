package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-01"
)

var hedgeBase = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newHedgeScheduler(t *testing.T) *impl.ReqHedgeGroupScheduler {
	t.Helper()
	return impl.NewReqHedgeGroupScheduler(impl.HedgeConfig{
		HedgeAfter:          50 * time.Millisecond,
		CancelTimeout:       30 * time.Millisecond,
		MaxGroups:           8,
		MaxAttemptsPerGroup: 2,
	})
}

func mustOpenHedge(t *testing.T, s *impl.ReqHedgeGroupScheduler, reqID string) impl.HedgeGroup {
	t.Helper()
	g, err := s.OpenGroup(reqID)
	if err != nil {
		t.Fatalf("OpenGroup(%q) error: %v", reqID, err)
	}
	return g
}

func mustPrimary(t *testing.T, s *impl.ReqHedgeGroupScheduler, reqID, attemptID string) impl.HedgeAttempt {
	t.Helper()
	a, err := s.DispatchPrimary(reqID, attemptID)
	if err != nil {
		t.Fatalf("DispatchPrimary(%q, %q) error: %v", reqID, attemptID, err)
	}
	return a
}

func mustHedge(t *testing.T, s *impl.ReqHedgeGroupScheduler, reqID, attemptID string) impl.HedgeAttempt {
	t.Helper()
	a, err := s.DispatchHedge(reqID, attemptID)
	if err != nil {
		t.Fatalf("DispatchHedge(%q, %q) error: %v", reqID, attemptID, err)
	}
	return a
}

func TestOpenGroupStartsPending(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	g := mustOpenHedge(t, s, "req-1")
	if g.State != impl.GroupStatePending {
		t.Fatalf("new group state = %q, want %q", g.State, impl.GroupStatePending)
	}
	if g.PrimaryID != "" || g.HedgeID != "" {
		t.Fatalf("new group already has attempts: primary=%q hedge=%q", g.PrimaryID, g.HedgeID)
	}
	if got := len(s.Attempts("req-1")); got != 0 {
		t.Fatalf("new group attempt count = %d, want 0", got)
	}
	if _, err := s.OpenGroup("req-1"); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate OpenGroup error = %v, want %v", err, impl.ErrGroupExists)
	}
}

func TestDispatchPrimaryRequiresPendingGroup(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	a := mustPrimary(t, s, "req-1", "p1")
	if a.Role != impl.AttemptRolePrimary {
		t.Fatalf("primary role = %q, want %q", a.Role, impl.AttemptRolePrimary)
	}
	if a.Stage != impl.AttemptStageDispatched {
		t.Fatalf("primary stage = %q, want %q", a.Stage, impl.AttemptStageDispatched)
	}
	if !a.DispatchedAt.Equal(hedgeBase) {
		t.Fatalf("primary dispatched at %v, want %v", a.DispatchedAt, hedgeBase)
	}
	g, ok := s.GroupState("req-1")
	if !ok || g.State != impl.GroupStatePrimary {
		t.Fatalf("group after primary = %+v ok=%v, want state %q", g, ok, impl.GroupStatePrimary)
	}
	if _, err := s.DispatchPrimary("req-1", "p2"); !errors.Is(err, impl.ErrAttemptState) {
		t.Fatalf("second primary error = %v, want %v", err, impl.ErrAttemptState)
	}
	if _, err := s.DispatchPrimary("missing", "p9"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("primary on missing group error = %v, want %v", err, impl.ErrGroupNotFound)
	}
}

func TestEvaluateHedgeUsesTriggerWindow(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")

	s.SetNow(hedgeBase.Add(49 * time.Millisecond))
	d, err := s.EvaluateHedge("req-1")
	if err != nil {
		t.Fatalf("EvaluateHedge before window error: %v", err)
	}
	if d.ShouldDispatch || d.Reason != impl.HedgeReasonWindowNotDue {
		t.Fatalf("decision before window = %+v, want no dispatch with reason %q", d, impl.HedgeReasonWindowNotDue)
	}

	s.SetNow(hedgeBase.Add(50 * time.Millisecond))
	d, err = s.EvaluateHedge("req-1")
	if err != nil {
		t.Fatalf("EvaluateHedge at window error: %v", err)
	}
	if !d.ShouldDispatch || d.Reason != impl.HedgeReasonDue {
		t.Fatalf("decision at window = %+v, want dispatch with reason %q", d, impl.HedgeReasonDue)
	}
}

func TestDispatchHedgeRejectedBeforeWindow(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")

	s.SetNow(hedgeBase.Add(20 * time.Millisecond))
	if _, err := s.DispatchHedge("req-1", "h1"); !errors.Is(err, impl.ErrHedgeNotDue) {
		t.Fatalf("early hedge error = %v, want %v", err, impl.ErrHedgeNotDue)
	}
	if got := len(s.Attempts("req-1")); got != 1 {
		t.Fatalf("attempt count after early hedge = %d, want 1", got)
	}
}

func TestHedgeIsDispatchedOnlyOnce(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	s.SetNow(hedgeBase.Add(60 * time.Millisecond))
	h := mustHedge(t, s, "req-1", "h1")
	if h.Role != impl.AttemptRoleHedge {
		t.Fatalf("hedge role = %q, want %q", h.Role, impl.AttemptRoleHedge)
	}
	d, err := s.EvaluateHedge("req-1")
	if err != nil {
		t.Fatalf("EvaluateHedge after hedge error: %v", err)
	}
	if d.ShouldDispatch || d.Reason != impl.HedgeReasonAlreadyDispatched {
		t.Fatalf("decision after hedge = %+v, want no dispatch with reason %q", d, impl.HedgeReasonAlreadyDispatched)
	}
	if _, err := s.DispatchHedge("req-1", "h2"); !errors.Is(err, impl.ErrHedgeLimit) {
		t.Fatalf("second hedge error = %v, want %v", err, impl.ErrHedgeLimit)
	}
	if got := len(s.Attempts("req-1")); got != 2 {
		t.Fatalf("attempt count = %d, want 2", got)
	}
}

func TestCancelConfirmedWithinDeadline(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")

	ticket, err := s.RequestCancel("req-1", "p1")
	if err != nil {
		t.Fatalf("RequestCancel error: %v", err)
	}
	if ticket.State != impl.CancelStateSent {
		t.Fatalf("cancel ticket state = %q, want %q", ticket.State, impl.CancelStateSent)
	}
	if want := hedgeBase.Add(30 * time.Millisecond); !ticket.Deadline.Equal(want) {
		t.Fatalf("cancel deadline = %v, want %v", ticket.Deadline, want)
	}

	s.SetNow(hedgeBase.Add(10 * time.Millisecond))
	confirmed, err := s.ConfirmCancel("req-1", "p1")
	if err != nil {
		t.Fatalf("ConfirmCancel error: %v", err)
	}
	if confirmed.State != impl.CancelStateConfirmed {
		t.Fatalf("confirmed ticket state = %q, want %q", confirmed.State, impl.CancelStateConfirmed)
	}
	attempts := s.Attempts("req-1")
	if len(attempts) != 1 {
		t.Fatalf("attempt count = %d, want 1", len(attempts))
	}
	if attempts[0].Stage != impl.AttemptStageCanceled || attempts[0].Outcome != impl.AttemptOutcomeCanceled {
		t.Fatalf("canceled attempt = %+v, want stage %q outcome %q", attempts[0], impl.AttemptStageCanceled, impl.AttemptOutcomeCanceled)
	}
	if attempts[0].CancelState != impl.CancelStateConfirmed {
		t.Fatalf("attempt cancel state = %q, want %q", attempts[0].CancelState, impl.CancelStateConfirmed)
	}
}

func TestCancelRejectedAfterIrreversibleWrite(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	locked, err := s.MarkIrreversible("req-1", "p1")
	if err != nil {
		t.Fatalf("MarkIrreversible error: %v", err)
	}
	if locked.Stage != impl.AttemptStageIrreversible {
		t.Fatalf("stage after irreversible = %q, want %q", locked.Stage, impl.AttemptStageIrreversible)
	}
	if _, err := s.RequestCancel("req-1", "p1"); !errors.Is(err, impl.ErrIrreversibleStage) {
		t.Fatalf("cancel after irreversible error = %v, want %v", err, impl.ErrIrreversibleStage)
	}
	attempts := s.Attempts("req-1")
	if attempts[0].Stage != impl.AttemptStageIrreversible {
		t.Fatalf("attempt stage changed to %q after rejected cancel", attempts[0].Stage)
	}
}

func TestExpireCancelMarksUnconfirmedAndKeepsStage(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	if _, err := s.RequestCancel("req-1", "p1"); err != nil {
		t.Fatalf("RequestCancel error: %v", err)
	}

	s.SetNow(hedgeBase.Add(31 * time.Millisecond))
	expired, err := s.ExpireCancels(hedgeBase.Add(31 * time.Millisecond))
	if err != nil {
		t.Fatalf("ExpireCancels error: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired cancel count = %d, want 1", expired)
	}
	attempts := s.Attempts("req-1")
	if attempts[0].CancelState != impl.CancelStateUnconfirmed {
		t.Fatalf("attempt cancel state = %q, want %q", attempts[0].CancelState, impl.CancelStateUnconfirmed)
	}
	if attempts[0].Stage == impl.AttemptStageCanceled {
		t.Fatalf("attempt was marked canceled after unconfirmed timeout")
	}
	settlement, err := s.SettleGroup("req-1", "probe-finished")
	if err != nil {
		t.Fatalf("SettleGroup error: %v", err)
	}
	if len(settlement.Attempts) != 1 || settlement.Attempts[0].CancelState != impl.CancelStateUnconfirmed {
		t.Fatalf("settlement attempts = %+v, want one line with unconfirmed cancel", settlement.Attempts)
	}
}

func TestRecordResultUpdatesAttemptStage(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")

	updated, err := s.RecordResult("req-1", "p1", impl.AttemptResult{Success: true})
	if err != nil {
		t.Fatalf("RecordResult error: %v", err)
	}
	if updated.Stage != impl.AttemptStageCompleted || updated.Outcome != impl.AttemptOutcomeSuccess {
		t.Fatalf("updated attempt = %+v, want completed success", updated)
	}
	if !updated.FinishedAt.Equal(hedgeBase) {
		t.Fatalf("finished at %v, want %v", updated.FinishedAt, hedgeBase)
	}
	g, ok := s.GroupState("req-1")
	if !ok || g.State == impl.GroupStateSettled {
		t.Fatalf("group settled implicitly after one result: %+v ok=%v", g, ok)
	}
	settlement, err := s.SettleGroup("req-1", "primary-won")
	if err != nil {
		t.Fatalf("SettleGroup error: %v", err)
	}
	if len(settlement.Attempts) != 1 || settlement.Attempts[0].Stage != impl.AttemptStageCompleted {
		t.Fatalf("settlement attempts = %+v, want one completed line", settlement.Attempts)
	}
}

func TestSettlementListsEveryAttemptAndWrite(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	s.SetNow(hedgeBase.Add(60 * time.Millisecond))
	mustHedge(t, s, "req-1", "h1")
	if _, err := s.MarkIrreversible("req-1", "p1"); err != nil {
		t.Fatalf("MarkIrreversible error: %v", err)
	}
	if _, err := s.RecordResult("req-1", "p1", impl.AttemptResult{Success: true}); err != nil {
		t.Fatalf("RecordResult primary error: %v", err)
	}
	if _, err := s.RecordResult("req-1", "h1", impl.AttemptResult{Success: true}); err != nil {
		t.Fatalf("RecordResult hedge error: %v", err)
	}

	settlement, err := s.SettleGroup("req-1", "both-finished")
	if err != nil {
		t.Fatalf("SettleGroup error: %v", err)
	}
	if len(settlement.Attempts) != 2 {
		t.Fatalf("settlement attempt lines = %d, want 2", len(settlement.Attempts))
	}
	if settlement.Attempts[0].AttemptID != "p1" || settlement.Attempts[1].AttemptID != "h1" {
		t.Fatalf("settlement order = %+v, want p1 then h1", settlement.Attempts)
	}
	if len(settlement.Writes) != 1 {
		t.Fatalf("write attribution count = %d, want 1", len(settlement.Writes))
	}
	if settlement.Writes[0].AttemptID != "p1" || settlement.Writes[0].Role != impl.AttemptRolePrimary {
		t.Fatalf("write attribution = %+v, want primary p1", settlement.Writes[0])
	}
	for _, line := range settlement.Attempts {
		if line.Outcome != impl.AttemptOutcomeSuccess {
			t.Fatalf("attempt %s outcome = %q, want success", line.AttemptID, line.Outcome)
		}
	}
}

func TestResultAfterSettlementRejected(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	if _, err := s.SettleGroup("req-1", "given-up"); err != nil {
		t.Fatalf("SettleGroup error: %v", err)
	}
	if _, err := s.RecordResult("req-1", "p1", impl.AttemptResult{Success: true}); !errors.Is(err, impl.ErrGroupSettled) {
		t.Fatalf("late result error = %v, want %v", err, impl.ErrGroupSettled)
	}
	attempts := s.Attempts("req-1")
	if attempts[0].Stage == impl.AttemptStageCompleted {
		t.Fatalf("late result still moved attempt to completed")
	}
}

func TestSettleGroupTwiceRejected(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	if _, err := s.SettleGroup("req-1", "first"); err != nil {
		t.Fatalf("first SettleGroup error: %v", err)
	}
	if _, err := s.SettleGroup("req-1", "second"); !errors.Is(err, impl.ErrGroupSettled) {
		t.Fatalf("second SettleGroup error = %v, want %v", err, impl.ErrGroupSettled)
	}
}

func TestConcurrentHedgeDispatchSingleSuccess(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	s.SetNow(hedgeBase.Add(70 * time.Millisecond))

	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	limits := 0
	other := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := s.DispatchHedge("req-1", fmt.Sprintf("h%d", n))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrHedgeLimit):
				limits++
			default:
				other++
			}
		}(i)
	}
	wg.Wait()

	if successes != 1 || limits != workers-1 || other != 0 {
		t.Fatalf("concurrent dispatch outcomes: success=%d limit=%d other=%d, want 1/%d/0", successes, limits, other, workers-1)
	}
	if got := len(s.Attempts("req-1")); got != 2 {
		t.Fatalf("attempt count after concurrent dispatch = %d, want 2", got)
	}
	g, _ := s.GroupState("req-1")
	if g.HedgeID == "" {
		t.Fatalf("group has no hedge attempt after concurrent dispatch")
	}
}

func TestSnapshotRestoreKeepsStagesAndCancelTickets(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	mustPrimary(t, s, "req-1", "p1")
	s.SetNow(hedgeBase.Add(60 * time.Millisecond))
	mustHedge(t, s, "req-1", "h1")
	if _, err := s.RequestCancel("req-1", "p1"); err != nil {
		t.Fatalf("RequestCancel error: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	restored := newHedgeScheduler(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	g, ok := restored.GroupState("req-1")
	if !ok || g.State != impl.GroupStateHedge {
		t.Fatalf("restored group = %+v ok=%v, want state %q", g, ok, impl.GroupStateHedge)
	}
	attempts := restored.Attempts("req-1")
	if len(attempts) != 2 {
		t.Fatalf("restored attempt count = %d, want 2", len(attempts))
	}
	tickets := restored.CancelTickets("req-1")
	if len(tickets) != 1 || tickets[0].State != impl.CancelStateSent {
		t.Fatalf("restored cancel tickets = %+v, want one sent ticket", tickets)
	}
	d, err := restored.EvaluateHedge("req-1")
	if err != nil {
		t.Fatalf("EvaluateHedge after restore error: %v", err)
	}
	if d.ShouldDispatch || d.Reason != impl.HedgeReasonAlreadyDispatched {
		t.Fatalf("restored decision = %+v, want no dispatch with reason %q", d, impl.HedgeReasonAlreadyDispatched)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	s := newHedgeScheduler(t)
	s.SetNow(hedgeBase)
	mustOpenHedge(t, s, "req-1")
	if _, err := s.Snapshot(); err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	if err := s.Restore([]byte("not-a-scheduler-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore corrupt error = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if _, ok := s.GroupState("req-1"); !ok {
		t.Fatalf("existing group disappeared after rejected restore")
	}
}
