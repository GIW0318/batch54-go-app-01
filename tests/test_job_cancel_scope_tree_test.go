package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-job-02"
)

func newCancelTree() *impl.JobCancelScopeTree {
	return impl.NewJobCancelScopeTree(impl.CancelConfig{
		MaxJobs:    16,
		MaxSteps:   32,
		MaxDepth:   4,
		MaxEffects: 64,
	})
}

func addJob(t *testing.T, tree *impl.JobCancelScopeTree, id, parent string) impl.JobNode {
	t.Helper()
	node, err := tree.RegisterJob(id, parent)
	if err != nil {
		t.Fatalf("RegisterJob(%q, %q) failed: %v", id, parent, err)
	}
	return node
}

func addStep(t *testing.T, tree *impl.JobCancelScopeTree, jobID, stepID string) impl.StepState {
	t.Helper()
	step, err := tree.RegisterStep(jobID, stepID)
	if err != nil {
		t.Fatalf("RegisterStep(%q, %q) failed: %v", jobID, stepID, err)
	}
	return step
}

func startStep(t *testing.T, tree *impl.JobCancelScopeTree, jobID, stepID string) impl.StepState {
	t.Helper()
	step, err := tree.StartStep(jobID, stepID)
	if err != nil {
		t.Fatalf("StartStep(%q, %q) failed: %v", jobID, stepID, err)
	}
	return step
}

func mustJob(t *testing.T, tree *impl.JobCancelScopeTree, id string) impl.JobNode {
	t.Helper()
	node, ok := tree.Job(id)
	if !ok {
		t.Fatalf("Job(%q) not found", id)
	}
	return node
}

func mustFence(t *testing.T, tree *impl.JobCancelScopeTree, jobID string) impl.CancelFence {
	t.Helper()
	fence, ok := tree.Fence(jobID)
	if !ok {
		t.Fatalf("Fence(%q) not found", jobID)
	}
	return fence
}

func mustBeginCancel(t *testing.T, tree *impl.JobCancelScopeTree, rootJobID, reason string) impl.CancelFence {
	t.Helper()
	fence, err := tree.BeginCancel(rootJobID, reason)
	if err != nil {
		t.Fatalf("BeginCancel(%q) failed: %v", rootJobID, err)
	}
	return fence
}

func mustPropagate(t *testing.T, tree *impl.JobCancelScopeTree, rootJobID string) []impl.StepState {
	t.Helper()
	states, err := tree.Propagate(rootJobID)
	if err != nil {
		t.Fatalf("Propagate(%q) failed: %v", rootJobID, err)
	}
	return states
}

func mustSettle(t *testing.T, tree *impl.JobCancelScopeTree, stepID, outcome string) impl.StepState {
	t.Helper()
	step, err := tree.SettleStep(stepID, outcome)
	if err != nil {
		t.Fatalf("SettleStep(%q, %q) failed: %v", stepID, outcome, err)
	}
	return step
}

func TestRegisterJobValidation(t *testing.T) {
	tree := newCancelTree()

	root := addJob(t, tree, "job-root", "")
	if root.Depth != 0 {
		t.Fatalf("root depth = %d, want 0", root.Depth)
	}
	if root.State != impl.JobRunning {
		t.Fatalf("root state = %q, want %q", root.State, impl.JobRunning)
	}

	child := addJob(t, tree, "job-child", "job-root")
	if child.Depth != 1 {
		t.Fatalf("child depth = %d, want 1", child.Depth)
	}
	if child.ParentID != "job-root" {
		t.Fatalf("child parent = %q, want job-root", child.ParentID)
	}

	if _, err := tree.RegisterJob("  ", ""); !errors.Is(err, impl.ErrInvalidJob) {
		t.Fatalf("blank job id error = %v, want ErrInvalidJob", err)
	}
	if _, err := tree.RegisterJob("job-root", ""); !errors.Is(err, impl.ErrJobExists) {
		t.Fatalf("duplicate job error = %v, want ErrJobExists", err)
	}
	if _, err := tree.RegisterJob("job-orphan", "job-missing"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("missing parent error = %v, want ErrJobNotFound", err)
	}
}

