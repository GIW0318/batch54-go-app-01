package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-09"
)

func newAgingQueue() *impl.JobPriorityAgingQueue {
	return impl.NewJobPriorityAgingQueue(impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: 30 * time.Second,
		MaxPriority:     9,
		MaxPromoted:     2,
		MaxJobs:         8,
	})
}

func mustEnqueue(t *testing.T, q *impl.JobPriorityAgingQueue, id string, base int) impl.AgingEntry {
	t.Helper()
	entry, err := q.Enqueue(id, base)
	if err != nil {
		t.Fatalf("Enqueue(%q, %d) failed: %v", id, base, err)
	}
	return entry
}

func mustStart(t *testing.T, q *impl.JobPriorityAgingQueue, id string) impl.AgingEntry {
	t.Helper()
	entry, err := q.Start(id)
	if err != nil {
		t.Fatalf("Start(%q) failed: %v", id, err)
	}
	return entry
}

func TestEnqueueValidations(t *testing.T) {
	q := newAgingQueue()

	entry := mustEnqueue(t, q, "job-a", 3)
	if entry.State != impl.JobStateQueued {
		t.Fatalf("new entry state = %q, want %q", entry.State, impl.JobStateQueued)
	}
	if entry.BasePriority != 3 || entry.EffectivePriority != 3 {
		t.Fatalf("new entry priorities = %d/%d, want 3/3", entry.BasePriority, entry.EffectivePriority)
	}
	if _, err := q.Enqueue("  ", 1); !errors.Is(err, impl.ErrInvalidJobID) {
		t.Fatalf("blank job error = %v, want ErrInvalidJobID", err)
	}
	if _, err := q.Enqueue("job-a", 1); !errors.Is(err, impl.ErrJobExists) {
		t.Fatalf("duplicate job error = %v, want ErrJobExists", err)
	}
	if _, err := q.Enqueue("job-negative", -1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("negative priority error = %v, want ErrInvalidPriority", err)
	}
	if _, err := q.Enqueue("job-high", 10); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("high priority error = %v, want ErrInvalidPriority", err)
	}
}

func TestJobLimitAndPending(t *testing.T) {
	q := impl.NewJobPriorityAgingQueue(impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: time.Hour,
		MaxPriority:     9,
		MaxPromoted:     1,
		MaxJobs:         2,
	})
	mustEnqueue(t, q, "job-a", 1)
	mustEnqueue(t, q, "job-b", 2)

	if _, err := q.Enqueue("job-c", 3); !errors.Is(err, impl.ErrJobLimit) {
		t.Fatalf("third job error = %v, want ErrJobLimit", err)
	}
	if got := q.Pending(); got != 2 {
		t.Fatalf("pending count = %d, want 2", got)
	}
}

func TestAdvanceRejectsBackwardsClock(t *testing.T) {
	q := newAgingQueue()
	if err := q.Advance(5 * time.Second); err != nil {
		t.Fatalf("Advance(5s) failed: %v", err)
	}
	if err := q.Advance(-time.Second); !errors.Is(err, impl.ErrClockBackwards) {
		t.Fatalf("backwards Advance error = %v, want ErrClockBackwards", err)
	}
	if got := q.Clock(); got != 5*time.Second {
		t.Fatalf("clock after rejected advance = %v, want 5s", got)
	}
}

func TestAgingTiersGrowWithClock(t *testing.T) {
	q := impl.NewJobPriorityAgingQueue(impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: 100 * time.Second,
		MaxPriority:     9,
		MaxPromoted:     2,
		MaxJobs:         8,
	})
	mustEnqueue(t, q, "job-a", 3)

	if err := q.Advance(25 * time.Second); err != nil {
		t.Fatalf("Advance(25s) failed: %v", err)
	}
	got, err := q.EffectivePriority("job-a")
	if err != nil {
		t.Fatalf("EffectivePriority failed: %v", err)
	}
	if got != 5 {
		t.Fatalf("effective priority after 25s = %d, want 5", got)
	}

	if err := q.Advance(15 * time.Second); err != nil {
		t.Fatalf("Advance(15s) failed: %v", err)
	}
	got, err = q.EffectivePriority("job-a")
	if err != nil {
		t.Fatalf("EffectivePriority failed: %v", err)
	}
	if got != 7 {
		t.Fatalf("effective priority after 40s = %d, want 7", got)
	}

	if err := q.Advance(60 * time.Second); err != nil {
		t.Fatalf("Advance(60s) failed: %v", err)
	}
	got, err = q.EffectivePriority("job-a")
	if err != nil {
		t.Fatalf("EffectivePriority failed: %v", err)
	}
	if got != 9 {
		t.Fatalf("effective priority after starvation = %d, want 9", got)
	}
}

