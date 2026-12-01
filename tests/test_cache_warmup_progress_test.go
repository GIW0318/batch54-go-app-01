package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-04"
)

var warmupClock = time.Date(2026, 5, 12, 2, 0, 0, 0, time.UTC)

func newWarmupProgress(cfg impl.WarmupConfig) *impl.CacheWarmupProgress {
	if cfg.TokenTTL == 0 {
		cfg.TokenTTL = time.Minute
	}
	progress := impl.NewCacheWarmupProgress(cfg)
	progress.SetNow(warmupClock)
	return progress
}

func highEntry(key string) impl.WarmupEntry {
	return impl.WarmupEntry{Key: key, Priority: impl.PriorityHigh}
}

func lowEntry(key string) impl.WarmupEntry {
	return impl.WarmupEntry{Key: key, Priority: impl.PriorityLow}
}

func priorityProgress(t *testing.T, bitmap impl.WarmupBitmap, priority int) impl.PriorityProgress {
	t.Helper()
	for _, progress := range bitmap.Priorities {
		if progress.Priority == priority {
			return progress
		}
	}
	t.Fatalf("bitmap has no priority %d: %+v", priority, bitmap.Priorities)
	return impl.PriorityProgress{}
}

func claimKeys(claims []impl.WarmupClaim) []string {
	keys := make([]string, 0, len(claims))
	for _, claim := range claims {
		keys = append(keys, claim.Key)
	}
	return keys
}

func findClaim(t *testing.T, claims []impl.WarmupClaim, key string) impl.WarmupClaim {
	t.Helper()
	for _, claim := range claims {
		if claim.Key == key {
			return claim
		}
	}
	t.Fatalf("claim for key %q not present in %v", key, claimKeys(claims))
	return impl.WarmupClaim{}
}

func TestCreatePlanSeedsBitmapAndDefaults(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{})
	cfg := progress.Config()
	if cfg.MaxEntries != 50000 || cfg.Concurrency != 16 || cfg.MaxStaged != 2000 {
		t.Fatalf("default config = %+v, want 50000/16/2000", cfg)
	}

	plan, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{
		highEntry("k1"),
		lowEntry("k2"),
		lowEntry("k3"),
	})
	if err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if plan.State != impl.PlanStateRunning || plan.Generation != 1 || plan.Total != 3 {
		t.Fatalf("new plan = %+v, want running generation 1 total 3", plan)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Pending != 3 || bitmap.Claimed != 0 || bitmap.Committed != 0 {
		t.Fatalf("new bitmap = %+v, want 3 pending", bitmap)
	}
	if got := priorityProgress(t, bitmap, impl.PriorityHigh); got.Pending != 1 {
		t.Fatalf("high priority progress = %+v, want one pending", got)
	}
	if got := priorityProgress(t, bitmap, impl.PriorityLow); got.Pending != 2 {
		t.Fatalf("low priority progress = %+v, want two pending", got)
	}
	if stored, ok := progress.PlanState("warm-1"); !ok || stored.Total != 3 {
		t.Fatalf("PlanState = %+v, want plan with three entries", stored)
	}
}

func TestCreatePlanValidation(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{MaxEntries: 2, Concurrency: 2, MaxStaged: 2})

	if _, err := progress.CreatePlan("  ", []impl.WarmupEntry{highEntry("a")}); !errors.Is(err, impl.ErrInvalidPlanID) {
		t.Fatalf("blank plan id error = %v, want ErrInvalidPlanID", err)
	}
	if _, err := progress.CreatePlan("warm-1", nil); !errors.Is(err, impl.ErrEmptyPlan) {
		t.Fatalf("empty plan error = %v, want ErrEmptyPlan", err)
	}
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("a")}); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate key error = %v, want ErrDuplicateKey", err)
	}
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{{Key: "a", Priority: 9}}); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("invalid priority error = %v, want ErrInvalidPriority", err)
	}
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b"), highEntry("c")}); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry limit error = %v, want ErrEntryLimit", err)
	}
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b")}); err != nil {
		t.Fatalf("valid CreatePlan failed: %v", err)
	}
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("c")}); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate plan error = %v, want ErrPlanExists", err)
	}
}

