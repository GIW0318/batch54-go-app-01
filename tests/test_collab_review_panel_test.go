package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-04"
)

var panelClock = time.Date(2026, 7, 15, 14, 0, 0, 0, time.UTC)

func newReviewPanel() *impl.CollabReviewPanel {
	panel := impl.NewCollabReviewPanel(impl.PanelConfig{Threshold: 2, MinMembers: 2})
	panel.SetNow(panelClock)
	return panel
}

func openReviewPanel(t *testing.T, panel *impl.CollabReviewPanel, itemID, panelID string, members ...string) impl.ReviewPanel {
	t.Helper()
	opened, err := panel.OpenPanel(itemID, panelID, members)
	if err != nil {
		t.Fatalf("OpenPanel(%q,%q) failed: %v", itemID, panelID, err)
	}
	return opened
}

func castPanelVote(t *testing.T, panel *impl.CollabReviewPanel, panelID, memberID, verdict string) impl.ReviewPanel {
	t.Helper()
	updated, err := panel.CastVote(panelID, memberID, verdict)
	if err != nil {
		t.Fatalf("CastVote(%q,%q,%q) failed: %v", panelID, memberID, verdict, err)
	}
	return updated
}

func voteForMember(t *testing.T, panel impl.ReviewPanel, memberID string) impl.ReviewVote {
	t.Helper()
	for _, vote := range panel.Votes {
		if vote.MemberID == memberID {
			return vote
		}
	}
	t.Fatalf("member %q has no vote in %+v", memberID, panel.Votes)
	return impl.ReviewVote{}
}

func TestOpenPanelFreezesNewActions(t *testing.T) {
	panel := newReviewPanel()
	first, err := panel.SubmitAction("item-1", "act-0", impl.ActionRelease)
	if err != nil {
		t.Fatalf("SubmitAction before panel failed: %v", err)
	}
	if first.State != impl.ActionStateApplied {
		t.Fatalf("action state = %q, want applied", first.State)
	}

	opened := openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	if opened.State != impl.PanelStateOpen || opened.Round != 1 {
		t.Fatalf("opened panel = %+v, want open round 1", opened)
	}
	if _, err := panel.SubmitAction("item-1", "act-1", impl.ActionTakedown); !errors.Is(err, impl.ErrEnforcementFrozen) {
		t.Fatalf("action while frozen error = %v, want ErrEnforcementFrozen", err)
	}
	state, ok := panel.Enforcements("item-1")
	if !ok || !state.Frozen {
		t.Fatalf("enforcement state = %+v, want frozen", state)
	}
	if len(state.Applied) != 1 || state.Applied[0].ActionID != "act-0" {
		t.Fatalf("applied actions = %+v, want only act-0", state.Applied)
	}
	if _, err := panel.OpenPanel("item-1", "panel-2", []string{"m1", "m2"}); !errors.Is(err, impl.ErrPanelActive) {
		t.Fatalf("second panel on item error = %v, want ErrPanelActive", err)
	}
	if _, err := panel.OpenPanel("item-1", "panel-1", []string{"m1", "m2"}); !errors.Is(err, impl.ErrPanelExists) {
		t.Fatalf("duplicate panel id error = %v, want ErrPanelExists", err)
	}
}

func TestOpenPanelMemberValidation(t *testing.T) {
	panel := newReviewPanel()
	if _, err := panel.OpenPanel(" ", "panel-1", []string{"m1", "m2"}); !errors.Is(err, impl.ErrInvalidItemID) {
		t.Fatalf("blank item error = %v, want ErrInvalidItemID", err)
	}
	if _, err := panel.OpenPanel("item-1", "", []string{"m1", "m2"}); !errors.Is(err, impl.ErrInvalidPanelID) {
		t.Fatalf("blank panel error = %v, want ErrInvalidPanelID", err)
	}
	if _, err := panel.OpenPanel("item-1", "panel-1", nil); !errors.Is(err, impl.ErrInvalidMembers) {
		t.Fatalf("empty members error = %v, want ErrInvalidMembers", err)
	}
	if _, err := panel.OpenPanel("item-1", "panel-1", []string{"m1"}); !errors.Is(err, impl.ErrInvalidMembers) {
		t.Fatalf("short members error = %v, want ErrInvalidMembers", err)
	}
	if _, err := panel.OpenPanel("item-1", "panel-1", []string{"m1", "m1"}); !errors.Is(err, impl.ErrInvalidMembers) {
		t.Fatalf("duplicate members error = %v, want ErrInvalidMembers", err)
	}
}

