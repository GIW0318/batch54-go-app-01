package task

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-04"
)

var fix04BaseTime = time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)

func fix04New() *impl.ConfigChangeApprovalLedger {
	return impl.NewConfigChangeApprovalLedger(impl.ApprovalConfig{
		ApprovalTTL:      72 * time.Hour,
		MaxPendingPerKey: 5,
	})
}

func fix04Flow(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, key, value, submitter, approver string) impl.ChangeApproval {
	t.Helper()
	draft, err := ledger.SubmitDraft(key, value, submitter)
	if err != nil {
		t.Fatalf("SubmitDraft: %v", err)
	}
	if _, err := ledger.SubmitForApproval(draft.ApprovalID); err != nil {
		t.Fatalf("SubmitForApproval: %v", err)
	}
	approved, err := ledger.Approve(draft.ApprovalID, approver)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	return approved
}

// Candidate drift is reachable through a tampered snapshot: the restored record
// carries candidate B while the frozen digest still signs candidate A.
func TestFix04CandidateDriftDetectedAfterRestore(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.cand", "A", "alice", "bob")

	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var snap map[string]any
	if err := json.Unmarshal(payload, &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	approvals := snap["approvals"].([]any)
	first := approvals[0].(map[string]any)
	first["Candidate"] = "B"
	tampered, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal tampered: %v", err)
	}
	if err := ledger.Restore(tampered); err != nil {
		t.Fatalf("Restore tampered (structurally valid) should succeed: %v", err)
	}

	_, err = ledger.Apply(approved.ApprovalID)
	if !errors.Is(err, impl.ErrCandidateDrift) {
		t.Fatalf("Apply candidate drift error = %v, want ErrCandidateDrift", err)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalInvalidated {
		t.Fatalf("state = %q, want invalidated", stored.State)
	}
	if revision, _ := ledger.CurrentRevision("feature.cand"); revision != 0 {
		t.Fatalf("revision = %d, want 0 (no write on drift)", revision)
	}
	if value, ok := ledger.CurrentValue("feature.cand"); ok {
		t.Fatalf("value = %q, want absent after drift", value)
	}
	if _, err := ledger.Apply(approved.ApprovalID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat apply invalidated error = %v, want ErrStateConflict", err)
	}
}

// Content returning to the original text does not reset the revision gate.
func TestFix04BaselineContentRevertStillDrifts(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)

	stale := fix04Flow(t, ledger, "feature.revert", "original", "alice", "bob")
	changed := fix04Flow(t, ledger, "feature.revert", "changed", "carol", "dave")
	if result, err := ledger.Apply(changed.ApprovalID); err != nil || result.Revision != 1 {
		t.Fatalf("apply changed = %+v, %v", result, err)
	}
	// A later change writes the original content back, advancing the revision.
	reverted := fix04Flow(t, ledger, "feature.revert", "original", "erin", "frank")
	if result, err := ledger.Apply(reverted.ApprovalID); err != nil || result.Revision != 2 {
		t.Fatalf("apply reverted = %+v, %v", result, err)
	}
	if value, _ := ledger.CurrentValue("feature.revert"); value != "original" {
		t.Fatalf("value = %q, want original", value)
	}

	_, err := ledger.Apply(stale.ApprovalID)
	if !errors.Is(err, impl.ErrBaselineDrift) {
		t.Fatalf("stale apply error = %v, want ErrBaselineDrift", err)
	}
	stored, _ := ledger.GetApproval(stale.ApprovalID)
	if stored.State != impl.ApprovalInvalidated {
		t.Fatalf("stale state = %q, want invalidated", stored.State)
	}
	if revision, _ := ledger.CurrentRevision("feature.revert"); revision != 2 {
		t.Fatalf("revision = %d, want 2 unchanged by failed stale apply", revision)
	}
	if value, _ := ledger.CurrentValue("feature.revert"); value != "original" {
		t.Fatalf("value = %q, want original untouched", value)
	}
}

