package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-09"
)

var arbBaseTime = time.Date(2026, 6, 5, 20, 0, 0, 0, time.UTC)

func arbWindow(start time.Time, hours int) impl.Window {
	return impl.Window{Start: start, End: start.Add(time.Duration(hours) * time.Hour)}
}

func newArbiter(cfg impl.ArbiterConfig) *impl.CoordMaintenanceWindowArbiter {
	a := impl.NewCoordMaintenanceWindowArbiter(cfg)
	a.SetNow(arbBaseTime)
	return a
}

func assertWindow(t *testing.T, got, want impl.Window) {
	t.Helper()
	if !got.Start.Equal(want.Start) || !got.End.Equal(want.End) {
		t.Fatalf("window = %v..%v, want %v..%v", got.Start, got.End, want.Start, want.End)
	}
}

func mustSubmitProposal(t *testing.T, a *impl.CoordMaintenanceWindowArbiter, proposalID, resourceID, teamID string, priority int, window impl.Window) impl.Proposal {
	t.Helper()
	p, err := a.SubmitProposal(proposalID, resourceID, teamID, priority, window)
	if err != nil {
		t.Fatalf("SubmitProposal(%q,%q,%q,%d) failed: %v", proposalID, resourceID, teamID, priority, err)
	}
	return p
}

func proposalByID(t *testing.T, a *impl.CoordMaintenanceWindowArbiter, proposalID string) impl.Proposal {
	t.Helper()
	p, ok := a.GetProposal(proposalID)
	if !ok {
		t.Fatalf("GetProposal(%q) not found", proposalID)
	}
	return p
}

func rejectionFor(t *testing.T, verdict impl.WindowVerdict, proposalID string) string {
	t.Helper()
	for _, rej := range verdict.Rejected {
		if rej.ProposalID == proposalID {
			return rej.Reason
		}
	}
	t.Fatalf("proposal %q not present in rejections %+v", proposalID, verdict.Rejected)
	return ""
}

func TestSubmitProposalStartsPending(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)

	p := mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	if p.State != impl.ProposalStatePending {
		t.Fatalf("new proposal state = %q, want %q", p.State, impl.ProposalStatePending)
	}
	if p.Seq != 1 || p.Version != 1 {
		t.Fatalf("new proposal seq/version = %d/%d, want 1/1", p.Seq, p.Version)
	}
	if p.Priority != 5 || p.TeamID != "team-platform" || p.ResourceID != "db-billing" {
		t.Fatalf("new proposal = %+v, want priority 5 on team-platform/db-billing", p)
	}
	assertWindow(t, p.Window, w)
	if !p.SubmittedAt.Equal(arbBaseTime) {
		t.Fatalf("submitted at = %v, want %v", p.SubmittedAt, arbBaseTime)
	}
	if p.Reason != "" {
		t.Fatalf("pending proposal reason = %q, want empty", p.Reason)
	}

	if _, err := a.SubmitProposal("pr-1", "db-billing", "team-x", 1, w); !errors.Is(err, impl.ErrProposalExists) {
		t.Fatalf("duplicate proposal error = %v, want ErrProposalExists", err)
	}
	if _, err := a.SubmitProposal("  ", "db-billing", "team-x", 1, w); !errors.Is(err, impl.ErrInvalidProposalID) {
		t.Fatalf("blank proposal id error = %v, want ErrInvalidProposalID", err)
	}
	if _, err := a.SubmitProposal("pr-2", "  ", "team-x", 1, w); !errors.Is(err, impl.ErrInvalidResourceID) {
		t.Fatalf("blank resource id error = %v, want ErrInvalidResourceID", err)
	}
	if _, err := a.SubmitProposal("pr-2", "db-billing", "  ", 1, w); !errors.Is(err, impl.ErrInvalidTeamID) {
		t.Fatalf("blank team id error = %v, want ErrInvalidTeamID", err)
	}
	if _, err := a.SubmitProposal("pr-2", "db-billing", "team-x", -1, w); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("negative priority error = %v, want ErrInvalidPriority", err)
	}
	bad := impl.Window{Start: arbBaseTime, End: arbBaseTime}
	if _, err := a.SubmitProposal("pr-2", "db-billing", "team-x", 1, bad); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("empty window error = %v, want ErrInvalidWindow", err)
	}
}

