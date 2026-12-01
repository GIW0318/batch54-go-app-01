package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-10"
)

var jobBaseTime = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

func newJobToken(maxStages int) *impl.JobStageHandoffToken {
	return impl.NewJobStageHandoffToken(impl.JobConfig{MaxStages: maxStages})
}

func mustRegister(t *testing.T, token *impl.JobStageHandoffToken, id string, deps ...string) impl.Stage {
	t.Helper()
	stage, err := token.RegisterStage(impl.StageSpec{ID: id, Name: "stage " + id, DependsOn: deps})
	if err != nil {
		t.Fatalf("RegisterStage(%q) failed: %v", id, err)
	}
	return stage
}

func mustComplete(t *testing.T, token *impl.JobStageHandoffToken, id string) impl.Stage {
	t.Helper()
	stage, err := token.CompleteStage(id)
	if err != nil {
		t.Fatalf("CompleteStage(%q) failed: %v", id, err)
	}
	return stage
}

func mustStart(t *testing.T, token *impl.JobStageHandoffToken, id, proofID string) impl.Stage {
	t.Helper()
	stage, err := token.StartStage(id, proofID)
	if err != nil {
		t.Fatalf("StartStage(%q, %q) failed: %v", id, proofID, err)
	}
	return stage
}

func TestRegisterStageInitialState(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)

	root := mustRegister(t, token, "prepare")
	if root.State != impl.StageStateReady {
		t.Fatalf("root state = %q, want %q", root.State, impl.StageStateReady)
	}
	if root.Generation != 1 {
		t.Fatalf("root generation = %d, want 1", root.Generation)
	}
	successor := mustRegister(t, token, "build", "prepare")
	if successor.State != impl.StageStateWaiting {
		t.Fatalf("successor state = %q, want %q", successor.State, impl.StageStateWaiting)
	}
	if len(token.StageTable()) != 2 {
		t.Fatalf("stage table length = %d, want 2", len(token.StageTable()))
	}
	if _, err := token.RegisterStage(impl.StageSpec{ID: "", Name: "blank"}); !errors.Is(err, impl.ErrInvalidStageID) {
		t.Fatalf("blank stage id error = %v, want ErrInvalidStageID", err)
	}
	if _, err := token.RegisterStage(impl.StageSpec{ID: "build", Name: "again"}); !errors.Is(err, impl.ErrStageExists) {
		t.Fatalf("duplicate stage error = %v, want ErrStageExists", err)
	}
	if _, err := token.RegisterStage(impl.StageSpec{ID: "ship", Name: "ship", DependsOn: []string{"missing"}}); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown dependency error = %v, want ErrStageNotFound", err)
	}
}

func TestAddDependencyValidationAndCycle(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b")
	mustRegister(t, token, "c")

	if err := token.AddDependency("b", "a"); err != nil {
		t.Fatalf("AddDependency(b, a) failed: %v", err)
	}
	if err := token.AddDependency("b", "a"); !errors.Is(err, impl.ErrDependencyExists) {
		t.Fatalf("duplicate dependency error = %v, want ErrDependencyExists", err)
	}
	if err := token.AddDependency("b", "b"); !errors.Is(err, impl.ErrInvalidDependency) {
		t.Fatalf("self dependency error = %v, want ErrInvalidDependency", err)
	}
	if err := token.AddDependency("b", "missing"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown predecessor error = %v, want ErrStageNotFound", err)
	}
	if err := token.AddDependency("a", "b"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("cycle error = %v, want ErrDependencyCycle", err)
	}
	state, _ := token.StageState("b")
	if state.State != impl.StageStateWaiting {
		t.Fatalf("b state = %q, want %q", state.State, impl.StageStateWaiting)
	}
	mustComplete(t, token, "a")
	state, _ = token.StageState("b")
	if state.State != impl.StageStateReady {
		t.Fatalf("b state after predecessor completion = %q, want %q", state.State, impl.StageStateReady)
	}
}

func TestStageLimit(t *testing.T) {
	token := newJobToken(2)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "one")
	mustRegister(t, token, "two")
	if _, err := token.RegisterStage(impl.StageSpec{ID: "three", Name: "three"}); !errors.Is(err, impl.ErrStageLimit) {
		t.Fatalf("third stage error = %v, want ErrStageLimit", err)
	}
	if len(token.StageTable()) != 2 {
		t.Fatalf("stage table length = %d, want 2", len(token.StageTable()))
	}
}

