package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-04"
)

var mergeClock = time.Date(2026, 4, 8, 9, 0, 0, 0, time.UTC)

func newMergeGuard() *impl.CoordCustomerMergeConsent {
	return impl.NewCoordCustomerMergeConsent(impl.MergeConfig{
		ConsentWindow: 10 * time.Minute,
		MaxOpenCases:  4,
	})
}

func registerMergeProfile(t *testing.T, guard *impl.CoordCustomerMergeConsent, profileID string, relations int) {
	t.Helper()
	if _, err := guard.RegisterProfile(profileID, "name-"+profileID, relations); err != nil {
		t.Fatalf("RegisterProfile(%q) failed: %v", profileID, err)
	}
}

func openMergeCase(t *testing.T, guard *impl.CoordCustomerMergeConsent, caseID, keepID, mergedID string) impl.CustomerMergeCase {
	t.Helper()
	opened, err := guard.OpenCase(caseID, keepID, mergedID)
	if err != nil {
		t.Fatalf("OpenCase(%q) failed: %v", caseID, err)
	}
	return opened
}

func confirmMerge(t *testing.T, guard *impl.CoordCustomerMergeConsent, caseID, profileID string) impl.MergeConsent {
	t.Helper()
	consent, err := guard.Consent(caseID, profileID)
	if err != nil {
		t.Fatalf("Consent(%q,%q) failed: %v", caseID, profileID, err)
	}
	return consent
}

func TestOpenCaseFreezesBothProfiles(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-keep", 3)
	registerMergeProfile(t, guard, "p-merge", 2)

	opened := openMergeCase(t, guard, "mc-1", "p-keep", "p-merge")
	if opened.State != impl.MergeStateAwaiting {
		t.Fatalf("case state = %q, want %q", opened.State, impl.MergeStateAwaiting)
	}
	if opened.Confirmed != 0 {
		t.Fatalf("case confirmed = %d, want 0", opened.Confirmed)
	}
	if !opened.ExpiresAt.Equal(mergeClock.Add(10 * time.Minute)) {
		t.Fatalf("case expiry = %v, want %v", opened.ExpiresAt, mergeClock.Add(10*time.Minute))
	}

	keep, ok := guard.ProfileState("p-keep")
	if !ok || keep.State != impl.ProfileStateFrozen {
		t.Fatalf("keep profile = %+v, want frozen", keep)
	}
	merged, ok := guard.ProfileState("p-merge")
	if !ok || merged.State != impl.ProfileStateFrozen {
		t.Fatalf("merged profile = %+v, want frozen", merged)
	}

	blockingCase, err := guard.WriteProfile("p-merge")
	if !errors.Is(err, impl.ErrProfileFrozen) {
		t.Fatalf("WriteProfile on frozen profile error = %v, want ErrProfileFrozen", err)
	}
	if blockingCase != "mc-1" {
		t.Fatalf("WriteProfile blocking case = %q, want mc-1", blockingCase)
	}
	if after, _ := guard.ProfileState("p-keep"); after.State != impl.ProfileStateFrozen {
		t.Fatalf("keep profile after write attempt = %q, want frozen", after.State)
	}
}