func TestSubmitProposalRejectsAwardedWindow(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	if _, err := a.Arbitrate("db-billing", w); err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}

	if _, err := a.SubmitProposal("pr-2", "db-billing", "team-billing", 9, w); !errors.Is(err, impl.ErrWindowAwarded) {
		t.Fatalf("submit on awarded window error = %v, want ErrWindowAwarded", err)
	}
	if got := len(a.ProposalsFor("db-billing", w)); got != 1 {
		t.Fatalf("proposals on awarded window = %d, want 1", got)
	}
}

func TestArbitratePicksHighestPriority(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 9, w)
	mustSubmitProposal(t, a, "pr-3", "db-billing", "team-risk", 7, w)

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-2" {
		t.Fatalf("winner = %q, want pr-2", verdict.WinnerID)
	}
	if got := rejectionFor(t, verdict, "pr-1"); got != impl.ReasonLowerPriority {
		t.Fatalf("pr-1 rejection = %q, want %q", got, impl.ReasonLowerPriority)
	}
	if got := rejectionFor(t, verdict, "pr-3"); got != impl.ReasonLowerPriority {
		t.Fatalf("pr-3 rejection = %q, want %q", got, impl.ReasonLowerPriority)
	}
	if winner := proposalByID(t, a, "pr-2"); winner.State != impl.ProposalStateApproved {
		t.Fatalf("winner state = %q, want approved", winner.State)
	}
	for _, id := range []string{"pr-1", "pr-3"} {
		lost := proposalByID(t, a, id)
		if lost.State != impl.ProposalStateRejected {
			t.Fatalf("%s state = %q, want rejected", id, lost.State)
		}
		if lost.Reason != impl.ReasonLowerPriority {
			t.Fatalf("%s reason = %q, want lower_priority", id, lost.Reason)
		}
	}
	award, ok := a.WindowState("db-billing", w)
	if !ok {
		t.Fatal("WindowState after arbitration not found")
	}
	if award.ProposalID != "pr-2" {
		t.Fatalf("award proposal = %q, want pr-2", award.ProposalID)
	}
	assertWindow(t, award.Window, w)
}

func TestArbitrateBreaksTieBySubmissionTime(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	a.SetNow(arbBaseTime.Add(time.Minute))
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 5, w)

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-1" {
		t.Fatalf("winner = %q, want pr-1", verdict.WinnerID)
	}
	if got := rejectionFor(t, verdict, "pr-2"); got != impl.ReasonLaterSubmission {
		t.Fatalf("pr-2 rejection = %q, want %q", got, impl.ReasonLaterSubmission)
	}
	if lost := proposalByID(t, a, "pr-2"); lost.State != impl.ProposalStateRejected {
		t.Fatalf("pr-2 state = %q, want rejected", lost.State)
	}
}

func TestArbitrateBreaksTieBySequence(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	first := mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	second := mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 5, w)
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("sequences = %d/%d, want 1/2", first.Seq, second.Seq)
	}

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-1" {
		t.Fatalf("winner = %q, want pr-1", verdict.WinnerID)
	}
	if got := rejectionFor(t, verdict, "pr-2"); got != impl.ReasonLaterSubmission {
		t.Fatalf("pr-2 rejection = %q, want %q", got, impl.ReasonLaterSubmission)
	}
}