func TestCastVoteCountsOncePerMember(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictUphold)
	castPanelVote(t, panel, "panel-1", "m2", impl.VerdictRevise)

	tally, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally failed: %v", err)
	}
	if tally.Total != 2 || tally.Counts[impl.VerdictUphold] != 1 || tally.Counts[impl.VerdictRevise] != 1 {
		t.Fatalf("tally = %+v, want one uphold and one revise", tally)
	}
	if _, err := panel.CastVote("panel-1", "m1", impl.VerdictRemand); !errors.Is(err, impl.ErrAlreadyVoted) {
		t.Fatalf("second vote by m1 error = %v, want ErrAlreadyVoted", err)
	}
	after, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally after duplicate failed: %v", err)
	}
	if after.Total != 2 || after.Counts[impl.VerdictRemand] != 0 {
		t.Fatalf("tally after duplicate vote = %+v, want unchanged", after)
	}
}

func TestVoteFromNonMemberRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	if _, err := panel.CastVote("panel-1", "outsider", impl.VerdictRevise); !errors.Is(err, impl.ErrNotPanelMember) {
		t.Fatalf("outsider vote error = %v, want ErrNotPanelMember", err)
	}
	tally, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally failed: %v", err)
	}
	if tally.Total != 0 {
		t.Fatalf("tally after outsider vote = %+v, want zero", tally)
	}
}

func TestInvalidVerdictRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	if _, err := panel.CastVote("panel-1", "m1", "delete-forever"); !errors.Is(err, impl.ErrInvalidVerdict) {
		t.Fatalf("invalid verdict error = %v, want ErrInvalidVerdict", err)
	}
	tally, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally failed: %v", err)
	}
	if tally.Total != 0 {
		t.Fatalf("tally after invalid verdict = %+v, want zero", tally)
	}
}

func TestChangeVoteOverwritesWithoutAddingVote(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictUphold)

	changed, err := panel.ChangeVote("panel-1", "m1", impl.VerdictRevise)
	if err != nil {
		t.Fatalf("ChangeVote failed: %v", err)
	}
	if vote := voteForMember(t, changed, "m1"); vote.Verdict != impl.VerdictRevise {
		t.Fatalf("m1 vote after change = %q, want revise", vote.Verdict)
	}
	tally, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally failed: %v", err)
	}
	if tally.Total != 1 || tally.Counts[impl.VerdictRevise] != 1 || tally.Counts[impl.VerdictUphold] != 0 {
		t.Fatalf("tally after change = %+v, want one revise", tally)
	}

	changedAgain, err := panel.ChangeVote("panel-1", "m1", impl.VerdictRemand)
	if err != nil {
		t.Fatalf("second ChangeVote failed: %v", err)
	}
	if vote := voteForMember(t, changedAgain, "m1"); vote.Verdict != impl.VerdictRemand {
		t.Fatalf("m1 vote after second change = %q, want remand", vote.Verdict)
	}
	after, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally after second change failed: %v", err)
	}
	if after.Total != 1 || after.Counts[impl.VerdictRemand] != 1 {
		t.Fatalf("tally after second change = %+v, want one remand", after)
	}
}

func TestChangeVoteWithoutPriorVoteRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	if _, err := panel.ChangeVote("panel-1", "m1", impl.VerdictRevise); !errors.Is(err, impl.ErrNoVote) {
		t.Fatalf("change without vote error = %v, want ErrNoVote", err)
	}
}