func TestJobLimitsAndDepth(t *testing.T) {
	tree := impl.NewJobCancelScopeTree(impl.CancelConfig{MaxJobs: 2, MaxSteps: 8, MaxDepth: 4, MaxEffects: 8})
	addJob(t, tree, "job-root", "")
	addJob(t, tree, "job-child", "job-root")
	if _, err := tree.RegisterJob("job-third", "job-root"); !errors.Is(err, impl.ErrJobLimit) {
		t.Fatalf("third job error = %v, want ErrJobLimit", err)
	}

	deep := impl.NewJobCancelScopeTree(impl.CancelConfig{MaxJobs: 8, MaxSteps: 8, MaxDepth: 2, MaxEffects: 8})
	addJob(t, deep, "d0", "")
	addJob(t, deep, "d1", "d0")
	addJob(t, deep, "d2", "d1")
	if _, err := deep.RegisterJob("d3", "d2"); !errors.Is(err, impl.ErrJobDepth) {
		t.Fatalf("depth overflow error = %v, want ErrJobDepth", err)
	}
}

func TestRegisterStepValidation(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")

	step := addStep(t, tree, "job-root", "step-a")
	if step.State != impl.StepNotStarted {
		t.Fatalf("new step state = %q, want %q", step.State, impl.StepNotStarted)
	}
	if step.StepID != "step-a" || step.JobID != "job-root" {
		t.Fatalf("new step = %+v, want step-a under job-root", step)
	}

	if _, err := tree.RegisterStep("job-root", "step-a"); !errors.Is(err, impl.ErrStepExists) {
		t.Fatalf("duplicate step error = %v, want ErrStepExists", err)
	}
	if _, err := tree.RegisterStep("job-root", " "); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("blank step error = %v, want ErrInvalidStep", err)
	}
	if _, err := tree.RegisterStep("job-missing", "step-x"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("unknown job error = %v, want ErrJobNotFound", err)
	}

	limited := impl.NewJobCancelScopeTree(impl.CancelConfig{MaxJobs: 4, MaxSteps: 2, MaxDepth: 4, MaxEffects: 8})
	addJob(t, limited, "job-root", "")
	addStep(t, limited, "job-root", "step-a")
	addStep(t, limited, "job-root", "step-b")
	if _, err := limited.RegisterStep("job-root", "step-c"); !errors.Is(err, impl.ErrStepLimit) {
		t.Fatalf("third step error = %v, want ErrStepLimit", err)
	}
}

func TestStartStepLifecycle(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")

	running := startStep(t, tree, "job-root", "step-a")
	if running.State != impl.StepRunning {
		t.Fatalf("started step state = %q, want %q", running.State, impl.StepRunning)
	}
	if _, err := tree.StartStep("job-root", "step-a"); !errors.Is(err, impl.ErrStepState) {
		t.Fatalf("second start error = %v, want ErrStepState", err)
	}
	if _, err := tree.StartStep("job-root", "step-missing"); !errors.Is(err, impl.ErrStepNotFound) {
		t.Fatalf("unknown step start error = %v, want ErrStepNotFound", err)
	}
}

func TestBeginCancelRootOnly(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addJob(t, tree, "job-child", "job-root")

	if _, err := tree.BeginCancel("job-child", "partial"); !errors.Is(err, impl.ErrNotRootJob) {
		t.Fatalf("child cancel error = %v, want ErrNotRootJob", err)
	}
	if _, err := tree.BeginCancel("job-missing", "partial"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("unknown job cancel error = %v, want ErrJobNotFound", err)
	}

	fence := mustBeginCancel(t, tree, "job-root", "budget breach")
	if fence.Number != 1 {
		t.Fatalf("first fence number = %d, want 1", fence.Number)
	}
	if fence.RootJobID != "job-root" || fence.Reason != "budget breach" {
		t.Fatalf("fence = %+v, want root job-root and reason budget breach", fence)
	}
	if job := mustJob(t, tree, "job-root"); job.State != impl.JobCanceling {
		t.Fatalf("root job state = %q, want %q", job.State, impl.JobCanceling)
	}
	if again := mustFence(t, tree, "job-root"); again.Number != fence.Number {
		t.Fatalf("fence lookup number = %d, want %d", again.Number, fence.Number)
	}
}