func TestCompleteStageStates(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")

	done := mustComplete(t, token, "a")
	if done.State != impl.StageStateCompleted {
		t.Fatalf("completed state = %q, want %q", done.State, impl.StageStateCompleted)
	}
	if !done.CompletedAt.Equal(jobBaseTime) {
		t.Fatalf("completed time = %v, want %v", done.CompletedAt, jobBaseTime)
	}
	if _, err := token.CompleteStage("a"); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("repeat complete error = %v, want ErrStageState", err)
	}
	if _, err := token.CompleteStage("b"); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("complete waiting stage error = %v, want ErrStageState", err)
	}
}

func TestIssueProofRequiresCompletedPredecessor(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")

	if _, err := token.IssueHandoffProof("a", "b"); !errors.Is(err, impl.ErrProofNotIssuable) {
		t.Fatalf("issue before completion error = %v, want ErrProofNotIssuable", err)
	}
	mustComplete(t, token, "a")
	proof, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}
	if proof.PredecessorID != "a" || proof.SuccessorID != "b" {
		t.Fatalf("proof binding = %s -> %s, want a -> b", proof.PredecessorID, proof.SuccessorID)
	}
	if proof.Generation != 1 || proof.State != impl.ProofStateIssued {
		t.Fatalf("proof generation/state = %d/%q, want 1/%q", proof.Generation, proof.State, impl.ProofStateIssued)
	}
	if !proof.IssuedAt.Equal(jobBaseTime) {
		t.Fatalf("proof issued time = %v, want %v", proof.IssuedAt, jobBaseTime)
	}
}

func TestIssueProofRequiresDirectDependency(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustRegister(t, token, "c", "b")
	mustComplete(t, token, "a")

	if _, err := token.IssueHandoffProof("a", "c"); !errors.Is(err, impl.ErrInvalidDependency) {
		t.Fatalf("indirect dependency error = %v, want ErrInvalidDependency", err)
	}
}

func TestStartRootStageWithoutProof(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")

	running := mustStart(t, token, "a", "")
	if running.State != impl.StageStateRunning {
		t.Fatalf("root state = %q, want %q", running.State, impl.StageStateRunning)
	}
	if _, err := token.StartStage("a", ""); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("repeat start error = %v, want ErrStageState", err)
	}
	if _, err := token.FinishStageRun("a", true); err != nil {
		t.Fatalf("FinishStageRun failed: %v", err)
	}
	if _, err := token.StartStage("a", ""); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("start completed stage error = %v, want ErrStageState", err)
	}
}

func TestStartRequiresProof(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")

	if _, err := token.StartStage("b", ""); !errors.Is(err, impl.ErrProofRequired) {
		t.Fatalf("missing proof error = %v, want ErrProofRequired", err)
	}
	if _, err := token.StartStage("b", "missing"); !errors.Is(err, impl.ErrProofNotFound) {
		t.Fatalf("unknown proof error = %v, want ErrProofNotFound", err)
	}
	state, _ := token.StageState("b")
	if state.State != impl.StageStateReady {
		t.Fatalf("b state = %q, want %q", state.State, impl.StageStateReady)
	}
}

func TestProofConsumedOnce(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	proof, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}

	mustStart(t, token, "b", proof.ID)
	used, ok := token.ProofState(proof.ID)
	if !ok || used.State != impl.ProofStateUsed {
		t.Fatalf("proof state = %+v, want used", used)
	}
	if !used.UsedAt.Equal(jobBaseTime) {
		t.Fatalf("proof used time = %v, want %v", used.UsedAt, jobBaseTime)
	}
	if _, err := token.FinishStageRun("b", false); err != nil {
		t.Fatalf("FinishStageRun failed: %v", err)
	}
	if _, err := token.StartStage("b", proof.ID); !errors.Is(err, impl.ErrProofUsed) {
		t.Fatalf("reuse proof error = %v, want ErrProofUsed", err)
	}
}

func TestStartRequiresAllPredecessorsCompleted(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b")
	mustRegister(t, token, "c", "a", "b")
	mustComplete(t, token, "a")
	proof, err := token.IssueHandoffProof("a", "c")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}

	if _, err := token.StartStage("c", proof.ID); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("start with incomplete predecessor error = %v, want ErrStageState", err)
	}
	still, ok := token.ProofState(proof.ID)
	if !ok || still.State != impl.ProofStateIssued {
		t.Fatalf("proof after rejected start = %+v, want issued", still)
	}
	state, _ := token.StageState("c")
	if state.State != impl.StageStateWaiting {
		t.Fatalf("c state = %q, want %q", state.State, impl.StageStateWaiting)
	}

	mustComplete(t, token, "b")
	mustStart(t, token, "c", proof.ID)
}

