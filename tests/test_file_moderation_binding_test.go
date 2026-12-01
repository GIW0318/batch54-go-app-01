package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-10"
)

var moderationBaseTime = time.Date(2026, 2, 18, 14, 0, 0, 0, time.UTC)

func newModeration(maxPending, maxRevisions, maxNote int) *impl.FileModerationBinding {
	return impl.NewFileModerationBinding(impl.ModerationConfig{
		MaxPendingCases:     maxPending,
		MaxRevisionsPerUser: maxRevisions,
		MaxNoteLength:       maxNote,
	})
}

func submitRevision(t *testing.T, b *impl.FileModerationBinding, submissionID, authorID, digest, note string) impl.Revision {
	t.Helper()
	revision, err := b.SubmitRevision(submissionID, authorID, digest, note)
	if err != nil {
		t.Fatalf("SubmitRevision(%q,%q) failed: %v", submissionID, authorID, err)
	}
	return revision
}

func claimModerationCase(t *testing.T, b *impl.FileModerationBinding, caseID, reviewerID string) impl.ModerationCase {
	t.Helper()
	c, err := b.ClaimCase(caseID, reviewerID)
	if err != nil {
		t.Fatalf("ClaimCase(%q,%q) failed: %v", caseID, reviewerID, err)
	}
	return c
}

func TestSubmitRevisionStartsPendingWithCase(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)

	revision := submitRevision(t, service, "sub-1", "author-1", "sha256-a", "first upload")
	if revision.Revision != 1 || revision.State != impl.RevisionStatePending {
		t.Fatalf("first revision = %+v, want revision 1 pending", revision)
	}
	if !revision.SubmittedAt.Equal(moderationBaseTime) {
		t.Fatalf("submitted at = %v, want %v", revision.SubmittedAt, moderationBaseTime)
	}
	cases := service.Cases("sub-1")
	if len(cases) != 1 {
		t.Fatalf("case count = %d, want 1", len(cases))
	}
	if cases[0].Revision != 1 || cases[0].State != impl.CaseStatePending || cases[0].CaseID == "" {
		t.Fatalf("opened case = %+v, want pending case for revision 1", cases[0])
	}
	if cases[0].ReviewerID != "" || cases[0].Decision != "" {
		t.Fatalf("new case already has reviewer or decision: %+v", cases[0])
	}
	visibility, err := service.Visibility("sub-1")
	if err != nil {
		t.Fatalf("Visibility failed: %v", err)
	}
	if visibility.Visible || visibility.Revision != 1 || visibility.CaseID != cases[0].CaseID || visibility.Reason == "" {
		t.Fatalf("visibility = %+v, want invisible pending revision 1", visibility)
	}
	if got := service.PendingCases(); got != 1 {
		t.Fatalf("pending cases = %d, want 1", got)
	}
}

func TestSubmitRevisionIncrementsRevisionAndSupersedesOldCase(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "first")

	second := submitRevision(t, service, "sub-1", "author-1", "sha256-b", "second")
	if second.Revision != 2 {
		t.Fatalf("second revision number = %d, want 2", second.Revision)
	}
	revisions := service.Revisions("sub-1")
	if len(revisions) != 2 {
		t.Fatalf("revision count = %d, want 2", len(revisions))
	}
	if revisions[0].State != impl.RevisionStateSuperseded {
		t.Fatalf("revision 1 state = %q, want superseded", revisions[0].State)
	}
	if revisions[1].State != impl.RevisionStatePending {
		t.Fatalf("revision 2 state = %q, want pending", revisions[1].State)
	}
	cases := service.Cases("sub-1")
	if len(cases) != 2 {
		t.Fatalf("case count = %d, want 2", len(cases))
	}
	if cases[0].State != impl.CaseStateSuperseded || cases[0].Revision != 1 {
		t.Fatalf("first case = %+v, want superseded revision 1", cases[0])
	}
	if cases[1].State != impl.CaseStatePending || cases[1].Revision != 2 {
		t.Fatalf("second case = %+v, want pending revision 2", cases[1])
	}
	if got := service.PendingCases(); got != 1 {
		t.Fatalf("pending cases = %d, want 1", got)
	}
}