func TestFenceNumberSharedAcrossSubtree(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addJob(t, tree, "job-child", "job-root")
	addJob(t, tree, "job-grand", "job-child")
	addJob(t, tree, "job-other", "")

	fence := mustBeginCancel(t, tree, "job-root", "incident")
	for _, jobID := range []string{"job-root", "job-child", "job-grand"} {
		seen := mustFence(t, tree, jobID)
		if seen.Number != fence.Number {
			t.Fatalf("fence number at %s = %d, want %d", jobID, seen.Number, fence.Number)
		}
		if seen.RootJobID != "job-root" {
			t.Fatalf("fence root at %s = %q, want job-root", jobID, seen.RootJobID)
		}
	}

	if _, ok := tree.Fence("job-other"); ok {
		t.Fatalf("unrelated root must not see a fence")
	}
	second := mustBeginCancel(t, tree, "job-other", "second incident")
	if second.Number != fence.Number+1 {
		t.Fatalf("second root fence number = %d, want %d", second.Number, fence.Number+1)
	}
}

func TestCancelIrreversibleAndBlocksStart(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")

	fence := mustBeginCancel(t, tree, "job-root", "manual stop")
	if _, err := tree.StartStep("job-root", "step-a"); !errors.Is(err, impl.ErrFenceActive) {
		t.Fatalf("start after fence error = %v, want ErrFenceActive", err)
	}
	if _, err := tree.RegisterStep("job-root", "step-b"); !errors.Is(err, impl.ErrFenceActive) {
		t.Fatalf("register step after fence error = %v, want ErrFenceActive", err)
	}
	if _, err := tree.BeginCancel("job-root", "again"); !errors.Is(err, impl.ErrAlreadyCanceling) {
		t.Fatalf("repeat cancel error = %v, want ErrAlreadyCanceling", err)
	}
	if seen := mustFence(t, tree, "job-root"); seen.Number != fence.Number {
		t.Fatalf("fence number after repeat = %d, want %d", seen.Number, fence.Number)
	}
}

func TestPropagateMarksFenceSeen(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addJob(t, tree, "job-left", "job-root")
	addJob(t, tree, "job-right", "job-root")
	addStep(t, tree, "job-left", "step-b")
	addStep(t, tree, "job-right", "step-a")
	addStep(t, tree, "job-root", "step-c")
	startStep(t, tree, "job-left", "step-b")
	startStep(t, tree, "job-right", "step-a")

	if _, err := tree.Propagate("job-root"); !errors.Is(err, impl.ErrNotCanceling) {
		t.Fatalf("propagate before cancel error = %v, want ErrNotCanceling", err)
	}

	mustBeginCancel(t, tree, "job-root", "drain")
	states := mustPropagate(t, tree, "job-root")
	if len(states) != 3 {
		t.Fatalf("propagated step count = %d, want 3", len(states))
	}
	want := []struct {
		id    string
		state string
	}{
		{"step-a", impl.StepFenceSeen},
		{"step-b", impl.StepFenceSeen},
		{"step-c", impl.StepNotStarted},
	}
	for i, expected := range want {
		if states[i].StepID != expected.id || states[i].State != expected.state {
			t.Fatalf("propagated[%d] = %s/%s, want %s/%s", i, states[i].StepID, states[i].State, expected.id, expected.state)
		}
		if expected.state == impl.StepFenceSeen && states[i].FenceNumber != 1 {
			t.Fatalf("propagated[%d] fence = %d, want 1", i, states[i].FenceNumber)
		}
	}
}

