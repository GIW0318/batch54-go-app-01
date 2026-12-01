package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-04"
)

var publisherBaseTime = time.Date(2026, 6, 8, 9, 0, 0, 0, time.UTC)

func newPublisher(maxGenerations, maxRuns int) *impl.JobOutputGenerationPublisher {
	p := impl.NewJobOutputGenerationPublisher(impl.GenerationConfig{
		MaxGenerations: maxGenerations,
		MaxRuns:        maxRuns,
	})
	p.SetNow(publisherBaseTime)
	return p
}

func openGenerationOK(t *testing.T, p *impl.JobOutputGenerationPublisher, runID string, gen int64, digest string, size int64) impl.Generation {
	t.Helper()
	g, err := p.OpenGeneration(runID, gen, digest, size)
	if err != nil {
		t.Fatalf("OpenGeneration(%q,%d) failed: %v", runID, gen, err)
	}
	return g
}

func validateGenerationOK(t *testing.T, p *impl.JobOutputGenerationPublisher, runID string, gen int64, digest string) impl.Generation {
	t.Helper()
	g, err := p.ValidateGeneration(runID, gen, digest)
	if err != nil {
		t.Fatalf("ValidateGeneration(%q,%d) failed: %v", runID, gen, err)
	}
	return g
}

func publishGenerationOK(t *testing.T, p *impl.JobOutputGenerationPublisher, runID string, gen int64) impl.PublishResult {
	t.Helper()
	res, err := p.Publish(runID, gen)
	if err != nil {
		t.Fatalf("Publish(%q,%d) failed: %v", runID, gen, err)
	}
	return res
}

func TestOpenGenerationStartsRecorded(t *testing.T) {
	p := newPublisher(8, 4)

	if _, err := p.OpenGeneration("   ", 1, "digest-a", 10); !errors.Is(err, impl.ErrInvalidRunID) {
		t.Fatalf("blank run id error = %v, want ErrInvalidRunID", err)
	}
	if _, err := p.OpenGeneration("run-1", 0, "digest-a", 10); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("zero generation error = %v, want ErrInvalidGeneration", err)
	}
	if _, err := p.OpenGeneration("run-1", -3, "digest-a", 10); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("negative generation error = %v, want ErrInvalidGeneration", err)
	}
	if _, err := p.OpenGeneration("run-1", 1, "  ", 10); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := p.OpenGeneration("run-1", 1, "digest-a", -1); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("negative size error = %v, want ErrInvalidSize", err)
	}

	g := openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	if g.State != impl.GenerationRecorded {
		t.Fatalf("new generation state = %q, want %q", g.State, impl.GenerationRecorded)
	}
	if g.Gen != 1 || g.Digest != "digest-a" || g.Size != 10 {
		t.Fatalf("new generation = %+v, want gen 1 digest-a size 10", g)
	}
	if !g.CreatedAt.Equal(publisherBaseTime) {
		t.Fatalf("CreatedAt = %v, want %v", g.CreatedAt, publisherBaseTime)
	}
	if g.ReadOnly || g.PublishCount != 0 || !g.ValidatedAt.IsZero() || !g.PublishedAt.IsZero() {
		t.Fatalf("new generation flags = %+v, want mutable, unpublished and not validated", g)
	}
	stored, ok := p.GenerationState("run-1", 1)
	if !ok || stored.Gen != 1 || stored.Digest != "digest-a" {
		t.Fatalf("GenerationState(run-1,1) = %+v/%v, want recorded generation", stored, ok)
	}
	if _, ok := p.GenerationState("run-1", 2); ok {
		t.Fatal("GenerationState(run-1,2) reported a generation that was never opened")
	}
	if _, err := p.Generations("ghost"); !errors.Is(err, impl.ErrRunNotFound) {
		t.Fatalf("Generations(ghost) error = %v, want ErrRunNotFound", err)
	}
}