func TestClaimBatchStagesEntries(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 16, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b"), highEntry("c")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}

	claims, err := progress.ClaimBatch("warm-1", "worker-1", 2)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if len(claims) != 2 {
		t.Fatalf("claim count = %d, want 2", len(claims))
	}
	seen := map[string]bool{}
	for _, claim := range claims {
		if claim.TokenID == "" || seen[claim.TokenID] {
			t.Fatalf("claim token is empty or duplicated: %+v", claim)
		}
		seen[claim.TokenID] = true
		if claim.Generation != 1 {
			t.Fatalf("claim generation = %d, want 1", claim.Generation)
		}
		if !claim.ExpiresAt.Equal(warmupClock.Add(time.Minute)) {
			t.Fatalf("claim expiry = %v, want %v", claim.ExpiresAt, warmupClock.Add(time.Minute))
		}
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Pending != 1 || bitmap.Claimed != 2 {
		t.Fatalf("bitmap after claim = %+v, want 1 pending 2 claimed", bitmap)
	}
	if plan, _ := progress.PlanState("warm-1"); plan.Claimed != 2 {
		t.Fatalf("plan claimed = %d, want 2", plan.Claimed)
	}
}

func TestClaimOrderPrefersHighPriority(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{lowEntry("a"), highEntry("b"), lowEntry("c")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 1)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if len(claims) != 1 || claims[0].Key != "b" {
		t.Fatalf("first claim = %v, want key b", claimKeys(claims))
	}
	if claims[0].Priority != impl.PriorityHigh {
		t.Fatalf("first claim priority = %d, want high", claims[0].Priority)
	}
}

func TestClaimDoesNotReissueClaimedEntry(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b"), highEntry("c")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	first, err := progress.ClaimBatch("warm-1", "worker-1", 1)
	if err != nil {
		t.Fatalf("first ClaimBatch failed: %v", err)
	}
	if len(first) != 1 || first[0].Key != "a" {
		t.Fatalf("first claim = %v, want key a", claimKeys(first))
	}
	second, err := progress.ClaimBatch("warm-1", "worker-2", 5)
	if err != nil {
		t.Fatalf("second ClaimBatch failed: %v", err)
	}
	if len(second) != 2 {
		t.Fatalf("second claim count = %d, want 2", len(second))
	}
	for _, claim := range second {
		if claim.Key == "a" {
			t.Fatal("claimed entry a was handed out twice")
		}
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Claimed != 3 || bitmap.Pending != 0 {
		t.Fatalf("bitmap after two claims = %+v, want 3 claimed", bitmap)
	}
}

func TestClaimCapsAndClamping(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 4, MaxStaged: 2})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b"), highEntry("c")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if _, err := progress.ClaimBatch("warm-1", "worker-1", 0); !errors.Is(err, impl.ErrInvalidClaimSize) {
		t.Fatalf("zero claim size error = %v, want ErrInvalidClaimSize", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 3)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if len(claims) != 2 {
		t.Fatalf("claim count = %d, want staged cap 2", len(claims))
	}
	if _, err := progress.ClaimBatch("warm-1", "worker-1", 1); !errors.Is(err, impl.ErrStagedLimit) {
		t.Fatalf("claim beyond staged cap error = %v, want ErrStagedLimit", err)
	}

	limited := newWarmupProgress(impl.WarmupConfig{Concurrency: 1, MaxStaged: 8})
	if _, err := limited.CreatePlan("warm-2", []impl.WarmupEntry{highEntry("x"), highEntry("y")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if _, err := limited.ClaimBatch("warm-2", "worker-1", 1); err != nil {
		t.Fatalf("first ClaimBatch failed: %v", err)
	}
	if _, err := limited.ClaimBatch("warm-2", "worker-1", 1); !errors.Is(err, impl.ErrConcurrencyLimit) {
		t.Fatalf("claim beyond concurrency error = %v, want ErrConcurrencyLimit", err)
	}
}

func TestCommitEntrySettlesToken(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 2)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	committed, err := progress.CommitEntry("warm-1", claims[0].TokenID)
	if err != nil {
		t.Fatalf("CommitEntry failed: %v", err)
	}
	if committed.Key != claims[0].Key || committed.State != impl.EntryStateCommitted {
		t.Fatalf("committed entry = %+v, want key %q committed", committed, claims[0].Key)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Claimed != 1 || bitmap.Committed != 1 || bitmap.Pending != 0 {
		t.Fatalf("bitmap after commit = %+v, want 1 claimed 1 committed", bitmap)
	}
	token, ok := progress.TokenState(claims[0].TokenID)
	if !ok || token.State != impl.TokenStateSettled {
		t.Fatalf("token after commit = %+v, want settled", token)
	}
	if _, err := progress.CommitEntry("warm-1", claims[0].TokenID); !errors.Is(err, impl.ErrTokenSettled) {
		t.Fatalf("second CommitEntry error = %v, want ErrTokenSettled", err)
	}
	if after, _ := progress.Bitmap("warm-1"); after.Committed != 1 {
		t.Fatalf("committed count after duplicate = %d, want 1", after.Committed)
	}
}

func TestCommitUnknownTokenRejected(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 4, MaxStaged: 4})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if _, err := progress.CommitEntry("warm-1", "tok-missing"); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown token error = %v, want ErrTokenNotFound", err)
	}
	if _, err := progress.CommitEntry("warm-missing", "tok-missing"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown plan error = %v, want ErrPlanNotFound", err)
	}
	if _, err := progress.ClaimBatch("warm-missing", "worker-1", 1); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("claim on unknown plan error = %v, want ErrPlanNotFound", err)
	}
	if _, err := progress.ClaimBatch("warm-1", " ", 1); !errors.Is(err, impl.ErrInvalidWorkerID) {
		t.Fatalf("blank worker error = %v, want ErrInvalidWorkerID", err)
	}
}

