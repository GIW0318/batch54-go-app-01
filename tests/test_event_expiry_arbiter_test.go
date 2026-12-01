package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-07"
)

var expiryBase = time.Date(2026, 4, 8, 10, 0, 0, 0, time.UTC)

func newExpiryArbiter() *impl.EventExpiryArbiter {
	return impl.NewEventExpiryArbiter(impl.ExpiryConfig{
		MaxPerKey: 10,
		MaxPlans:  50,
		MaxDelay:  time.Hour,
	})
}

func registerPlan(t *testing.T, a *impl.EventExpiryArbiter, planID, key string, delay time.Duration) impl.DelayPlan {
	t.Helper()
	plan, err := a.RegisterPlan(impl.PlanSpec{PlanID: planID, Key: key, Delay: delay})
	if err != nil {
		t.Fatalf("RegisterPlan(%q) failed: %v", planID, err)
	}
	if plan.PlanID != planID {
		t.Fatalf("RegisterPlan(%q).PlanID = %q", planID, plan.PlanID)
	}
	return plan
}

func claimReleases(t *testing.T, a *impl.EventExpiryArbiter, key string, max int) []impl.ReleaseItem {
	t.Helper()
	items, err := a.ClaimReleases(key, max)
	if err != nil {
		t.Fatalf("ClaimReleases(%q,%d) failed: %v", key, max, err)
	}
	return items
}

func confirmRelease(t *testing.T, a *impl.EventExpiryArbiter, planID string) impl.DelayPlan {
	t.Helper()
	plan, err := a.ConfirmRelease(planID)
	if err != nil {
		t.Fatalf("ConfirmRelease(%q) failed: %v", planID, err)
	}
	return plan
}

func planStateOf(t *testing.T, a *impl.EventExpiryArbiter, planID string) impl.DelayPlan {
	t.Helper()
	plan, ok := a.PlanState(planID)
	if !ok {
		t.Fatalf("PlanState(%q) not found", planID)
	}
	return plan
}

func TestRegisterPlanStartsPending(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)

	plan := registerPlan(t, a, "p-1", "k-1", 10*time.Second)
	if plan.State != impl.PlanStatePending {
		t.Fatalf("new plan state = %q, want %q", plan.State, impl.PlanStatePending)
	}
	if plan.Version != 1 {
		t.Fatalf("new plan version = %d, want 1", plan.Version)
	}
	if plan.Seq != 1 {
		t.Fatalf("new plan seq = %d, want 1", plan.Seq)
	}
	if !plan.DueAt.Equal(expiryBase.Add(10 * time.Second)) {
		t.Fatalf("new plan due at = %v", plan.DueAt)
	}
	if _, err := a.RegisterPlan(impl.PlanSpec{PlanID: "p-1", Key: "k-1", Delay: time.Second}); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate register error = %v, want ErrPlanExists", err)
	}
	if _, err := a.RegisterPlan(impl.PlanSpec{PlanID: "  ", Key: "k-1", Delay: time.Second}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("blank plan id error = %v, want ErrInvalidPlan", err)
	}
	if _, err := a.RegisterPlan(impl.PlanSpec{PlanID: "p-2", Key: "", Delay: time.Second}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("blank key error = %v, want ErrInvalidPlan", err)
	}
}