func TestOpenGenerationRequiresStrictlyIncreasingNumbers(t *testing.T) {
	p := newPublisher(8, 4)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	if _, err := p.OpenGeneration("run-1", 1, "digest-a", 10); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("lower generation error = %v, want ErrGenerationRegression", err)
	}
	if _, err := p.OpenGeneration("run-1", 2, "digest-b2", 21); !errors.Is(err, impl.ErrGenerationExists) {
		t.Fatalf("duplicate generation error = %v, want ErrGenerationExists", err)
	}
	openGenerationOK(t, p, "run-1", 3, "digest-c", 30)

	gens, err := p.Generations("run-1")
	if err != nil {
		t.Fatalf("Generations(run-1) failed: %v", err)
	}
	if len(gens) != 2 {
		t.Fatalf("generations = %d, want 2", len(gens))
	}
	if gens[0].Gen != 2 || gens[1].Gen != 3 {
		t.Fatalf("generation order = [%d,%d], want [2,3]", gens[0].Gen, gens[1].Gen)
	}
}

func TestGenerationLimitPerRun(t *testing.T) {
	p := newPublisher(2, 4)

	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	if _, err := p.OpenGeneration("run-1", 3, "digest-c", 30); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("over generation limit error = %v, want ErrGenerationLimit", err)
	}
	gens, err := p.Generations("run-1")
	if err != nil {
		t.Fatalf("Generations(run-1) failed: %v", err)
	}
	if len(gens) != 2 {
		t.Fatalf("generations after refused open = %d, want 2", len(gens))
	}
}

func TestRunLimitAppliesToNewRuns(t *testing.T) {
	p := newPublisher(8, 1)

	openGenerationOK(t, p, "run-a", 1, "digest-a", 10)
	if _, err := p.OpenGeneration("run-b", 1, "digest-b", 10); !errors.Is(err, impl.ErrRunLimit) {
		t.Fatalf("second run error = %v, want ErrRunLimit", err)
	}
	openGenerationOK(t, p, "run-a", 2, "digest-a2", 11)
	if got := p.RunCount(); got != 1 {
		t.Fatalf("RunCount = %d, want 1", got)
	}
}

func TestValidateGenerationRecordsSuccess(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)

	g := validateGenerationOK(t, p, "run-1", 1, "digest-a")
	if g.State != impl.GenerationValidated {
		t.Fatalf("validated state = %q, want %q", g.State, impl.GenerationValidated)
	}
	if !g.ValidatedAt.Equal(publisherBaseTime) {
		t.Fatalf("ValidatedAt = %v, want %v", g.ValidatedAt, publisherBaseTime)
	}
	again := validateGenerationOK(t, p, "run-1", 1, "digest-a")
	if again.State != impl.GenerationValidated || !again.ValidatedAt.Equal(g.ValidatedAt) {
		t.Fatalf("repeated validation = %+v, want the original validated record", again)
	}
	if _, err := p.ValidateGeneration("run-1", 9, "digest-a"); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("validation of unknown generation error = %v, want ErrGenerationNotFound", err)
	}
	if _, err := p.ValidateGeneration("ghost", 1, "digest-a"); !errors.Is(err, impl.ErrRunNotFound) {
		t.Fatalf("validation on unknown run error = %v, want ErrRunNotFound", err)
	}
}

func TestValidateGenerationRejectsDigestMismatch(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)

	if _, err := p.ValidateGeneration("run-1", 1, "digest-other"); !errors.Is(err, impl.ErrValidationFailed) {
		t.Fatalf("mismatched digest error = %v, want ErrValidationFailed", err)
	}
	g, ok := p.GenerationState("run-1", 1)
	if !ok || g.State != impl.GenerationValidationFailed {
		t.Fatalf("state after mismatch = %+v, want %q", g, impl.GenerationValidationFailed)
	}
	if !g.ValidatedAt.IsZero() {
		t.Fatalf("ValidatedAt after mismatch = %v, want zero", g.ValidatedAt)
	}
	if _, err := p.ValidateGeneration("run-1", 1, "digest-a"); !errors.Is(err, impl.ErrValidationClosed) {
		t.Fatalf("revalidation of failed generation error = %v, want ErrValidationClosed", err)
	}
	if _, err := p.Publish("run-1", 1); !errors.Is(err, impl.ErrNotValidated) {
		t.Fatalf("publish of failed generation error = %v, want ErrNotValidated", err)
	}
}

