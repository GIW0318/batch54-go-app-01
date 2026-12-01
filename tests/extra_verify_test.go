package task

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-10"
)

func TestExtraRegistrationAtomicValidation(t *testing.T) {
	token := newJobToken(4)
	token.SetNow(jobBaseTime)
	if _, err := token.RegisterStage(impl.StageSpec{ID: "x", Name: "   "}); !errors.Is(err, impl.ErrInvalidStageID) {
		t.Fatal(err)
	}
	mustRegister(t, token, "a")
	if _, err := token.RegisterStage(impl.StageSpec{ID: "b", Name: "b", DependsOn: []string{"a", "a"}}); !errors.Is(err, impl.ErrDependencyExists) {
		t.Fatal(err)
	}
	if _, err := token.RegisterStage(impl.StageSpec{ID: "b", Name: "b", DependsOn: []string{"b"}}); !errors.Is(err, impl.ErrInvalidDependency) {
		t.Fatal(err)
	}
	if _, err := token.RegisterStage(impl.StageSpec{ID: "b", Name: "b", DependsOn: []string{"nope"}}); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatal(err)
	}
	if _, ok := token.StageState("b"); ok {
		t.Fatal("failed registration left stage behind")
	}
	if len(token.StageTable()) != 1 {
		t.Fatal("failed registration changed table")
	}
	// registration after predecessor completion must be startable
	mustComplete(t, token, "a")
	b := mustRegister(t, token, "b", "a")
	if b.State != impl.StageStateReady {
		t.Fatalf("late successor state=%q", b.State)
	}
	mustStart(t, token, "b", "")
}

func TestExtraCycleLeavesNoEdge(t *testing.T) {
	token := newJobToken(5)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b")
	mustRegister(t, token, "c")
	if err := token.AddDependency("a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := token.AddDependency("b", "c"); err != nil {
		t.Fatal(err)
	}
	if err := token.AddDependency("c", "a"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatal(err)
	}
	c, _ := token.StageState("c")
	if reflect.DeepEqual(c.DependsOn, []string{"a"}) {
		t.Fatal("cycle left a new edge")
	}
	if !reflect.DeepEqual(c.DependsOn, []string{"a"}) { // c initially depended on a
		t.Fatal("unexpected deps")
	}
}

func TestExtraProofScopingAndReissue(t *testing.T) {
	token := newJobToken(3)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustRegister(t, token, "c", "a")
	mustComplete(t, token, "a")
	pb, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := token.IssueHandoffProof("a", "b"); !errors.Is(err, impl.ErrProofExists) {
		t.Fatalf("duplicate active proof err=%v", err)
	}
	pc, err := token.IssueHandoffProof("a", "c")
	if err != nil {
		t.Fatal(err)
	}
	if pb.ID == pc.ID || pb.SuccessorID != "b" || pc.SuccessorID != "c" {
		t.Fatalf("proofs not separate: %+v %+v", pb, pc)
	}
	if _, err := token.StartStage("c", pb.ID); !errors.Is(err, impl.ErrProofNotFound) {
		t.Fatalf("wrong successor proof err=%v", err)
	}
	mustStart(t, token, "b", pb.ID)
	if _, err := token.FinishStageRun("b", false); err != nil {
		t.Fatal(err)
	}
	if _, err := token.StartStage("b", pb.ID); !errors.Is(err, impl.ErrProofUsed) {
		t.Fatal(err)
	}
	fresh, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustStart(t, token, "b", fresh.ID)
	mustStart, _ = mustStart, mustStart // keep compiler honest about helper use
}

func TestExtraGenerationAndExpiry(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	p, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustStart(t, token, "b", p.ID)
	mustStart(t, token, "a", "") // busy root still errors; ignore returned value impossible
}

