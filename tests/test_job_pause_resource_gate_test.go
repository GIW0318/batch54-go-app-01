package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-07"
)

var jobBaseTime = time.Date(2026, 4, 13, 2, 0, 0, 0, time.UTC)

func newPauseGate() *impl.JobPauseResourceGate {
	return impl.NewJobPauseResourceGate(impl.GateConfig{
		MaxSlotsPerJob: 4,
		MaxQuotaPerJob: 2,
	})
}

func holdByRef(t *testing.T, holds []impl.ResourceHold, ref string) impl.ResourceHold {
	t.Helper()
	for _, hold := range holds {
		if hold.Ref == ref {
			return hold
		}
	}
	t.Fatalf("hold %q not present in %v", ref, holds)
	return impl.ResourceHold{}
}

func startJob(t *testing.T, gate *impl.JobPauseResourceGate, jobID string) impl.JobRun {
	t.Helper()
	run, err := gate.StartJob(jobID, 2, 1)
	if err != nil {
		t.Fatalf("StartJob(%q) failed: %v", jobID, err)
	}
	return run
}

func pausedJob(t *testing.T, gate *impl.JobPauseResourceGate, jobID string) {
	t.Helper()
	startJob(t, gate, jobID)
	if _, err := gate.BeginPause(jobID); err != nil {
		t.Fatalf("BeginPause(%q) failed: %v", jobID, err)
	}
	for _, ref := range []string{"slot-1", "slot-2", "quota-1"} {
		if _, err := gate.ReleaseHold(jobID, ref); err != nil {
			t.Fatalf("ReleaseHold(%q,%q) failed: %v", jobID, ref, err)
		}
	}
	if _, err := gate.ConfirmPause(jobID); err != nil {
		t.Fatalf("ConfirmPause(%q) failed: %v", jobID, err)
	}
}

func TestStartJobStartsRunningWithHolds(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)

	run, err := gate.StartJob("job-1", 2, 1)
	if err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}
	if run.State != impl.JobStateRunning {
		t.Fatalf("new job state = %q, want %q", run.State, impl.JobStateRunning)
	}
	if run.Barrier {
		t.Fatal("new job has pause barrier raised")
	}
	if run.Watermark != 0 {
		t.Fatalf("new job watermark = %d, want 0", run.Watermark)
	}
	if len(run.Holds) != 3 {
		t.Fatalf("hold count = %d, want 3", len(run.Holds))
	}
	for ref, kind := range map[string]string{
		"slot-1":  impl.HoldKindSlot,
		"slot-2":  impl.HoldKindSlot,
		"quota-1": impl.HoldKindQuota,
	} {
		hold := holdByRef(t, run.Holds, ref)
		if hold.Kind != kind {
			t.Fatalf("hold %q kind = %q, want %q", ref, hold.Kind, kind)
		}
		if hold.State != impl.HoldStateHeld {
			t.Fatalf("hold %q state = %q, want %q", ref, hold.State, impl.HoldStateHeld)
		}
	}
}

func TestStartJobRejectsInvalidAndDuplicate(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)

	if _, err := gate.StartJob("   ", 1, 1); !errors.Is(err, impl.ErrInvalidJobID) {
		t.Fatalf("blank job id error = %v, want ErrInvalidJobID", err)
	}
	if _, err := gate.StartJob("job-1", 0, 1); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("zero slots error = %v, want ErrInvalidResource", err)
	}
	if _, err := gate.StartJob("job-1", 5, 1); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("slots above ceiling error = %v, want ErrInvalidResource", err)
	}
	startJob(t, gate, "job-1")
	if _, err := gate.StartJob("job-1", 1, 1); !errors.Is(err, impl.ErrJobExists) {
		t.Fatalf("duplicate StartJob error = %v, want ErrJobExists", err)
	}
	if _, err := gate.BeginPause("job-missing"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("BeginPause on unknown job error = %v, want ErrJobNotFound", err)
	}
}