func TestConcludeBlockedBelowThreshold(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictRevise)

	if _, err := panel.Conclude("panel-1"); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("conclude below threshold error = %v, want ErrThresholdNotMet", err)
	}
	open, ok := panel.GetPanel("panel-1")
	if !ok || open.State != impl.PanelStateOpen {
		t.Fatalf("panel after blocked conclude = %+v, want open", open)
	}
	if _, err := panel.SubmitAction("item-1", "act-1", impl.ActionTakedown); !errors.Is(err, impl.ErrEnforcementFrozen) {
		t.Fatalf("action after blocked conclude error = %v, want ErrEnforcementFrozen", err)
	}
}

func TestConcludeFormsFinalVerdictAndUnfreezes(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictRevise)
	castPanelVote(t, panel, "panel-1", "m2", impl.VerdictRevise)

	concluded, err := panel.Conclude("panel-1")
	if err != nil {
		t.Fatalf("Conclude failed: %v", err)
	}
	if concluded.State != impl.PanelStateConcluded || concluded.FinalVerdict != impl.VerdictRevise {
		t.Fatalf("concluded panel = %+v, want revise", concluded)
	}
	if concluded.ConcludedAt.IsZero() {
		t.Fatal("concluded panel has zero conclusion time")
	}
	if _, ok := panel.ActivePanel("item-1"); ok {
		t.Fatal("item still has an open panel after conclusion")
	}
	action, err := panel.SubmitAction("item-1", "act-1", impl.ActionTakedown)
	if err != nil {
		t.Fatalf("SubmitAction after conclusion failed: %v", err)
	}
	if action.State != impl.ActionStateApplied {
		t.Fatalf("action after conclusion = %+v, want applied", action)
	}
}

func TestChangeVoteAfterConcludeRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictRevise)
	castPanelVote(t, panel, "panel-1", "m2", impl.VerdictRevise)
	if _, err := panel.Conclude("panel-1"); err != nil {
		t.Fatalf("Conclude failed: %v", err)
	}
	if _, err := panel.ChangeVote("panel-1", "m1", impl.VerdictUphold); !errors.Is(err, impl.ErrPanelClosed) {
		t.Fatalf("change after conclude error = %v, want ErrPanelClosed", err)
	}
	if _, err := panel.CastVote("panel-1", "m3", impl.VerdictUphold); !errors.Is(err, impl.ErrPanelClosed) {
		t.Fatalf("cast after conclude error = %v, want ErrPanelClosed", err)
	}
}

func TestConcludeTwiceRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictUphold)
	castPanelVote(t, panel, "panel-1", "m2", impl.VerdictUphold)
	if _, err := panel.Conclude("panel-1"); err != nil {
		t.Fatalf("first Conclude failed: %v", err)
	}
	if _, err := panel.Conclude("panel-1"); !errors.Is(err, impl.ErrPanelClosed) {
		t.Fatalf("second Conclude error = %v, want ErrPanelClosed", err)
	}
	if _, err := panel.Conclude("panel-missing"); !errors.Is(err, impl.ErrPanelNotFound) {
		t.Fatalf("Conclude on unknown panel error = %v, want ErrPanelNotFound", err)
	}
}