// Concurrent duplicate Apply clicks commit exactly one revision and replay the
// first result to every loser.
func TestFix04ConcurrentApplyCommitsOnce(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.race-apply", "value-x", "alice", "bob")

	const goroutines = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan impl.ApplyResult, goroutines)
	errs := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := ledger.Apply(approved.ApprovalID)
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Apply returned error: %v", err)
	}
	firsts, duplicates := 0, 0
	for result := range results {
		if result.Revision != 1 || result.Value != "value-x" || result.State != impl.ApprovalApplied {
			t.Fatalf("unexpected result %+v", result)
		}
		if result.Duplicate {
			duplicates++
		} else {
			firsts++
		}
	}
	if firsts != 1 || duplicates != goroutines-1 {
		t.Fatalf("firsts=%d duplicates=%d, want 1 and %d", firsts, duplicates, goroutines-1)
	}
	if revision, _ := ledger.CurrentRevision("feature.race-apply"); revision != 1 {
		t.Fatalf("revision = %d, want 1", revision)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalApplied || stored.AppliedRevision != 1 {
		t.Fatalf("stored = %+v, want applied revision 1", stored)
	}
}

// Apply and batch expiry racing at the deadline must settle one terminal state
// and never write a revision.
func TestFix04ApplyExpireRaceSingleTerminal(t *testing.T) {
	deadline := fix04BaseTime.Add(72 * time.Hour)
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.race-expire", "value-y", "alice", "bob")
	ledger.SetNow(deadline)

	const applyN, expireN = 16, 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	applyErrs := make(chan error, applyN)
	expireCounts := make(chan int, expireN)
	for i := 0; i < applyN; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := ledger.Apply(approved.ApprovalID)
			applyErrs <- err
		}()
	}
	for i := 0; i < expireN; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			count, err := ledger.ExpireApprovals(deadline)
			if err != nil {
				t.Errorf("ExpireApprovals: %v", err)
			}
			expireCounts <- count
		}()
	}
	close(start)
	wg.Wait()
	close(applyErrs)
	close(expireCounts)

	transitionedByCleanup := 0
	for count := range expireCounts {
		transitionedByCleanup += count
	}
	if transitionedByCleanup > 1 {
		t.Fatalf("cleanup expired %d approvals, want at most 1", transitionedByCleanup)
	}
	for err := range applyErrs {
		if !errors.Is(err, impl.ErrApprovalExpired) {
			t.Fatalf("racing Apply error = %v, want ErrApprovalExpired", err)
		}
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalExpired {
		t.Fatalf("final state = %q, want expired", stored.State)
	}
	if revision, _ := ledger.CurrentRevision("feature.race-expire"); revision != 0 {
		t.Fatalf("revision = %d, want 0", revision)
	}
	if _, ok := ledger.CurrentValue("feature.race-expire"); ok {
		t.Fatal("value committed during expiry race")
	}
}

// Expiry is inclusive of the absolute deadline instant.
func TestFix04ExpiryDeadlineBoundary(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.boundary", "v", "alice", "bob")
	deadline := approved.ExpiresAt

	ledger.SetNow(deadline)
	if _, err := ledger.Apply(approved.ApprovalID); !errors.Is(err, impl.ErrApprovalExpired) {
		t.Fatalf("apply at deadline error = %v, want ErrApprovalExpired", err)
	}

	other := fix04Flow(t, ledger, "feature.boundary2", "w", "alice", "bob")
	count, err := ledger.ExpireApprovals(other.ExpiresAt)
	if err != nil || count != 1 {
		t.Fatalf("ExpireApprovals at deadline count=%d err=%v, want 1 nil", count, err)
	}
}

// Restoring a pre-apply snapshot after apply must not roll applied state back.
func TestFix04RestoreCannotRollbackApplied(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.roll-applied", "value-a", "alice", "bob")
	beforeApply, err := ledger.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	result := mustApply(t, ledger, approved.ApprovalID)
	if result.Revision != 1 {
		t.Fatalf("apply revision = %d", result.Revision)
	}

	if err := ledger.Restore(beforeApply); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("rollback restore error = %v, want ErrBadSnapshot", err)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalApplied || stored.AppliedRevision != 1 {
		t.Fatalf("state after rejected restore = %+v, want applied rev1", stored)
	}
	if revision, _ := ledger.CurrentRevision("feature.roll-applied"); revision != 1 {
		t.Fatalf("revision after rejected restore = %d, want 1", revision)
	}
}