func TestInvalidSubmissionIdentifiersRejected(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)

	if _, err := service.SubmitRevision("   ", "author-1", "sha256-a", "note"); !errors.Is(err, impl.ErrInvalidSubmissionID) {
		t.Fatalf("blank submission error = %v, want ErrInvalidSubmissionID", err)
	}
	if _, err := service.SubmitRevision("sub-1", "  ", "sha256-a", "note"); !errors.Is(err, impl.ErrInvalidAuthorID) {
		t.Fatalf("blank author error = %v, want ErrInvalidAuthorID", err)
	}
	if _, err := service.SubmitRevision("sub-1", "author-1", "   ", "note"); !errors.Is(err, impl.ErrInvalidContentDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidContentDigest", err)
	}
	if got := len(service.Revisions("sub-1")); got != 0 {
		t.Fatalf("revisions after rejected submissions = %d, want 0", got)
	}
}

func TestNoteLengthLimit(t *testing.T) {
	service := newModeration(10, 10, 5)
	service.SetNow(moderationBaseTime)

	if _, err := service.SubmitRevision("sub-1", "author-1", "sha256-a", "123456"); !errors.Is(err, impl.ErrNoteTooLong) {
		t.Fatalf("too long note error = %v, want ErrNoteTooLong", err)
	}
	if got := len(service.Revisions("sub-1")); got != 0 {
		t.Fatalf("revisions after long note = %d, want 0", got)
	}
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "12345")
}