func TestManualFreezeOnlyBlocksNewActions(t *testing.T) {
	panel := newReviewPanel()
	if _, err := panel.SubmitAction("item-1", "act-0", impl.ActionRelease); err != nil {
		t.Fatalf("first SubmitAction failed: %v", err)
	}
	frozen, err := panel.FreezeEnforcement("item-1", true)
	if err != nil {
		t.Fatalf("FreezeEnforcement(true) failed: %v", err)
	}
	if !frozen.Frozen || len(frozen.Applied) != 1 {
		t.Fatalf("frozen enforcement state = %+v, want one applied action", frozen)
	}
	if _, err := panel.SubmitAction("item-1", "act-1", impl.ActionTakedown); !errors.Is(err, impl.ErrEnforcementFrozen) {
		t.Fatalf("action while manually frozen error = %v, want ErrEnforcementFrozen", err)
	}
	released, err := panel.FreezeEnforcement("item-1", false)
	if err != nil {
		t.Fatalf("FreezeEnforcement(false) failed: %v", err)
	}
	if released.Frozen {
		t.Fatal("enforcement still frozen after release")
	}
	if _, err := panel.SubmitAction("item-1", "act-1", impl.ActionTakedown); err != nil {
		t.Fatalf("action after release failed: %v", err)
	}
	state, _ := panel.Enforcements("item-1")
	if len(state.Applied) != 2 {
		t.Fatalf("applied actions after release = %d, want 2", len(state.Applied))
	}
	if _, err := panel.SubmitAction("item-1", "act-0", impl.ActionRelease); !errors.Is(err, impl.ErrActionExists) {
		t.Fatalf("duplicate action error = %v, want ErrActionExists", err)
	}
}

func TestTallyThresholdReporting(t *testing.T) {
	panel := impl.NewCollabReviewPanel(impl.PanelConfig{Threshold: 3, MinMembers: 2})
	panel.SetNow(panelClock)
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictUphold)
	castPanelVote(t, panel, "panel-1", "m2", impl.VerdictUphold)

	tally, err := panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally failed: %v", err)
	}
	if tally.Total != 2 || tally.Threshold != 3 || tally.Reached {
		t.Fatalf("tally with two votes = %+v, want not reached", tally)
	}
	castPanelVote(t, panel, "panel-1", "m3", impl.VerdictUphold)
	tally, err = panel.Tally("panel-1")
	if err != nil {
		t.Fatalf("Tally after third vote failed: %v", err)
	}
	if tally.Total != 3 || tally.Counts[impl.VerdictUphold] != 3 || !tally.Reached {
		t.Fatalf("tally with three votes = %+v, want reached", tally)
	}
}

func TestSnapshotRestorePanelState(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	castPanelVote(t, panel, "panel-1", "m1", impl.VerdictRevise)
	data, err := panel.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newReviewPanel()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	opened, ok := restored.GetPanel("panel-1")
	if !ok || opened.State != impl.PanelStateOpen {
		t.Fatalf("restored panel = %+v, want open", opened)
	}
	tally, err := restored.Tally("panel-1")
	if err != nil {
		t.Fatalf("restored Tally failed: %v", err)
	}
	if tally.Total != 1 || tally.Counts[impl.VerdictRevise] != 1 {
		t.Fatalf("restored tally = %+v, want one revise", tally)
	}
	if _, err := restored.SubmitAction("item-1", "act-1", impl.ActionTakedown); !errors.Is(err, impl.ErrEnforcementFrozen) {
		t.Fatalf("action after restore error = %v, want ErrEnforcementFrozen", err)
	}
	castPanelVote(t, restored, "panel-1", "m2", impl.VerdictRevise)
	if _, err := restored.Conclude("panel-1"); err != nil {
		t.Fatalf("restored Conclude failed: %v", err)
	}
	if _, err := restored.SubmitAction("item-1", "act-1", impl.ActionTakedown); err != nil {
		t.Fatalf("action after restored conclusion failed: %v", err)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	panel := newReviewPanel()
	openReviewPanel(t, panel, "item-1", "panel-1", "m1", "m2", "m3")
	if err := panel.Restore([]byte(`{"panels":[{"panel_id":"panel-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	opened, ok := panel.GetPanel("panel-1")
	if !ok || opened.State != impl.PanelStateOpen {
		t.Fatalf("panel after malformed restore = %+v, want open", opened)
	}
	if state, ok := panel.Enforcements("item-1"); !ok || !state.Frozen {
		t.Fatalf("enforcement after malformed restore = %+v, want frozen", state)
	}
}