func TestBackpressurePausesLowPriority(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 16, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{
		highEntry("h1"), highEntry("h2"), lowEntry("l1"), lowEntry("l2"),
	}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	throttled, err := progress.ReportBackpressure("warm-1", true)
	if err != nil {
		t.Fatalf("ReportBackpressure(true) failed: %v", err)
	}
	if throttled.State != impl.PlanStateThrottled {
		t.Fatalf("plan state under backpressure = %q, want throttled", throttled.State)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 10)
	if err != nil {
		t.Fatalf("throttled ClaimBatch failed: %v", err)
	}
	if len(claims) != 2 {
		t.Fatalf("throttled claim count = %d, want 2 high entries", len(claims))
	}
	for _, claim := range claims {
		if claim.Priority != impl.PriorityHigh {
			t.Fatalf("throttled claim = %+v, want high priority only", claim)
		}
	}
	for _, claim := range claims {
		if _, err := progress.CommitEntry("warm-1", claim.TokenID); err != nil {
			t.Fatalf("commit %q failed: %v", claim.Key, err)
		}
	}
	blocked, err := progress.ClaimBatch("warm-1", "worker-1", 10)
	if err != nil {
		t.Fatalf("low priority ClaimBatch failed: %v", err)
	}
	if len(blocked) != 0 {
		t.Fatalf("low priority claims under backpressure = %v, want none", claimKeys(blocked))
	}

	running, err := progress.ReportBackpressure("warm-1", false)
	if err != nil {
		t.Fatalf("ReportBackpressure(false) failed: %v", err)
	}
	if running.State != impl.PlanStateRunning {
		t.Fatalf("plan state after release = %q, want running", running.State)
	}
	resumed, err := progress.ClaimBatch("warm-1", "worker-1", 10)
	if err != nil {
		t.Fatalf("released ClaimBatch failed: %v", err)
	}
	if len(resumed) != 2 {
		t.Fatalf("released claim count = %d, want 2", len(resumed))
	}
	for _, claim := range resumed {
		if claim.Priority != impl.PriorityLow {
			t.Fatalf("claim after release = %+v, want low priority", claim)
		}
	}
}