func TestPublishRequiresValidatedGeneration(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)

	if _, err := p.Publish("run-1", 1); !errors.Is(err, impl.ErrNotValidated) {
		t.Fatalf("publish before validation error = %v, want ErrNotValidated", err)
	}
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	if _, err := p.Publish("run-1", 2); !errors.Is(err, impl.ErrNotValidated) {
		t.Fatalf("publish of unvalidated generation error = %v, want ErrNotValidated", err)
	}
	if _, err := p.Publish("run-1", 9); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("publish of unknown generation error = %v, want ErrGenerationNotFound", err)
	}
	if _, err := p.Publish("ghost", 1); !errors.Is(err, impl.ErrRunNotFound) {
		t.Fatalf("publish on unknown run error = %v, want ErrRunNotFound", err)
	}
}

func TestFirstPublishSetsDownstreamView(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")

	if _, err := p.Downstream("run-1"); !errors.Is(err, impl.ErrNoPublishedGeneration) {
		t.Fatalf("downstream before publish error = %v, want ErrNoPublishedGeneration", err)
	}
	if _, err := p.CurrentGeneration("run-1"); !errors.Is(err, impl.ErrNoPublishedGeneration) {
		t.Fatalf("current before publish error = %v, want ErrNoPublishedGeneration", err)
	}

	res := publishGenerationOK(t, p, "run-1", 1)
	if !res.Published || res.AlreadyPublished || res.Gen != 1 || res.PreviousGen != 0 {
		t.Fatalf("first publish result = %+v, want published gen 1 after none", res)
	}
	if !res.PublishedAt.Equal(publisherBaseTime) {
		t.Fatalf("first publish time = %v, want %v", res.PublishedAt, publisherBaseTime)
	}
	view, err := p.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream(run-1) failed: %v", err)
	}
	if view.Gen != 1 || view.Digest != "digest-a" || view.Size != 10 {
		t.Fatalf("downstream view = %+v, want gen 1 digest-a size 10", view)
	}
	if !view.PublishedAt.Equal(publisherBaseTime) {
		t.Fatalf("downstream publish time = %v, want %v", view.PublishedAt, publisherBaseTime)
	}
	g, err := p.ReadPublished("run-1", 1)
	if err != nil {
		t.Fatalf("ReadPublished(run-1,1) failed: %v", err)
	}
	if g.ReadOnly {
		t.Fatalf("current generation marked read-only: %+v", g)
	}
	log, err := p.PublishLog("run-1")
	if err != nil {
		t.Fatalf("PublishLog(run-1) failed: %v", err)
	}
	if len(log) != 1 || log[0].Gen != 1 || !log[0].PublishedAt.Equal(publisherBaseTime) {
		t.Fatalf("publish log = %+v, want one event for gen 1", log)
	}
}

func TestRepeatPublishIsIdempotent(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	first := publishGenerationOK(t, p, "run-1", 1)

	p.SetNow(publisherBaseTime.Add(time.Hour))
	second := publishGenerationOK(t, p, "run-1", 1)
	if !second.Published || !second.AlreadyPublished {
		t.Fatalf("repeat publish = %+v, want already published", second)
	}
	if second.Gen != 1 || second.PreviousGen != 1 {
		t.Fatalf("repeat publish generations = %d/%d, want 1/1", second.PreviousGen, second.Gen)
	}
	if !second.PublishedAt.Equal(first.PublishedAt) {
		t.Fatalf("repeat publish time = %v, want original %v", second.PublishedAt, first.PublishedAt)
	}
	log, err := p.PublishLog("run-1")
	if err != nil {
		t.Fatalf("PublishLog(run-1) failed: %v", err)
	}
	if len(log) != 1 {
		t.Fatalf("publish log length after repeat = %d, want 1", len(log))
	}
	g, ok := p.GenerationState("run-1", 1)
	if !ok || g.PublishCount != 1 {
		t.Fatalf("publish count after repeat = %d, want 1", g.PublishCount)
	}
}

