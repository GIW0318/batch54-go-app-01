package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-job-01"
)

func TestEdgeSameFingerprintUpstreamDoesNotInterruptRunningDownstream(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "upstream")
	mustRegisterNode(t, g, "downstream")
	if err := g.AddDependency("downstream", "upstream"); err != nil {
		t.Fatal(err)
	}
	mustSubmitOutput(t, g, "upstream", "same-v1")
	ticket := mustStartNode(t, g, "downstream")

	duplicate := mustSubmitOutput(t, g, "upstream", "same-v1")
	if !duplicate.Duplicate || duplicate.Number != 1 || duplicate.SubmitSeq != 1 {
		t.Fatalf("duplicate submission = %+v, want generation 1 duplicate", duplicate)
	}
	downstream := nodeByID(t, g, "downstream")
	if downstream.State != impl.NodeStateRunning || downstream.RunID != ticket.RunID {
		t.Fatalf("running downstream changed after duplicate: %+v", downstream)
	}

	result := mustSubmitResult(t, g, "downstream", ticket.RunID, "downstream-v1")
	if result.Number != 1 || result.State != impl.GenerationStateValid {
		t.Fatalf("result after duplicate upstream = %+v", result)
	}
	if downstream := nodeByID(t, g, "downstream"); downstream.State != impl.NodeStateFresh {
		t.Fatalf("downstream state = %q, want fresh", downstream.State)
	}
}

func TestEdgeChangedUpstreamInvalidatesRunningResult(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "upstream")
	mustRegisterNode(t, g, "downstream")
	if err := g.AddDependency("downstream", "upstream"); err != nil {
		t.Fatal(err)
	}
	mustSubmitOutput(t, g, "upstream", "v1")
	ticket := mustStartNode(t, g, "downstream")
	mustSubmitOutput(t, g, "upstream", "v2")

	if _, err := g.SubmitResult("downstream", ticket.RunID, "late"); !errors.Is(err, impl.ErrGenerationChanged) {
		t.Fatalf("late result error = %v, want ErrGenerationChanged", err)
	}
	downstream := nodeByID(t, g, "downstream")
	if downstream.State != impl.NodeStateReady || downstream.RunID != "" {
		t.Fatalf("rejected run node = %+v, want ready without run id", downstream)
	}
	retry := mustStartNode(t, g, "downstream")
	if retry.RunID == ticket.RunID || retry.DependsOn["upstream"] != 2 {
		t.Fatalf("retry ticket = %+v, want new run on upstream generation 2", retry)
	}
}

func TestEdgeSkipOneOfMultipleUpstreamsKeepsGeneration(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "up-one")
	mustRegisterNode(t, g, "up-two")
	mustRegisterNode(t, g, "report")
	if err := g.AddDependency("report", "up-one"); err != nil {
		t.Fatal(err)
	}
	if err := g.AddDependency("report", "up-two"); err != nil {
		t.Fatal(err)
	}
	mustSubmitOutput(t, g, "up-one", "one-v1")
	mustSubmitOutput(t, g, "up-two", "two-v1")

	skipped, err := g.SkipNode("up-two")
	if err != nil {
		t.Fatal(err)
	}
	if skipped.State != impl.NodeStateSkipped || skipped.Generation != 1 || skipped.Fingerprint != "two-v1" {
		t.Fatalf("skipped upstream = %+v, want retained generation 1", skipped)
	}
	report := nodeByID(t, g, "report")
	if report.State != impl.NodeStateReady {
		t.Fatalf("report state after skip = %q, want ready", report.State)
	}
	if report.DependsOn["up-one"] != 1 || report.DependsOn["up-two"] != 1 {
		t.Fatalf("report input snapshot = %v", report.DependsOn)
	}
	if ready := g.ReadyNodes(); len(ready) != 1 || ready[0] != "report" {
		t.Fatalf("ready = %v, want [report]", ready)
	}

	ticket := mustStartNode(t, g, "report")
	if ticket.DependsOn["up-two"] != 1 {
		t.Fatalf("start snapshot dropped skipped upstream: %v", ticket.DependsOn)
	}
	if result := mustSubmitResult(t, g, "report", ticket.RunID, "report-v1"); result.Number != 1 {
		t.Fatalf("report result = %+v", result)
	}
}

func TestEdgePropagationCountsDiamondOncePerCall(t *testing.T) {
	g := newJobGraph(8)
	for _, id := range []string{"source", "left", "right", "sink"} {
		mustRegisterNode(t, g, id)
	}
	mustAddDependency(t, g, "left", "source")
	mustAddDependency(t, g, "right", "source")
	mustAddDependency(t, g, "sink", "left")
	mustAddDependency(t, g, "sink", "right")

	count, err := g.PropagateInvalidation("source")
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("first diamond propagation count = %d, want 3", count)
	}
	count, err = g.PropagateInvalidation("source")
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("repeat propagation count = %d, want 0", count)
	}
	if state := nodeByID(t, g, "sink").State; state != impl.NodeStateStale {
		t.Fatalf("sink with missing inputs state = %q, want stale", state)
	}
}