func TestArbitrateRejectsBlacklistedTeam(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	if err := a.RegisterBlacklistEntry("db-billing", "team-billing"); err != nil {
		t.Fatalf("RegisterBlacklistEntry failed: %v", err)
	}
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 3, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 9, w)

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-1" {
		t.Fatalf("winner = %q, want pr-1", verdict.WinnerID)
	}
	if got := rejectionFor(t, verdict, "pr-2"); got != impl.ReasonBlacklisted {
		t.Fatalf("pr-2 rejection = %q, want %q", got, impl.ReasonBlacklisted)
	}
	blocked := proposalByID(t, a, "pr-2")
	if blocked.State != impl.ProposalStateRejected || blocked.Reason != impl.ReasonBlacklisted {
		t.Fatalf("blacklisted proposal = %+v, want rejected/blacklisted", blocked)
	}
}

func TestBlacklistAppliesAfterSubmission(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-billing", 9, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-platform", 3, w)

	if err := a.RegisterBlacklistEntry("db-billing", "team-billing"); err != nil {
		t.Fatalf("RegisterBlacklistEntry failed: %v", err)
	}
	if err := a.RegisterBlacklistEntry("db-billing", "team-billing"); err != nil {
		t.Fatalf("duplicate RegisterBlacklistEntry failed: %v", err)
	}
	if err := a.RegisterBlacklistEntry("  ", "team-billing"); !errors.Is(err, impl.ErrInvalidResourceID) {
		t.Fatalf("blank resource blacklist error = %v, want ErrInvalidResourceID", err)
	}
	if err := a.RegisterBlacklistEntry("db-billing", "  "); !errors.Is(err, impl.ErrInvalidTeamID) {
		t.Fatalf("blank team blacklist error = %v, want ErrInvalidTeamID", err)
	}

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-2" {
		t.Fatalf("winner = %q, want pr-2", verdict.WinnerID)
	}
	if got := rejectionFor(t, verdict, "pr-1"); got != impl.ReasonBlacklisted {
		t.Fatalf("pr-1 rejection = %q, want %q", got, impl.ReasonBlacklisted)
	}
}

func TestArbitrateKeepsSingleApproved(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 4, w)

	first, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("first Arbitrate failed: %v", err)
	}
	if first.WinnerID != "pr-1" {
		t.Fatalf("first winner = %q, want pr-1", first.WinnerID)
	}
	a.SetNow(arbBaseTime.Add(time.Hour))
	second, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("second Arbitrate failed: %v", err)
	}
	if second.WinnerID != "pr-1" {
		t.Fatalf("second winner = %q, want pr-1", second.WinnerID)
	}
	if !second.DecidedAt.Equal(first.DecidedAt) {
		t.Fatalf("second decided at = %v, want %v", second.DecidedAt, first.DecidedAt)
	}
	if len(second.Rejected) != len(first.Rejected) {
		t.Fatalf("second rejections = %d, want %d", len(second.Rejected), len(first.Rejected))
	}
	if lost := proposalByID(t, a, "pr-2"); lost.State != impl.ProposalStateRejected {
		t.Fatalf("pr-2 state after second arbitration = %q, want rejected", lost.State)
	}
	if got := len(a.ProposalsFor("db-billing", w)); got != 2 {
		t.Fatalf("proposals = %d, want 2", got)
	}
}

func TestArbitrateWithoutProposals(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)

	if _, err := a.Arbitrate("db-billing", w); !errors.Is(err, impl.ErrNoProposals) {
		t.Fatalf("empty arbitration error = %v, want ErrNoProposals", err)
	}
	if _, ok := a.WindowState("db-billing", w); ok {
		t.Fatal("WindowState on empty window must not be found")
	}
	if _, err := a.Arbitrate("db-billing", impl.Window{}); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("invalid window arbitration error = %v, want ErrInvalidWindow", err)
	}
}

