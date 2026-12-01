package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-01"
)

var eventBase = time.Date(2026, 4, 13, 10, 0, 0, 0, time.UTC)

func newVerifier(t *testing.T, staging int) *impl.EventSubscriptionVerifier {
	t.Helper()
	return impl.NewEventSubscriptionVerifier(impl.SubscriptionConfig{
		MaxSubscriptionsPerTenant: 3,
		MaxConditions:             2,
		StagingCapacity:           staging,
		ChallengeTTL:              24 * time.Hour,
	})
}

func mustCreateSubscription(t *testing.T, v *impl.EventSubscriptionVerifier, id, tenant string) impl.Subscription {
	t.Helper()
	sub, err := v.CreateSubscription(impl.SubscriptionSpec{
		ID:       id,
		TenantID: tenant,
		Endpoint: "https://hooks.example.com/" + id,
	})
	if err != nil {
		t.Fatalf("CreateSubscription(%q) error: %v", id, err)
	}
	return sub
}

func mustActivateSubscription(t *testing.T, v *impl.EventSubscriptionVerifier, id string) impl.Subscription {
	t.Helper()
	challenge, err := v.InitiateVerification(id)
	if err != nil {
		t.Fatalf("InitiateVerification(%q) error: %v", id, err)
	}
	sub, err := v.SubmitVerification(id, challenge.Revision, challenge.ID, true)
	if err != nil {
		t.Fatalf("SubmitVerification(%q) error: %v", id, err)
	}
	return sub
}

func TestCreateSubscriptionStartsPending(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	sub := mustCreateSubscription(t, v, "sub-1", "tenant-a")
	if sub.State != impl.SubStatePendingVerification {
		t.Fatalf("new subscription state = %q, want %q", sub.State, impl.SubStatePendingVerification)
	}
	if sub.Revision != 1 || sub.ActiveRevision != 0 {
		t.Fatalf("new subscription revision=%d active=%d, want 1/0", sub.Revision, sub.ActiveRevision)
	}
	if _, err := v.CreateSubscription(impl.SubscriptionSpec{ID: "sub-1", TenantID: "tenant-a", Endpoint: "https://hooks.example.com/dup"}); !errors.Is(err, impl.ErrSubscriptionExists) {
		t.Fatalf("duplicate create error = %v, want %v", err, impl.ErrSubscriptionExists)
	}
}

func TestTenantSubscriptionLimit(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustCreateSubscription(t, v, "sub-2", "tenant-a")
	mustCreateSubscription(t, v, "sub-3", "tenant-a")
	if _, err := v.CreateSubscription(impl.SubscriptionSpec{ID: "sub-4", TenantID: "tenant-a", Endpoint: "https://hooks.example.com/sub-4"}); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("fourth subscription error = %v, want %v", err, impl.ErrTenantLimit)
	}
}

func TestInitiateVerificationBindsRevision(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	challenge, err := v.InitiateVerification("sub-1")
	if err != nil {
		t.Fatalf("InitiateVerification error: %v", err)
	}
	if challenge.Revision != 1 {
		t.Fatalf("challenge revision = %d, want 1", challenge.Revision)
	}
	if challenge.ID == "" {
		t.Fatalf("challenge id is empty")
	}
	if want := eventBase.Add(24 * time.Hour); !challenge.ExpiresAt.Equal(want) {
		t.Fatalf("challenge expiry = %v, want %v", challenge.ExpiresAt, want)
	}
	sub, ok := v.SubscriptionState("sub-1")
	if !ok || sub.State != impl.SubStateVerifying {
		t.Fatalf("subscription after initiate = %+v ok=%v, want state %q", sub, ok, impl.SubStateVerifying)
	}
	revisions := v.Revisions("sub-1")
	if len(revisions) != 1 || revisions[0].State != impl.RevisionStateCandidate {
		t.Fatalf("revisions after initiate = %+v, want one candidate", revisions)
	}
}

func TestSubmitVerificationActivatesRevision(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	sub := mustActivateSubscription(t, v, "sub-1")
	if sub.State != impl.SubStateActive {
		t.Fatalf("subscription state after verification = %q, want %q", sub.State, impl.SubStateActive)
	}
	if sub.ActiveRevision != 1 {
		t.Fatalf("active revision = %d, want 1", sub.ActiveRevision)
	}
	revisions := v.Revisions("sub-1")
	if len(revisions) != 1 || revisions[0].State != impl.RevisionStateActive {
		t.Fatalf("revision records = %+v, want one active revision", revisions)
	}
}

func TestStaleRevisionSubmissionRejected(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	if _, err := v.UpdateFilter("sub-1", 1, []string{"plan=pro"}); err != nil {
		t.Fatalf("UpdateFilter error: %v", err)
	}
	challenge, err := v.InitiateVerification("sub-1")
	if err != nil {
		t.Fatalf("InitiateVerification error: %v", err)
	}
	if challenge.Revision != 2 {
		t.Fatalf("challenge revision = %d, want 2", challenge.Revision)
	}
	if _, err := v.SubmitVerification("sub-1", 1, challenge.ID, true); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("stale revision submit error = %v, want %v", err, impl.ErrChallengeInvalid)
	}
	sub, ok := v.SubscriptionState("sub-1")
	if !ok || sub.State == impl.SubStateActive || sub.ActiveRevision != 0 {
		t.Fatalf("subscription after stale submit = %+v ok=%v, want not active and no watermark", sub, ok)
	}
}