func TestRegisterPlanValidatesDelayAndLimits(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)

	if _, err := a.RegisterPlan(impl.PlanSpec{PlanID: "p-0", Key: "k-1", Delay: 0}); !errors.Is(err, impl.ErrInvalidDelay) {
		t.Fatalf("zero delay error = %v, want ErrInvalidDelay", err)
	}
	if _, err := a.RegisterPlan(impl.PlanSpec{PlanID: "p-0", Key: "k-1", Delay: 2 * time.Hour}); !errors.Is(err, impl.ErrDelayTooLong) {
		t.Fatalf("oversized delay error = %v, want ErrDelayTooLong", err)
	}

	perKey := impl.NewEventExpiryArbiter(impl.ExpiryConfig{MaxPerKey: 2, MaxPlans: 10, MaxDelay: time.Hour})
	perKey.SetNow(expiryBase)
	registerPlan(t, perKey, "p-1", "k-1", time.Second)
	registerPlan(t, perKey, "p-2", "k-1", time.Second)
	if _, err := perKey.RegisterPlan(impl.PlanSpec{PlanID: "p-3", Key: "k-1", Delay: time.Second}); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("per-key limit error = %v, want ErrKeyLimit", err)
	}

	global := impl.NewEventExpiryArbiter(impl.ExpiryConfig{MaxPerKey: 10, MaxPlans: 2, MaxDelay: time.Hour})
	global.SetNow(expiryBase)
	registerPlan(t, global, "p-1", "k-1", time.Second)
	registerPlan(t, global, "p-2", "k-2", time.Second)
	if _, err := global.RegisterPlan(impl.PlanSpec{PlanID: "p-3", Key: "k-3", Delay: time.Second}); !errors.Is(err, impl.ErrGlobalLimit) {
		t.Fatalf("global limit error = %v, want ErrGlobalLimit", err)
	}
}

func TestCancelWinsAndBlocksRelease(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", 10*time.Second)

	verdict, err := a.CancelPlan("p-1", 1, "operator canceled")
	if err != nil {
		t.Fatalf("CancelPlan failed: %v", err)
	}
	if verdict.Kind != impl.ArbitrationCancel {
		t.Fatalf("verdict kind = %q, want %q", verdict.Kind, impl.ArbitrationCancel)
	}
	if verdict.Reason != "operator canceled" {
		t.Fatalf("verdict reason = %q", verdict.Reason)
	}
	plan := planStateOf(t, a, "p-1")
	if plan.State != impl.PlanStateCanceled {
		t.Fatalf("plan state = %q, want %q", plan.State, impl.PlanStateCanceled)
	}
	if items := claimReleases(t, a, "k-1", 10); len(items) != 0 {
		t.Fatalf("released items = %v, want none", items)
	}
	if got := a.ReleaseCount(); got != 0 {
		t.Fatalf("release count = %d, want 0", got)
	}

	late, err := a.TriggerExpiry("p-1", 1)
	if !errors.Is(err, impl.ErrAlreadyArbitrated) {
		t.Fatalf("late expiry error = %v, want ErrAlreadyArbitrated", err)
	}
	if late.Kind != impl.ArbitrationCancel {
		t.Fatalf("late expiry verdict = %q, want %q", late.Kind, impl.ArbitrationCancel)
	}
	if state := planStateOf(t, a, "p-1").State; state != impl.PlanStateCanceled {
		t.Fatalf("plan state after late expiry = %q, want %q", state, impl.PlanStateCanceled)
	}
}

func TestExpiryWinsAndBlocksCancel(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", 10*time.Second)

	verdict, err := a.TriggerExpiry("p-1", 1)
	if err != nil {
		t.Fatalf("TriggerExpiry failed: %v", err)
	}
	if verdict.Kind != impl.ArbitrationExpiry {
		t.Fatalf("verdict kind = %q, want %q", verdict.Kind, impl.ArbitrationExpiry)
	}
	plan := planStateOf(t, a, "p-1")
	if plan.State != impl.PlanStatePendingRelease {
		t.Fatalf("plan state = %q, want %q", plan.State, impl.PlanStatePendingRelease)
	}

	late, err := a.CancelPlan("p-1", 1, "too late")
	if !errors.Is(err, impl.ErrAlreadyArbitrated) {
		t.Fatalf("late cancel error = %v, want ErrAlreadyArbitrated", err)
	}
	if late.Kind != impl.ArbitrationExpiry {
		t.Fatalf("late cancel verdict = %q, want %q", late.Kind, impl.ArbitrationExpiry)
	}
	stored, ok := a.PlanVerdict("p-1")
	if !ok || stored.Kind != impl.ArbitrationExpiry {
		t.Fatalf("stored verdict = %+v, want expiry", stored)
	}
	if items := claimReleases(t, a, "k-1", 10); len(items) != 1 {
		t.Fatalf("release items = %v, want one", items)
	}
}