func TestRescheduleLosingProposal(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w1 := arbWindow(arbBaseTime, 2)
	w2 := arbWindow(arbBaseTime.Add(24*time.Hour), 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w1)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 9, w1)
	if _, err := a.Arbitrate("db-billing", w1); err != nil {
		t.Fatalf("Arbitrate(w1) failed: %v", err)
	}
	a.SetNow(arbBaseTime.Add(10 * time.Minute))

	moved, err := a.RescheduleProposal("pr-1", w2)
	if err != nil {
		t.Fatalf("RescheduleProposal(pr-1) failed: %v", err)
	}
	if moved.State != impl.ProposalStatePending {
		t.Fatalf("rescheduled state = %q, want pending", moved.State)
	}
	if moved.Version != 2 {
		t.Fatalf("rescheduled version = %d, want 2", moved.Version)
	}
	if moved.Reason != "" {
		t.Fatalf("rescheduled reason = %q, want empty", moved.Reason)
	}
	assertWindow(t, moved.Window, w2)
	if moved.Seq != 3 {
		t.Fatalf("rescheduled sequence = %d, want 3", moved.Seq)
	}

	mustSubmitProposal(t, a, "pr-3", "db-billing", "team-risk", 1, w2)
	verdict, err := a.Arbitrate("db-billing", w2)
	if err != nil {
		t.Fatalf("Arbitrate(w2) failed: %v", err)
	}
	if verdict.WinnerID != "pr-1" {
		t.Fatalf("winner on w2 = %q, want pr-1", verdict.WinnerID)
	}
	if winner := proposalByID(t, a, "pr-1"); winner.State != impl.ProposalStateApproved {
		t.Fatalf("rescheduled proposal state = %q, want approved", winner.State)
	}
}

func TestRescheduleRejectsNonLosingProposal(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w1 := arbWindow(arbBaseTime, 2)
	w2 := arbWindow(arbBaseTime.Add(24*time.Hour), 2)
	w3 := arbWindow(arbBaseTime.Add(48*time.Hour), 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 9, w1)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 4, w1)
	mustSubmitProposal(t, a, "pr-3", "db-billing", "team-risk", 2, w3)

	if _, err := a.RescheduleProposal("pr-3", w2); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("reschedule pending error = %v, want ErrProposalState", err)
	}
	if _, err := a.RescheduleProposal("pr-missing", w2); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("reschedule unknown error = %v, want ErrProposalNotFound", err)
	}
	if _, err := a.Arbitrate("db-billing", w1); err != nil {
		t.Fatalf("Arbitrate(w1) failed: %v", err)
	}
	if _, err := a.Arbitrate("db-billing", w3); err != nil {
		t.Fatalf("Arbitrate(w3) failed: %v", err)
	}
	if _, err := a.RescheduleProposal("pr-1", w2); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("reschedule approved error = %v, want ErrProposalState", err)
	}
	if _, err := a.RescheduleProposal("pr-2", impl.Window{}); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("reschedule invalid window error = %v, want ErrInvalidWindow", err)
	}
	if lost := proposalByID(t, a, "pr-2"); lost.State != impl.ProposalStateRejected {
		t.Fatalf("pr-2 state after refused reschedule = %q, want rejected", lost.State)
	}
}

func TestWithdrawProposal(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 9, w)

	withdrawn, err := a.WithdrawProposal("pr-1", "scope-dropped")
	if err != nil {
		t.Fatalf("WithdrawProposal(pr-1) failed: %v", err)
	}
	if withdrawn.State != impl.ProposalStateWithdrawn {
		t.Fatalf("withdrawn state = %q, want withdrawn", withdrawn.State)
	}
	if withdrawn.Reason != "scope-dropped" {
		t.Fatalf("withdrawn reason = %q, want scope-dropped", withdrawn.Reason)
	}
	if _, err := a.WithdrawProposal("pr-1", "again"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("second withdraw error = %v, want ErrProposalState", err)
	}
	if _, err := a.WithdrawProposal("pr-missing", "x"); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("withdraw unknown error = %v, want ErrProposalNotFound", err)
	}

	verdict, err := a.Arbitrate("db-billing", w)
	if err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	if verdict.WinnerID != "pr-2" {
		t.Fatalf("winner = %q, want pr-2", verdict.WinnerID)
	}
	if _, err := a.WithdrawProposal("pr-2", "too-late"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("withdraw approved error = %v, want ErrProposalState", err)
	}
}