func TestOpenCaseValidation(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)

	if _, err := guard.RegisterProfile("  ", "blank", 0); !errors.Is(err, impl.ErrInvalidProfileID) {
		t.Fatalf("blank RegisterProfile error = %v, want ErrInvalidProfileID", err)
	}
	registerMergeProfile(t, guard, "p-a", 1)
	if _, err := guard.RegisterProfile("p-a", "again", 1); !errors.Is(err, impl.ErrProfileExists) {
		t.Fatalf("duplicate RegisterProfile error = %v, want ErrProfileExists", err)
	}
	if _, err := guard.RegisterProfile("p-neg", "neg", -1); !errors.Is(err, impl.ErrInvalidRelations) {
		t.Fatalf("negative relations error = %v, want ErrInvalidRelations", err)
	}

	if _, err := guard.OpenCase(" ", "p-a", "p-a"); !errors.Is(err, impl.ErrInvalidCaseID) {
		t.Fatalf("blank OpenCase error = %v, want ErrInvalidCaseID", err)
	}
	if _, err := guard.OpenCase("mc-x", "", "p-a"); !errors.Is(err, impl.ErrInvalidProfileID) {
		t.Fatalf("blank profile OpenCase error = %v, want ErrInvalidProfileID", err)
	}
	if _, err := guard.OpenCase("mc-x", "p-a", "p-a"); !errors.Is(err, impl.ErrSameProfile) {
		t.Fatalf("same profile OpenCase error = %v, want ErrSameProfile", err)
	}
	if _, err := guard.OpenCase("mc-x", "p-a", "p-missing"); !errors.Is(err, impl.ErrProfileNotFound) {
		t.Fatalf("unknown profile OpenCase error = %v, want ErrProfileNotFound", err)
	}

	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	if _, err := guard.OpenCase("mc-1", "p-a", "p-b"); !errors.Is(err, impl.ErrCaseExists) {
		t.Fatalf("duplicate OpenCase error = %v, want ErrCaseExists", err)
	}
}

func TestConsentRequiresCaseParty(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	registerMergeProfile(t, guard, "p-out", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")

	if _, err := guard.Consent("mc-1", "p-out"); !errors.Is(err, impl.ErrConsentActor) {
		t.Fatalf("outsider Consent error = %v, want ErrConsentActor", err)
	}
	if got := len(guard.Consents("mc-1")); got != 0 {
		t.Fatalf("consent count after outsider = %d, want 0", got)
	}
	if _, err := guard.Consent("mc-missing", "p-a"); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("unknown case Consent error = %v, want ErrCaseNotFound", err)
	}
}

func TestFirstConsentKeepsCaseAwaiting(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")

	consent := confirmMerge(t, guard, "mc-1", "p-a")
	if consent.State != impl.ConsentStateConfirmed {
		t.Fatalf("consent state = %q, want %q", consent.State, impl.ConsentStateConfirmed)
	}
	opened, ok := guard.CaseState("mc-1")
	if !ok || opened.State != impl.MergeStateAwaiting {
		t.Fatalf("case after one consent = %+v, want awaiting", opened)
	}
	if opened.Confirmed != 1 {
		t.Fatalf("confirmed count = %d, want 1", opened.Confirmed)
	}
	if _, err := guard.Consent("mc-1", "p-a"); !errors.Is(err, impl.ErrDuplicateConsent) {
		t.Fatalf("duplicate Consent error = %v, want ErrDuplicateConsent", err)
	}
	if profile, _ := guard.ProfileState("p-a"); profile.State != impl.ProfileStateFrozen {
		t.Fatalf("confirmed profile = %q, want frozen", profile.State)
	}
}

func TestBothConsentsMakeCaseMergeable(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	confirmMerge(t, guard, "mc-1", "p-a")
	confirmMerge(t, guard, "mc-1", "p-b")

	opened, ok := guard.CaseState("mc-1")
	if !ok || opened.State != impl.MergeStateMergeable {
		t.Fatalf("case after both consents = %+v, want mergeable", opened)
	}
	if opened.Confirmed != 2 {
		t.Fatalf("confirmed count = %d, want 2", opened.Confirmed)
	}
	consents := guard.Consents("mc-1")
	if len(consents) != 2 || consents[0].ProfileID != "p-a" || consents[1].ProfileID != "p-b" {
		t.Fatalf("consents = %+v, want p-a then p-b", consents)
	}
}