func TestBeginPauseRaisesBarrier(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")

	session, err := gate.BeginPause("job-1")
	if err != nil {
		t.Fatalf("BeginPause failed: %v", err)
	}
	if session.State != impl.JobStatePausing {
		t.Fatalf("pause session state = %q, want %q", session.State, impl.JobStatePausing)
	}
	if !session.Barrier {
		t.Fatal("pause session barrier = false, want true")
	}
	if len(session.Holds) != 3 {
		t.Fatalf("pause session hold count = %d, want 3", len(session.Holds))
	}
	if _, err := gate.StartStep("job-1", "step-1", 1); !errors.Is(err, impl.ErrPauseBarrier) {
		t.Fatalf("StartStep during pause error = %v, want ErrPauseBarrier", err)
	}
	for _, hold := range gate.Holds("job-1") {
		if hold.State != impl.HoldStateHeld {
			t.Fatalf("hold %q state after BeginPause = %q, want held", hold.Ref, hold.State)
		}
	}
}

func TestReleaseHoldOnlyWhilePausingAndTracksState(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")

	if _, err := gate.ReleaseHold("job-1", "slot-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ReleaseHold while running error = %v, want ErrStateConflict", err)
	}
	if _, err := gate.BeginPause("job-1"); err != nil {
		t.Fatalf("BeginPause failed: %v", err)
	}
	released, err := gate.ReleaseHold("job-1", "slot-1")
	if err != nil {
		t.Fatalf("ReleaseHold(slot-1) failed: %v", err)
	}
	if released.State != impl.HoldStateReleased {
		t.Fatalf("released hold state = %q, want %q", released.State, impl.HoldStateReleased)
	}
	if _, err := gate.ReleaseHold("job-1", "slot-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second ReleaseHold error = %v, want ErrStateConflict", err)
	}
	if _, err := gate.ReleaseHold("job-1", "slot-9"); !errors.Is(err, impl.ErrHoldNotFound) {
		t.Fatalf("unknown ReleaseHold error = %v, want ErrHoldNotFound", err)
	}
	if got := holdByRef(t, gate.Holds("job-1"), "slot-2"); got.State != impl.HoldStateHeld {
		t.Fatalf("slot-2 state = %q, want held", got.State)
	}
}

func TestConfirmPauseRejectsWhenHoldsRemain(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")
	if _, err := gate.BeginPause("job-1"); err != nil {
		t.Fatalf("BeginPause failed: %v", err)
	}
	if _, err := gate.ReleaseHold("job-1", "slot-1"); err != nil {
		t.Fatalf("ReleaseHold failed: %v", err)
	}

	if _, err := gate.ConfirmPause("job-1"); !errors.Is(err, impl.ErrHoldsRemaining) {
		t.Fatalf("ConfirmPause with holds error = %v, want ErrHoldsRemaining", err)
	}
	run, ok := gate.JobState("job-1")
	if !ok {
		t.Fatal("job missing after failed ConfirmPause")
	}
	if run.State != impl.JobStatePausing {
		t.Fatalf("job state after failed ConfirmPause = %q, want pausing", run.State)
	}
}

func TestConfirmPauseReachesPaused(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")
	if _, err := gate.BeginPause("job-1"); err != nil {
		t.Fatalf("BeginPause failed: %v", err)
	}
	for _, ref := range []string{"slot-1", "slot-2", "quota-1"} {
		if _, err := gate.ReleaseHold("job-1", ref); err != nil {
			t.Fatalf("ReleaseHold(%q) failed: %v", ref, err)
		}
	}

	session, err := gate.ConfirmPause("job-1")
	if err != nil {
		t.Fatalf("ConfirmPause failed: %v", err)
	}
	if session.State != impl.JobStatePaused {
		t.Fatalf("session state = %q, want paused", session.State)
	}
	if session.Released != 3 {
		t.Fatalf("session released count = %d, want 3", session.Released)
	}
	run, ok := gate.JobState("job-1")
	if !ok || run.State != impl.JobStatePaused || !run.Barrier {
		t.Fatalf("job after ConfirmPause = %+v, want paused with barrier", run)
	}
	for _, hold := range gate.Holds("job-1") {
		if hold.State != impl.HoldStateReleased {
			t.Fatalf("hold %q state = %q, want released", hold.Ref, hold.State)
		}
	}
}