func TestClaimAndConfirmRelease(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", 10*time.Second)
	if _, err := a.TriggerExpiry("p-1", 1); err != nil {
		t.Fatalf("TriggerExpiry failed: %v", err)
	}

	items := claimReleases(t, a, "k-1", 5)
	if len(items) != 1 {
		t.Fatalf("release item count = %d, want 1", len(items))
	}
	if items[0].PlanID != "p-1" || items[0].Seq != 1 {
		t.Fatalf("release item = %+v, want p-1 seq 1", items[0])
	}
	if items[0].ReleaseState != impl.PlanStateClaimed {
		t.Fatalf("release state = %q, want %q", items[0].ReleaseState, impl.PlanStateClaimed)
	}
	if !items[0].ClaimedAt.Equal(expiryBase) {
		t.Fatalf("claimed at = %v, want %v", items[0].ClaimedAt, expiryBase)
	}
	if got := a.ReleaseCount(); got != 0 {
		t.Fatalf("release count after claim = %d, want 0", got)
	}

	plan := confirmRelease(t, a, "p-1")
	if plan.State != impl.PlanStateReleased {
		t.Fatalf("confirmed plan state = %q, want %q", plan.State, impl.PlanStateReleased)
	}
	if !plan.ReleasedAt.Equal(expiryBase) {
		t.Fatalf("released at = %v, want %v", plan.ReleasedAt, expiryBase)
	}
	if got := a.ReleaseCount(); got != 1 {
		t.Fatalf("release count = %d, want 1", got)
	}
	again := confirmRelease(t, a, "p-1")
	if again.State != impl.PlanStateReleased {
		t.Fatalf("repeat confirm state = %q, want %q", again.State, impl.PlanStateReleased)
	}
	if got := a.ReleaseCount(); got != 1 {
		t.Fatalf("release count after repeat = %d, want 1", got)
	}
}

func TestClaimFollowsRegistrationOrderNotDueTime(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", 20*time.Second)
	registerPlan(t, a, "p-2", "k-1", 5*time.Second)
	if _, err := a.TriggerExpiry("p-1", 1); err != nil {
		t.Fatalf("TriggerExpiry(p-1) failed: %v", err)
	}
	if _, err := a.TriggerExpiry("p-2", 1); err != nil {
		t.Fatalf("TriggerExpiry(p-2) failed: %v", err)
	}

	items := claimReleases(t, a, "k-1", 5)
	if len(items) != 2 {
		t.Fatalf("release item count = %d, want 2", len(items))
	}
	if items[0].PlanID != "p-1" || items[1].PlanID != "p-2" {
		t.Fatalf("release order = %q,%q, want p-1,p-2", items[0].PlanID, items[1].PlanID)
	}
	if !items[1].DueAt.Before(items[0].DueAt) {
		t.Fatalf("expected the later plan to be due earlier, got %v and %v", items[0].DueAt, items[1].DueAt)
	}
}

func TestClaimTakesContiguousPrefix(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)
	registerPlan(t, a, "p-2", "k-1", 2*time.Second)
	registerPlan(t, a, "p-3", "k-1", 3*time.Second)
	for _, planID := range []string{"p-1", "p-2", "p-3"} {
		if _, err := a.TriggerExpiry(planID, 1); err != nil {
			t.Fatalf("TriggerExpiry(%q) failed: %v", planID, err)
		}
	}

	first := claimReleases(t, a, "k-1", 2)
	if len(first) != 2 || first[0].PlanID != "p-1" || first[1].PlanID != "p-2" {
		t.Fatalf("first batch = %v, want p-1 and p-2", first)
	}
	if state := planStateOf(t, a, "p-3").State; state != impl.PlanStatePendingRelease {
		t.Fatalf("p-3 state = %q, want %q", state, impl.PlanStatePendingRelease)
	}
	second := claimReleases(t, a, "k-1", 2)
	if len(second) != 1 || second[0].PlanID != "p-3" {
		t.Fatalf("second batch = %v, want p-3", second)
	}
	for _, planID := range []string{"p-1", "p-2", "p-3"} {
		confirmRelease(t, a, planID)
	}
	if got := a.ReleaseCount(); got != 3 {
		t.Fatalf("release count = %d, want 3", got)
	}
}

