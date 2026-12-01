package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-09"
)

var mergeBaseTime = time.Date(2026, 8, 3, 14, 0, 0, 0, time.UTC)

func newMergeQueue(cfg impl.MergeConfig) *impl.CollabMergeRequest {
	c := impl.NewCollabMergeRequest(cfg)
	c.SetNow(mergeBaseTime)
	return c
}

func setupDocument(t *testing.T, c *impl.CollabMergeRequest) {
	t.Helper()
	if _, err := c.RegisterDocument("doc-1"); err != nil {
		t.Fatalf("RegisterDocument(doc-1) failed: %v", err)
	}
	if _, err := c.RegisterBranch("doc-1", "br-1"); err != nil {
		t.Fatalf("RegisterBranch(doc-1,br-1) failed: %v", err)
	}
}

func mustAdvanceTarget(t *testing.T, c *impl.CollabMergeRequest, ranges []impl.LineRange) impl.Document {
	t.Helper()
	doc, err := c.AdvanceTarget("doc-1", ranges)
	if err != nil {
		t.Fatalf("AdvanceTarget(%v) failed: %v", ranges, err)
	}
	return doc
}

func mustRecordChange(t *testing.T, c *impl.CollabMergeRequest, start, end int) {
	t.Helper()
	if err := c.RecordBranchChange("doc-1", "br-1", impl.LineRange{Start: start, End: end}); err != nil {
		t.Fatalf("RecordBranchChange(%d,%d) failed: %v", start, end, err)
	}
}

func mustOpenRequest(t *testing.T, c *impl.CollabMergeRequest, requestID string) impl.MergeRequest {
	t.Helper()
	req, err := c.OpenRequest(requestID, "doc-1", "br-1")
	if err != nil {
		t.Fatalf("OpenRequest(%q) failed: %v", requestID, err)
	}
	return req
}

func twoConflictRequest(t *testing.T, c *impl.CollabMergeRequest) impl.MergeRequest {
	t.Helper()
	setupDocument(t, c)
	mustRecordChange(t, c, 15, 25)
	mustRecordChange(t, c, 35, 45)
	mustAdvanceTarget(t, c, []impl.LineRange{{Start: 10, End: 20}, {Start: 30, End: 40}})
	return mustOpenRequest(t, c, "req-1")
}

func TestOpenRequestLocksTargetVersion(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustAdvanceTarget(t, c, nil)
	mustAdvanceTarget(t, c, []impl.LineRange{{Start: 90, End: 95}})

	req := mustOpenRequest(t, c, "req-1")
	if req.LockedTargetVersion != 3 {
		t.Fatalf("locked target version = %d, want 3", req.LockedTargetVersion)
	}
	if req.MergeBase != 1 {
		t.Fatalf("merge base = %d, want 1", req.MergeBase)
	}
	if req.State != impl.RequestStateOpen {
		t.Fatalf("request state = %q, want %q", req.State, impl.RequestStateOpen)
	}
	if req.DocumentID != "doc-1" || req.BranchID != "br-1" {
		t.Fatalf("request target = %q/%q, want doc-1/br-1", req.DocumentID, req.BranchID)
	}
	if !req.CreatedAt.Equal(mergeBaseTime) {
		t.Fatalf("request created at = %v, want %v", req.CreatedAt, mergeBaseTime)
	}
	if len(req.Conflicts) != 0 {
		t.Fatalf("request conflicts = %v, want none", req.Conflicts)
	}
}

func TestOpenRequestReusesOpenRequest(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	first := mustOpenRequest(t, c, "req-1")

	second, err := c.OpenRequest("req-2", "doc-1", "br-1")
	if err != nil {
		t.Fatalf("second OpenRequest failed: %v", err)
	}
	if second.RequestID != first.RequestID {
		t.Fatalf("second request id = %q, want %q", second.RequestID, first.RequestID)
	}
	if _, ok := c.GetRequest("req-2"); ok {
		t.Fatal("second request id must not be registered")
	}
	if got := len(c.ListOpenRequests("doc-1", "br-1")); got != 1 {
		t.Fatalf("open requests = %d, want 1", got)
	}
}