// Restoring a pre-drift snapshot after invalidation must not revive the order.
func TestFix04RestoreCannotRollbackInvalidated(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	stale := fix04Flow(t, ledger, "feature.roll-invalid", "a", "alice", "bob")
	beforeDrift, err := ledger.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	winner := fix04Flow(t, ledger, "feature.roll-invalid", "b", "carol", "dave")
	if _, err := ledger.Apply(winner.ApprovalID); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Apply(stale.ApprovalID); !errors.Is(err, impl.ErrBaselineDrift) {
		t.Fatalf("drift error = %v", err)
	}

	if err := ledger.Restore(beforeDrift); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("rollback invalidated restore error = %v, want ErrBadSnapshot", err)
	}
	stored, _ := ledger.GetApproval(stale.ApprovalID)
	if stored.State != impl.ApprovalInvalidated {
		t.Fatalf("state after rejected restore = %q, want invalidated", stored.State)
	}
}

// Corrupt payloads fail atomically and never disturb the live ledger.
func TestFix04MalformedSnapshotsAreAtomic(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	approved := fix04Flow(t, ledger, "feature.atomic", "value-a", "alice", "bob")
	if _, err := ledger.Apply(approved.ApprovalID); err != nil {
		t.Fatal(err)
	}
	good, err := ledger.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	corrupt := [][]byte{
		nil,
		[]byte(""),
		[]byte("garbage"),
		[]byte(`{"format_version":2}`),
		append(append([]byte{}, good...), []byte(` {"extra":true}`)...),
		[]byte(`{"format_version":1,"unknown_field":1}`),
	}
	for i, payload := range corrupt {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("payload %d Restore error = %v, want ErrBadSnapshot", i, err)
		}
		stored, _ := ledger.GetApproval(approved.ApprovalID)
		if stored.State != impl.ApprovalApplied || stored.AppliedRevision != 1 {
			t.Fatalf("payload %d disturbed ledger: %+v", i, stored)
		}
		if revision, _ := ledger.CurrentRevision("feature.atomic"); revision != 1 {
			t.Fatalf("payload %d revision = %d, want 1", i, revision)
		}
	}

	// A valid snapshot still restores after the failed attempts.
	other := fix04New()
	if err := other.Restore(good); err != nil {
		t.Fatalf("Restore good after corrupt attempts failed: %v", err)
	}
	if revision, _ := other.CurrentRevision("feature.atomic"); revision != 1 {
		t.Fatalf("restored revision = %d, want 1", revision)
	}
}

// Pending slots free up when a queue entry leaves the pending state.
func TestFix04PendingLimitReleasesSlots(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	var ids []string
	for i := 0; i < 5; i++ {
		draft, err := ledger.SubmitDraft("feature.cap", "v", "alice")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ledger.SubmitForApproval(draft.ApprovalID); err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
		ids = append(ids, draft.ApprovalID)
	}
	if _, err := ledger.Approve(ids[0], "bob"); err != nil {
		t.Fatal(err)
	}
	draft6, err := ledger.SubmitDraft("feature.cap", "v", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.SubmitForApproval(draft6.ApprovalID); err != nil {
		t.Fatalf("sixth after approve should fit: %v", err)
	}
	draft7, _ := ledger.SubmitDraft("feature.cap", "v", "alice")
	if _, err := ledger.SubmitForApproval(draft7.ApprovalID); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("seventh error = %v, want ErrPendingLimit", err)
	}
	pending := ledger.ListPending("feature.cap")
	if len(pending) != 5 {
		t.Fatalf("pending = %d, want 5", len(pending))
	}
	if pending[0].ApprovalID != ids[1] {
		t.Fatalf("order head = %s, want %s (approved head removed)", pending[0].ApprovalID, ids[1])
	}
}

