package task

import (
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-10"
)

var splitBase = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newSplit(t *testing.T) *impl.TenantSplitOffline {
	t.Helper()
	s := impl.NewTenantSplitOffline(impl.SplitConfig{
		MaxResources: 16,
		MaxBatches:   8,
		MaxPerBatch:  4,
	})
	s.SetNow(splitBase)
	return s
}

func createSplitPlan(t *testing.T, s *impl.TenantSplitOffline, planID string) impl.SplitPlan {
	t.Helper()
	plan, err := s.CreatePlan(planID, "tenant-source", "tenant-left", "tenant-right")
	if err != nil {
		t.Fatalf("CreatePlan(%q) failed: %v", planID, err)
	}
	return plan
}

func registerResource(t *testing.T, s *impl.TenantSplitOffline, planID, resourceID, kind string) {
	t.Helper()
	if err := s.RegisterResource(planID, resourceID, kind); err != nil {
		t.Fatalf("RegisterResource(%q, %q) failed: %v", resourceID, kind, err)
	}
}

func mapResource(t *testing.T, s *impl.TenantSplitOffline, planID, resourceID, side string) impl.ResourceMapping {
	t.Helper()
	mapping, err := s.MapResource(planID, resourceID, side)
	if err != nil {
		t.Fatalf("MapResource(%q, %q) failed: %v", resourceID, side, err)
	}
	return mapping
}

func freezeAndCopy(t *testing.T, s *impl.TenantSplitOffline, planID string) impl.SplitPlan {
	t.Helper()
	if _, err := s.ValidateMapping(planID); err != nil {
		t.Fatalf("ValidateMapping(%q) failed: %v", planID, err)
	}
	if _, err := s.Freeze(planID); err != nil {
		t.Fatalf("Freeze(%q) failed: %v", planID, err)
	}
	plan, err := s.BeginCopy(planID)
	if err != nil {
		t.Fatalf("BeginCopy(%q) failed: %v", planID, err)
	}
	return plan
}

func copyResources(t *testing.T, s *impl.TenantSplitOffline, planID, side string, index int, resources []string) impl.BatchResult {
	t.Helper()
	digests := make(map[string]string, len(resources))
	for _, resource := range resources {
		digests[resource] = "digest-" + resource
	}
	batch, err := s.CopyBatch(planID, side, index, resources, digests)
	if err != nil {
		t.Fatalf("CopyBatch(%q, %q, %d) failed: %v", side, index, len(resources), err)
	}
	return batch
}

func TestCreatePlanValidation(t *testing.T) {
	s := newSplit(t)

	plan := createSplitPlan(t, s, "plan-1")
	if plan.State != impl.PlanStateDraft || plan.ResourceCount != 0 {
		t.Fatalf("new plan = %+v, want draft with zero resources", plan)
	}
	if plan.SourceTenant != "tenant-source" || plan.LeftTenant != "tenant-left" || plan.RightTenant != "tenant-right" {
		t.Fatalf("new plan tenants = %+v", plan)
	}
	if _, err := s.CreatePlan("plan-1", "tenant-source", "tenant-left", "tenant-right"); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate plan error = %v, want ErrPlanExists", err)
	}
	if _, err := s.CreatePlan("  ", "tenant-source", "tenant-left", "tenant-right"); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("blank plan error = %v, want ErrInvalidPlan", err)
	}
	if _, err := s.CreatePlan("plan-2", "tenant-source", "tenant-same", "tenant-same"); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("equal targets error = %v, want ErrInvalidPlan", err)
	}
	if _, err := s.CreatePlan("plan-3", "tenant-source", "tenant-source", "tenant-right"); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("source equals target error = %v, want ErrInvalidPlan", err)
	}
}

