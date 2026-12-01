package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-job-01"
)

func newJobGraph(maxNodes int) *impl.JobDependencyGeneration {
	return impl.NewJobDependencyGeneration(impl.GraphConfig{MaxNodes: maxNodes})
}

func mustRegisterNode(t *testing.T, g *impl.JobDependencyGeneration, id string) impl.DependencyNode {
	t.Helper()
	node, err := g.RegisterNode(id)
	if err != nil {
		t.Fatalf("RegisterNode(%q) failed: %v", id, err)
	}
	return node
}

func mustSubmitOutput(t *testing.T, g *impl.JobDependencyGeneration, id, fingerprint string) impl.OutputGeneration {
	t.Helper()
	gen, err := g.SubmitOutput(id, fingerprint)
	if err != nil {
		t.Fatalf("SubmitOutput(%q, %q) failed: %v", id, fingerprint, err)
	}
	return gen
}

func mustStartNode(t *testing.T, g *impl.JobDependencyGeneration, id string) impl.RunTicket {
	t.Helper()
	ticket, err := g.StartNode(id)
	if err != nil {
		t.Fatalf("StartNode(%q) failed: %v", id, err)
	}
	return ticket
}

func mustSubmitResult(t *testing.T, g *impl.JobDependencyGeneration, id, runID, fingerprint string) impl.OutputGeneration {
	t.Helper()
	gen, err := g.SubmitResult(id, runID, fingerprint)
	if err != nil {
		t.Fatalf("SubmitResult(%q, %q) failed: %v", id, runID, err)
	}
	return gen
}

func nodeByID(t *testing.T, g *impl.JobDependencyGeneration, id string) impl.DependencyNode {
	t.Helper()
	node, ok := g.Node(id)
	if !ok {
		t.Fatalf("node %q not found", id)
	}
	return node
}

func TestRegisterNodeValidation(t *testing.T) {
	g := newJobGraph(2)

	node := mustRegisterNode(t, g, "job-a")
	if node.State != impl.NodeStateFresh {
		t.Fatalf("new node state = %q, want %q", node.State, impl.NodeStateFresh)
	}
	if node.Generation != 0 {
		t.Fatalf("new node generation = %d, want 0", node.Generation)
	}
	if len(node.Upstreams) != 0 || len(node.Downstreams) != 0 {
		t.Fatalf("new node edges = %v/%v, want empty", node.Upstreams, node.Downstreams)
	}
	if _, err := g.RegisterNode("job-a"); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	if _, err := g.RegisterNode("   "); !errors.Is(err, impl.ErrInvalidNodeID) {
		t.Fatalf("blank node error = %v, want ErrInvalidNodeID", err)
	}
	mustRegisterNode(t, g, "job-b")
	if _, err := g.RegisterNode("job-c"); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("third node error = %v, want ErrNodeLimit", err)
	}
}

func TestAddDependencyValidation(t *testing.T) {
	g := newJobGraph(8)
	for _, id := range []string{"job-a", "job-b", "job-c"} {
		mustRegisterNode(t, g, id)
	}

	if err := g.AddDependency("job-a", "job-missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown upstream error = %v, want ErrNodeNotFound", err)
	}
	if err := g.AddDependency("job-missing", "job-a"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node error = %v, want ErrNodeNotFound", err)
	}
	if err := g.AddDependency("job-a", "job-a"); !errors.Is(err, impl.ErrSelfDependency) {
		t.Fatalf("self dependency error = %v, want ErrSelfDependency", err)
	}
	if err := g.AddDependency("job-a", "job-b"); err != nil {
		t.Fatalf("AddDependency(job-a, job-b) failed: %v", err)
	}
	if err := g.AddDependency("job-a", "job-b"); !errors.Is(err, impl.ErrDependencyExists) {
		t.Fatalf("duplicate dependency error = %v, want ErrDependencyExists", err)
	}
	if err := g.AddDependency("job-b", "job-a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle error = %v, want ErrCycle", err)
	}
	if err := g.AddDependency("job-c", "job-a"); err != nil {
		t.Fatalf("AddDependency(job-c, job-a) failed: %v", err)
	}
	if err := g.AddDependency("job-b", "job-c"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("indirect cycle error = %v, want ErrCycle", err)
	}
	node := nodeByID(t, g, "job-a")
	if len(node.Upstreams) != 1 || node.Upstreams[0] != "job-b" {
		t.Fatalf("job-a upstreams = %v, want [job-b]", node.Upstreams)
	}
}