func TestResumeRequiresPausedState(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")

	if _, err := gate.ResumeJob("job-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ResumeJob while running error = %v, want ErrStateConflict", err)
	}
	if _, err := gate.BeginPause("job-1"); err != nil {
		t.Fatalf("BeginPause failed: %v", err)
	}
	if _, err := gate.ResumeJob("job-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ResumeJob while pausing error = %v, want ErrStateConflict", err)
	}
	for _, ref := range []string{"slot-1", "slot-2", "quota-1"} {
		if _, err := gate.ReleaseHold("job-1", ref); err != nil {
			t.Fatalf("ReleaseHold(%q) failed: %v", ref, err)
		}
	}
	if _, err := gate.ConfirmPause("job-1"); err != nil {
		t.Fatalf("ConfirmPause failed: %v", err)
	}
	session, err := gate.ResumeJob("job-1")
	if err != nil {
		t.Fatalf("ResumeJob failed: %v", err)
	}
	if session.State != impl.JobStateResuming {
		t.Fatalf("session state = %q, want resuming", session.State)
	}
	if _, err := gate.StartStep("job-1", "step-1", 1); !errors.Is(err, impl.ErrPauseBarrier) {
		t.Fatalf("StartStep during resume error = %v, want ErrPauseBarrier", err)
	}
}

func TestPartialReacquireStaysResuming(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	pausedJob(t, gate, "job-1")
	if _, err := gate.ResumeJob("job-1"); err != nil {
		t.Fatalf("ResumeJob failed: %v", err)
	}

	hold, err := gate.ReacquireHold("job-1", "slot-1")
	if err != nil {
		t.Fatalf("ReacquireHold(slot-1) failed: %v", err)
	}
	if hold.State != impl.HoldStateReacquired {
		t.Fatalf("reacquired hold state = %q, want %q", hold.State, impl.HoldStateReacquired)
	}
	run, ok := gate.JobState("job-1")
	if !ok || run.State != impl.JobStateResuming || !run.Barrier {
		t.Fatalf("job after partial reacquire = %+v, want resuming with barrier", run)
	}
	if _, err := gate.ReacquireHold("job-1", "slot-9"); !errors.Is(err, impl.ErrHoldNotFound) {
		t.Fatalf("unknown ReacquireHold error = %v, want ErrHoldNotFound", err)
	}
	watermark, err := gate.Watermark("job-1")
	if err != nil {
		t.Fatalf("Watermark failed: %v", err)
	}
	if watermark != 0 {
		t.Fatalf("watermark after partial reacquire = %d, want 0", watermark)
	}
}

func TestUnavailableResourceReturnsToPaused(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	pausedJob(t, gate, "job-1")
	if _, err := gate.ResumeJob("job-1"); err != nil {
		t.Fatalf("ResumeJob failed: %v", err)
	}
	if _, err := gate.ReacquireHold("job-1", "slot-1"); err != nil {
		t.Fatalf("ReacquireHold(slot-1) failed: %v", err)
	}

	session, err := gate.ReacquireUnavailable("job-1", "quota-1", "quota exhausted")
	if err != nil {
		t.Fatalf("ReacquireUnavailable failed: %v", err)
	}
	if session.State != impl.JobStatePaused {
		t.Fatalf("session state = %q, want paused", session.State)
	}
	if !session.Barrier {
		t.Fatal("session barrier = false, want true")
	}
	run, ok := gate.JobState("job-1")
	if !ok || run.State != impl.JobStatePaused {
		t.Fatalf("job state = %+v, want paused", run)
	}
	for _, hold := range gate.Holds("job-1") {
		if hold.State != impl.HoldStateReleased {
			t.Fatalf("hold %q state after reacquire failure = %q, want released", hold.Ref, hold.State)
		}
	}
	if watermark, err := gate.Watermark("job-1"); err != nil || watermark != 0 {
		t.Fatalf("watermark = %d, %v; want 0, nil", watermark, err)
	}
}