func TestRegisterResourceValidation(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")

	if err := s.RegisterResource("plan-1", "  ", impl.KindFile); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	if err := s.RegisterResource("plan-1", "file-a", " "); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank kind error = %v, want ErrInvalidResource", err)
	}
	if err := s.RegisterResource("plan-missing", "file-a", impl.KindFile); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown plan error = %v, want ErrPlanNotFound", err)
	}
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	if err := s.RegisterResource("plan-1", "file-a", impl.KindFile); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}

	limited := impl.NewTenantSplitOffline(impl.SplitConfig{MaxResources: 2, MaxBatches: 4, MaxPerBatch: 2})
	limited.SetNow(splitBase)
	createSplitPlan(t, limited, "plan-small")
	registerResource(t, limited, "plan-small", "file-a", impl.KindFile)
	registerResource(t, limited, "plan-small", "file-b", impl.KindFile)
	if err := limited.RegisterResource("plan-small", "file-c", impl.KindFile); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("third resource error = %v, want ErrResourceLimit", err)
	}
}

func TestMapResourceValidation(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)

	if _, err := s.MapResource("plan-1", "file-missing", impl.SideLeft); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unregistered resource error = %v, want ErrResourceNotFound", err)
	}
	if _, err := s.MapResource("plan-1", "file-a", "center"); !errors.Is(err, impl.ErrInvalidSide) {
		t.Fatalf("invalid side error = %v, want ErrInvalidSide", err)
	}
	mapping := mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	if mapping.Side != impl.SideLeft || mapping.Kind != impl.KindFile {
		t.Fatalf("mapping = %+v, want left file", mapping)
	}
	again := mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	if again != mapping {
		t.Fatalf("same-side mapping = %+v, want existing %+v", again, mapping)
	}
	if _, err := s.MapResource("plan-1", "file-a", impl.SideRight); !errors.Is(err, impl.ErrResourceMapped) {
		t.Fatalf("other-side mapping error = %v, want ErrResourceMapped", err)
	}
}

func TestSharedResourceCannotMapBothSides(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "cred-1", impl.KindCredential)
	registerResource(t, s, "plan-1", "domain-1", impl.KindDomain)

	mapResource(t, s, "plan-1", "cred-1", impl.SideLeft)
	if _, err := s.MapResource("plan-1", "cred-1", impl.SideRight); !errors.Is(err, impl.ErrSharedResource) {
		t.Fatalf("shared credential both sides error = %v, want ErrSharedResource", err)
	}
	mapResource(t, s, "plan-1", "domain-1", impl.SideRight)
	if _, err := s.MapResource("plan-1", "domain-1", impl.SideLeft); !errors.Is(err, impl.ErrSharedResource) {
		t.Fatalf("shared domain both sides error = %v, want ErrSharedResource", err)
	}
	report, err := s.ValidateMapping("plan-1")
	if err != nil {
		t.Fatalf("ValidateMapping failed: %v", err)
	}
	if len(report.SharedConflicts) != 0 {
		t.Fatalf("shared conflicts = %v, want none after rejected mappings", report.SharedConflicts)
	}
}

func TestValidateMappingReport(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	registerResource(t, s, "plan-1", "file-c", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideRight)

	report, err := s.ValidateMapping("plan-1")
	if err != nil {
		t.Fatalf("ValidateMapping failed: %v", err)
	}
	if report.Total != 3 || report.Mapped != 2 || report.Complete {
		t.Fatalf("mapping report = %+v, want 2 of 3 incomplete", report)
	}
	if len(report.Unowned) != 1 || report.Unowned[0] != "file-c" {
		t.Fatalf("unowned = %v, want [file-c]", report.Unowned)
	}
	if plan, _ := s.PlanState("plan-1"); plan.State != impl.PlanStateMapping {
		t.Fatalf("plan state after validation = %q, want mapping", plan.State)
	}

	mapResource(t, s, "plan-1", "file-c", impl.SideLeft)
	report, err = s.ValidateMapping("plan-1")
	if err != nil {
		t.Fatalf("second ValidateMapping failed: %v", err)
	}
	if !report.Complete || report.Mapped != 3 || len(report.Unowned) != 0 {
		t.Fatalf("complete mapping report = %+v, want all mapped", report)
	}
}

