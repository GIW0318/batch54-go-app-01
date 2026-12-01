package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-04"
)

var approvalBaseTime = time.Date(2026, 8, 3, 11, 0, 0, 0, time.UTC)

func newApprovalLedger() *impl.ConfigChangeApprovalLedger {
	return impl.NewConfigChangeApprovalLedger(impl.ApprovalConfig{
		ApprovalTTL:      72 * time.Hour,
		MaxPendingPerKey: 5,
	})
}

func mustSubmitDraft(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, key, value, submitter string) impl.ChangeApproval {
	t.Helper()
	approval, err := ledger.SubmitDraft(key, value, submitter)
	if err != nil {
		t.Fatalf("SubmitDraft(%q,%q,%q) failed: %v", key, value, submitter, err)
	}
	return approval
}

func mustSubmitForApproval(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, approvalID string) impl.ChangeApproval {
	t.Helper()
	approval, err := ledger.SubmitForApproval(approvalID)
	if err != nil {
		t.Fatalf("SubmitForApproval(%q) failed: %v", approvalID, err)
	}
	return approval
}

func mustApprove(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, approvalID, approver string) impl.ChangeApproval {
	t.Helper()
	approval, err := ledger.Approve(approvalID, approver)
	if err != nil {
		t.Fatalf("Approve(%q,%q) failed: %v", approvalID, approver, err)
	}
	return approval
}

func mustApply(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, approvalID string) impl.ApplyResult {
	t.Helper()
	result, err := ledger.Apply(approvalID)
	if err != nil {
		t.Fatalf("Apply(%q) failed: %v", approvalID, err)
	}
	return result
}

func approvedChange(t *testing.T, ledger *impl.ConfigChangeApprovalLedger, key, value, submitter, approver string) impl.ChangeApproval {
	t.Helper()
	draft := mustSubmitDraft(t, ledger, key, value, submitter)
	mustSubmitForApproval(t, ledger, draft.ApprovalID)
	return mustApprove(t, ledger, draft.ApprovalID, approver)
}

func TestSubmitDraftStartsDraftAndRevisionZero(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)

	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")
	if draft.State != impl.ApprovalDraft || draft.Candidate != "10" || draft.Submitter != "alice" {
		t.Fatalf("draft = %+v, want draft candidate 10 by alice", draft)
	}
	if draft.BaseRevision != 0 {
		t.Fatalf("draft base revision = %d, want 0", draft.BaseRevision)
	}
	if draft.CandidateDigest == "" {
		t.Fatal("draft candidate digest is empty")
	}
	if !draft.CreatedAt.Equal(approvalBaseTime) {
		t.Fatalf("created at = %v, want %v", draft.CreatedAt, approvalBaseTime)
	}
	revision, err := ledger.CurrentRevision("feature.limit")
	if err != nil || revision != 0 {
		t.Fatalf("CurrentRevision = %d/%v, want 0 nil", revision, err)
	}
	if value, ok := ledger.CurrentValue("feature.limit"); ok || value != "" {
		t.Fatalf("CurrentValue = %q/%v, want empty false", value, ok)
	}
	if _, err := ledger.SubmitDraft("  ", "10", "alice"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := ledger.SubmitDraft("feature.limit", "  ", "alice"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank value error = %v, want ErrInvalidValue", err)
	}
	if _, err := ledger.SubmitDraft("feature.limit", "10", "  "); !errors.Is(err, impl.ErrInvalidSubmitter) {
		t.Fatalf("blank submitter error = %v, want ErrInvalidSubmitter", err)
	}
}

func TestEditDraftOnlyBySubmitter(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")

	if _, err := ledger.EditDraft(draft.ApprovalID, "20", "bob"); !errors.Is(err, impl.ErrNotSubmitter) {
		t.Fatalf("non-submitter edit error = %v, want ErrNotSubmitter", err)
	}
	edited, err := ledger.EditDraft(draft.ApprovalID, "20", "alice")
	if err != nil {
		t.Fatalf("EditDraft failed: %v", err)
	}
	if edited.Candidate != "20" || edited.State != impl.ApprovalDraft {
		t.Fatalf("edited draft = %+v, want candidate 20 draft", edited)
	}
	mustSubmitForApproval(t, ledger, draft.ApprovalID)
	if _, err := ledger.EditDraft(draft.ApprovalID, "30", "alice"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("edit pending error = %v, want ErrStateConflict", err)
	}
}