func TestPublishingNewerGenerationTakesOver(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	validateGenerationOK(t, p, "run-1", 2, "digest-b")
	p.SetNow(publisherBaseTime.Add(time.Minute))
	res := publishGenerationOK(t, p, "run-1", 2)
	if res.PreviousGen != 1 || res.Gen != 2 {
		t.Fatalf("second publish moved %d->%d, want 1->2", res.PreviousGen, res.Gen)
	}
	if !res.PublishedAt.Equal(publisherBaseTime.Add(time.Minute)) {
		t.Fatalf("second publish time = %v, want %v", res.PublishedAt, publisherBaseTime.Add(time.Minute))
	}
	view, err := p.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream(run-1) failed: %v", err)
	}
	if view.Gen != 2 || view.Digest != "digest-b" || view.Size != 20 {
		t.Fatalf("downstream after takeover = %+v, want gen 2", view)
	}
	old, err := p.ReadPublished("run-1", 1)
	if err != nil {
		t.Fatalf("ReadPublished(run-1,1) failed: %v", err)
	}
	if old.Digest != "digest-a" || old.Size != 10 || !old.ReadOnly {
		t.Fatalf("old generation after takeover = %+v, want digest-a retained read-only", old)
	}
	cur, err := p.ReadPublished("run-1", 2)
	if err != nil {
		t.Fatalf("ReadPublished(run-1,2) failed: %v", err)
	}
	if cur.ReadOnly {
		t.Fatalf("new current generation marked read-only: %+v", cur)
	}
	gens, err := p.Generations("run-1")
	if err != nil {
		t.Fatalf("Generations(run-1) failed: %v", err)
	}
	if len(gens) != 2 || gens[0].Gen != 1 || gens[1].Gen != 2 {
		t.Fatalf("generation list = %+v, want gen 1 then gen 2", gens)
	}
}

func TestPublishOlderGenerationRejected(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	validateGenerationOK(t, p, "run-1", 2, "digest-b")
	publishGenerationOK(t, p, "run-1", 2)

	if _, err := p.Publish("run-1", 1); !errors.Is(err, impl.ErrGenerationSuperseded) {
		t.Fatalf("publish older generation error = %v, want ErrGenerationSuperseded", err)
	}
	view, err := p.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream(run-1) failed: %v", err)
	}
	if view.Gen != 2 {
		t.Fatalf("downstream after rejected publish = %d, want 2", view.Gen)
	}
	repeat := publishGenerationOK(t, p, "run-1", 2)
	if !repeat.AlreadyPublished {
		t.Fatalf("repeat publish of current generation = %+v, want already published", repeat)
	}
}

func TestRollbackToPreviouslyPublishedGeneration(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	validateGenerationOK(t, p, "run-1", 2, "digest-b")
	p.SetNow(publisherBaseTime.Add(time.Minute))
	publishGenerationOK(t, p, "run-1", 2)

	p.SetNow(publisherBaseTime.Add(2 * time.Minute))
	res, err := p.Rollback("run-1", 1)
	if err != nil {
		t.Fatalf("Rollback(run-1,1) failed: %v", err)
	}
	if !res.RolledBack || res.AlreadyCurrent {
		t.Fatalf("rollback result = %+v, want rolled back", res)
	}
	if res.FromGen != 2 || res.ToGen != 1 {
		t.Fatalf("rollback moved %d->%d, want 2->1", res.FromGen, res.ToGen)
	}
	if !res.RolledBackAt.Equal(publisherBaseTime.Add(2 * time.Minute)) {
		t.Fatalf("rollback time = %v, want %v", res.RolledBackAt, publisherBaseTime.Add(2*time.Minute))
	}
	view, err := p.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream(run-1) failed: %v", err)
	}
	if view.Gen != 1 || view.Digest != "digest-a" {
		t.Fatalf("downstream after rollback = %+v, want gen 1", view)
	}
	g1, err := p.ReadPublished("run-1", 1)
	if err != nil {
		t.Fatalf("ReadPublished(run-1,1) failed: %v", err)
	}
	if g1.ReadOnly {
		t.Fatalf("rollback target still read-only: %+v", g1)
	}
	g2, err := p.ReadPublished("run-1", 2)
	if err != nil {
		t.Fatalf("ReadPublished(run-1,2) failed: %v", err)
	}
	if !g2.ReadOnly {
		t.Fatalf("superseded generation after rollback = %+v, want read-only", g2)
	}
	cur, err := p.CurrentGeneration("run-1")
	if err != nil {
		t.Fatalf("CurrentGeneration(run-1) failed: %v", err)
	}
	if cur != 1 {
		t.Fatalf("current generation after rollback = %d, want 1", cur)
	}

	again, err := p.Rollback("run-1", 1)
	if err != nil {
		t.Fatalf("repeated Rollback failed: %v", err)
	}
	if again.RolledBack || !again.AlreadyCurrent || again.FromGen != 1 || again.ToGen != 1 {
		t.Fatalf("repeated rollback = %+v, want already current", again)
	}
}