func TestBackpressureCommitSettlesClaimedLow(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("h1"), lowEntry("l1")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 2)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	low := findClaim(t, claims, "l1")
	if _, err := progress.ReportBackpressure("warm-1", true); err != nil {
		t.Fatalf("ReportBackpressure failed: %v", err)
	}
	if _, err := progress.CommitEntry("warm-1", low.TokenID); err != nil {
		t.Fatalf("commit claimed low entry under backpressure failed: %v", err)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Claimed != 1 || bitmap.Committed != 1 {
		t.Fatalf("bitmap after throttled commit = %+v, want 1 claimed 1 committed", bitmap)
	}
	if got := priorityProgress(t, bitmap, impl.PriorityLow); got.Committed != 1 || got.Claimed != 0 {
		t.Fatalf("low priority progress = %+v, want committed", got)
	}
}

func TestTokenExpiryReturnsUncommittedEntry(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8, TokenTTL: 10 * time.Second})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 2)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	progress.SetNow(warmupClock.Add(11 * time.Second))
	expired, err := progress.ExpireTokens("warm-1", 10)
	if err != nil {
		t.Fatalf("ExpireTokens failed: %v", err)
	}
	if expired != 2 {
		t.Fatalf("expired token count = %d, want 2", expired)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Claimed != 0 || bitmap.Pending != 2 || bitmap.Committed != 0 {
		t.Fatalf("bitmap after expiry = %+v, want two pending", bitmap)
	}
	token, ok := progress.TokenState(claims[0].TokenID)
	if !ok || token.State != impl.TokenStateExpired {
		t.Fatalf("expired token record = %+v, want expired", token)
	}
	if _, err := progress.CommitEntry("warm-1", claims[0].TokenID); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("commit on expired token error = %v, want ErrTokenExpired", err)
	}
}

func TestCommittedEntrySurvivesTokenExpiry(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8, TokenTTL: 10 * time.Second})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 1)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if _, err := progress.CommitEntry("warm-1", claims[0].TokenID); err != nil {
		t.Fatalf("CommitEntry failed: %v", err)
	}
	progress.SetNow(warmupClock.Add(11 * time.Second))
	expired, err := progress.ExpireTokens("warm-1", 10)
	if err != nil {
		t.Fatalf("ExpireTokens failed: %v", err)
	}
	if expired != 0 {
		t.Fatalf("expired token count after commit = %d, want 0", expired)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap failed: %v", err)
	}
	if bitmap.Committed != 1 || bitmap.Claimed != 0 || bitmap.Pending != 0 {
		t.Fatalf("bitmap after sweep = %+v, want committed entry kept", bitmap)
	}
	token, ok := progress.TokenState(claims[0].TokenID)
	if !ok || token.State != impl.TokenStateSettled {
		t.Fatalf("token after sweep = %+v, want settled", token)
	}
	if plan, _ := progress.PlanState("warm-1"); plan.State != impl.PlanStateCompleted {
		t.Fatalf("plan state = %q, want completed", plan.State)
	}
}

func TestAbortBlocksClaimsAndResumeSkipsCommitted(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{
		highEntry("a"), highEntry("b"), highEntry("c"), highEntry("d"),
	}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	claims, err := progress.ClaimBatch("warm-1", "worker-1", 2)
	if err != nil {
		t.Fatalf("ClaimBatch failed: %v", err)
	}
	if _, err := progress.CommitEntry("warm-1", claims[0].TokenID); err != nil {
		t.Fatalf("CommitEntry failed: %v", err)
	}
	aborted, err := progress.AbortPlan("warm-1", "scheduled-stop")
	if err != nil {
		t.Fatalf("AbortPlan failed: %v", err)
	}
	if aborted.State != impl.PlanStateAborted {
		t.Fatalf("plan state after abort = %q, want aborted", aborted.State)
	}
	if _, err := progress.ClaimBatch("warm-1", "worker-1", 1); !errors.Is(err, impl.ErrPlanAborted) {
		t.Fatalf("claim on aborted plan error = %v, want ErrPlanAborted", err)
	}

	resumed, err := progress.ResumePlan("warm-1")
	if err != nil {
		t.Fatalf("ResumePlan failed: %v", err)
	}
	if resumed.State != impl.PlanStateRunning || resumed.Generation != 2 {
		t.Fatalf("resumed plan = %+v, want running generation 2", resumed)
	}
	bitmap, err := progress.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("Bitmap after resume failed: %v", err)
	}
	if bitmap.Committed != 1 || bitmap.Claimed != 0 || bitmap.Pending != 3 {
		t.Fatalf("bitmap after resume = %+v, want 1 committed 3 pending", bitmap)
	}
	reclaims, err := progress.ClaimBatch("warm-1", "worker-2", 10)
	if err != nil {
		t.Fatalf("ClaimBatch after resume failed: %v", err)
	}
	if len(reclaims) != 3 {
		t.Fatalf("reclaim count = %d, want 3", len(reclaims))
	}
	for _, claim := range reclaims {
		if claim.Key == "a" {
			t.Fatal("committed entry a was reclaimed after resume")
		}
	}
	for _, claim := range reclaims {
		if _, err := progress.CommitEntry("warm-1", claim.TokenID); err != nil {
			t.Fatalf("commit after resume %q failed: %v", claim.Key, err)
		}
	}
	if plan, _ := progress.PlanState("warm-1"); plan.Committed != 4 || plan.State != impl.PlanStateCompleted {
		t.Fatalf("plan after resumed commits = %+v, want completed with four", plan)
	}
}