func TestSubmitForApprovalPendingLimit(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	var ids []string
	for i := 0; i < 5; i++ {
		draft := mustSubmitDraft(t, ledger, "feature.limit", "value", "alice")
		mustSubmitForApproval(t, ledger, draft.ApprovalID)
		ids = append(ids, draft.ApprovalID)
	}
	sixth := mustSubmitDraft(t, ledger, "feature.limit", "value", "alice")
	if _, err := ledger.SubmitForApproval(sixth.ApprovalID); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("sixth pending error = %v, want ErrPendingLimit", err)
	}
	pending := ledger.ListPending("feature.limit")
	if len(pending) != 5 {
		t.Fatalf("pending count = %d, want 5", len(pending))
	}
	if pending[0].ApprovalID != ids[0] || pending[4].ApprovalID != ids[4] {
		t.Fatalf("pending order = %s..%s, want submission order", pending[0].ApprovalID, pending[4].ApprovalID)
	}
}

func TestApproveFreezesCandidateAndBaseline(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")
	mustSubmitForApproval(t, ledger, draft.ApprovalID)

	approvedAt := approvalBaseTime.Add(10 * time.Minute)
	ledger.SetNow(approvedAt)
	approved := mustApprove(t, ledger, draft.ApprovalID, "bob")
	if approved.State != impl.ApprovalApproved || approved.Approver != "bob" {
		t.Fatalf("approved = %+v, want approved by bob", approved)
	}
	if !approved.ApprovedAt.Equal(approvedAt) {
		t.Fatalf("approved at = %v, want %v", approved.ApprovedAt, approvedAt)
	}
	if !approved.ExpiresAt.Equal(approvedAt.Add(72 * time.Hour)) {
		t.Fatalf("expires at = %v, want %v", approved.ExpiresAt, approvedAt.Add(72*time.Hour))
	}
	if approved.FrozenDigest != approved.CandidateDigest {
		t.Fatalf("frozen digest = %q, want candidate digest %q", approved.FrozenDigest, approved.CandidateDigest)
	}
	if approved.FrozenRevision != 0 || approved.BaseRevision != 0 {
		t.Fatalf("frozen/base revision = %d/%d, want 0/0", approved.FrozenRevision, approved.BaseRevision)
	}
}

func TestSelfApprovalRejected(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")
	mustSubmitForApproval(t, ledger, draft.ApprovalID)

	if _, err := ledger.Approve(draft.ApprovalID, "alice"); !errors.Is(err, impl.ErrSelfApproval) {
		t.Fatalf("self approve error = %v, want ErrSelfApproval", err)
	}
	stored, _ := ledger.GetApproval(draft.ApprovalID)
	if stored.State != impl.ApprovalPending {
		t.Fatalf("state after self approve = %q, want pending", stored.State)
	}
	if _, err := ledger.Reject(draft.ApprovalID, "alice", "self"); !errors.Is(err, impl.ErrSelfApproval) {
		t.Fatalf("self reject error = %v, want ErrSelfApproval", err)
	}
	rejected, err := ledger.Reject(draft.ApprovalID, "bob", "policy")
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.State != impl.ApprovalRejected || rejected.Reason != "policy" {
		t.Fatalf("rejected = %+v, want rejected with reason policy", rejected)
	}
}

func TestApproveRequiresPending(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")

	if _, err := ledger.Approve(draft.ApprovalID, "bob"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("approve draft error = %v, want ErrStateConflict", err)
	}
	if _, err := ledger.Approve("missing", "bob"); !errors.Is(err, impl.ErrApprovalNotFound) {
		t.Fatalf("approve missing error = %v, want ErrApprovalNotFound", err)
	}
	if _, err := ledger.SubmitForApproval("missing"); !errors.Is(err, impl.ErrApprovalNotFound) {
		t.Fatalf("submit missing error = %v, want ErrApprovalNotFound", err)
	}
}