func TestFullReacquireReturnsToRunning(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	pausedJob(t, gate, "job-1")
	if _, err := gate.ResumeJob("job-1"); err != nil {
		t.Fatalf("ResumeJob failed: %v", err)
	}
	for _, ref := range []string{"slot-1", "slot-2"} {
		if _, err := gate.ReacquireHold("job-1", ref); err != nil {
			t.Fatalf("ReacquireHold(%q) failed: %v", ref, err)
		}
	}
	if run, ok := gate.JobState("job-1"); !ok || run.State != impl.JobStateResuming {
		t.Fatalf("job before last reacquire = %+v, want resuming", run)
	}
	if _, err := gate.ReacquireHold("job-1", "quota-1"); err != nil {
		t.Fatalf("ReacquireHold(quota-1) failed: %v", err)
	}
	run, ok := gate.JobState("job-1")
	if !ok || run.State != impl.JobStateRunning {
		t.Fatalf("job after full reacquire = %+v, want running", run)
	}
	if run.Barrier {
		t.Fatal("barrier still raised after full reacquire")
	}
	for _, hold := range run.Holds {
		if hold.State != impl.HoldStateReacquired {
			t.Fatalf("hold %q state = %q, want reacquired", hold.Ref, hold.State)
		}
	}
	if _, err := gate.StartStep("job-1", "step-1", 1); err != nil {
		t.Fatalf("StartStep after resume failed: %v", err)
	}
}

func TestCommitStepAdvancesWatermarkOnlyOnCommit(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")

	started, err := gate.StartStep("job-1", "step-1", 1)
	if err != nil {
		t.Fatalf("StartStep failed: %v", err)
	}
	if started.State != impl.StepStateRunning {
		t.Fatalf("started step state = %q, want running", started.State)
	}
	computed, err := gate.CompleteStep("job-1", "step-1")
	if err != nil {
		t.Fatalf("CompleteStep failed: %v", err)
	}
	if computed.State != impl.StepStateComputed {
		t.Fatalf("computed step state = %q, want computed", computed.State)
	}
	if watermark, err := gate.Watermark("job-1"); err != nil || watermark != 0 {
		t.Fatalf("watermark after compute = %d, %v; want 0, nil", watermark, err)
	}
	committed, err := gate.CommitStep("job-1", "step-1")
	if err != nil {
		t.Fatalf("CommitStep failed: %v", err)
	}
	if committed.State != impl.StepStateCommitted {
		t.Fatalf("committed step state = %q, want committed", committed.State)
	}
	if committed.CommittedAt.IsZero() {
		t.Fatal("committed step has zero commit time")
	}
	if watermark, err := gate.Watermark("job-1"); err != nil || watermark != 1 {
		t.Fatalf("watermark after commit = %d, %v; want 1, nil", watermark, err)
	}
}

func TestCommitStepRequiresComputedAndInOrder(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")

	if _, err := gate.StartStep("job-1", "step-2", 2); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("out-of-order StartStep error = %v, want ErrStepOrder", err)
	}
	if _, err := gate.StartStep("job-1", "step-1", 1); err != nil {
		t.Fatalf("StartStep(step-1) failed: %v", err)
	}
	if _, err := gate.StartStep("job-1", "step-1", 1); !errors.Is(err, impl.ErrStepExists) {
		t.Fatalf("duplicate StartStep error = %v, want ErrStepExists", err)
	}
	if _, err := gate.CommitStep("job-1", "step-1"); !errors.Is(err, impl.ErrStepState) {
		t.Fatalf("commit before compute error = %v, want ErrStepState", err)
	}
	if _, err := gate.CommitStep("job-1", "step-9"); !errors.Is(err, impl.ErrStepNotFound) {
		t.Fatalf("commit unknown step error = %v, want ErrStepNotFound", err)
	}
	if _, err := gate.CompleteStep("job-1", "step-1"); err != nil {
		t.Fatalf("CompleteStep failed: %v", err)
	}
	if _, err := gate.CommitStep("job-1", "step-1"); err != nil {
		t.Fatalf("CommitStep failed: %v", err)
	}
	if _, err := gate.StartStep("job-1", "step-3", 3); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("StartStep after gap error = %v, want ErrStepOrder", err)
	}
}