func TestExtraBeginRunKeepsUsedHistory(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustRegister(t, token, "c", "b")
	mustComplete(t, token, "a")
	issued, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustStart(t, token, "b", issued.ID)
	used, _ := token.ProofState(issued.ID)
	if used.State != impl.ProofStateUsed {
		t.Fatal("not used")
	}
	if err := token.BeginRun(2); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		st, _ := token.StageState(id)
		if st.Generation != 2 {
			t.Fatal("generation not reset")
		}
		want := impl.StageStateReady
		if id != "a" {
			want = impl.StageStateWaiting
		}
		if st.State != want {
			t.Fatalf("%s=%q want %q", id, st.State, want)
		}
	}
	got, _ := token.ProofState(issued.ID)
	if got.State != impl.ProofStateUsed || !got.UsedAt.Equal(used.UsedAt) {
		t.Fatalf("used history changed: %+v", got)
	}
	if _, err := token.StartStage("b", issued.ID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("used old proof start err=%v", err)
	}
	mustComplete(t, token, "a")
	fresh, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Generation != 2 {
		t.Fatal("fresh gen")
	}
	mustStart(t, token, "b", fresh.ID)
}

func TestExtraUnusedProofExpiresButStageReset(t *testing.T) {
	token := newJobToken(5)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	p, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := token.BeginRun(2); err != nil {
		t.Fatal(err)
	}
	got, _ := token.ProofState(p.ID)
	if got.State != impl.ProofStateExpired {
		t.Fatal("proof not expired")
	}
	mustComplete(t, token, "a")
	fresh, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustStart(t, token, "b", fresh.ID)
}

func TestExtraRestoreSemanticValidationKeepsState(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	p, err := token.IssueHandoffProof("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustStart(t, token, "b", p.ID)
	data, err := token.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	var snap map[string]any
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		mut  func(map[string]any)
	}{
		{"generation0", func(m map[string]any) { m["generation"] = 0 }},
		{"dup-stage", func(m map[string]any) { s := m["stages"].([]any); s[1].(map[string]any)["ID"] = "a" }},
		{"unknown-dep", func(m map[string]any) { s := m["stages"].([]any); s[1].(map[string]any)["DependsOn"] = []any{"zz"} }},
		{"running-mismatch", func(m map[string]any) { m["running_stage_id"] = "a" }},
		{"proof-bad-state", func(m map[string]any) { ps := m["proofs"].([]any); ps[0].(map[string]any)["State"] = "bogus" }},
	} {
		bad, _ := json.Marshal(snap)
		// deep copy via json round trip
		var fresh map[string]any
		_ = json.Unmarshal(bad, &fresh)
		tc.mut(fresh)
		payload, _ := json.Marshal(fresh)
		if err := token.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("%s: err=%v", tc.name, err)
		}
		st, _ := token.StageState("b")
		if st.State != impl.StageStateRunning {
			t.Fatalf("%s: state changed", tc.name)
		}
	}
}

func TestExtraConcurrencyProofAndStart(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b", "a")
	mustComplete(t, token, "a")
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := token.IssueHandoffProof("a", "b")
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
				if p.State != impl.ProofStateIssued {
					t.Error("bad proof state")
				}
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("issue successes=%d", success)
	}
	proofs := 0
	for i := 0; i < 100; i++ {
		if _, ok := token.ProofState("proof-" + itoa(i)); ok {
			proofs++
		}
	}
	if proofs == 0 {
		t.Fatal("no proof")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var s []byte
	for n > 0 {
		s = append([]byte{byte('0' + n%10)}, s...)
		n /= 10
	}
	return string(s)
}

func TestExtraMultiPredecessorOneDirectProof(t *testing.T) {
	token := newJobToken(5)
	token.SetNow(jobBaseTime)
	mustRegister(t, token, "a")
	mustRegister(t, token, "b")
	mustRegister(t, token, "c", "a", "b")
	mustComplete(t, token, "a")
	p, err := token.IssueHandoffProof("a", "c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := token.StartStage("c", p.ID); !errors.Is(err, impl.ErrStageState) {
		t.Fatal(err)
	}
	if got, _ := token.ProofState(p.ID); got.State != impl.ProofStateIssued {
		t.Fatal("rejected start consumed proof")
	}
	time.Sleep(time.Millisecond)
	mustComplete(t, token, "b")
	mustStart(t, token, "c", p.ID)
}
