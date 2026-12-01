package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-05"
)

var jobBaseTime = time.Date(2026, 4, 6, 1, 0, 0, 0, time.UTC)

func newFanIn() *impl.JobQuorumFanIn {
	return impl.NewJobQuorumFanIn(impl.QuorumConfig{
		Quorum:    2,
		Deadline:  30 * time.Minute,
		MaxShards: 4,
	})
}

func openFanInSet(t *testing.T, j *impl.JobQuorumFanIn, setID string, shards []string) impl.FanInSet {
	t.Helper()
	set, err := j.OpenSet(setID, shards)
	if err != nil {
		t.Fatalf("OpenSet(%q, %v) failed: %v", setID, shards, err)
	}
	return set
}

func reportFanInShard(t *testing.T, j *impl.JobQuorumFanIn, setID, shardID string, success bool) impl.ShardOutcome {
	t.Helper()
	outcome, err := j.ReportShard(setID, shardID, impl.ShardReport{Success: success})
	if err != nil {
		t.Fatalf("ReportShard(%q,%q,%v) failed: %v", setID, shardID, success, err)
	}
	return outcome
}

func TestOpenSetStartsCollecting(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)

	set := openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})
	if set.State != impl.SetStateCollecting {
		t.Fatalf("new set state = %q, want %q", set.State, impl.SetStateCollecting)
	}
	if set.Quorum != 2 {
		t.Fatalf("set quorum = %d, want 2", set.Quorum)
	}
	if set.ShardCount != 3 {
		t.Fatalf("set shard count = %d, want 3", set.ShardCount)
	}
	if set.SuccessCount != 0 {
		t.Fatalf("set success count = %d, want 0", set.SuccessCount)
	}
	if !set.OpenedAt.Equal(jobBaseTime) {
		t.Fatalf("set open time = %v, want %v", set.OpenedAt, jobBaseTime)
	}
	if !set.Deadline.Equal(jobBaseTime.Add(30 * time.Minute)) {
		t.Fatalf("set deadline = %v, want %v", set.Deadline, jobBaseTime.Add(30*time.Minute))
	}
	if got := j.OpenSets(); got != 1 {
		t.Fatalf("OpenSets = %d, want 1", got)
	}
	if _, err := j.OpenSet("set-1", []string{"shard-a"}); !errors.Is(err, impl.ErrSetExists) {
		t.Fatalf("duplicate OpenSet error = %v, want ErrSetExists", err)
	}
	if _, err := j.OpenSet("  ", []string{"shard-a"}); !errors.Is(err, impl.ErrInvalidSetID) {
		t.Fatalf("blank OpenSet error = %v, want ErrInvalidSetID", err)
	}
}

func TestOpenSetValidatesShardList(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)

	if _, err := j.OpenSet("set-empty", nil); !errors.Is(err, impl.ErrNoShards) {
		t.Fatalf("empty shard list error = %v, want ErrNoShards", err)
	}
	if _, err := j.OpenSet("set-blank", []string{"shard-a", " "}); !errors.Is(err, impl.ErrInvalidShardID) {
		t.Fatalf("blank shard id error = %v, want ErrInvalidShardID", err)
	}
	if _, err := j.OpenSet("set-duplicate", []string{"shard-a", "shard-a"}); !errors.Is(err, impl.ErrDuplicateShard) {
		t.Fatalf("duplicate shard error = %v, want ErrDuplicateShard", err)
	}
	if _, err := j.OpenSet("set-over", []string{"a", "b", "c", "d", "e"}); !errors.Is(err, impl.ErrShardLimit) {
		t.Fatalf("oversized shard list error = %v, want ErrShardLimit", err)
	}
	if _, ok := j.SetState("set-over"); ok {
		t.Fatal("rejected set was registered")
	}
}

func TestReportSuccessCountsShardOnce(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})

	outcome := reportFanInShard(t, j, "set-1", "shard-a", true)
	if outcome.State != impl.ShardStateSucceeded {
		t.Fatalf("shard outcome state = %q, want %q", outcome.State, impl.ShardStateSucceeded)
	}
	if !outcome.ReportedAt.Equal(jobBaseTime) {
		t.Fatalf("shard report time = %v, want %v", outcome.ReportedAt, jobBaseTime)
	}
	reportFanInShard(t, j, "set-1", "shard-a", true)

	count, err := j.QuorumCount("set-1")
	if err != nil {
		t.Fatalf("QuorumCount failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("QuorumCount = %d, want 1", count)
	}
	results, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("Results length = %d, want 1", len(results))
	}
	if _, err := j.ReportShard("set-1", "shard-x", impl.ShardReport{Success: true}); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("unknown shard error = %v, want ErrShardUnknown", err)
	}
	if _, err := j.ReportShard("set-x", "shard-a", impl.ShardReport{Success: true}); !errors.Is(err, impl.ErrSetNotFound) {
		t.Fatalf("unknown set error = %v, want ErrSetNotFound", err)
	}
}