func TestOpenRequestValidation(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	if _, err := c.RegisterDocument("  "); !errors.Is(err, impl.ErrInvalidDocumentID) {
		t.Fatalf("blank document error = %v, want ErrInvalidDocumentID", err)
	}
	setupDocument(t, c)
	if _, err := c.RegisterDocument("doc-1"); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	if _, err := c.RegisterBranch("doc-1", "br-1"); !errors.Is(err, impl.ErrBranchExists) {
		t.Fatalf("duplicate branch error = %v, want ErrBranchExists", err)
	}
	if _, err := c.RegisterBranch("doc-missing", "br-2"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("branch on unknown document error = %v, want ErrDocumentNotFound", err)
	}
	if _, err := c.OpenRequest("  ", "doc-1", "br-1"); !errors.Is(err, impl.ErrInvalidRequestID) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequestID", err)
	}
	if _, err := c.OpenRequest("req-1", "doc-missing", "br-1"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("open on unknown document error = %v, want ErrDocumentNotFound", err)
	}
	if _, err := c.OpenRequest("req-1", "doc-1", "br-missing"); !errors.Is(err, impl.ErrBranchNotFound) {
		t.Fatalf("open on unknown branch error = %v, want ErrBranchNotFound", err)
	}
}

func TestOpenRequestComputesConflicts(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustAdvanceTarget(t, c, []impl.LineRange{{Start: 10, End: 20}})
	mustRecordChange(t, c, 15, 25)

	req := mustOpenRequest(t, c, "req-1")
	if req.State != impl.RequestStateConflictsPending {
		t.Fatalf("request state = %q, want %q", req.State, impl.RequestStateConflictsPending)
	}
	if len(req.Conflicts) != 1 {
		t.Fatalf("conflicts = %d, want 1", len(req.Conflicts))
	}
	conflict := req.Conflicts[0]
	if conflict.ConflictID != "conflict-1" {
		t.Fatalf("conflict id = %q, want conflict-1", conflict.ConflictID)
	}
	if conflict.Start != 15 || conflict.End != 20 {
		t.Fatalf("conflict range = %d-%d, want 15-20", conflict.Start, conflict.End)
	}
	if conflict.TargetVersion != 2 {
		t.Fatalf("conflict target version = %d, want 2", conflict.TargetVersion)
	}
	if conflict.Resolved {
		t.Fatal("new conflict must not be resolved")
	}
	if got := len(c.ListConflicts("req-1")); got != 1 {
		t.Fatalf("ListConflicts = %d, want 1", got)
	}
}

func TestOpenRequestWithoutConflictsIsOpen(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustRecordChange(t, c, 100, 110)
	mustAdvanceTarget(t, c, []impl.LineRange{{Start: 10, End: 20}})

	req := mustOpenRequest(t, c, "req-1")
	if req.State != impl.RequestStateOpen {
		t.Fatalf("request state = %q, want %q", req.State, impl.RequestStateOpen)
	}
	if len(req.Conflicts) != 0 {
		t.Fatalf("conflicts = %v, want none", req.Conflicts)
	}
	if req.LockedTargetVersion != 2 || req.MergeBase != 1 {
		t.Fatalf("request versions = %d/%d, want 2/1", req.LockedTargetVersion, req.MergeBase)
	}
}

func TestResolveConflictMarksResolved(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	twoConflictRequest(t, c)

	resolved, err := c.ResolveConflict("req-1", "conflict-1")
	if err != nil {
		t.Fatalf("ResolveConflict(conflict-1) failed: %v", err)
	}
	if !resolved.Conflicts[0].Resolved {
		t.Fatal("conflict-1 not marked resolved")
	}
	if resolved.Conflicts[1].Resolved {
		t.Fatal("conflict-2 must stay unresolved")
	}
	if resolved.State != impl.RequestStateConflictsPending {
		t.Fatalf("state after one resolution = %q, want conflicts_pending", resolved.State)
	}
	conflicts := c.ListConflicts("req-1")
	if len(conflicts) != 2 {
		t.Fatalf("ListConflicts = %d, want 2", len(conflicts))
	}
	if conflicts[0].ConflictID != "conflict-1" || conflicts[1].ConflictID != "conflict-2" {
		t.Fatalf("conflict ids = %q/%q, want conflict-1/conflict-2", conflicts[0].ConflictID, conflicts[1].ConflictID)
	}
	if conflicts[1].Start != 35 || conflicts[1].End != 40 {
		t.Fatalf("conflict-2 range = %d-%d, want 35-40", conflicts[1].Start, conflicts[1].End)
	}
}

func TestResolveConflictRejectsUnknownAndDuplicate(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	twoConflictRequest(t, c)

	if _, err := c.ResolveConflict("req-1", "conflict-9"); !errors.Is(err, impl.ErrConflictNotFound) {
		t.Fatalf("unknown conflict error = %v, want ErrConflictNotFound", err)
	}
	if _, err := c.ResolveConflict("req-missing", "conflict-1"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request error = %v, want ErrRequestNotFound", err)
	}
	if _, err := c.ResolveConflict("req-1", "conflict-1"); err != nil {
		t.Fatalf("first resolution failed: %v", err)
	}
	if _, err := c.ResolveConflict("req-1", "conflict-1"); !errors.Is(err, impl.ErrConflictResolved) {
		t.Fatalf("duplicate resolution error = %v, want ErrConflictResolved", err)
	}
}