func TestClaimRejectsBadBatchSizeAndUnknownKey(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)

	if _, err := a.ClaimReleases("k-1", 0); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("zero batch size error = %v, want ErrInvalidClaim", err)
	}
	items, err := a.ClaimReleases("k-missing", 5)
	if err != nil {
		t.Fatalf("unknown key claim failed: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("unknown key items = %v, want none", items)
	}
	if len(claimReleases(t, a, "k-1", 5)) != 0 {
		t.Fatal("unarbitrated plan must not be claimable")
	}
}

func TestConfirmBeforeClaimRejected(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)
	if _, err := a.TriggerExpiry("p-1", 1); err != nil {
		t.Fatalf("TriggerExpiry failed: %v", err)
	}

	if _, err := a.ConfirmRelease("p-1"); !errors.Is(err, impl.ErrNotReleasable) {
		t.Fatalf("confirm before claim error = %v, want ErrNotReleasable", err)
	}
	if state := planStateOf(t, a, "p-1").State; state != impl.PlanStatePendingRelease {
		t.Fatalf("plan state = %q, want %q", state, impl.PlanStatePendingRelease)
	}
	if got := a.ReleaseCount(); got != 0 {
		t.Fatalf("release count = %d, want 0", got)
	}
}

func TestPendingClosureRecoverAndRelease(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)
	registerPlan(t, a, "p-2", "k-1", 2*time.Second)
	for _, planID := range []string{"p-1", "p-2"} {
		if _, err := a.TriggerExpiry(planID, 1); err != nil {
			t.Fatalf("TriggerExpiry(%q) failed: %v", planID, err)
		}
	}
	if items := claimReleases(t, a, "k-1", 1); len(items) != 1 || items[0].PlanID != "p-1" {
		t.Fatalf("claimed items = %v, want p-1", items)
	}

	closure := a.PendingClosure()
	if len(closure) != 2 {
		t.Fatalf("pending closure count = %d, want 2", len(closure))
	}
	if closure[0].PlanID != "p-1" || closure[1].PlanID != "p-2" {
		t.Fatalf("pending closure order = %+v", closure)
	}
	recovered, err := a.RecoverPending()
	if err != nil {
		t.Fatalf("RecoverPending failed: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered count = %d, want 1", recovered)
	}
	if state := planStateOf(t, a, "p-1").State; state != impl.PlanStatePendingRelease {
		t.Fatalf("p-1 state after recover = %q, want %q", state, impl.PlanStatePendingRelease)
	}
	if items := claimReleases(t, a, "k-1", 1); len(items) != 1 || items[0].PlanID != "p-1" {
		t.Fatalf("reclaimed items = %v, want p-1", items)
	}
	confirmRelease(t, a, "p-1")
	if got := a.ReleaseCount(); got != 1 {
		t.Fatalf("release count = %d, want 1", got)
	}
}

func TestExportRestoreKeepsVerdictAndSequence(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)
	registerPlan(t, a, "p-2", "k-1", 2*time.Second)
	if _, err := a.TriggerExpiry("p-1", 1); err != nil {
		t.Fatalf("TriggerExpiry(p-1) failed: %v", err)
	}
	if _, err := a.CancelPlan("p-2", 1, "duplicate"); err != nil {
		t.Fatalf("CancelPlan(p-2) failed: %v", err)
	}

	data, err := a.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newExpiryArbiter()
	restored.SetNow(expiryBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first, ok := restored.PlanVerdict("p-1")
	if !ok || first.Kind != impl.ArbitrationExpiry {
		t.Fatalf("restored p-1 verdict = %+v, want expiry", first)
	}
	second, ok := restored.PlanVerdict("p-2")
	if !ok || second.Kind != impl.ArbitrationCancel {
		t.Fatalf("restored p-2 verdict = %+v, want cancel", second)
	}
	order := restored.SameKeyOrder("k-1")
	if len(order) != 2 || order[0] != "p-1" || order[1] != "p-2" {
		t.Fatalf("restored order = %v, want [p-1 p-2]", order)
	}
	if items := claimReleases(t, restored, "k-1", 5); len(items) != 1 || items[0].PlanID != "p-1" {
		t.Fatalf("restored claim = %v, want p-1", items)
	}
	confirmRelease(t, restored, "p-1")
	if got := restored.ReleaseCount(); got != 1 {
		t.Fatalf("restored release count = %d, want 1", got)
	}
	fresh := registerPlan(t, restored, "p-3", "k-1", 3*time.Second)
	if fresh.Seq != 3 {
		t.Fatalf("new plan seq after restore = %d, want 3", fresh.Seq)
	}
}