func TestExecuteMergeRequiresBothConsents(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	confirmMerge(t, guard, "mc-1", "p-a")

	if _, err := guard.ExecuteMerge("mc-1"); !errors.Is(err, impl.ErrNotBothConfirmed) {
		t.Fatalf("ExecuteMerge with one consent error = %v, want ErrNotBothConfirmed", err)
	}
	if profile, _ := guard.ProfileState("p-b"); profile.State != impl.ProfileStateFrozen {
		t.Fatalf("unconfirmed profile = %q, want frozen", profile.State)
	}
	if _, ok := guard.Receipt("mc-1"); ok {
		t.Fatal("receipt exists before merge")
	}
}

func TestExecuteMergeTransfersRelations(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-keep", 3)
	registerMergeProfile(t, guard, "p-merge", 2)
	openMergeCase(t, guard, "mc-1", "p-keep", "p-merge")
	confirmMerge(t, guard, "mc-1", "p-keep")
	confirmMerge(t, guard, "mc-1", "p-merge")

	receipt, err := guard.ExecuteMerge("mc-1")
	if err != nil {
		t.Fatalf("ExecuteMerge failed: %v", err)
	}
	if receipt.ReceiptID == "" {
		t.Fatal("merge receipt id is empty")
	}
	if receipt.KeepProfileID != "p-keep" || receipt.MergedProfileID != "p-merge" {
		t.Fatalf("receipt profiles = %+v", receipt)
	}
	if receipt.RelationsMoved != 5 {
		t.Fatalf("relations moved = %d, want 5", receipt.RelationsMoved)
	}

	keep, ok := guard.ProfileState("p-keep")
	if !ok || keep.State != impl.ProfileStateActive || keep.Relations != 5 || keep.Version != 2 {
		t.Fatalf("keep profile after merge = %+v, want active relations 5 version 2", keep)
	}
	merged, ok := guard.ProfileState("p-merge")
	if !ok || merged.State != impl.ProfileStateMerged || merged.Relations != 0 {
		t.Fatalf("merged profile after merge = %+v, want merged with relations 0", merged)
	}
	opened, _ := guard.CaseState("mc-1")
	if opened.State != impl.MergeStateMerged {
		t.Fatalf("case state after merge = %q, want merged", opened.State)
	}
}

func TestExecuteMergeIsIdempotent(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-keep", 3)
	registerMergeProfile(t, guard, "p-merge", 2)
	openMergeCase(t, guard, "mc-1", "p-keep", "p-merge")
	confirmMerge(t, guard, "mc-1", "p-keep")
	confirmMerge(t, guard, "mc-1", "p-merge")

	first, err := guard.ExecuteMerge("mc-1")
	if err != nil {
		t.Fatalf("first ExecuteMerge failed: %v", err)
	}
	second, err := guard.ExecuteMerge("mc-1")
	if err != nil {
		t.Fatalf("second ExecuteMerge failed: %v", err)
	}
	if second.ReceiptID != first.ReceiptID {
		t.Fatalf("second receipt id = %q, want %q", second.ReceiptID, first.ReceiptID)
	}
	if second.RelationsMoved != 5 {
		t.Fatalf("second receipt relations moved = %d, want 5", second.RelationsMoved)
	}
	keep, _ := guard.ProfileState("p-keep")
	if keep.Relations != 5 || keep.Version != 2 {
		t.Fatalf("keep profile after duplicate merge = %+v, want relations 5 version 2", keep)
	}
}