func TestFreezeRequiresMappingAndRejectsWrites(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)

	if _, err := s.Freeze("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Freeze before mapping error = %v, want ErrStateConflict", err)
	}
	if _, err := s.ValidateMapping("plan-1"); err != nil {
		t.Fatalf("ValidateMapping failed: %v", err)
	}
	if _, err := s.Freeze("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Freeze without mappings error = %v, want ErrStateConflict", err)
	}
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	frozen, err := s.Freeze("plan-1")
	if err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if frozen.State != impl.PlanStateFrozen || frozen.FrozenAt.IsZero() {
		t.Fatalf("frozen plan = %+v, want frozen with timestamp", frozen)
	}
	if _, err := s.Freeze("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Freeze error = %v, want ErrStateConflict", err)
	}
	if err := s.SourceWrite("plan-1", "file-a"); !errors.Is(err, impl.ErrSourceFrozen) {
		t.Fatalf("write after freeze error = %v, want ErrSourceFrozen", err)
	}
}

func TestSourceWriteBeforeFreezeCounted(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)

	if err := s.SourceWrite("plan-1", "file-a"); err != nil {
		t.Fatalf("first write before freeze failed: %v", err)
	}
	if err := s.SourceWrite("plan-1", "file-a"); err != nil {
		t.Fatalf("second write before freeze failed: %v", err)
	}
	plan, _ := s.PlanState("plan-1")
	if plan.AcceptedWrites != 2 {
		t.Fatalf("accepted writes before freeze = %d, want 2", plan.AcceptedWrites)
	}
	if _, err := s.ValidateMapping("plan-1"); err != nil {
		t.Fatalf("ValidateMapping failed: %v", err)
	}
	if _, err := s.Freeze("plan-1"); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if err := s.SourceWrite("plan-1", "file-a"); !errors.Is(err, impl.ErrSourceFrozen) {
		t.Fatalf("write after freeze error = %v, want ErrSourceFrozen", err)
	}
	if err := s.SourceWrite("plan-1", "file-missing"); !errors.Is(err, impl.ErrSourceFrozen) {
		t.Fatalf("unknown write after freeze error = %v, want ErrSourceFrozen before lookup", err)
	}
	plan, _ = s.PlanState("plan-1")
	if plan.AcceptedWrites != 2 {
		t.Fatalf("accepted writes after rejected writes = %d, want 2", plan.AcceptedWrites)
	}
}

func TestBeginCopyRequiresFrozen(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	if _, err := s.ValidateMapping("plan-1"); err != nil {
		t.Fatalf("ValidateMapping failed: %v", err)
	}

	if _, err := s.BeginCopy("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("BeginCopy before freeze error = %v, want ErrStateConflict", err)
	}
	if _, err := s.Freeze("plan-1"); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	copying, err := s.BeginCopy("plan-1")
	if err != nil {
		t.Fatalf("BeginCopy failed: %v", err)
	}
	if copying.State != impl.PlanStateCopying {
		t.Fatalf("copying state = %q, want copying", copying.State)
	}
	if _, err := s.BeginCopy("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat BeginCopy error = %v, want ErrStateConflict", err)
	}
}

func TestCopyBatchRequiresMappedSide(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideRight)
	freezeAndCopy(t, s, "plan-1")

	if _, err := s.CopyBatch("plan-1", impl.SideRight, 0, []string{"file-a"}, map[string]string{"file-a": "digest-a"}); !errors.Is(err, impl.ErrResourceMapped) {
		t.Fatalf("wrong-side batch error = %v, want ErrResourceMapped", err)
	}
	if _, err := s.CopyBatch("plan-1", impl.SideLeft, 0, []string{"file-missing"}, map[string]string{"file-missing": "digest-x"}); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unregistered batch error = %v, want ErrResourceNotFound", err)
	}
	batch := copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})
	if batch.Copied != 1 || batch.Replayed {
		t.Fatalf("valid batch = %+v, want one copied resource", batch)
	}
	if batch.Digest == "" {
		t.Fatal("valid batch digest empty, want a stable digest")
	}
}