func TestRollbackRejectsNeverPublishedGeneration(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	validateGenerationOK(t, p, "run-1", 2, "digest-b")

	if _, err := p.Rollback("run-1", 2); !errors.Is(err, impl.ErrNotPublished) {
		t.Fatalf("rollback to unpublished generation error = %v, want ErrNotPublished", err)
	}
	if _, err := p.Rollback("run-1", 9); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("rollback to unknown generation error = %v, want ErrGenerationNotFound", err)
	}
	if _, err := p.Rollback("ghost", 1); !errors.Is(err, impl.ErrRunNotFound) {
		t.Fatalf("rollback on unknown run error = %v, want ErrRunNotFound", err)
	}
	view, err := p.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream(run-1) failed: %v", err)
	}
	if view.Gen != 1 {
		t.Fatalf("downstream after rejected rollback = %d, want 1", view.Gen)
	}
}

func TestConcurrentPublishIssuesSingleEvent(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")

	const workers = 8
	results := make([]impl.PublishResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = p.Publish("run-1", 1)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Publish[%d] error = %v", i, err)
		}
		if !results[i].Published || results[i].Gen != 1 {
			t.Fatalf("concurrent Publish[%d] = %+v, want published gen 1", i, results[i])
		}
		if !results[i].PublishedAt.Equal(results[0].PublishedAt) {
			t.Fatalf("concurrent publish time[%d] = %v, want %v", i, results[i].PublishedAt, results[0].PublishedAt)
		}
	}
	log, err := p.PublishLog("run-1")
	if err != nil {
		t.Fatalf("PublishLog(run-1) failed: %v", err)
	}
	if len(log) != 1 {
		t.Fatalf("publish log after concurrent publish = %d events, want 1", len(log))
	}
	g, ok := p.GenerationState("run-1", 1)
	if !ok || g.PublishCount != 1 {
		t.Fatalf("publish count after concurrent publish = %d, want 1", g.PublishCount)
	}
}

func TestSnapshotRestoreKeepsPublicationState(t *testing.T) {
	p := newPublisher(8, 4)
	openGenerationOK(t, p, "run-1", 1, "digest-a", 10)
	validateGenerationOK(t, p, "run-1", 1, "digest-a")
	publishGenerationOK(t, p, "run-1", 1)

	openGenerationOK(t, p, "run-1", 2, "digest-b", 20)
	validateGenerationOK(t, p, "run-1", 2, "digest-b")
	p.SetNow(publisherBaseTime.Add(time.Minute))
	second := publishGenerationOK(t, p, "run-1", 2)

	blob, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPublisher(8, 4)
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Downstream("run-1")
	if err != nil {
		t.Fatalf("restored Downstream failed: %v", err)
	}
	if view.Gen != 2 || view.Digest != "digest-b" || view.Size != 20 {
		t.Fatalf("restored downstream view = %+v, want gen 2", view)
	}
	old, err := restored.ReadPublished("run-1", 1)
	if err != nil {
		t.Fatalf("restored ReadPublished(run-1,1) failed: %v", err)
	}
	if old.Digest != "digest-a" || old.Size != 10 {
		t.Fatalf("restored old generation = %+v, want digest-a size 10", old)
	}
	again := publishGenerationOK(t, restored, "run-1", 2)
	if !again.AlreadyPublished || !again.PublishedAt.Equal(second.PublishedAt) {
		t.Fatalf("repeat publish after restore = %+v, want idempotent at %v", again, second.PublishedAt)
	}

	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	kept, err := restored.Downstream("run-1")
	if err != nil {
		t.Fatalf("Downstream after malformed restore failed: %v", err)
	}
	if kept.Gen != 2 || kept.Digest != "digest-b" {
		t.Fatalf("downstream after malformed restore = %+v, want gen 2 intact", kept)
	}
}