func TestRepeatedHeadDoesNotAge(t *testing.T) {
	q := impl.NewJobPriorityAgingQueue(impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: 100 * time.Second,
		MaxPriority:     9,
		MaxPromoted:     2,
		MaxJobs:         8,
	})
	mustEnqueue(t, q, "job-a", 1)
	if err := q.Advance(9 * time.Second); err != nil {
		t.Fatalf("Advance(9s) failed: %v", err)
	}

	for i := 0; i < 3; i++ {
		head, err := q.Head()
		if err != nil {
			t.Fatalf("Head attempt %d failed: %v", i, err)
		}
		if head.EffectivePriority != 1 {
			t.Fatalf("Head attempt %d effective priority = %d, want 1", i, head.EffectivePriority)
		}
	}
	if got := q.Clock(); got != 9*time.Second {
		t.Fatalf("clock after three Head calls = %v, want 9s", got)
	}
	if err := q.Advance(time.Second); err != nil {
		t.Fatalf("Advance(1s) failed: %v", err)
	}
	got, err := q.EffectivePriority("job-a")
	if err != nil {
		t.Fatalf("EffectivePriority failed: %v", err)
	}
	if got != 2 {
		t.Fatalf("effective priority after one tier = %d, want 2", got)
	}
}

func TestStarvationPromotionToTop(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-low", 1)
	if err := q.Advance(30 * time.Second); err != nil {
		t.Fatalf("Advance(30s) failed: %v", err)
	}
	mustEnqueue(t, q, "job-high", 8)

	low, ok := q.EntryState("job-low")
	if !ok {
		t.Fatal("job-low missing from queue")
	}
	if !low.Promoted {
		t.Fatal("job-low must be promoted after passing the starvation limit")
	}
	if low.PromotionSource != impl.PromotionSourceStarvation {
		t.Fatalf("promotion source = %q, want %q", low.PromotionSource, impl.PromotionSourceStarvation)
	}
	if low.EffectivePriority != 9 {
		t.Fatalf("starving entry effective priority = %d, want 9", low.EffectivePriority)
	}

	head, err := q.Head()
	if err != nil {
		t.Fatalf("Head failed: %v", err)
	}
	if head.JobID != "job-low" {
		t.Fatalf("head job = %q, want job-low", head.JobID)
	}
}

func TestStarvingReportAndQueueState(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-low", 1)

	if got := q.QueueState(); got != impl.QueueStateNormal {
		t.Fatalf("initial queue state = %q, want %q", got, impl.QueueStateNormal)
	}
	if err := q.Advance(20 * time.Second); err != nil {
		t.Fatalf("Advance(20s) failed: %v", err)
	}
	mustEnqueue(t, q, "job-high", 8)
	if got := q.QueueState(); got != impl.QueueStateAtRisk {
		t.Fatalf("queue state at 20s = %q, want %q", got, impl.QueueStateAtRisk)
	}
	if starving := q.Starving(); len(starving) != 0 {
		t.Fatalf("starving at 20s = %v, want empty", starving)
	}
	if err := q.Advance(10 * time.Second); err != nil {
		t.Fatalf("Advance(10s) failed: %v", err)
	}
	starving := q.Starving()
	if len(starving) != 1 || starving[0] != "job-low" {
		t.Fatalf("starving at 30s = %v, want [job-low]", starving)
	}
	if got := q.QueueState(); got != impl.QueueStateForced {
		t.Fatalf("queue state at 30s = %q, want %q", got, impl.QueueStateForced)
	}
}

func TestStartRestoresBasePriority(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-low", 2)
	if err := q.Advance(30 * time.Second); err != nil {
		t.Fatalf("Advance(30s) failed: %v", err)
	}
	promoted, ok := q.EntryState("job-low")
	if !ok || !promoted.Promoted {
		t.Fatalf("job-low not promoted before Start: %+v", promoted)
	}

	started := mustStart(t, q, "job-low")
	if started.State != impl.JobStateRunning {
		t.Fatalf("started state = %q, want %q", started.State, impl.JobStateRunning)
	}
	if started.Promoted {
		t.Fatal("temporary promotion must be cleared when the job starts")
	}
	if started.EffectivePriority != 2 {
		t.Fatalf("started effective priority = %d, want base priority 2", started.EffectivePriority)
	}
	if started.PromotionSource != impl.PromotionSourceStarvation {
		t.Fatalf("started promotion source = %q, want %q", started.PromotionSource, impl.PromotionSourceStarvation)
	}
	if got := q.Pending(); got != 0 {
		t.Fatalf("pending after Start = %d, want 0", got)
	}
}

func TestManualPromotionQuota(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-a", 1)
	mustEnqueue(t, q, "job-b", 2)
	mustEnqueue(t, q, "job-c", 3)

	first, err := q.Promote("job-a")
	if err != nil {
		t.Fatalf("Promote(job-a) failed: %v", err)
	}
	if !first.Promoted || first.PromotionSource != impl.PromotionSourceManual {
		t.Fatalf("manual promotion record = %+v, want promoted from manual source", first)
	}
	if first.EffectivePriority != 9 {
		t.Fatalf("manual promotion effective priority = %d, want 9", first.EffectivePriority)
	}
	if _, err := q.Promote("job-b"); err != nil {
		t.Fatalf("Promote(job-b) failed: %v", err)
	}
	if _, err := q.Promote("job-c"); !errors.Is(err, impl.ErrPromotionLimit) {
		t.Fatalf("third promotion error = %v, want ErrPromotionLimit", err)
	}
}