func TestReportFailureDoesNotReachQuorum(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})

	failed := reportFanInShard(t, j, "set-1", "shard-a", false)
	if failed.State != impl.ShardStateFailed {
		t.Fatalf("failed shard state = %q, want %q", failed.State, impl.ShardStateFailed)
	}
	reportFanInShard(t, j, "set-1", "shard-b", false)

	count, err := j.QuorumCount("set-1")
	if err != nil {
		t.Fatalf("QuorumCount failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("QuorumCount after failures = %d, want 0", count)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateCollecting {
		t.Fatalf("set after failures = %+v, want collecting", set)
	}
	if _, err := j.TryFinalize("set-1"); !errors.Is(err, impl.ErrQuorumNotReached) {
		t.Fatalf("TryFinalize without quorum error = %v, want ErrQuorumNotReached", err)
	}
	results, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("Results length = %d, want 2", len(results))
	}
}

func TestQuorumReachedThenFinalize(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})

	reportFanInShard(t, j, "set-1", "shard-a", true)
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateCollecting {
		t.Fatalf("set after one success = %+v, want collecting", set)
	}

	reportFanInShard(t, j, "set-1", "shard-b", true)
	set, ok = j.SetState("set-1")
	if !ok || set.State != impl.SetStateQuorumReached {
		t.Fatalf("set after quorum = %+v, want quorum_reached", set)
	}
	if set.SuccessCount != 2 {
		t.Fatalf("success count = %d, want 2", set.SuccessCount)
	}

	j.SetNow(jobBaseTime.Add(2 * time.Minute))
	finalized, err := j.TryFinalize("set-1")
	if err != nil {
		t.Fatalf("TryFinalize failed: %v", err)
	}
	if finalized.State != impl.SetStateFinalized {
		t.Fatalf("finalized state = %q, want %q", finalized.State, impl.SetStateFinalized)
	}
	if !finalized.FinalizedAt.Equal(jobBaseTime.Add(2 * time.Minute)) {
		t.Fatalf("finalized at = %v, want %v", finalized.FinalizedAt, jobBaseTime.Add(2*time.Minute))
	}
	if got := j.OpenSets(); got != 0 {
		t.Fatalf("OpenSets after finalize = %d, want 0", got)
	}
}

func TestTryFinalizeBeforeQuorumRejected(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})
	reportFanInShard(t, j, "set-1", "shard-a", true)

	if _, err := j.TryFinalize("set-1"); !errors.Is(err, impl.ErrQuorumNotReached) {
		t.Fatalf("TryFinalize before quorum error = %v, want ErrQuorumNotReached", err)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateCollecting || !set.FinalizedAt.IsZero() {
		t.Fatalf("set after early finalize = %+v, want collecting without finalize time", set)
	}
	if _, err := j.TryFinalize("set-x"); !errors.Is(err, impl.ErrSetNotFound) {
		t.Fatalf("TryFinalize on unknown set error = %v, want ErrSetNotFound", err)
	}
}

func TestFinalizeIsIdempotent(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})
	reportFanInShard(t, j, "set-1", "shard-a", true)
	reportFanInShard(t, j, "set-1", "shard-b", true)

	first, err := j.TryFinalize("set-1")
	if err != nil {
		t.Fatalf("first TryFinalize failed: %v", err)
	}
	firstResults, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}

	j.SetNow(jobBaseTime.Add(10 * time.Minute))
	second, err := j.TryFinalize("set-1")
	if err != nil {
		t.Fatalf("second TryFinalize failed: %v", err)
	}
	if second.State != impl.SetStateFinalized {
		t.Fatalf("second finalize state = %q, want finalized", second.State)
	}
	if !second.FinalizedAt.Equal(first.FinalizedAt) {
		t.Fatalf("second finalize time = %v, want %v", second.FinalizedAt, first.FinalizedAt)
	}
	if second.SuccessCount != first.SuccessCount {
		t.Fatalf("success count changed from %d to %d", first.SuccessCount, second.SuccessCount)
	}
	secondResults, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("second Results failed: %v", err)
	}
	if len(secondResults) != len(firstResults) {
		t.Fatalf("result count changed from %d to %d", len(firstResults), len(secondResults))
	}
	for i := range firstResults {
		if secondResults[i].ShardID != firstResults[i].ShardID || secondResults[i].State != firstResults[i].State {
			t.Fatalf("result %d changed from %+v to %+v", i, firstResults[i], secondResults[i])
		}
	}
}