func TestSubmitOutputCreatesGeneration(t *testing.T) {
	g := newJobGraph(4)
	mustRegisterNode(t, g, "job-a")

	gen := mustSubmitOutput(t, g, "job-a", "content-v1")
	if gen.Number != 1 || gen.State != impl.GenerationStateValid {
		t.Fatalf("first generation = %+v, want number 1 valid", gen)
	}
	if gen.Fingerprint != "content-v1" {
		t.Fatalf("first generation fingerprint = %q, want content-v1", gen.Fingerprint)
	}
	if gen.Duplicate {
		t.Fatal("first generation marked duplicate")
	}
	node := nodeByID(t, g, "job-a")
	if node.Generation != 1 || node.Fingerprint != "content-v1" || node.State != impl.NodeStateFresh {
		t.Fatalf("node after output = %+v, want generation 1 fresh", node)
	}
	if gens := g.Generations("job-a"); len(gens) != 1 {
		t.Fatalf("generation history length = %d, want 1", len(gens))
	}
}

func TestSubmitSameFingerprintDuplicate(t *testing.T) {
	g := newJobGraph(4)
	mustRegisterNode(t, g, "job-a")
	mustSubmitOutput(t, g, "job-a", "content-v1")

	again := mustSubmitOutput(t, g, "job-a", "content-v1")
	if !again.Duplicate {
		t.Fatalf("same fingerprint generation = %+v, want duplicate", again)
	}
	if again.Number != 1 {
		t.Fatalf("duplicate generation number = %d, want 1", again.Number)
	}
	if gens := g.Generations("job-a"); len(gens) != 1 {
		t.Fatalf("generation history length = %d, want 1 after duplicate", len(gens))
	}
	node := nodeByID(t, g, "job-a")
	if node.Generation != 1 || node.State != impl.NodeStateFresh {
		t.Fatalf("node after duplicate = %+v, want generation 1 fresh", node)
	}
}

func TestSubmitDifferentFingerprintSupersedes(t *testing.T) {
	g := newJobGraph(4)
	mustRegisterNode(t, g, "job-a")
	mustSubmitOutput(t, g, "job-a", "content-v1")

	gen := mustSubmitOutput(t, g, "job-a", "content-v2")
	if gen.Number != 2 || gen.Duplicate {
		t.Fatalf("second generation = %+v, want number 2 not duplicate", gen)
	}
	gens := g.Generations("job-a")
	if len(gens) != 2 {
		t.Fatalf("generation history length = %d, want 2", len(gens))
	}
	if gens[0].State != impl.GenerationStateSuperseded || gens[1].State != impl.GenerationStateValid {
		t.Fatalf("generation states = %q/%q, want superseded/valid", gens[0].State, gens[1].State)
	}
	node := nodeByID(t, g, "job-a")
	if node.Generation != 2 || node.Fingerprint != "content-v2" {
		t.Fatalf("node after replacement = %+v, want generation 2 content-v2", node)
	}
}