func TestCopyBatchIdempotentUnderConcurrency(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	for _, resource := range []string{"file-a", "file-b"} {
		registerResource(t, s, "plan-1", resource, impl.KindFile)
		mapResource(t, s, "plan-1", resource, impl.SideLeft)
	}
	freezeAndCopy(t, s, "plan-1")

	digests := map[string]string{"file-a": "digest-a", "file-b": "digest-b"}
	results := make([]impl.BatchResult, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = s.CopyBatch("plan-1", impl.SideLeft, 0, []string{"file-a", "file-b"}, digests)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent CopyBatch[%d] error = %v", i, errs[i])
		}
	}
	first, replayed := results[0], results[1]
	if first.Replayed {
		first, replayed = replayed, first
	}
	if first.Replayed || first.Copied != 2 {
		t.Fatalf("first batch = %+v, want two copied resources", first)
	}
	if !replayed.Replayed || replayed.Copied != 0 {
		t.Fatalf("replayed batch = %+v, want replay with zero new copies", replayed)
	}
	if first.Digest == "" || first.Digest != replayed.Digest {
		t.Fatalf("batch digests = %q/%q, want equal non-empty", first.Digest, replayed.Digest)
	}
}

func TestCopyBatchConflictingReplay(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideLeft)
	freezeAndCopy(t, s, "plan-1")

	original := copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})
	if _, err := s.CopyBatch("plan-1", impl.SideLeft, 0, []string{"file-b"}, map[string]string{"file-b": "digest-b"}); !errors.Is(err, impl.ErrBatchConflict) {
		t.Fatalf("different resources replay error = %v, want ErrBatchConflict", err)
	}
	if _, err := s.CopyBatch("plan-1", impl.SideLeft, 0, []string{"file-a"}, map[string]string{"file-a": "other-digest"}); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("different digest replay error = %v, want ErrDigestMismatch", err)
	}
	again := copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})
	if !again.Replayed || again.Digest != original.Digest {
		t.Fatalf("original replay = %+v, want replayed with digest %q", again, original.Digest)
	}
}

func TestVerifyRequiresAllCopies(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideRight)
	freezeAndCopy(t, s, "plan-1")
	copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})

	partial, err := s.VerifyCopies("plan-1")
	if !errors.Is(err, impl.ErrVerificationPending) {
		t.Fatalf("partial VerifyCopies error = %v, want ErrVerificationPending", err)
	}
	if partial.Matched || len(partial.Missing) != 1 || partial.Missing[0] != "file-b" {
		t.Fatalf("partial verification = %+v, want missing file-b", partial)
	}
	if plan, _ := s.PlanState("plan-1"); plan.State != impl.PlanStateCopying {
		t.Fatalf("plan state after partial verify = %q, want copying", plan.State)
	}

	copyResources(t, s, "plan-1", impl.SideRight, 0, []string{"file-b"})
	complete, err := s.VerifyCopies("plan-1")
	if err != nil {
		t.Fatalf("complete VerifyCopies failed: %v", err)
	}
	if !complete.Matched || complete.Total != 2 || complete.LeftCount != 1 || complete.RightCount != 1 {
		t.Fatalf("complete verification = %+v, want matched 1/1 of 2", complete)
	}
	if plan, _ := s.PlanState("plan-1"); plan.State != impl.PlanStateVerifying {
		t.Fatalf("plan state after verification = %q, want verifying", plan.State)
	}
}

func TestSealRequiresVerified(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	freezeAndCopy(t, s, "plan-1")
	copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})

	if _, err := s.Seal("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Seal before verification error = %v, want ErrStateConflict", err)
	}
	if _, err := s.VerifyCopies("plan-1"); err != nil {
		t.Fatalf("VerifyCopies failed: %v", err)
	}
	sealed, err := s.Seal("plan-1")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if sealed.State != impl.PlanStateSealed || sealed.SealedAt.IsZero() {
		t.Fatalf("sealed plan = %+v, want sealed with timestamp", sealed)
	}
	held := s.HeldResources("plan-1")
	if len(held) != 0 {
		t.Fatalf("held resources = %v, want none for a complete mapping", held)
	}
	if _, err := s.Seal("plan-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Seal error = %v, want ErrStateConflict", err)
	}
}