func TestRestoreMalformedKeepsPlans(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)

	if err := a.Restore([]byte(`{"plans":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	plan := planStateOf(t, a, "p-1")
	if plan.State != impl.PlanStatePending {
		t.Fatalf("plan state after malformed restore = %q, want %q", plan.State, impl.PlanStatePending)
	}
	if order := a.SameKeyOrder("k-1"); len(order) != 1 {
		t.Fatalf("order after malformed restore = %v, want one plan", order)
	}
}

func TestConcurrentArbitrationSingleWinner(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)

	var wg sync.WaitGroup
	results := make(chan struct {
		kind string
		err  error
	}, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		verdict, err := a.CancelPlan("p-1", 1, "raced")
		results <- struct {
			kind string
			err  error
		}{kind: verdict.Kind, err: err}
	}()
	go func() {
		defer wg.Done()
		verdict, err := a.TriggerExpiry("p-1", 1)
		results <- struct {
			kind string
			err  error
		}{kind: verdict.Kind, err: err}
	}()
	wg.Wait()
	close(results)

	var winner string
	successes := 0
	losers := 0
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			winner = result.kind
		case errors.Is(result.err, impl.ErrAlreadyArbitrated):
			losers++
		default:
			t.Fatalf("unexpected arbitration error: %v", result.err)
		}
	}
	if successes != 1 || losers != 1 {
		t.Fatalf("arbitration successes=%d losers=%d, want 1 and 1", successes, losers)
	}
	if winner != impl.ArbitrationCancel && winner != impl.ArbitrationExpiry {
		t.Fatalf("winner kind = %q", winner)
	}
	stored, ok := a.PlanVerdict("p-1")
	if !ok || stored.Kind != winner {
		t.Fatalf("stored verdict = %+v, want %q", stored.Kind, winner)
	}
	if got := a.ReleaseCount(); got != 0 {
		t.Fatalf("release count = %d, want 0", got)
	}
}

func TestUnknownPlanOperations(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)

	if _, err := a.CancelPlan("p-missing", 1, "x"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("cancel unknown error = %v, want ErrPlanNotFound", err)
	}
	if _, err := a.TriggerExpiry("p-missing", 1); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("expiry unknown error = %v, want ErrPlanNotFound", err)
	}
	if _, err := a.ConfirmRelease("p-missing"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("confirm unknown error = %v, want ErrPlanNotFound", err)
	}
	if _, ok := a.PlanVerdict("p-missing"); ok {
		t.Fatal("PlanVerdict on unknown plan = found")
	}
	if order := a.SameKeyOrder("k-missing"); len(order) != 0 {
		t.Fatalf("unknown key order = %v, want empty", order)
	}
	if closure := a.PendingClosure(); len(closure) != 0 {
		t.Fatalf("empty arbiter closure = %v, want empty", closure)
	}
}

func TestCancellationDoesNotConsumeSequence(t *testing.T) {
	a := newExpiryArbiter()
	a.SetNow(expiryBase)
	registerPlan(t, a, "p-1", "k-1", time.Second)
	registerPlan(t, a, "p-2", "k-1", 2*time.Second)
	if _, err := a.CancelPlan("p-1", 1, "withdrawn"); err != nil {
		t.Fatalf("CancelPlan(p-1) failed: %v", err)
	}
	third := registerPlan(t, a, "p-3", "k-1", 3*time.Second)
	if third.Seq != 3 {
		t.Fatalf("sequence after cancel = %d, want 3", third.Seq)
	}
	order := a.SameKeyOrder("k-1")
	if len(order) != 3 || order[0] != "p-1" || order[1] != "p-2" || order[2] != "p-3" {
		t.Fatalf("same key order = %v, want [p-1 p-2 p-3]", order)
	}
	if items := claimReleases(t, a, "k-1", 5); len(items) != 0 {
		t.Fatalf("claim with no arbitrated release = %v, want none", items)
	}
}