func TestResolveAllConflictsReopensRequest(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	twoConflictRequest(t, c)

	if _, err := c.ResolveConflict("req-1", "conflict-1"); err != nil {
		t.Fatalf("resolve conflict-1 failed: %v", err)
	}
	req, err := c.ResolveConflict("req-1", "conflict-2")
	if err != nil {
		t.Fatalf("resolve conflict-2 failed: %v", err)
	}
	if req.State != impl.RequestStateOpen {
		t.Fatalf("state after all resolutions = %q, want %q", req.State, impl.RequestStateOpen)
	}
	for _, conflict := range req.Conflicts {
		if !conflict.Resolved {
			t.Fatalf("conflict %s still unresolved", conflict.ConflictID)
		}
	}
}

func TestApproveMergeRequiresResolvedConflicts(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	twoConflictRequest(t, c)
	if _, err := c.ResolveConflict("req-1", "conflict-1"); err != nil {
		t.Fatalf("resolve conflict-1 failed: %v", err)
	}

	if _, err := c.ApproveMerge("req-1", "lead"); !errors.Is(err, impl.ErrConflictsUnresolved) {
		t.Fatalf("approve with pending conflicts error = %v, want ErrConflictsUnresolved", err)
	}
	req, ok := c.GetRequest("req-1")
	if !ok || req.State != impl.RequestStateConflictsPending || req.ApprovedBy != "" {
		t.Fatalf("request after refused approval = %+v, want unchanged", req)
	}
	if _, err := c.ResolveConflict("req-1", "conflict-2"); err != nil {
		t.Fatalf("resolve conflict-2 failed: %v", err)
	}
	if _, err := c.ApproveMerge("req-1", "  "); !errors.Is(err, impl.ErrInvalidApprover) {
		t.Fatalf("blank approver error = %v, want ErrInvalidApprover", err)
	}
}

func TestApproveMergeMovesToReady(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustOpenRequest(t, c, "req-1")

	approved, err := c.ApproveMerge("req-1", "lead-reviewer")
	if err != nil {
		t.Fatalf("ApproveMerge failed: %v", err)
	}
	if approved.State != impl.RequestStateReadyToMerge {
		t.Fatalf("state after approval = %q, want %q", approved.State, impl.RequestStateReadyToMerge)
	}
	if approved.ApprovedBy != "lead-reviewer" {
		t.Fatalf("approver = %q, want lead-reviewer", approved.ApprovedBy)
	}
	if _, err := c.ApproveMerge("req-1", "second-reviewer"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second approval error = %v, want ErrRequestState", err)
	}
}

func TestMergeRequiresApproval(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustAdvanceTarget(t, c, nil)
	mustOpenRequest(t, c, "req-1")

	if _, err := c.Merge("req-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("merge without approval error = %v, want ErrRequestState", err)
	}
	doc, ok := c.DocumentState("doc-1")
	if !ok || doc.TargetVersion != 2 {
		t.Fatalf("document after refused merge = %+v, want target version 2", doc)
	}
	req, ok := c.GetRequest("req-1")
	if !ok || req.State != impl.RequestStateOpen {
		t.Fatalf("request after refused merge = %+v, want open", req)
	}
}

func TestMergeWritesNewTargetVersion(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustRecordChange(t, c, 100, 110)
	mustAdvanceTarget(t, c, nil)
	mustOpenRequest(t, c, "req-1")
	if _, err := c.ApproveMerge("req-1", "lead"); err != nil {
		t.Fatalf("ApproveMerge failed: %v", err)
	}

	result, err := c.Merge("req-1")
	if err != nil {
		t.Fatalf("Merge failed: %v", err)
	}
	if result.PreviousVersion != 2 || result.MergedVersion != 3 {
		t.Fatalf("merged versions = %d->%d, want 2->3", result.PreviousVersion, result.MergedVersion)
	}
	if result.RequestID != "req-1" || result.DocumentID != "doc-1" {
		t.Fatalf("merge result identity = %q/%q, want req-1/doc-1", result.RequestID, result.DocumentID)
	}
	doc, ok := c.DocumentState("doc-1")
	if !ok || doc.TargetVersion != 3 {
		t.Fatalf("document after merge = %+v, want target version 3", doc)
	}
	req, ok := c.GetRequest("req-1")
	if !ok || req.State != impl.RequestStateMerged || req.MergedVersion != 3 {
		t.Fatalf("request after merge = %+v, want merged at 3", req)
	}
	if _, err := c.Merge("req-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second merge error = %v, want ErrRequestState", err)
	}
}