func TestSnapshotRestoreRerunsUncommittedSteps(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")
	if _, err := gate.StartStep("job-1", "step-1", 1); err != nil {
		t.Fatalf("StartStep(step-1) failed: %v", err)
	}
	if _, err := gate.CompleteStep("job-1", "step-1"); err != nil {
		t.Fatalf("CompleteStep(step-1) failed: %v", err)
	}
	if _, err := gate.CommitStep("job-1", "step-1"); err != nil {
		t.Fatalf("CommitStep(step-1) failed: %v", err)
	}
	if _, err := gate.StartStep("job-1", "step-2", 2); err != nil {
		t.Fatalf("StartStep(step-2) failed: %v", err)
	}
	if _, err := gate.CompleteStep("job-1", "step-2"); err != nil {
		t.Fatalf("CompleteStep(step-2) failed: %v", err)
	}

	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPauseGate()
	restored.SetNow(jobBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if watermark, err := restored.Watermark("job-1"); err != nil || watermark != 1 {
		t.Fatalf("restored watermark = %d, %v; want 1, nil", watermark, err)
	}
	steps := restored.Steps("job-1")
	if len(steps) != 2 {
		t.Fatalf("restored step count = %d, want 2", len(steps))
	}
	for _, step := range steps {
		if step.StepID == "step-1" && step.State != impl.StepStateCommitted {
			t.Fatalf("restored committed step state = %q, want committed", step.State)
		}
		if step.StepID == "step-2" && step.State != impl.StepStatePending {
			t.Fatalf("restored uncommitted step state = %q, want pending rerun", step.State)
		}
	}
	if _, err := restored.StartStep("job-1", "step-2", 2); err != nil {
		t.Fatalf("rerun StartStep(step-2) failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsPausedSession(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	pausedJob(t, gate, "job-1")

	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPauseGate()
	restored.SetNow(jobBaseTime.Add(90 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	run, ok := restored.JobState("job-1")
	if !ok || run.State != impl.JobStatePaused || !run.Barrier {
		t.Fatalf("restored job = %+v, want paused with barrier", run)
	}
	session, ok := restored.Session("job-1")
	if !ok || session.Released != 3 {
		t.Fatalf("restored session = %+v, ok=%v; want released=3", session, ok)
	}
	if _, err := restored.ResumeJob("job-1"); err != nil {
		t.Fatalf("ResumeJob after restore failed: %v", err)
	}
	for _, ref := range []string{"slot-1", "slot-2", "quota-1"} {
		if _, err := restored.ReacquireHold("job-1", ref); err != nil {
			t.Fatalf("ReacquireHold(%q) after restore failed: %v", ref, err)
		}
	}
	if run, ok := restored.JobState("job-1"); !ok || run.State != impl.JobStateRunning {
		t.Fatalf("restored job after reacquire = %+v, want running", run)
	}
}

func TestMalformedSnapshotRejectedAndStateKept(t *testing.T) {
	gate := newPauseGate()
	gate.SetNow(jobBaseTime)
	startJob(t, gate, "job-1")
	if _, err := gate.StartStep("job-1", "step-1", 1); err != nil {
		t.Fatalf("StartStep failed: %v", err)
	}
	if _, err := gate.CompleteStep("job-1", "step-1"); err != nil {
		t.Fatalf("CompleteStep failed: %v", err)
	}
	if _, err := gate.CommitStep("job-1", "step-1"); err != nil {
		t.Fatalf("CommitStep failed: %v", err)
	}

	if err := gate.Restore([]byte(`{"jobs":[{"job_id":"job-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if err := gate.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	run, ok := gate.JobState("job-1")
	if !ok {
		t.Fatal("job lost after malformed restore")
	}
	if run.State != impl.JobStateRunning || len(run.Holds) != 3 {
		t.Fatalf("job after malformed restore = %+v, want running with 3 holds", run)
	}
	if watermark, err := gate.Watermark("job-1"); err != nil || watermark != 1 {
		t.Fatalf("watermark after malformed restore = %d, %v; want 1, nil", watermark, err)
	}
}