func TestStartStateConflicts(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-a", 1)
	mustStart(t, q, "job-a")

	if _, err := q.Start("job-a"); !errors.Is(err, impl.ErrJobState) {
		t.Fatalf("second Start error = %v, want ErrJobState", err)
	}
	if _, err := q.Start("job-unknown"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("Start unknown error = %v, want ErrJobNotFound", err)
	}
}

func TestCompleteAndCancel(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-a", 2)
	mustEnqueue(t, q, "job-b", 1)
	mustStart(t, q, "job-a")

	done, err := q.Complete("job-a")
	if err != nil {
		t.Fatalf("Complete(job-a) failed: %v", err)
	}
	if done.State != impl.JobStateDone {
		t.Fatalf("completed state = %q, want %q", done.State, impl.JobStateDone)
	}
	if _, err := q.Complete("job-b"); !errors.Is(err, impl.ErrJobState) {
		t.Fatalf("Complete queued job error = %v, want ErrJobState", err)
	}
	canceled, err := q.Cancel("job-b")
	if err != nil {
		t.Fatalf("Cancel(job-b) failed: %v", err)
	}
	if canceled.State != impl.JobStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.JobStateCanceled)
	}
	if got := q.Pending(); got != 0 {
		t.Fatalf("pending after completion and cancellation = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesWait(t *testing.T) {
	cfg := impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: 100 * time.Second,
		MaxPriority:     9,
		MaxPromoted:     2,
		MaxJobs:         8,
	}
	q := impl.NewJobPriorityAgingQueue(cfg)
	mustEnqueue(t, q, "job-a", 1)
	if err := q.Advance(20 * time.Second); err != nil {
		t.Fatalf("Advance(20s) failed: %v", err)
	}
	payload, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("snapshot payload is empty")
	}

	restored := impl.NewJobPriorityAgingQueue(cfg)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Clock(); got != 20*time.Second {
		t.Fatalf("restored clock = %v, want 20s", got)
	}
	entry, ok := restored.EntryState("job-a")
	if !ok {
		t.Fatal("job-a missing after Restore")
	}
	if entry.Waited != 20*time.Second {
		t.Fatalf("restored waited = %v, want 20s", entry.Waited)
	}
	got, err := restored.EffectivePriority("job-a")
	if err != nil {
		t.Fatalf("EffectivePriority after Restore failed: %v", err)
	}
	if got != 3 {
		t.Fatalf("restored effective priority = %d, want 3", got)
	}
}

func TestRestoreRejectsBadData(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-a", 2)

	if err := q.Restore([]byte("not-a-queue-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	entry, ok := q.EntryState("job-a")
	if !ok {
		t.Fatal("existing entry lost after rejected Restore")
	}
	if entry.BasePriority != 2 {
		t.Fatalf("existing entry priority = %d, want 2", entry.BasePriority)
	}
}

func TestHeadOrderByEffectivePriority(t *testing.T) {
	q := impl.NewJobPriorityAgingQueue(impl.AgingConfig{
		TierSize:        10 * time.Second,
		StarvationLimit: 100 * time.Second,
		MaxPriority:     9,
		MaxPromoted:     2,
		MaxJobs:         8,
	})
	mustEnqueue(t, q, "job-low", 2)
	if err := q.Advance(40 * time.Second); err != nil {
		t.Fatalf("Advance(40s) failed: %v", err)
	}
	mustEnqueue(t, q, "job-high", 5)

	head, err := q.Head()
	if err != nil {
		t.Fatalf("aged Head failed: %v", err)
	}
	if head.JobID != "job-low" {
		t.Fatalf("aged head = %q, want job-low", head.JobID)
	}
	if head.EffectivePriority != 6 {
		t.Fatalf("aged head effective priority = %d, want 6", head.EffectivePriority)
	}
}

func TestEntryStateAndPendingAfterCancel(t *testing.T) {
	q := newAgingQueue()
	mustEnqueue(t, q, "job-a", 4)

	canceled, err := q.Cancel("job-a")
	if err != nil {
		t.Fatalf("Cancel(job-a) failed: %v", err)
	}
	if canceled.State != impl.JobStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.JobStateCanceled)
	}
	entry, ok := q.EntryState("job-a")
	if !ok {
		t.Fatal("canceled entry no longer queryable")
	}
	if entry.State != impl.JobStateCanceled {
		t.Fatalf("queried state = %q, want %q", entry.State, impl.JobStateCanceled)
	}
	if _, err := q.Cancel("job-unknown"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("Cancel unknown error = %v, want ErrJobNotFound", err)
	}
	if got := q.Pending(); got != 0 {
		t.Fatalf("pending after cancellation = %d, want 0", got)
	}
}