func TestLateSuccessRejectedAfterFinalize(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})
	reportFanInShard(t, j, "set-1", "shard-a", true)
	reportFanInShard(t, j, "set-1", "shard-b", true)
	if _, err := j.TryFinalize("set-1"); err != nil {
		t.Fatalf("TryFinalize failed: %v", err)
	}

	j.SetNow(jobBaseTime.Add(3 * time.Minute))
	late, err := j.ReportShard("set-1", "shard-c", impl.ShardReport{Success: true, Payload: "late-payload"})
	if !errors.Is(err, impl.ErrSetFinalized) {
		t.Fatalf("late success error = %v, want ErrSetFinalized", err)
	}
	if late.State != impl.ShardStateLate || !late.Late {
		t.Fatalf("late outcome = %+v, want late state", late)
	}
	if late.ShardID != "shard-c" {
		t.Fatalf("late outcome shard = %q, want shard-c", late.ShardID)
	}
	reports := j.LateReports("set-1")
	if len(reports) != 1 || reports[0].ShardID != "shard-c" {
		t.Fatalf("late reports = %+v, want one entry for shard-c", reports)
	}
	count, err := j.QuorumCount("set-1")
	if err != nil {
		t.Fatalf("QuorumCount failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("success count after late report = %d, want 2", count)
	}
	results, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("result count after late report = %d, want 2", len(results))
	}
}

func TestDeadlineSweepFailsWithoutQuorum(t *testing.T) {
	j := impl.NewJobQuorumFanIn(impl.QuorumConfig{Quorum: 3, Deadline: 10 * time.Minute, MaxShards: 4})
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c", "shard-d"})
	reportFanInShard(t, j, "set-1", "shard-a", true)

	j.SetNow(jobBaseTime.Add(11 * time.Minute))
	moved, err := j.DeadlineSweep(jobBaseTime.Add(11 * time.Minute))
	if err != nil {
		t.Fatalf("DeadlineSweep failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("DeadlineSweep transitions = %d, want 1", moved)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateFailed {
		t.Fatalf("set after deadline = %+v, want failed", set)
	}
	if set.Reason == "" {
		t.Fatal("failed set has empty reason")
	}
	if set.SuccessCount != 1 {
		t.Fatalf("failed set success count = %d, want 1", set.SuccessCount)
	}
	results, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results after deadline failed: %v", err)
	}
	if len(results) != 1 || results[0].ShardID != "shard-a" || results[0].State != impl.ShardStateSucceeded {
		t.Fatalf("partial results after deadline = %+v, want shard-a succeeded", results)
	}
	if _, err := j.TryFinalize("set-1"); !errors.Is(err, impl.ErrSetFailed) {
		t.Fatalf("TryFinalize on failed set error = %v, want ErrSetFailed", err)
	}
	if got := j.OpenSets(); got != 0 {
		t.Fatalf("OpenSets after failure = %d, want 0", got)
	}
}

func TestDeadlineSweepFinalizesWithQuorum(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})
	reportFanInShard(t, j, "set-1", "shard-a", true)
	reportFanInShard(t, j, "set-1", "shard-b", true)

	sweepAt := jobBaseTime.Add(31 * time.Minute)
	j.SetNow(sweepAt)
	moved, err := j.DeadlineSweep(sweepAt)
	if err != nil {
		t.Fatalf("DeadlineSweep failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("DeadlineSweep transitions = %d, want 1", moved)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateFinalized {
		t.Fatalf("set after quorum deadline = %+v, want finalized", set)
	}
	if !set.FinalizedAt.Equal(sweepAt) {
		t.Fatalf("finalize time = %v, want %v", set.FinalizedAt, sweepAt)
	}
}