func TestUpdateFilterInvalidatesPreviousChallenge(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	old, err := v.InitiateVerification("sub-1")
	if err != nil {
		t.Fatalf("InitiateVerification error: %v", err)
	}
	updated, err := v.UpdateFilter("sub-1", 1, []string{"region=us"})
	if err != nil {
		t.Fatalf("UpdateFilter error: %v", err)
	}
	if updated.Revision != 2 || updated.State != impl.SubStatePendingVerification {
		t.Fatalf("updated subscription revision=%d state=%q, want 2/pending_verification", updated.Revision, updated.State)
	}
	if _, err := v.SubmitVerification("sub-1", old.Revision, old.ID, true); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("old challenge submit error = %v, want %v", err, impl.ErrChallengeInvalid)
	}
	if got := len(v.Revisions("sub-1")); got != 2 {
		t.Fatalf("revision record count = %d, want 2", got)
	}
}

func TestPauseStagesAndResumeReplaysInOrder(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustActivateSubscription(t, v, "sub-1")

	if _, err := v.Pause("sub-1", 1); err != nil {
		t.Fatalf("Pause error: %v", err)
	}
	for i := 1; i <= 3; i++ {
		decision, err := v.Deliver("sub-1", impl.Event{ID: "evt-" + string(rune('0'+i)), Seq: int64(i)})
		if err != nil {
			t.Fatalf("Deliver event %d error: %v", i, err)
		}
		if decision.Delivered || !decision.Staged {
			t.Fatalf("decision while paused = %+v, want not delivered and staged", decision)
		}
		if decision.Revision != 1 {
			t.Fatalf("decision revision while paused = %d, want 1", decision.Revision)
		}
	}
	if got := len(v.StagedEvents("sub-1")); got != 3 {
		t.Fatalf("staged event count = %d, want 3", got)
	}

	result, err := v.Resume("sub-1", 1)
	if err != nil {
		t.Fatalf("Resume error: %v", err)
	}
	if result.Subscription.State != impl.SubStateActive {
		t.Fatalf("subscription state after resume = %q, want %q", result.Subscription.State, impl.SubStateActive)
	}
	if len(result.Replayed) != 3 {
		t.Fatalf("replayed event count = %d, want 3", len(result.Replayed))
	}
	for i, ev := range result.Replayed {
		if ev.Seq != int64(i+1) {
			t.Fatalf("replayed event %d seq = %d, want %d", i, ev.Seq, i+1)
		}
	}
	if got := len(v.StagedEvents("sub-1")); got != 0 {
		t.Fatalf("staged event count after resume = %d, want 0", got)
	}
	decision, err := v.Deliver("sub-1", impl.Event{ID: "evt-4", Seq: 4})
	if err != nil {
		t.Fatalf("Deliver after resume error: %v", err)
	}
	if !decision.Delivered || decision.Revision != 1 {
		t.Fatalf("decision after resume = %+v, want delivered at revision 1", decision)
	}
}

func TestStagingOverflowDropsOldestAndCountsSkip(t *testing.T) {
	v := newVerifier(t, 3)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustActivateSubscription(t, v, "sub-1")
	if _, err := v.Pause("sub-1", 1); err != nil {
		t.Fatalf("Pause error: %v", err)
	}
	for i := 1; i <= 4; i++ {
		if _, err := v.Deliver("sub-1", impl.Event{ID: "evt", Seq: int64(i)}); err != nil {
			t.Fatalf("Deliver event %d error: %v", i, err)
		}
	}
	staged := v.StagedEvents("sub-1")
	if len(staged) != 3 {
		t.Fatalf("staged event count = %d, want 3", len(staged))
	}
	want := []int64{2, 3, 4}
	for i, ev := range staged {
		if ev.Seq != want[i] {
			t.Fatalf("staged[%d].Seq = %d, want %d", i, ev.Seq, want[i])
		}
	}
	if got := v.SkipCount("sub-1"); got != 1 {
		t.Fatalf("skip count = %d, want 1", got)
	}
}

func TestFailedVerificationKeepsPending(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	challenge, err := v.InitiateVerification("sub-1")
	if err != nil {
		t.Fatalf("InitiateVerification error: %v", err)
	}
	if _, err := v.SubmitVerification("sub-1", 1, challenge.ID, false); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("failed verification error = %v, want %v", err, impl.ErrVerificationFailed)
	}
	sub, ok := v.SubscriptionState("sub-1")
	if !ok || sub.State != impl.SubStatePendingVerification || sub.ActiveRevision != 0 {
		t.Fatalf("subscription after failed verification = %+v ok=%v, want pending with no watermark", sub, ok)
	}
	if _, err := v.SubmitVerification("sub-1", 1, challenge.ID, true); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("reused failed challenge error = %v, want %v", err, impl.ErrChallengeInvalid)
	}
}