func TestInvalidationReachesTransitiveDownstream(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	mustRegisterNode(t, g, "job-c")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency(job-b, job-a) failed: %v", err)
	}
	if err := g.AddDependency("job-c", "job-b"); err != nil {
		t.Fatalf("AddDependency(job-c, job-b) failed: %v", err)
	}

	mustSubmitOutput(t, g, "job-a", "a-v1")
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateReady {
		t.Fatalf("direct downstream state = %q, want ready", state)
	}
	if state := nodeByID(t, g, "job-c").State; state != impl.NodeStateStale {
		t.Fatalf("indirect downstream state = %q, want stale before its input exists", state)
	}
	runB := mustStartNode(t, g, "job-b")
	mustSubmitResult(t, g, "job-b", runB.RunID, "b-v1")
	if state := nodeByID(t, g, "job-c").State; state != impl.NodeStateReady {
		t.Fatalf("indirect downstream state = %q, want ready after upstream output", state)
	}
	runC := mustStartNode(t, g, "job-c")
	mustSubmitResult(t, g, "job-c", runC.RunID, "c-v1")

	mustSubmitOutput(t, g, "job-a", "a-v2")
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateReady {
		t.Fatalf("direct downstream state after a-v2 = %q, want ready", state)
	}
	if state := nodeByID(t, g, "job-c").State; state != impl.NodeStateReady {
		t.Fatalf("indirect downstream state after a-v2 = %q, want ready", state)
	}
	if !nodeByID(t, g, "job-c").Invalid {
		t.Fatal("indirect downstream not marked invalid after a-v2")
	}
}