func TestEdgeFailurePreservesOutputAndAllowsRetry(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "upstream")
	mustRegisterNode(t, g, "worker")
	mustAddDependency(t, g, "worker", "upstream")
	mustSubmitOutput(t, g, "upstream", "u-v1")
	first := mustStartNode(t, g, "worker")
	mustSubmitResult(t, g, "worker", first.RunID, "worker-v1")

	mustSubmitOutput(t, g, "upstream", "u-v2")
	rerun := mustStartNode(t, g, "worker")
	if rerun.BaseGeneration != 1 {
		t.Fatalf("rerun base generation = %d, want retained worker generation 1", rerun.BaseGeneration)
	}
	failed, err := g.FailNode("worker", rerun.RunID, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != impl.NodeStateFailed || failed.FailureReason != "boom" || failed.Generation != 1 || failed.Fingerprint != "worker-v1" {
		t.Fatalf("failed worker = %+v", failed)
	}
	retry, err := g.StartNode("worker")
	if err != nil {
		t.Fatalf("retry after failure failed: %v", err)
	}
	if retry.RunID == rerun.RunID || retry.DependsOn["upstream"] != 2 {
		t.Fatalf("failure retry ticket = %+v", retry)
	}
}

func TestEdgeSnapshotRestoresActiveRun(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "upstream")
	mustRegisterNode(t, g, "worker")
	mustAddDependency(t, g, "worker", "upstream")
	mustSubmitOutput(t, g, "upstream", "u-v1")
	ticket := mustStartNode(t, g, "worker")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	restored := newJobGraph(8)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	worker := nodeByID(t, restored, "worker")
	if worker.State != impl.NodeStateRunning || worker.RunID != ticket.RunID {
		t.Fatalf("restored worker = %+v, want active run %q", worker, ticket.RunID)
	}
	result, err := restored.SubmitResult("worker", ticket.RunID, "worker-v1")
	if err != nil {
		t.Fatalf("restored active run result failed: %v", err)
	}
	if result.Number != 1 || result.Fingerprint != "worker-v1" {
		t.Fatalf("restored run result = %+v", result)
	}
}

func TestEdgeSubmitResultSameFingerprintDoesNotPropagate(t *testing.T) {
	g := newJobGraph(8)
	mustRegisterNode(t, g, "source")
	mustRegisterNode(t, g, "card")
	mustRegisterNode(t, g, "summary")
	mustAddDependency(t, g, "card", "source")
	mustAddDependency(t, g, "summary", "card")

	mustSubmitOutput(t, g, "source", "source-v1")
	cardRun := mustStartNode(t, g, "card")
	mustSubmitResult(t, g, "card", cardRun.RunID, "card-v1")
	summaryRun := mustStartNode(t, g, "summary")
	mustSubmitResult(t, g, "summary", summaryRun.RunID, "summary-v1")

	mustSubmitOutput(t, g, "source", "source-v2")

	recheckSummary := mustStartNode(t, g, "summary")
	sameSummary := mustSubmitResult(t, g, "summary", recheckSummary.RunID, "summary-v1")
	if sameSummary.Number != 1 || len(g.Generations("summary")) != 1 {
		t.Fatalf("same summary result advanced generation: %+v history=%d", sameSummary, len(g.Generations("summary")))
	}
	if summary := nodeByID(t, g, "summary"); summary.State != impl.NodeStateFresh || summary.Invalid {
		t.Fatalf("summary after same result = %+v, want fresh and valid", summary)
	}

	recheckCard := mustStartNode(t, g, "card")
	sameCard := mustSubmitResult(t, g, "card", recheckCard.RunID, "card-v1")
	if sameCard.Number != 1 || !sameCard.Duplicate || len(g.Generations("card")) != 1 {
		t.Fatalf("same card result = %+v history=%d, want current generation duplicate", sameCard, len(g.Generations("card")))
	}
	summary := nodeByID(t, g, "summary")
	if summary.State != impl.NodeStateFresh || summary.Invalid || summary.Generation != 1 {
		t.Fatalf("downstream changed after same-fingerprint result: %+v", summary)
	}
	if ready := g.ReadyNodes(); len(ready) != 0 {
		t.Fatalf("ready nodes after idempotent results = %v, want empty", ready)
	}
}

func TestEdgeRestoreSemanticallyInvalidKeepsCurrentGraph(t *testing.T) {
	g := newJobGraph(4)
	mustRegisterNode(t, g, "job-a")
	mustSubmitOutput(t, g, "job-a", "a-v1")

	bad := []byte(`{"schema":"gsb-batch54-go-app-job-01","version":1,"nodes":[{"id":"job-a","state":"running","run_id":"missing"}],"generations":{},"runs":[]}`)
	if err := g.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("semantic invalid restore error = %v, want ErrBadSnapshot", err)
	}
	node := nodeByID(t, g, "job-a")
	if node.Generation != 1 || node.Fingerprint != "a-v1" {
		t.Fatalf("current graph changed after failed restore: %+v", node)
	}
}

func TestEdgeConcurrentOperationsKeepSnapshotConsistent(t *testing.T) {
	g := newJobGraph(32)
	mustRegisterNode(t, g, "source")
	mustRegisterNode(t, g, "worker")
	mustAddDependency(t, g, "worker", "source")

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			fingerprint := fmt.Sprintf("source-v%d", index)
			if _, err := g.SubmitOutput("source", fingerprint); err != nil {
				t.Errorf("SubmitOutput concurrent %d: %v", index, err)
			}
			_ = g.ReadyNodes()
			if _, err := g.Snapshot(); err != nil {
				t.Errorf("Snapshot concurrent %d: %v", index, err)
			}
		}(i)
	}
	wg.Wait()

	data, err := g.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := newJobGraph(32)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restored concurrent snapshot: %v", err)
	}
	if len(restored.Generations("source")) != 16 {
		t.Fatalf("restored source generations = %d, want 16", len(restored.Generations("source")))
	}
}

func mustAddDependency(t *testing.T, g *impl.JobDependencyGeneration, nodeID, upstreamID string) {
	t.Helper()
	if err := g.AddDependency(nodeID, upstreamID); err != nil {
		t.Fatalf("AddDependency(%q, %q): %v", nodeID, upstreamID, err)
	}
}