func TestMergeInvalidatesWhenTargetAdvanced(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustAdvanceTarget(t, c, nil)
	mustOpenRequest(t, c, "req-1")
	if _, err := c.ApproveMerge("req-1", "lead"); err != nil {
		t.Fatalf("ApproveMerge failed: %v", err)
	}
	mustAdvanceTarget(t, c, []impl.LineRange{{Start: 5, End: 8}})

	if _, err := c.Merge("req-1"); !errors.Is(err, impl.ErrRequestInvalidated) {
		t.Fatalf("merge after target advance error = %v, want ErrRequestInvalidated", err)
	}
	req, ok := c.GetRequest("req-1")
	if !ok || req.State != impl.RequestStateInvalidated {
		t.Fatalf("request after invalidation = %+v, want invalidated", req)
	}
	doc, ok := c.DocumentState("doc-1")
	if !ok || doc.TargetVersion != 3 {
		t.Fatalf("document after invalidation = %+v, want target version 3", doc)
	}
	if _, err := c.Merge("req-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("merge on invalidated request error = %v, want ErrRequestState", err)
	}

	reopened, err := c.OpenRequest("req-2", "doc-1", "br-1")
	if err != nil {
		t.Fatalf("reopen after invalidation failed: %v", err)
	}
	if reopened.RequestID != "req-2" {
		t.Fatalf("reopened request id = %q, want req-2", reopened.RequestID)
	}
	if reopened.LockedTargetVersion != 3 {
		t.Fatalf("reopened locked version = %d, want 3", reopened.LockedTargetVersion)
	}
}

func TestCloseTerminalRequest(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	setupDocument(t, c)
	mustOpenRequest(t, c, "req-1")

	closed, err := c.Close("req-1", "superseded")
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if closed.State != impl.RequestStateClosed {
		t.Fatalf("closed state = %q, want %q", closed.State, impl.RequestStateClosed)
	}
	if closed.Reason != "superseded" {
		t.Fatalf("closed reason = %q, want superseded", closed.Reason)
	}
	if _, err := c.Merge("req-1"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("merge closed request error = %v, want ErrRequestState", err)
	}
	if _, err := c.Close("req-1", "again"); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second close error = %v, want ErrRequestState", err)
	}
	if _, err := c.Close("req-missing", "x"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("close unknown request error = %v, want ErrRequestNotFound", err)
	}
	next, err := c.OpenRequest("req-2", "doc-1", "br-1")
	if err != nil {
		t.Fatalf("open after close failed: %v", err)
	}
	if next.RequestID != "req-2" {
		t.Fatalf("request after close id = %q, want req-2", next.RequestID)
	}
}

func TestSnapshotRestoreKeepsLockAndState(t *testing.T) {
	c := newMergeQueue(impl.MergeConfig{})
	twoConflictRequest(t, c)
	if _, err := c.ResolveConflict("req-1", "conflict-1"); err != nil {
		t.Fatalf("resolve conflict-1 failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMergeQueue(impl.MergeConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	req, ok := restored.GetRequest("req-1")
	if !ok {
		t.Fatal("restored GetRequest(req-1) not found")
	}
	if req.State != impl.RequestStateConflictsPending {
		t.Fatalf("restored state = %q, want conflicts_pending", req.State)
	}
	if req.LockedTargetVersion != 2 || req.MergeBase != 1 {
		t.Fatalf("restored versions = %d/%d, want 2/1", req.LockedTargetVersion, req.MergeBase)
	}
	if len(req.Conflicts) != 2 {
		t.Fatalf("restored conflicts = %d, want 2", len(req.Conflicts))
	}
	if !req.Conflicts[0].Resolved || req.Conflicts[1].Resolved {
		t.Fatalf("restored resolution flags = %v/%v, want true/false", req.Conflicts[0].Resolved, req.Conflicts[1].Resolved)
	}
	if _, err := restored.ResolveConflict("req-1", "conflict-2"); err != nil {
		t.Fatalf("resolve after restore failed: %v", err)
	}
	reopened, ok := restored.GetRequest("req-1")
	if !ok || reopened.State != impl.RequestStateOpen {
		t.Fatalf("request after full resolution = %+v, want open", reopened)
	}

	if err := restored.Restore([]byte(`{"requests":[{"request_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.GetRequest("req-1"); !ok {
		t.Fatal("request lost after malformed restore")
	}
}