func TestPropagateInvalidationCountsOnce(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	mustRegisterNode(t, g, "job-c")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency(job-b, job-a) failed: %v", err)
	}
	if err := g.AddDependency("job-c", "job-b"); err != nil {
		t.Fatalf("AddDependency(job-c, job-b) failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")
	runB := mustStartNode(t, g, "job-b")
	mustSubmitResult(t, g, "job-b", runB.RunID, "b-v1")
	runC := mustStartNode(t, g, "job-c")
	mustSubmitResult(t, g, "job-c", runC.RunID, "c-v1")

	count, err := g.PropagateInvalidation("job-a")
	if err != nil {
		t.Fatalf("PropagateInvalidation failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("propagated node count = %d, want 2", count)
	}
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateReady {
		t.Fatalf("job-b state = %q, want ready", state)
	}
	if state := nodeByID(t, g, "job-c").State; state != impl.NodeStateReady {
		t.Fatalf("job-c state = %q, want ready", state)
	}
	count, err = g.PropagateInvalidation("job-a")
	if err != nil {
		t.Fatalf("second PropagateInvalidation failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("second propagated node count = %d, want 0", count)
	}
	if _, err := g.PropagateInvalidation("job-missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node propagation error = %v, want ErrNodeNotFound", err)
	}
}

func TestReadySetOrdered(t *testing.T) {
	g := newJobGraph(16)
	for _, id := range []string{"job-s1", "job-s2", "job-s3", "job-s4", "job-a", "job-b", "job-c", "job-stale"} {
		mustRegisterNode(t, g, id)
	}
	for _, id := range []string{"job-a", "job-b", "job-c"} {
		if err := g.AddDependency(id, "job-s1"); err != nil {
			t.Fatalf("AddDependency(%q, job-s1) failed: %v", id, err)
		}
	}
	if err := g.AddDependency("job-stale", "job-s4"); err != nil {
		t.Fatalf("AddDependency(job-stale, job-s4) failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-s1", "s1-v1")

	ready := g.ReadyNodes()
	want := []string{"job-a", "job-b", "job-c"}
	if len(ready) != len(want) {
		t.Fatalf("ready nodes = %v, want %v", ready, want)
	}
	for i := range want {
		if ready[i] != want[i] {
			t.Fatalf("ready nodes = %v, want %v", ready, want)
		}
	}
	ticket := mustStartNode(t, g, "job-b")
	ready = g.ReadyNodes()
	if len(ready) != 2 || ready[0] != "job-a" || ready[1] != "job-c" {
		t.Fatalf("ready nodes while job-b runs = %v, want [job-a job-c]", ready)
	}
	if ticket.NodeID != "job-b" {
		t.Fatalf("run ticket node = %q, want job-b", ticket.NodeID)
	}
}

func TestStartNodeRequiresReady(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}

	if _, err := g.StartNode("job-missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node start error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.StartNode("job-b"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("start before input error = %v, want ErrNotReady", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")
	ticket := mustStartNode(t, g, "job-b")
	if ticket.RunID == "" {
		t.Fatal("run ticket has empty run id")
	}
	if ticket.BaseGeneration != 0 {
		t.Fatalf("run ticket base generation = %d, want 0", ticket.BaseGeneration)
	}
	if len(ticket.DependsOn) != 1 || ticket.DependsOn["job-a"] != 1 {
		t.Fatalf("run ticket depends on = %v, want map[job-a:1]", ticket.DependsOn)
	}
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateRunning {
		t.Fatalf("started node state = %q, want running", state)
	}
	if _, err := g.StartNode("job-b"); !errors.Is(err, impl.ErrAlreadyRunning) {
		t.Fatalf("second start error = %v, want ErrAlreadyRunning", err)
	}
}

func TestSubmitResultSuccessUpdatesGeneration(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")

	first := mustStartNode(t, g, "job-b")
	gen := mustSubmitResult(t, g, "job-b", first.RunID, "b-v1")
	if gen.Number != 1 || gen.State != impl.GenerationStateValid {
		t.Fatalf("first result generation = %+v, want number 1 valid", gen)
	}
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateFresh {
		t.Fatalf("node state after success = %q, want fresh", state)
	}

	mustSubmitOutput(t, g, "job-a", "a-v2")
	second := mustStartNode(t, g, "job-b")
	gen = mustSubmitResult(t, g, "job-b", second.RunID, "b-v2")
	if gen.Number != 2 {
		t.Fatalf("second result generation number = %d, want 2", gen.Number)
	}
	gens := g.Generations("job-b")
	if len(gens) != 2 || gens[0].State != impl.GenerationStateSuperseded || gens[1].State != impl.GenerationStateValid {
		t.Fatalf("job-b generation history = %+v, want superseded then valid", gens)
	}
	node := nodeByID(t, g, "job-b")
	if node.Generation != 2 || node.Fingerprint != "b-v2" {
		t.Fatalf("job-b after second result = %+v, want generation 2 b-v2", node)
	}
	if node.DependsOn["job-a"] != 2 {
		t.Fatalf("job-b depends on = %v, want job-a generation 2", node.DependsOn)
	}
}

func TestSubmitResultRejectsChangedGeneration(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")

	ticket := mustStartNode(t, g, "job-b")
	mustSubmitOutput(t, g, "job-a", "a-v2")

	if _, err := g.SubmitResult("job-b", ticket.RunID, "b-late"); !errors.Is(err, impl.ErrGenerationChanged) {
		t.Fatalf("late result error = %v, want ErrGenerationChanged", err)
	}
	node := nodeByID(t, g, "job-b")
	if node.State != impl.NodeStateReady {
		t.Fatalf("node state after rejected result = %q, want ready", node.State)
	}
	if node.Generation != 0 {
		t.Fatalf("node generation after rejected result = %d, want 0", node.Generation)
	}
	if gens := g.Generations("job-b"); len(gens) != 0 {
		t.Fatalf("generation history after rejected result = %v, want empty", gens)
	}
	retry := mustStartNode(t, g, "job-b")
	if retry.RunID == ticket.RunID {
		t.Fatal("requeued node reused the discarded run id")
	}
	if retry.DependsOn["job-a"] != 2 {
		t.Fatalf("retry depends on = %v, want job-a generation 2", retry.DependsOn)
	}
}

func TestSubmitResultRunMismatchAndFail(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")
	ticket := mustStartNode(t, g, "job-b")

	if _, err := g.SubmitResult("job-b", "run-does-not-exist", "b-v1"); !errors.Is(err, impl.ErrRunMismatch) {
		t.Fatalf("wrong run id error = %v, want ErrRunMismatch", err)
	}
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateRunning {
		t.Fatalf("node state after wrong run id = %q, want running", state)
	}
	node, err := g.FailNode("job-b", ticket.RunID, "downstream timeout")
	if err != nil {
		t.Fatalf("FailNode failed: %v", err)
	}
	if node.State != impl.NodeStateFailed {
		t.Fatalf("failed node state = %q, want failed", node.State)
	}
	if node.FailureReason != "downstream timeout" {
		t.Fatalf("failure reason = %q, want downstream timeout", node.FailureReason)
	}
	if _, err := g.StartNode("job-b"); err != nil {
		t.Fatalf("retry after failure failed: %v", err)
	}
}

func TestSkipNodeExcludesFromReady(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")
	if state := nodeByID(t, g, "job-b").State; state != impl.NodeStateReady {
		t.Fatalf("job-b state = %q, want ready", state)
	}

	node, err := g.SkipNode("job-b")
	if err != nil {
		t.Fatalf("SkipNode failed: %v", err)
	}
	if node.State != impl.NodeStateSkipped {
		t.Fatalf("skipped node state = %q, want skipped", node.State)
	}
	if node.Generation != 0 {
		t.Fatalf("skipped node generation = %d, want 0", node.Generation)
	}
	if ready := g.ReadyNodes(); len(ready) != 0 {
		t.Fatalf("ready nodes after skip = %v, want empty", ready)
	}
	if _, err := g.StartNode("job-b"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("start skipped node error = %v, want ErrNotReady", err)
	}
	if _, err := g.SkipNode("job-missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("skip unknown node error = %v, want ErrNodeNotFound", err)
	}
}

func TestSnapshotRestoreGraph(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "job-a")
	mustRegisterNode(t, g, "job-b")
	mustRegisterNode(t, g, "job-c")
	mustRegisterNode(t, g, "job-d")
	if err := g.AddDependency("job-b", "job-a"); err != nil {
		t.Fatalf("AddDependency(job-b, job-a) failed: %v", err)
	}
	if err := g.AddDependency("job-c", "job-b"); err != nil {
		t.Fatalf("AddDependency(job-c, job-b) failed: %v", err)
	}
	mustSubmitOutput(t, g, "job-a", "a-v1")
	runB := mustStartNode(t, g, "job-b")
	mustSubmitResult(t, g, "job-b", runB.RunID, "b-v1")
	if _, err := g.SkipNode("job-d"); err != nil {
		t.Fatalf("SkipNode(job-d) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newJobGraph(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if state := nodeByID(t, restored, "job-a").State; state != impl.NodeStateFresh {
		t.Fatalf("restored job-a state = %q, want fresh", state)
	}
	if node := nodeByID(t, restored, "job-b"); node.Generation != 1 || node.Fingerprint != "b-v1" {
		t.Fatalf("restored job-b = %+v, want generation 1 b-v1", node)
	}
	if state := nodeByID(t, restored, "job-c").State; state != impl.NodeStateReady {
		t.Fatalf("restored job-c state = %q, want ready", state)
	}
	if state := nodeByID(t, restored, "job-d").State; state != impl.NodeStateSkipped {
		t.Fatalf("restored job-d state = %q, want skipped", state)
	}
	if gens := restored.Generations("job-b"); len(gens) != 1 {
		t.Fatalf("restored job-b generations = %d, want 1", len(gens))
	}
	mustSubmitOutput(t, restored, "job-a", "a-v2")
	if state := nodeByID(t, restored, "job-c").State; state != impl.NodeStateReady {
		t.Fatalf("restored job-c state after a-v2 = %q, want ready", state)
	}
	if !nodeByID(t, restored, "job-c").Invalid {
		t.Fatal("restored graph did not propagate invalidation")
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	g := newJobGraph(4)
	mustRegisterNode(t, g, "job-a")
	mustSubmitOutput(t, g, "job-a", "a-v1")

	if err := g.Restore([]byte(`{"nodes":[{"id":"job-a","state":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	node := nodeByID(t, g, "job-a")
	if node.Generation != 1 || node.Fingerprint != "a-v1" {
		t.Fatalf("node after malformed restore = %+v, want generation 1 a-v1", node)
	}
}