func TestStartRejectedWhileAnotherStageRunning(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b")
	mustStart(t, token, "a", "")

	if _, err := token.StartStage("b", ""); !errors.Is(err, impl.ErrStageBusy) {
		t.Fatalf("start while busy error = %v, want ErrStageBusy", err)
	}
	state, _ := token.StageState("b")
	if state.State != impl.StageStateReady {
		t.Fatalf("b state = %q, want %q", state.State, impl.StageStateReady)
	}
}

func TestFinishStageRunOutcomes(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")

	mustStart(t, token, "a", "")
	failed, err := token.FinishStageRun("a", false)
	if err != nil {
		t.Fatalf("FinishStageRun(false) failed: %v", err)
	}
	if failed.State != impl.StageStateReady {
		t.Fatalf("failed run state = %q, want %q", failed.State, impl.StageStateReady)
	}
	mustStart(t, token, "a", "")
	passed, err := token.FinishStageRun("a", true)
	if err != nil {
		t.Fatalf("FinishStageRun(true) failed: %v", err)
	}
	if passed.State != impl.StageStateCompleted {
		t.Fatalf("successful run state = %q, want %q", passed.State, impl.StageStateCompleted)
	}
	if !passed.CompletedAt.Equal(jobBaseTime) {
		t.Fatalf("completed time = %v, want %v", passed.CompletedAt, jobBaseTime)
	}
	if _, err := token.FinishStageRun("a", true); !errors.Is(err, impl.ErrStageState) {
		t.Fatalf("finish non-running error = %v, want ErrStageState", err)
	}
}

func TestBeginRunExpiresProofs(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	oldProof, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}

	if err := token.BeginRun(1); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("same generation error = %v, want ErrInvalidGeneration", err)
	}
	if err := token.BeginRun(2); err != nil {
		t.Fatalf("BeginRun(2) failed: %v", err)
	}
	state, _ := token.StageState("a")
	if state.State != impl.StageStateReady || state.Generation != 2 {
		t.Fatalf("a after new run = %+v, want ready generation 2", state)
	}
	expired, ok := token.ProofState(oldProof.ID)
	if !ok || expired.State != impl.ProofStateExpired {
		t.Fatalf("old proof = %+v, want expired", expired)
	}

	mustComplete(t, token, "a")
	if _, err := token.StartStage("b", oldProof.ID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation proof error = %v, want ErrStaleGeneration", err)
	}
	fresh, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("fresh IssueHandoffProof failed: %v", err)
	}
	if fresh.Generation != 2 {
		t.Fatalf("fresh proof generation = %d, want 2", fresh.Generation)
	}
	mustStart(t, token, "b", fresh.ID)
}

func TestSnapshotRestoreStageTable(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	proof, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}
	mustStart(t, token, "b", proof.ID)

	data, err := token.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJobToken(5)
	restored.SetNow(jobBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.StageState("b")
	if !ok || state.State != impl.StageStateRunning || state.Generation != 1 {
		t.Fatalf("restored b = %+v, want running generation 1", state)
	}
	restoredProof, ok := restored.ProofState(proof.ID)
	if !ok || restoredProof.State != impl.ProofStateUsed {
		t.Fatalf("restored proof = %+v, want used", restoredProof)
	}
	if _, ok := restored.StageState("a"); !ok {
		t.Fatal("restored stage a not found")
	}
	if err := restored.Restore([]byte(`{"generation":1,"stages":[{"id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := restored.StageState("b"); !ok || state.State != impl.StageStateRunning {
		t.Fatalf("b after malformed restore = %+v, want running", state)
	}
}

func TestConcurrentStartUsesProofOnce(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	proof, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatalf("IssueHandoffProof failed: %v", err)
	}

	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, results[idx] = token.StartStage("b", proof.ID)
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful starts = %d, want 1 (results %v)", success, results)
	}
	state, _ := token.StageState("b")
	if state.State != impl.StageStateRunning {
		t.Fatalf("b state = %q, want %q", state.State, impl.StageStateRunning)
	}
}