func TestEditAfterApprovalRejected(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	approved := approvedChange(t, ledger, "feature.limit", "10", "alice", "bob")

	if _, err := ledger.EditDraft(approved.ApprovalID, "99", "alice"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("edit approved error = %v, want ErrStateConflict", err)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.Candidate != "10" || stored.FrozenDigest != approved.FrozenDigest {
		t.Fatalf("approved candidate changed to %+v", stored)
	}
}

func TestApplyWritesWholeValueAndRevision(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	approved := approvedChange(t, ledger, "feature.limit", "value-1", "alice", "bob")

	appliedAt := approvalBaseTime.Add(15 * time.Minute)
	ledger.SetNow(appliedAt)
	result := mustApply(t, ledger, approved.ApprovalID)
	if result.State != impl.ApprovalApplied || result.Value != "value-1" || result.Revision != 1 {
		t.Fatalf("apply result = %+v, want applied value-1 revision 1", result)
	}
	if result.Duplicate {
		t.Fatal("first apply marked duplicate")
	}
	if !result.AppliedAt.Equal(appliedAt) {
		t.Fatalf("applied at = %v, want %v", result.AppliedAt, appliedAt)
	}
	revision, err := ledger.CurrentRevision("feature.limit")
	if err != nil || revision != 1 {
		t.Fatalf("CurrentRevision = %d/%v, want 1 nil", revision, err)
	}
	value, ok := ledger.CurrentValue("feature.limit")
	if !ok || value != "value-1" {
		t.Fatalf("CurrentValue = %q/%v, want value-1 true", value, ok)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalApplied || stored.AppliedRevision != 1 {
		t.Fatalf("stored approval = %+v, want applied revision 1", stored)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	approved := approvedChange(t, ledger, "feature.limit", "value-1", "alice", "bob")
	first := mustApply(t, ledger, approved.ApprovalID)

	second, err := ledger.Apply(approved.ApprovalID)
	if err != nil {
		t.Fatalf("second Apply failed: %v", err)
	}
	if !second.Duplicate || second.Revision != first.Revision || second.Value != first.Value {
		t.Fatalf("second apply = %+v, want duplicate of %+v", second, first)
	}
	if !second.AppliedAt.Equal(first.AppliedAt) {
		t.Fatalf("second applied at = %v, want %v", second.AppliedAt, first.AppliedAt)
	}
	revision, _ := ledger.CurrentRevision("feature.limit")
	if revision != 1 {
		t.Fatalf("revision after duplicate = %d, want 1", revision)
	}
}

func TestApplyRejectsBaselineDrift(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	first := approvedChange(t, ledger, "feature.limit", "value-a", "alice", "bob")
	second := approvedChange(t, ledger, "feature.limit", "value-b", "carol", "dave")

	if _, err := ledger.Apply(second.ApprovalID); err != nil {
		t.Fatalf("Apply(second) failed: %v", err)
	}
	_, err := ledger.Apply(first.ApprovalID)
	if !errors.Is(err, impl.ErrBaselineDrift) {
		t.Fatalf("stale apply error = %v, want ErrBaselineDrift", err)
	}
	stored, _ := ledger.GetApproval(first.ApprovalID)
	if stored.State != impl.ApprovalInvalidated {
		t.Fatalf("stale approval state = %q, want invalidated", stored.State)
	}
	value, ok := ledger.CurrentValue("feature.limit")
	if !ok || value != "value-b" {
		t.Fatalf("CurrentValue = %q/%v, want value-b", value, ok)
	}
	if revision, _ := ledger.CurrentRevision("feature.limit"); revision != 1 {
		t.Fatalf("revision = %d, want 1", revision)
	}
}

func TestApplyExpiredApproval(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	approved := approvedChange(t, ledger, "feature.limit", "value-1", "alice", "bob")

	ledger.SetNow(approvalBaseTime.Add(73 * time.Hour))
	if _, err := ledger.Apply(approved.ApprovalID); !errors.Is(err, impl.ErrApprovalExpired) {
		t.Fatalf("expired apply error = %v, want ErrApprovalExpired", err)
	}
	stored, _ := ledger.GetApproval(approved.ApprovalID)
	if stored.State != impl.ApprovalExpired {
		t.Fatalf("state after expired apply = %q, want expired", stored.State)
	}
	if revision, _ := ledger.CurrentRevision("feature.limit"); revision != 0 {
		t.Fatalf("revision = %d, want 0", revision)
	}
	if _, ok := ledger.CurrentValue("feature.limit"); ok {
		t.Fatal("value was committed by an expired approval")
	}
}

func TestExpireApprovals(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	first := approvedChange(t, ledger, "feature.a", "a", "alice", "bob")
	second := approvedChange(t, ledger, "feature.b", "b", "alice", "bob")

	expired, err := ledger.ExpireApprovals(approvalBaseTime.Add(73 * time.Hour))
	if err != nil {
		t.Fatalf("ExpireApprovals failed: %v", err)
	}
	if expired != 2 {
		t.Fatalf("expired count = %d, want 2", expired)
	}
	for _, id := range []string{first.ApprovalID, second.ApprovalID} {
		stored, _ := ledger.GetApproval(id)
		if stored.State != impl.ApprovalExpired {
			t.Fatalf("approval %s state = %q, want expired", id, stored.State)
		}
	}
	again, err := ledger.ExpireApprovals(approvalBaseTime.Add(74 * time.Hour))
	if err != nil {
		t.Fatalf("second ExpireApprovals failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("second expired count = %d, want 0", again)
	}
}

func TestRejectRequiresPending(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	draft := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")
	if _, err := ledger.Reject(draft.ApprovalID, "bob", "early"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reject draft error = %v, want ErrStateConflict", err)
	}
	mustSubmitForApproval(t, ledger, draft.ApprovalID)
	rejected, err := ledger.Reject(draft.ApprovalID, "bob", "not-now")
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.State != impl.ApprovalRejected || rejected.Reason != "not-now" {
		t.Fatalf("rejected = %+v, want rejected not-now", rejected)
	}
	if _, err := ledger.Approve(draft.ApprovalID, "bob"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("approve rejected error = %v, want ErrStateConflict", err)
	}
	if _, err := ledger.Apply(draft.ApprovalID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("apply rejected error = %v, want ErrStateConflict", err)
	}
}

func TestListPendingAndGetApproval(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	first := mustSubmitDraft(t, ledger, "feature.limit", "10", "alice")
	mustSubmitForApproval(t, ledger, first.ApprovalID)
	second := mustSubmitDraft(t, ledger, "feature.limit", "20", "bob")
	mustSubmitForApproval(t, ledger, second.ApprovalID)
	other := mustSubmitDraft(t, ledger, "feature.other", "on", "alice")
	mustSubmitForApproval(t, ledger, other.ApprovalID)

	pending := ledger.ListPending("feature.limit")
	if len(pending) != 2 || pending[0].ApprovalID != first.ApprovalID || pending[1].ApprovalID != second.ApprovalID {
		t.Fatalf("pending = %+v, want two approvals in order", pending)
	}
	stored, ok := ledger.GetApproval(second.ApprovalID)
	if !ok || stored.Candidate != "20" || stored.State != impl.ApprovalPending {
		t.Fatalf("GetApproval = %+v/%v, want pending candidate 20", stored, ok)
	}
	if _, ok := ledger.GetApproval("missing"); ok {
		t.Fatal("GetApproval(missing) reported found")
	}
	if got := ledger.ListPending("feature.missing"); len(got) != 0 {
		t.Fatalf("pending of missing key = %+v, want empty", got)
	}
}

func TestSnapshotRestorePreservesExpiry(t *testing.T) {
	ledger := newApprovalLedger()
	ledger.SetNow(approvalBaseTime)
	applied := approvedChange(t, ledger, "feature.applied", "value-a", "alice", "bob")
	mustApply(t, ledger, applied.ApprovalID)
	approvedAt := approvalBaseTime.Add(30 * time.Minute)
	ledger.SetNow(approvedAt)
	pendingApply := approvedChange(t, ledger, "feature.pending", "value-b", "carol", "dave")

	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newApprovalLedger()
	restored.SetNow(approvalBaseTime)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if revision, err := restored.CurrentRevision("feature.applied"); err != nil || revision != 1 {
		t.Fatalf("restored revision = %d/%v, want 1 nil", revision, err)
	}
	if value, ok := restored.CurrentValue("feature.applied"); !ok || value != "value-a" {
		t.Fatalf("restored value = %q/%v, want value-a", value, ok)
	}
	stored, ok := restored.GetApproval(pendingApply.ApprovalID)
	if !ok || stored.State != impl.ApprovalApproved {
		t.Fatalf("restored pending approval = %+v/%v, want approved", stored, ok)
	}
	if !stored.ExpiresAt.Equal(approvedAt.Add(72 * time.Hour)) {
		t.Fatalf("restored expiry = %v, want %v", stored.ExpiresAt, approvedAt.Add(72*time.Hour))
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if stored, _ := restored.GetApproval(pendingApply.ApprovalID); stored.State != impl.ApprovalApproved {
		t.Fatalf("state after bad restore = %q, want approved", stored.State)
	}
	restored.SetNow(approvedAt.Add(73 * time.Hour))
	if _, err := restored.Apply(pendingApply.ApprovalID); !errors.Is(err, impl.ErrApprovalExpired) {
		t.Fatalf("restored expired apply error = %v, want ErrApprovalExpired", err)
	}
}