func TestArchiveViewPerSide(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	registerResource(t, s, "plan-1", "cred-1", impl.KindCredential)
	registerResource(t, s, "plan-1", "domain-1", impl.KindDomain)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideRight)
	mapResource(t, s, "plan-1", "cred-1", impl.SideLeft)
	mapResource(t, s, "plan-1", "domain-1", impl.SideRight)
	freezeAndCopy(t, s, "plan-1")
	copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a", "cred-1"})
	copyResources(t, s, "plan-1", impl.SideRight, 0, []string{"file-b", "domain-1"})
	if _, err := s.VerifyCopies("plan-1"); err != nil {
		t.Fatalf("VerifyCopies failed: %v", err)
	}
	if _, err := s.Seal("plan-1"); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}

	left, err := s.ArchiveView("plan-1", impl.SideLeft)
	if err != nil {
		t.Fatalf("ArchiveView(left) failed: %v", err)
	}
	leftIDs := make([]string, 0, len(left))
	for _, item := range left {
		leftIDs = append(leftIDs, item.ResourceID)
	}
	sort.Strings(leftIDs)
	if len(leftIDs) != 2 || leftIDs[0] != "cred-1" || leftIDs[1] != "file-a" {
		t.Fatalf("left archive = %v, want [cred-1 file-a]", leftIDs)
	}
	right, err := s.ArchiveView("plan-1", impl.SideRight)
	if err != nil {
		t.Fatalf("ArchiveView(right) failed: %v", err)
	}
	rightIDs := make([]string, 0, len(right))
	for _, item := range right {
		rightIDs = append(rightIDs, item.ResourceID)
	}
	sort.Strings(rightIDs)
	if len(rightIDs) != 2 || rightIDs[0] != "domain-1" || rightIDs[1] != "file-b" {
		t.Fatalf("right archive = %v, want [domain-1 file-b]", rightIDs)
	}
	if _, err := s.ArchiveView("plan-1", "center"); !errors.Is(err, impl.ErrInvalidSide) {
		t.Fatalf("invalid archive side error = %v, want ErrInvalidSide", err)
	}
}

func TestSnapshotRestoreMidCopy(t *testing.T) {
	s := newSplit(t)
	createSplitPlan(t, s, "plan-1")
	registerResource(t, s, "plan-1", "file-a", impl.KindFile)
	registerResource(t, s, "plan-1", "file-b", impl.KindFile)
	mapResource(t, s, "plan-1", "file-a", impl.SideLeft)
	mapResource(t, s, "plan-1", "file-b", impl.SideRight)
	freezeAndCopy(t, s, "plan-1")
	copyResources(t, s, "plan-1", impl.SideLeft, 0, []string{"file-a"})

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}

	restored := newSplit(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.PlanState("plan-1")
	if !ok || plan.State != impl.PlanStateCopying {
		t.Fatalf("restored plan = %+v/%v, want copying", plan, ok)
	}
	replay := copyResources(t, restored, "plan-1", impl.SideLeft, 0, []string{"file-a"})
	if !replay.Replayed {
		t.Fatalf("restored batch replay = %+v, want replayed without copy", replay)
	}
	copyResources(t, restored, "plan-1", impl.SideRight, 0, []string{"file-b"})
	if _, err := restored.VerifyCopies("plan-1"); err != nil {
		t.Fatalf("restored VerifyCopies failed: %v", err)
	}
	if _, err := restored.Seal("plan-1"); err != nil {
		t.Fatalf("restored Seal failed: %v", err)
	}
	right, err := restored.ArchiveView("plan-1", impl.SideRight)
	if err != nil {
		t.Fatalf("restored ArchiveView failed: %v", err)
	}
	if len(right) != 1 || right[0].ResourceID != "file-b" {
		t.Fatalf("restored right archive = %+v, want file-b", right)
	}
	if err := restored.Restore([]byte(`{"plans":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if plan, _ := restored.PlanState("plan-1"); plan.State != impl.PlanStateSealed {
		t.Fatalf("plan state after malformed restore = %q, want sealed", plan.State)
	}
}