func TestChallengeIsSingleUse(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	challenge, err := v.InitiateVerification("sub-1")
	if err != nil {
		t.Fatalf("InitiateVerification error: %v", err)
	}
	if _, err := v.SubmitVerification("sub-1", 1, challenge.ID, true); err != nil {
		t.Fatalf("first submit error: %v", err)
	}
	if _, err := v.SubmitVerification("sub-1", 1, challenge.ID, true); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("second submit error = %v, want %v", err, impl.ErrChallengeInvalid)
	}
	sub, _ := v.SubscriptionState("sub-1")
	if sub.State != impl.SubStateActive {
		t.Fatalf("subscription state after replay = %q, want %q", sub.State, impl.SubStateActive)
	}
}

func TestArchiveIsTerminal(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustActivateSubscription(t, v, "sub-1")

	archived, err := v.Archive("sub-1")
	if err != nil {
		t.Fatalf("Archive error: %v", err)
	}
	if archived.State != impl.SubStateArchived {
		t.Fatalf("archived state = %q, want %q", archived.State, impl.SubStateArchived)
	}
	if _, err := v.InitiateVerification("sub-1"); !errors.Is(err, impl.ErrArchived) {
		t.Fatalf("verify after archive error = %v, want %v", err, impl.ErrArchived)
	}
	if _, err := v.UpdateFilter("sub-1", 1, []string{"region=us"}); !errors.Is(err, impl.ErrArchived) {
		t.Fatalf("update after archive error = %v, want %v", err, impl.ErrArchived)
	}
}

func TestPauseResumeRevisionChecks(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustActivateSubscription(t, v, "sub-1")

	if _, err := v.Pause("sub-1", 9); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale pause error = %v, want %v", err, impl.ErrRevisionStale)
	}
	if _, err := v.Pause("sub-1", 1); err != nil {
		t.Fatalf("Pause error: %v", err)
	}
	if _, err := v.Pause("sub-1", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("double pause error = %v, want %v", err, impl.ErrStateConflict)
	}
	if _, err := v.Resume("sub-1", 9); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale resume error = %v, want %v", err, impl.ErrRevisionStale)
	}
	sub, err := v.Resume("sub-1", 1)
	if err != nil {
		t.Fatalf("Resume error: %v", err)
	}
	if sub.Subscription.State != impl.SubStateActive {
		t.Fatalf("state after resume = %q, want %q", sub.Subscription.State, impl.SubStateActive)
	}
}

func TestConcurrentFilterUpdateSingleWinner(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")

	const workers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	stale := 0
	other := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := v.UpdateFilter("sub-1", 1, []string{"shard=" + string(rune('a'+n))})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrRevisionStale):
				stale++
			default:
				other++
			}
		}(i)
	}
	wg.Wait()

	if successes != 1 || stale != workers-1 || other != 0 {
		t.Fatalf("concurrent update outcomes: success=%d stale=%d other=%d, want 1/%d/0", successes, stale, other, workers-1)
	}
	sub, ok := v.SubscriptionState("sub-1")
	if !ok || sub.Revision != 2 || sub.State != impl.SubStatePendingVerification {
		t.Fatalf("subscription after concurrent update = %+v ok=%v, want revision 2 pending", sub, ok)
	}
}

func TestSnapshotRestoreKeepsStagingAndWatermark(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	mustActivateSubscription(t, v, "sub-1")
	if _, err := v.Pause("sub-1", 1); err != nil {
		t.Fatalf("Pause error: %v", err)
	}
	for i := 1; i <= 2; i++ {
		if _, err := v.Deliver("sub-1", impl.Event{ID: "evt", Seq: int64(i)}); err != nil {
			t.Fatalf("Deliver error: %v", err)
		}
	}

	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	restored := newVerifier(t, 500)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	sub, ok := restored.SubscriptionState("sub-1")
	if !ok || sub.State != impl.SubStatePaused || sub.ActiveRevision != 1 {
		t.Fatalf("restored subscription = %+v ok=%v, want paused with watermark 1", sub, ok)
	}
	staged := restored.StagedEvents("sub-1")
	if len(staged) != 2 || staged[0].Seq != 1 || staged[1].Seq != 2 {
		t.Fatalf("restored staged events = %+v, want seq 1 then 2", staged)
	}
	if got := restored.SkipCount("sub-1"); got != 0 {
		t.Fatalf("restored skip count = %d, want 0", got)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	v := newVerifier(t, 500)
	v.SetNow(eventBase)
	mustCreateSubscription(t, v, "sub-1", "tenant-a")
	if _, err := v.Snapshot(); err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	if err := v.Restore([]byte("not-a-subscription-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore corrupt error = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if sub, ok := v.SubscriptionState("sub-1"); !ok || sub.State != impl.SubStatePendingVerification {
		t.Fatalf("subscription after rejected restore = %+v ok=%v, want pending", sub, ok)
	}
}