func TestAuthorRevisionLimit(t *testing.T) {
	service := newModeration(10, 2, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	submitRevision(t, service, "sub-1", "author-1", "sha256-b", "two")

	if _, err := service.SubmitRevision("sub-1", "author-1", "sha256-c", "three"); !errors.Is(err, impl.ErrAuthorRevisionLimit) {
		t.Fatalf("revision limit error = %v, want ErrAuthorRevisionLimit", err)
	}
	if got := len(service.Revisions("sub-1")); got != 2 {
		t.Fatalf("revision count = %d, want 2", got)
	}
}

func TestPendingCaseLimit(t *testing.T) {
	service := newModeration(1, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")

	if _, err := service.SubmitRevision("sub-2", "author-1", "sha256-b", "two"); !errors.Is(err, impl.ErrPendingCaseLimit) {
		t.Fatalf("pending case limit error = %v, want ErrPendingCaseLimit", err)
	}
	if got := len(service.Revisions("sub-2")); got != 0 {
		t.Fatalf("revisions for rejected submission = %d, want 0", got)
	}
}

func TestOpenCaseReusesActiveCase(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")

	first, err := service.OpenCase("sub-1", 1)
	if err != nil {
		t.Fatalf("OpenCase failed: %v", err)
	}
	again, err := service.OpenCase("sub-1", 1)
	if err != nil {
		t.Fatalf("second OpenCase failed: %v", err)
	}
	if first.CaseID != again.CaseID {
		t.Fatalf("case ids differ: %q and %q", first.CaseID, again.CaseID)
	}
	if got := len(service.Cases("sub-1")); got != 1 {
		t.Fatalf("case count = %d, want 1", got)
	}
	if _, err := service.OpenCase("sub-1", 9); !errors.Is(err, impl.ErrRevisionNotFound) {
		t.Fatalf("missing revision error = %v, want ErrRevisionNotFound", err)
	}
}

func TestClaimCaseMovesToInReview(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	opened, err := service.OpenCase("sub-1", 1)
	if err != nil {
		t.Fatalf("OpenCase failed: %v", err)
	}

	claimed := claimModerationCase(t, service, opened.CaseID, "reviewer-a")
	if claimed.State != impl.CaseStateInReview || claimed.ReviewerID != "reviewer-a" {
		t.Fatalf("claimed case = %+v, want in_review by reviewer-a", claimed)
	}
	if !claimed.ClaimedAt.Equal(moderationBaseTime) {
		t.Fatalf("claimed at = %v, want %v", claimed.ClaimedAt, moderationBaseTime)
	}
	if _, err := service.ClaimCase(opened.CaseID, "reviewer-b"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("second claim error = %v, want ErrCaseState", err)
	}
	if _, err := service.ClaimCase("case-missing", "reviewer-b"); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("missing case claim error = %v, want ErrCaseNotFound", err)
	}
}

func TestDecisionApprovesLatestRevision(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	revision := submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	cases := service.Cases("sub-1")
	claimModerationCase(t, service, cases[0].CaseID, "reviewer-a")

	receipt, err := service.SubmitDecision(cases[0].CaseID, "reviewer-a", impl.DecisionApprove, "looks good")
	if err != nil {
		t.Fatalf("SubmitDecision failed: %v", err)
	}
	if !receipt.Visible || receipt.Decision != impl.DecisionApprove || receipt.Revision != revision.Revision {
		t.Fatalf("receipt = %+v, want approved visible revision 1", receipt)
	}
	if !receipt.DecidedAt.Equal(moderationBaseTime) {
		t.Fatalf("decided at = %v, want %v", receipt.DecidedAt, moderationBaseTime)
	}
	decided, ok := service.CaseState(cases[0].CaseID)
	if !ok || decided.State != impl.CaseStateApproved || decided.Decision != impl.DecisionApprove {
		t.Fatalf("decided case = %+v, want approved", decided)
	}
	visibility, err := service.Visibility("sub-1")
	if err != nil {
		t.Fatalf("Visibility failed: %v", err)
	}
	if !visibility.Visible || visibility.Revision != 1 || visibility.CaseID != cases[0].CaseID {
		t.Fatalf("visibility = %+v, want visible revision 1", visibility)
	}
}

func TestDecisionRejectsLatestRevision(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	cases := service.Cases("sub-1")
	claimModerationCase(t, service, cases[0].CaseID, "reviewer-a")

	receipt, err := service.SubmitDecision(cases[0].CaseID, "reviewer-a", impl.DecisionReject, "policy")
	if err != nil {
		t.Fatalf("SubmitDecision failed: %v", err)
	}
	if receipt.Visible || receipt.Decision != impl.DecisionReject {
		t.Fatalf("receipt = %+v, want rejected invisible", receipt)
	}
	revisions := service.Revisions("sub-1")
	if len(revisions) != 1 || revisions[0].State != impl.RevisionStateRejected {
		t.Fatalf("revisions = %+v, want revision 1 rejected", revisions)
	}
	visibility, err := service.Visibility("sub-1")
	if err != nil {
		t.Fatalf("Visibility failed: %v", err)
	}
	if visibility.Visible || visibility.Reason == "" {
		t.Fatalf("visibility = %+v, want invisible with reason", visibility)
	}
}

func TestDecisionRequiresClaimedCase(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	cases := service.Cases("sub-1")

	if _, err := service.SubmitDecision(cases[0].CaseID, "reviewer-a", impl.DecisionApprove, "quick pass"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("decision without claim error = %v, want ErrCaseState", err)
	}
	state, ok := service.CaseState(cases[0].CaseID)
	if !ok || state.State != impl.CaseStatePending {
		t.Fatalf("case after rejected decision = %+v, want pending", state)
	}
	visibility, err := service.Visibility("sub-1")
	if err != nil {
		t.Fatalf("Visibility failed: %v", err)
	}
	if visibility.Visible {
		t.Fatal("pending case became visible after rejected decision")
	}
}

func TestDecisionByOtherReviewerRejected(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	cases := service.Cases("sub-1")
	claimModerationCase(t, service, cases[0].CaseID, "reviewer-a")

	if _, err := service.SubmitDecision(cases[0].CaseID, "reviewer-b", impl.DecisionApprove, "not mine"); !errors.Is(err, impl.ErrNotCaseReviewer) {
		t.Fatalf("other reviewer decision error = %v, want ErrNotCaseReviewer", err)
	}
	state, ok := service.CaseState(cases[0].CaseID)
	if !ok || state.State != impl.CaseStateInReview || state.ReviewerID != "reviewer-a" {
		t.Fatalf("case after other reviewer = %+v, want still in review by reviewer-a", state)
	}
}

func TestNewRevisionSupersedesPriorRejection(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "first")
	firstCases := service.Cases("sub-1")
	claimModerationCase(t, service, firstCases[0].CaseID, "reviewer-a")
	if _, err := service.SubmitDecision(firstCases[0].CaseID, "reviewer-a", impl.DecisionReject, "too rough"); err != nil {
		t.Fatalf("first decision failed: %v", err)
	}

	service.SetNow(moderationBaseTime.Add(time.Hour))
	submitRevision(t, service, "sub-1", "author-1", "sha256-b", "second")
	oldCase, ok := service.CaseState(firstCases[0].CaseID)
	if !ok || oldCase.State != impl.CaseStateSuperseded {
		t.Fatalf("old case after new revision = %+v, want superseded", oldCase)
	}
	cases := service.Cases("sub-1")
	if len(cases) != 2 || cases[1].State != impl.CaseStatePending {
		t.Fatalf("cases after new revision = %+v, want new pending case", cases)
	}
	visibility, err := service.Visibility("sub-1")
	if err != nil {
		t.Fatalf("Visibility failed: %v", err)
	}
	if visibility.Visible || visibility.Revision != 2 || visibility.CaseID != cases[1].CaseID {
		t.Fatalf("visibility = %+v, want invisible pending revision 2", visibility)
	}
}