func TestDeclineReleasesBothProfiles(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 3)
	registerMergeProfile(t, guard, "p-b", 2)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	confirmMerge(t, guard, "mc-1", "p-a")

	declined, err := guard.Decline("mc-1", "p-b", "not-the-same-person")
	if err != nil {
		t.Fatalf("Decline failed: %v", err)
	}
	if declined.State != impl.ConsentStateDeclined || declined.Reason != "not-the-same-person" {
		t.Fatalf("decline consent = %+v", declined)
	}
	opened, _ := guard.CaseState("mc-1")
	if opened.State != impl.MergeStateRejected {
		t.Fatalf("case state after decline = %q, want rejected", opened.State)
	}
	for _, id := range []string{"p-a", "p-b"} {
		profile, ok := guard.ProfileState(id)
		if !ok || profile.State != impl.ProfileStateActive {
			t.Fatalf("profile %q after decline = %+v, want active", id, profile)
		}
		if profile.Version != 1 {
			t.Fatalf("profile %q version after decline = %d, want 1", id, profile.Version)
		}
	}
	if keep, _ := guard.ProfileState("p-a"); keep.Relations != 3 {
		t.Fatalf("keep relations after decline = %d, want 3", keep.Relations)
	}
	if caseID, err := guard.WriteProfile("p-a"); err != nil || caseID != "" {
		t.Fatalf("WriteProfile after decline = (%q,%v), want write allowed", caseID, err)
	}
	consents := guard.Consents("mc-1")
	if len(consents) != 2 || consents[1].Reason != "not-the-same-person" {
		t.Fatalf("consents after decline = %+v", consents)
	}
}

func TestDeclineAfterMergeRejected(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	confirmMerge(t, guard, "mc-1", "p-a")
	confirmMerge(t, guard, "mc-1", "p-b")
	if _, err := guard.ExecuteMerge("mc-1"); err != nil {
		t.Fatalf("ExecuteMerge failed: %v", err)
	}

	if _, err := guard.Decline("mc-1", "p-b", "too-late"); !errors.Is(err, impl.ErrCaseTerminal) {
		t.Fatalf("Decline after merge error = %v, want ErrCaseTerminal", err)
	}
	if _, err := guard.Consent("mc-1", "p-a"); !errors.Is(err, impl.ErrCaseTerminal) {
		t.Fatalf("Consent after merge error = %v, want ErrCaseTerminal", err)
	}
	opened, _ := guard.CaseState("mc-1")
	if opened.State != impl.MergeStateMerged {
		t.Fatalf("case state after late decline = %q, want merged", opened.State)
	}
	if _, ok := guard.Receipt("mc-1"); !ok {
		t.Fatal("receipt lost after late decline")
	}
}

func TestExpiredCaseReleasesFreeze(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	guard.SetNow(mergeClock.Add(11 * time.Minute))

	if _, err := guard.ExecuteMerge("mc-1"); !errors.Is(err, impl.ErrCaseExpired) {
		t.Fatalf("ExecuteMerge after expiry error = %v, want ErrCaseExpired", err)
	}
	opened, _ := guard.CaseState("mc-1")
	if opened.State != impl.MergeStateExpired {
		t.Fatalf("case state after expiry = %q, want expired", opened.State)
	}
	for _, id := range []string{"p-a", "p-b"} {
		profile, _ := guard.ProfileState(id)
		if profile.State != impl.ProfileStateActive {
			t.Fatalf("profile %q after expiry = %q, want active", id, profile.State)
		}
	}
	if _, err := guard.WriteProfile("p-a"); err != nil {
		t.Fatalf("WriteProfile after expiry failed: %v", err)
	}
}

func TestLateConsentAfterWindowRejected(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	guard.SetNow(mergeClock.Add(11 * time.Minute))

	if _, err := guard.Consent("mc-1", "p-a"); !errors.Is(err, impl.ErrConsentWindowClosed) {
		t.Fatalf("late Consent error = %v, want ErrConsentWindowClosed", err)
	}
	opened, _ := guard.CaseState("mc-1")
	if opened.State != impl.MergeStateExpired || opened.Confirmed != 0 {
		t.Fatalf("case after late consent = %+v, want expired confirmed 0", opened)
	}
	if profile, _ := guard.ProfileState("p-a"); profile.State != impl.ProfileStateActive {
		t.Fatalf("profile after late consent = %q, want active", profile.State)
	}
}