func TestDeadlineSweepBeforeDeadlineNoop(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})
	reportFanInShard(t, j, "set-1", "shard-a", true)

	early := jobBaseTime.Add(29 * time.Minute)
	moved, err := j.DeadlineSweep(early)
	if err != nil {
		t.Fatalf("early DeadlineSweep failed: %v", err)
	}
	if moved != 0 {
		t.Fatalf("early DeadlineSweep transitions = %d, want 0", moved)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateCollecting {
		t.Fatalf("set before deadline = %+v, want collecting", set)
	}

	atDeadline := jobBaseTime.Add(30 * time.Minute)
	j.SetNow(atDeadline)
	moved, err = j.DeadlineSweep(atDeadline)
	if err != nil {
		t.Fatalf("deadline DeadlineSweep failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("deadline transitions = %d, want 1", moved)
	}
	set, ok = j.SetState("set-1")
	if !ok || set.State != impl.SetStateFailed {
		t.Fatalf("set at deadline = %+v, want failed", set)
	}
}

func TestCancelShardMarksCanceled(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})

	canceled, err := j.CancelShard("set-1", "shard-a", "shard-lease-lost")
	if err != nil {
		t.Fatalf("CancelShard failed: %v", err)
	}
	if canceled.State != impl.ShardStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.ShardStateCanceled)
	}
	if canceled.Reason != "shard-lease-lost" {
		t.Fatalf("canceled reason = %q, want shard-lease-lost", canceled.Reason)
	}
	if _, err := j.CancelShard("set-1", "shard-a", "again"); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("second CancelShard error = %v, want ErrShardState", err)
	}
	if _, err := j.ReportShard("set-1", "shard-a", impl.ShardReport{Success: true}); !errors.Is(err, impl.ErrShardState) {
		t.Fatalf("report of canceled shard error = %v, want ErrShardState", err)
	}
	count, err := j.QuorumCount("set-1")
	if err != nil {
		t.Fatalf("QuorumCount failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("success count after cancel = %d, want 0", count)
	}
	if _, err := j.CancelShard("set-1", "shard-x", "nope"); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("cancel unknown shard error = %v, want ErrShardUnknown", err)
	}
}

func TestResultsSortedByShardID(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-c", "shard-a", "shard-b"})

	reportFanInShard(t, j, "set-1", "shard-b", true)
	reportFanInShard(t, j, "set-1", "shard-a", false)
	reportFanInShard(t, j, "set-1", "shard-c", true)

	results, err := j.Results("set-1")
	if err != nil {
		t.Fatalf("Results failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("Results length = %d, want 3", len(results))
	}
	wantIDs := []string{"shard-a", "shard-b", "shard-c"}
	for i, want := range wantIDs {
		if results[i].ShardID != want {
			t.Fatalf("result %d shard = %q, want %q", i, results[i].ShardID, want)
		}
	}
	if results[0].State != impl.ShardStateFailed || results[1].State != impl.ShardStateSucceeded || results[2].State != impl.ShardStateSucceeded {
		t.Fatalf("result states = %q,%q,%q", results[0].State, results[1].State, results[2].State)
	}
}

func TestSnapshotRestoreKeepsFinalizedState(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b", "shard-c"})
	reportFanInShard(t, j, "set-1", "shard-a", true)
	reportFanInShard(t, j, "set-1", "shard-b", true)
	j.SetNow(jobBaseTime.Add(time.Minute))
	if _, err := j.TryFinalize("set-1"); err != nil {
		t.Fatalf("TryFinalize failed: %v", err)
	}
	j.SetNow(jobBaseTime.Add(2 * time.Minute))
	if _, err := j.ReportShard("set-1", "shard-c", impl.ShardReport{Success: true}); !errors.Is(err, impl.ErrSetFinalized) {
		t.Fatalf("late report error = %v, want ErrSetFinalized", err)
	}

	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newFanIn()
	restored.SetNow(jobBaseTime.Add(5 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	set, ok := restored.SetState("set-1")
	if !ok || set.State != impl.SetStateFinalized {
		t.Fatalf("restored set = %+v, want finalized", set)
	}
	if !set.FinalizedAt.Equal(jobBaseTime.Add(time.Minute)) {
		t.Fatalf("restored finalize time = %v, want %v", set.FinalizedAt, jobBaseTime.Add(time.Minute))
	}
	if set.SuccessCount != 2 {
		t.Fatalf("restored success count = %d, want 2", set.SuccessCount)
	}
	if len(restored.LateReports("set-1")) != 1 {
		t.Fatalf("restored late reports = %d, want 1", len(restored.LateReports("set-1")))
	}
	if _, err := restored.ReportShard("set-1", "shard-c", impl.ShardReport{Success: true}); !errors.Is(err, impl.ErrSetFinalized) {
		t.Fatalf("post-restore report error = %v, want ErrSetFinalized", err)
	}
	if got := restored.OpenSets(); got != 0 {
		t.Fatalf("restored OpenSets = %d, want 0", got)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	j := newFanIn()
	j.SetNow(jobBaseTime)
	openFanInSet(t, j, "set-1", []string{"shard-a", "shard-b"})

	if err := j.Restore([]byte(`{"sets":[{"set_id":"set-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	set, ok := j.SetState("set-1")
	if !ok || set.State != impl.SetStateCollecting {
		t.Fatalf("existing set after malformed restore = %+v, want collecting", set)
	}
}