func TestRevisionAndCaseHistoryOrdered(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	service.SetNow(moderationBaseTime.Add(time.Minute))
	submitRevision(t, service, "sub-1", "author-1", "sha256-b", "two")

	revisions := service.Revisions("sub-1")
	if len(revisions) != 2 || revisions[0].Revision != 1 || revisions[1].Revision != 2 {
		t.Fatalf("revision order = %+v, want 1 then 2", revisions)
	}
	cases := service.Cases("sub-1")
	if len(cases) != 2 || cases[0].Revision != 1 || cases[1].Revision != 2 {
		t.Fatalf("case order = %+v, want revision 1 then 2", cases)
	}
	if cases[0].CaseID == cases[1].CaseID {
		t.Fatal("two revisions share one case id")
	}
	if !revisions[1].SubmittedAt.Equal(moderationBaseTime.Add(time.Minute)) {
		t.Fatalf("second submitted at = %v, want base+1m", revisions[1].SubmittedAt)
	}
}

func TestSnapshotRestorePreservesRevisionsCasesAndVisibility(t *testing.T) {
	service := newModeration(10, 10, 200)
	service.SetNow(moderationBaseTime)
	submitRevision(t, service, "sub-1", "author-1", "sha256-a", "one")
	firstCases := service.Cases("sub-1")
	claimModerationCase(t, service, firstCases[0].CaseID, "reviewer-a")
	if _, err := service.SubmitDecision(firstCases[0].CaseID, "reviewer-a", impl.DecisionApprove, "ok"); err != nil {
		t.Fatalf("first decision failed: %v", err)
	}
	submitRevision(t, service, "sub-1", "author-1", "sha256-b", "two")

	data, err := service.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newModeration(10, 10, 200)
	restored.SetNow(moderationBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	revisions := restored.Revisions("sub-1")
	if len(revisions) != 2 || revisions[0].State != impl.RevisionStateSuperseded || revisions[1].State != impl.RevisionStatePending {
		t.Fatalf("restored revisions = %+v, want superseded then pending", revisions)
	}
	cases := restored.Cases("sub-1")
	if len(cases) != 2 || cases[0].State != impl.CaseStateSuperseded || cases[1].State != impl.CaseStatePending {
		t.Fatalf("restored cases = %+v, want superseded then pending", cases)
	}
	visibility, err := restored.Visibility("sub-1")
	if err != nil {
		t.Fatalf("restored Visibility failed: %v", err)
	}
	if visibility.Visible || visibility.Revision != 2 {
		t.Fatalf("restored visibility = %+v, want invisible revision 2", visibility)
	}
	if got := restored.PendingCases(); got != 1 {
		t.Fatalf("restored pending cases = %d, want 1", got)
	}

	if err := restored.Restore([]byte("{\"revisions\":[")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Revisions("sub-1")); got != 2 {
		t.Fatalf("revisions after malformed restore = %d, want 2", got)
	}
}