func TestCancelCaseBeforeMerge(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")

	cancelled, err := guard.CancelCase("mc-1", "duplicate-request")
	if err != nil {
		t.Fatalf("CancelCase failed: %v", err)
	}
	if cancelled.State != impl.MergeStateCancelled {
		t.Fatalf("case state after cancel = %q, want cancelled", cancelled.State)
	}
	for _, id := range []string{"p-a", "p-b"} {
		if profile, _ := guard.ProfileState(id); profile.State != impl.ProfileStateActive {
			t.Fatalf("profile %q after cancel = %q, want active", id, profile.State)
		}
	}
	if _, err := guard.CancelCase("mc-1", "again"); !errors.Is(err, impl.ErrCaseTerminal) {
		t.Fatalf("second CancelCase error = %v, want ErrCaseTerminal", err)
	}
	if _, err := guard.Consent("mc-1", "p-a"); !errors.Is(err, impl.ErrCaseTerminal) {
		t.Fatalf("Consent after cancel error = %v, want ErrCaseTerminal", err)
	}
}

func TestSnapshotRestoreKeepsFreezeAndReceipt(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 3)
	registerMergeProfile(t, guard, "p-b", 2)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")
	confirmMerge(t, guard, "mc-1", "p-a")
	confirmMerge(t, guard, "mc-1", "p-b")
	firstReceipt, err := guard.ExecuteMerge("mc-1")
	if err != nil {
		t.Fatalf("ExecuteMerge failed: %v", err)
	}
	registerMergeProfile(t, guard, "p-c", 1)
	registerMergeProfile(t, guard, "p-d", 1)
	openMergeCase(t, guard, "mc-2", "p-c", "p-d")

	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newMergeGuard()
	restored.SetNow(mergeClock.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	opened, ok := restored.CaseState("mc-1")
	if !ok || opened.State != impl.MergeStateMerged {
		t.Fatalf("restored merged case = %+v", opened)
	}
	receipt, ok := restored.Receipt("mc-1")
	if !ok || receipt.ReceiptID != firstReceipt.ReceiptID {
		t.Fatalf("restored receipt = %+v, want %q", receipt, firstReceipt.ReceiptID)
	}
	if again, err := restored.ExecuteMerge("mc-1"); err != nil || again.ReceiptID != firstReceipt.ReceiptID {
		t.Fatalf("restored duplicate merge = (%+v,%v)", again, err)
	}
	pending, ok := restored.CaseState("mc-2")
	if !ok || pending.State != impl.MergeStateAwaiting {
		t.Fatalf("restored pending case = %+v, want awaiting", pending)
	}
	for _, id := range []string{"p-c", "p-d"} {
		if profile, _ := restored.ProfileState(id); profile.State != impl.ProfileStateFrozen {
			t.Fatalf("restored profile %q = %q, want frozen", id, profile.State)
		}
	}
	confirmMerge(t, restored, "mc-2", "p-c")
	confirmMerge(t, restored, "mc-2", "p-d")
	if caseAfter, _ := restored.CaseState("mc-2"); caseAfter.State != impl.MergeStateMergeable {
		t.Fatalf("restored pending case after consents = %q, want mergeable", caseAfter.State)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	guard := newMergeGuard()
	guard.SetNow(mergeClock)
	registerMergeProfile(t, guard, "p-a", 1)
	registerMergeProfile(t, guard, "p-b", 1)
	openMergeCase(t, guard, "mc-1", "p-a", "p-b")

	if err := guard.Restore([]byte(`{"cases":[{"case_id":"mc-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	opened, ok := guard.CaseState("mc-1")
	if !ok || opened.State != impl.MergeStateAwaiting {
		t.Fatalf("case after malformed restore = %+v, want awaiting", opened)
	}
	if profile, _ := guard.ProfileState("p-a"); profile.State != impl.ProfileStateFrozen {
		t.Fatalf("profile after malformed restore = %q, want frozen", profile.State)
	}
}