func TestRecordEffectBeforeFenceCommitted(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-a")

	first, err := tree.RecordEffect("step-a", "eff-1")
	if err != nil {
		t.Fatalf("RecordEffect(eff-1) failed: %v", err)
	}
	if first.State != impl.EffectCommitted || first.Seq != 1 || first.FenceNumber != 0 {
		t.Fatalf("first effect = %+v, want committed seq 1 fence 0", first)
	}

	second, err := tree.RecordEffect("step-a", "eff-2")
	if err != nil {
		t.Fatalf("RecordEffect(eff-2) failed: %v", err)
	}
	if second.Seq != 2 {
		t.Fatalf("second effect seq = %d, want 2", second.Seq)
	}

	records := tree.Effects("step-a")
	if len(records) != 2 || records[0].EffectID != "eff-1" || records[1].EffectID != "eff-2" {
		t.Fatalf("ledger = %+v, want eff-1 then eff-2", records)
	}
	if late := tree.LateEffects("job-root"); len(late) != 0 {
		t.Fatalf("late effects before fence = %d, want 0", len(late))
	}
}

func TestRecordEffectAfterFenceRejected(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-a")
	mustBeginCancel(t, tree, "job-root", "drain")
	mustPropagate(t, tree, "job-root")

	record, err := tree.RecordEffect("step-a", "eff-late")
	if !errors.Is(err, impl.ErrEffectRejectedLate) {
		t.Fatalf("late effect error = %v, want ErrEffectRejectedLate", err)
	}
	if record.State != impl.EffectRejectedLate {
		t.Fatalf("late effect state = %q, want %q", record.State, impl.EffectRejectedLate)
	}
	if record.FenceNumber != 1 {
		t.Fatalf("late effect fence = %d, want 1", record.FenceNumber)
	}

	late := tree.LateEffects("job-root")
	if len(late) != 1 || late[0].EffectID != "eff-late" {
		t.Fatalf("late ledger = %+v, want one eff-late entry", late)
	}
	if records := tree.Effects("step-a"); len(records) != 1 {
		t.Fatalf("step ledger length = %d, want 1", len(records))
	}
}

func TestRecordEffectDuplicateAndLimit(t *testing.T) {
	tree := impl.NewJobCancelScopeTree(impl.CancelConfig{MaxJobs: 4, MaxSteps: 4, MaxDepth: 3, MaxEffects: 2})
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-a")

	if _, err := tree.RecordEffect("step-a", "eff-1"); err != nil {
		t.Fatalf("RecordEffect(eff-1) failed: %v", err)
	}
	if _, err := tree.RecordEffect("step-a", "eff-1"); !errors.Is(err, impl.ErrEffectExists) {
		t.Fatalf("duplicate effect error = %v, want ErrEffectExists", err)
	}
	if _, err := tree.RecordEffect("step-a", "eff-2"); err != nil {
		t.Fatalf("RecordEffect(eff-2) failed: %v", err)
	}
	if _, err := tree.RecordEffect("step-a", "eff-3"); !errors.Is(err, impl.ErrEffectLimit) {
		t.Fatalf("third effect error = %v, want ErrEffectLimit", err)
	}
	if records := tree.Effects("step-a"); len(records) != 2 {
		t.Fatalf("ledger length = %d, want 2", len(records))
	}
}

func TestSettleStepOutcomes(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	addStep(t, tree, "job-root", "step-b")
	addStep(t, tree, "job-root", "step-c")
	startStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-b")
	startStep(t, tree, "job-root", "step-c")
	mustBeginCancel(t, tree, "job-root", "drain")
	mustPropagate(t, tree, "job-root")

	aborted := mustSettle(t, tree, "step-a", impl.OutcomeAborted)
	if aborted.State != impl.StepSettledAborted || aborted.Outcome != impl.OutcomeAborted {
		t.Fatalf("aborted step = %+v, want settled_aborted", aborted)
	}
	committed := mustSettle(t, tree, "step-b", impl.OutcomeCommitted)
	if committed.State != impl.StepSettledCommit || committed.Outcome != impl.OutcomeCommitted {
		t.Fatalf("committed step = %+v, want settled_committed", committed)
	}
	if _, err := tree.SettleStep("step-c", "maybe"); !errors.Is(err, impl.ErrInvalidOutcome) {
		t.Fatalf("invalid outcome error = %v, want ErrInvalidOutcome", err)
	}
	if _, err := tree.SettleStep("step-a", impl.OutcomeAborted); !errors.Is(err, impl.ErrStepSettled) {
		t.Fatalf("repeat settlement error = %v, want ErrStepSettled", err)
	}
}