// Snapshot round-trip preserves every audit field and absolute expiry instant.
func TestFix04SnapshotRoundTripFields(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	applied := fix04Flow(t, ledger, "feature.round-applied", `{"k":"v"}`, "alice", "bob")
	ledger.SetNow(fix04BaseTime.Add(20 * time.Minute))
	if _, err := ledger.Apply(applied.ApprovalID); err != nil {
		t.Fatal(err)
	}
	pending := fix04Flow(t, ledger, "feature.round-pending", "candidate-2", "carol", "dave")
	rejectedDraft, _ := ledger.SubmitDraft("feature.round-rejected", "x", "erin")
	if _, err := ledger.SubmitForApproval(rejectedDraft.ApprovalID); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Reject(rejectedDraft.ApprovalID, "frank", "no-go"); err != nil {
		t.Fatal(err)
	}

	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := fix04New()
	restored.SetNow(fix04BaseTime)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	gotApplied, ok := restored.GetApproval(applied.ApprovalID)
	if !ok || gotApplied.State != impl.ApprovalApplied || gotApplied.Candidate != `{"k":"v"}` ||
		gotApplied.AppliedRevision != 1 || !gotApplied.AppliedAt.Equal(applied.ApprovedAt.Add(20*time.Minute)) {
		t.Fatalf("applied round-trip = %+v ok=%v", gotApplied, ok)
	}
	if value, ok := restored.CurrentValue("feature.round-applied"); !ok || value != `{"k":"v"}` {
		t.Fatalf("round-trip value = %q/%v", value, ok)
	}
	if revision, _ := restored.CurrentRevision("feature.round-applied"); revision != 1 {
		t.Fatalf("revision = %d, want 1", revision)
	}
	gotPending, ok := restored.GetApproval(pending.ApprovalID)
	if !ok || gotPending.State != impl.ApprovalApproved {
		t.Fatalf("pending round-trip = %+v/%v", gotPending, ok)
	}
	if !gotPending.ExpiresAt.Equal(pending.ApprovedAt.Add(72 * time.Hour)) {
		t.Fatalf("absolute expiry lost: %v want %v", gotPending.ExpiresAt, pending.ApprovedAt.Add(72*time.Hour))
	}
	gotRejected, ok := restored.GetApproval(rejectedDraft.ApprovalID)
	if !ok || gotRejected.State != impl.ApprovalRejected || gotRejected.Reason != "no-go" || gotRejected.Approver != "frank" {
		t.Fatalf("rejected round-trip = %+v/%v", gotRejected, ok)
	}
	if pendingList := restored.ListPending("feature.round-pending"); len(pendingList) != 0 {
		t.Fatalf("approved key should have no pending list entries: %+v", pendingList)
	}
}

// Self-approval and self-rejection are refused without moving state or freezing.
func TestFix04SelfActionsLeavePending(t *testing.T) {
	ledger := fix04New()
	ledger.SetNow(fix04BaseTime)
	draft, _ := ledger.SubmitDraft("feature.self", "1", "alice")
	if _, err := ledger.SubmitForApproval(draft.ApprovalID); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Approve(draft.ApprovalID, "alice"); !errors.Is(err, impl.ErrSelfApproval) {
		t.Fatalf("self approve = %v", err)
	}
	if _, err := ledger.Reject(draft.ApprovalID, "alice", "self"); !errors.Is(err, impl.ErrSelfApproval) {
		t.Fatalf("self reject = %v", err)
	}
	stored, _ := ledger.GetApproval(draft.ApprovalID)
	if stored.State != impl.ApprovalPending || stored.FrozenDigest != "" || !stored.ExpiresAt.IsZero() {
		t.Fatalf("record after self actions = %+v, want still pending unfrozen", stored)
	}
	approved, err := ledger.Approve(draft.ApprovalID, "bob")
	if err != nil {
		t.Fatalf("bob approve after refused self actions: %v", err)
	}
	if approved.State != impl.ApprovalApproved || approved.Approver != "bob" {
		t.Fatalf("approved = %+v", approved)
	}
}