func TestCompleteApprovedProposal(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 9, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 4, w)

	if _, err := a.CompleteProposal("pr-1"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("complete pending error = %v, want ErrProposalState", err)
	}
	if _, err := a.Arbitrate("db-billing", w); err != nil {
		t.Fatalf("Arbitrate failed: %v", err)
	}
	completed, err := a.CompleteProposal("pr-1")
	if err != nil {
		t.Fatalf("CompleteProposal(pr-1) failed: %v", err)
	}
	if completed.State != impl.ProposalStateCompleted {
		t.Fatalf("completed state = %q, want completed", completed.State)
	}
	if _, err := a.CompleteProposal("pr-1"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("second complete error = %v, want ErrProposalState", err)
	}
	if _, err := a.CompleteProposal("pr-2"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("complete rejected error = %v, want ErrProposalState", err)
	}
	if _, err := a.WithdrawProposal("pr-1", "too-late"); !errors.Is(err, impl.ErrProposalState) {
		t.Fatalf("withdraw completed proposal error = %v, want ErrProposalState", err)
	}
}

func TestProposalLimitPerWindow(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{MaxProposalsPerWindow: 2})
	w := arbWindow(arbBaseTime, 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 5, w)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 4, w)

	if _, err := a.SubmitProposal("pr-3", "db-billing", "team-risk", 3, w); !errors.Is(err, impl.ErrProposalLimit) {
		t.Fatalf("third proposal error = %v, want ErrProposalLimit", err)
	}
	if got := len(a.ProposalsFor("db-billing", w)); got != 2 {
		t.Fatalf("proposals = %d, want 2", got)
	}
	other := arbWindow(arbBaseTime.Add(24*time.Hour), 2)
	mustSubmitProposal(t, a, "pr-3", "db-billing", "team-risk", 3, other)
}

func TestSnapshotRestoreKeepsAward(t *testing.T) {
	a := newArbiter(impl.ArbiterConfig{})
	w1 := arbWindow(arbBaseTime, 2)
	w2 := arbWindow(arbBaseTime.Add(24*time.Hour), 2)
	mustSubmitProposal(t, a, "pr-1", "db-billing", "team-platform", 9, w1)
	mustSubmitProposal(t, a, "pr-2", "db-billing", "team-billing", 4, w1)
	mustSubmitProposal(t, a, "pr-3", "db-billing", "team-risk", 6, w2)
	if _, err := a.Arbitrate("db-billing", w1); err != nil {
		t.Fatalf("Arbitrate(w1) failed: %v", err)
	}

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(impl.ArbiterConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	award, ok := restored.WindowState("db-billing", w1)
	if !ok || award.ProposalID != "pr-1" {
		t.Fatalf("restored award = %+v, want pr-1", award)
	}
	if winner := proposalByID(t, restored, "pr-1"); winner.State != impl.ProposalStateApproved {
		t.Fatalf("restored winner state = %q, want approved", winner.State)
	}
	lost := proposalByID(t, restored, "pr-2")
	if lost.State != impl.ProposalStateRejected || lost.Reason != impl.ReasonLowerPriority {
		t.Fatalf("restored loser = %+v, want rejected/lower_priority", lost)
	}
	pending := proposalByID(t, restored, "pr-3")
	if pending.State != impl.ProposalStatePending || !pending.Window.Start.Equal(w2.Start) {
		t.Fatalf("restored pending = %+v, want pending on w2", pending)
	}
	if got := len(restored.ProposalsFor("db-billing", w1)); got != 2 {
		t.Fatalf("restored proposals on w1 = %d, want 2", got)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.GetProposal("pr-1"); !ok {
		t.Fatal("proposal lost after malformed restore")
	}
}