func TestSnapshotRestoreKeepsBitmapAndTokens(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a"), highEntry("b"), highEntry("c")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	first, err := progress.ClaimBatch("warm-1", "worker-1", 1)
	if err != nil {
		t.Fatalf("first ClaimBatch failed: %v", err)
	}
	if _, err := progress.CommitEntry("warm-1", first[0].TokenID); err != nil {
		t.Fatalf("CommitEntry failed: %v", err)
	}
	second, err := progress.ClaimBatch("warm-1", "worker-1", 1)
	if err != nil {
		t.Fatalf("second ClaimBatch failed: %v", err)
	}
	data, err := progress.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newWarmupProgress(impl.WarmupConfig{Concurrency: 8, MaxStaged: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.PlanState("warm-1")
	if !ok || plan.State != impl.PlanStateRunning || plan.Generation != 1 {
		t.Fatalf("restored plan = %+v, want running generation 1", plan)
	}
	bitmap, err := restored.Bitmap("warm-1")
	if err != nil {
		t.Fatalf("restored Bitmap failed: %v", err)
	}
	if bitmap.Committed != 1 || bitmap.Claimed != 1 || bitmap.Pending != 1 {
		t.Fatalf("restored bitmap = %+v, want 1 committed 1 claimed 1 pending", bitmap)
	}
	token, ok := restored.TokenState(second[0].TokenID)
	if !ok || token.State != impl.TokenStateOpen {
		t.Fatalf("restored token = %+v, want open", token)
	}
	third, err := restored.ClaimBatch("warm-1", "worker-2", 10)
	if err != nil {
		t.Fatalf("post-restore ClaimBatch failed: %v", err)
	}
	if len(third) != 1 {
		t.Fatalf("post-restore claim count = %d, want 1", len(third))
	}
	for _, claim := range append(second, third...) {
		if _, err := restored.CommitEntry("warm-1", claim.TokenID); err != nil {
			t.Fatalf("post-restore commit %q failed: %v", claim.Key, err)
		}
	}
	if after, _ := restored.PlanState("warm-1"); after.Committed != 3 || after.State != impl.PlanStateCompleted {
		t.Fatalf("plan after restored commits = %+v, want completed with three", after)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	progress := newWarmupProgress(impl.WarmupConfig{Concurrency: 4, MaxStaged: 4})
	if _, err := progress.CreatePlan("warm-1", []impl.WarmupEntry{highEntry("a")}); err != nil {
		t.Fatalf("CreatePlan failed: %v", err)
	}
	if err := progress.Restore([]byte(`{"plans":[{"plan_id":"warm-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	plan, ok := progress.PlanState("warm-1")
	if !ok || plan.State != impl.PlanStateRunning {
		t.Fatalf("plan after malformed restore = %+v, want running", plan)
	}
	if bitmap, err := progress.Bitmap("warm-1"); err != nil || bitmap.Pending != 1 {
		t.Fatalf("bitmap after malformed restore = %+v, %v", bitmap, err)
	}
}