func TestCompleteCancelRequiresReceipts(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	addStep(t, tree, "job-root", "step-b")
	startStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-b")

	if _, err := tree.CompleteCancel("job-root"); !errors.Is(err, impl.ErrNotCanceling) {
		t.Fatalf("complete before cancel error = %v, want ErrNotCanceling", err)
	}

	mustBeginCancel(t, tree, "job-root", "drain")
	mustPropagate(t, tree, "job-root")
	mustSettle(t, tree, "step-a", impl.OutcomeAborted)

	if _, err := tree.CompleteCancel("job-root"); !errors.Is(err, impl.ErrSettlementIncomplete) {
		t.Fatalf("missing receipt error = %v, want ErrSettlementIncomplete", err)
	}
	if job := mustJob(t, tree, "job-root"); job.State == impl.JobCanceled {
		t.Fatalf("job must not be canceled while a receipt is missing")
	}
}

func TestCompleteCancelPartialWithLost(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	addStep(t, tree, "job-root", "step-b")
	addStep(t, tree, "job-root", "step-c")
	startStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-b")
	startStep(t, tree, "job-root", "step-c")

	if _, err := tree.RecordEffect("step-b", "eff-1"); err != nil {
		t.Fatalf("RecordEffect(eff-1) failed: %v", err)
	}
	mustBeginCancel(t, tree, "job-root", "drain")
	mustPropagate(t, tree, "job-root")
	mustSettle(t, tree, "step-a", impl.OutcomeAborted)
	mustSettle(t, tree, "step-b", impl.OutcomeCommitted)

	lost, err := tree.MarkLost("step-c")
	if err != nil {
		t.Fatalf("MarkLost(step-c) failed: %v", err)
	}
	if lost.State != impl.StepLost {
		t.Fatalf("lost step state = %q, want %q", lost.State, impl.StepLost)
	}

	report, err := tree.CompleteCancel("job-root")
	if err != nil {
		t.Fatalf("CompleteCancel failed: %v", err)
	}
	if report.State != impl.JobPartialCancel {
		t.Fatalf("report state = %q, want %q", report.State, impl.JobPartialCancel)
	}
	if report.Aborted != 1 || report.Committed != 1 {
		t.Fatalf("report counts = aborted %d committed %d, want 1/1", report.Aborted, report.Committed)
	}
	if len(report.Lost) != 1 || report.Lost[0] != "step-c" {
		t.Fatalf("report lost = %v, want [step-c]", report.Lost)
	}
	if report.LateEffects != 0 {
		t.Fatalf("report late effects = %d, want 0", report.LateEffects)
	}
	if job := mustJob(t, tree, "job-root"); job.State != impl.JobPartialCancel {
		t.Fatalf("job state = %q, want %q", job.State, impl.JobPartialCancel)
	}
}

func TestCompleteCancelAllAbortedAndSnapshot(t *testing.T) {
	tree := newCancelTree()
	addJob(t, tree, "job-root", "")
	addStep(t, tree, "job-root", "step-a")
	addStep(t, tree, "job-root", "step-b")
	startStep(t, tree, "job-root", "step-a")
	startStep(t, tree, "job-root", "step-b")
	mustBeginCancel(t, tree, "job-root", "drain")
	mustPropagate(t, tree, "job-root")
	mustSettle(t, tree, "step-a", impl.OutcomeAborted)
	mustSettle(t, tree, "step-b", impl.OutcomeAborted)

	report, err := tree.CompleteCancel("job-root")
	if err != nil {
		t.Fatalf("CompleteCancel failed: %v", err)
	}
	if report.State != impl.JobCanceled || report.Aborted != 2 || len(report.Lost) != 0 {
		t.Fatalf("report = %+v, want fully canceled with 2 aborted", report)
	}

	data, err := tree.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCancelTree()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if job := mustJob(t, restored, "job-root"); job.State != impl.JobCanceled {
		t.Fatalf("restored job state = %q, want %q", job.State, impl.JobCanceled)
	}
	if fence := mustFence(t, restored, "job-root"); fence.Number != 1 {
		t.Fatalf("restored fence number = %d, want 1", fence.Number)
	}
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
