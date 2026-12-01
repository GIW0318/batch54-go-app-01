package task

import (
	"errors"
	"strings"
	"testing"

	impl "gsb/batch54-go-app-collab-08"
)

func newWizard() *impl.CollabFormWizard {
	return impl.NewCollabFormWizard(impl.WizardConfig{MaxSteps: 6, MaxAnswerBytes: 64, MaxSnapshots: 8})
}

func startForm(t *testing.T, w *impl.CollabFormWizard, formID string) impl.FormDraft {
	t.Helper()
	draft, err := w.StartDraft(formID, []string{"basic", "contact"})
	if err != nil {
		t.Fatalf("StartDraft(%s) failed: %v", formID, err)
	}
	return draft
}

func saveStep(t *testing.T, w *impl.CollabFormWizard, formID, stepID, content string) impl.FormDraft {
	t.Helper()
	draft, err := w.SaveStep(formID, stepID, content)
	if err != nil {
		t.Fatalf("SaveStep(%s,%s) failed: %v", formID, stepID, err)
	}
	return draft
}

func validateStep(t *testing.T, w *impl.CollabFormWizard, formID, stepID string, valid bool) impl.FormDraft {
	t.Helper()
	draft, err := w.ValidateStep(formID, stepID, valid)
	if err != nil {
		t.Fatalf("ValidateStep(%s,%s) failed: %v", formID, stepID, err)
	}
	return draft
}

func submitForm(t *testing.T, w *impl.CollabFormWizard, formID string, at int64) impl.FormSnapshot {
	t.Helper()
	snapshot, err := w.Submit(formID, at)
	if err != nil {
		t.Fatalf("Submit(%s) failed: %v", formID, err)
	}
	return snapshot
}

func completeForm(t *testing.T, w *impl.CollabFormWizard, formID string, at int64) impl.FormSnapshot {
	t.Helper()
	startForm(t, w, formID)
	saveStep(t, w, formID, "basic", "Alice")
	saveStep(t, w, formID, "contact", "alice@example.com")
	validateStep(t, w, formID, "basic", true)
	validateStep(t, w, formID, "contact", true)
	return submitForm(t, w, formID, at)
}

func stepByName(t *testing.T, steps []impl.StepAnswer, stepID string) impl.StepAnswer {
	t.Helper()
	for _, step := range steps {
		if step.StepID == stepID {
			return step
		}
	}
	t.Fatalf("step %q not present in %+v", stepID, steps)
	return impl.StepAnswer{}
}

func TestStartDraftValidation(t *testing.T) {
	w := newWizard()

	if _, err := w.StartDraft("  ", []string{"basic"}); !errors.Is(err, impl.ErrInvalidForm) {
		t.Fatalf("StartDraft(blank form) error = %v, want ErrInvalidForm", err)
	}
	if _, err := w.StartDraft("form-1", nil); !errors.Is(err, impl.ErrNoSteps) {
		t.Fatalf("StartDraft(no steps) error = %v, want ErrNoSteps", err)
	}
	if _, err := w.StartDraft("form-1", []string{"basic", "basic"}); !errors.Is(err, impl.ErrDuplicateStep) {
		t.Fatalf("StartDraft(duplicate step) error = %v, want ErrDuplicateStep", err)
	}
	tooMany := []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7"}
	if _, err := w.StartDraft("form-1", tooMany); !errors.Is(err, impl.ErrStepLimit) {
		t.Fatalf("StartDraft(seven steps) error = %v, want ErrStepLimit", err)
	}

	draft, err := w.StartDraft("form-1", []string{"basic", "contact"})
	if err != nil {
		t.Fatalf("StartDraft failed: %v", err)
	}
	if draft.Revision != 1 || draft.Status != impl.FormFilling {
		t.Fatalf("new draft = revision %d status %q, want 1/filling", draft.Revision, draft.Status)
	}
	if len(draft.Steps) != 2 || draft.Steps[0].StepID != "basic" || draft.Steps[1].StepID != "contact" {
		t.Fatalf("new draft steps = %+v, want basic,contact", draft.Steps)
	}
	for _, step := range draft.Steps {
		if step.Version != 0 || step.Content != "" || step.Valid {
			t.Fatalf("new step %q = %+v, want version 0 empty invalid", step.StepID, step)
		}
	}
}

func TestSingleFillingDraft(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")

	if _, err := w.StartDraft("form-1", []string{"basic", "contact"}); !errors.Is(err, impl.ErrDraftExists) {
		t.Fatalf("second StartDraft error = %v, want ErrDraftExists", err)
	}
	saveStep(t, w, "form-1", "basic", "Alice")
	saveStep(t, w, "form-1", "contact", "alice@example.com")
	validateStep(t, w, "form-1", "basic", true)
	validateStep(t, w, "form-1", "contact", true)
	submitForm(t, w, "form-1", 1000)

	if _, err := w.StartDraft("form-1", []string{"basic", "contact"}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("StartDraft(submitted form) error = %v, want ErrStateConflict", err)
	}
}

func TestSaveStepAdvancesVersion(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")

	draft := saveStep(t, w, "form-1", "basic", "Alice")
	basic := stepByName(t, draft.Steps, "basic")
	if basic.Version != 1 || basic.Content != "Alice" {
		t.Fatalf("saved step = %+v, want version 1 content Alice", basic)
	}
	draft = saveStep(t, w, "form-1", "basic", "Alice-2")
	basic = stepByName(t, draft.Steps, "basic")
	if basic.Version != 2 || basic.Content != "Alice-2" {
		t.Fatalf("resaved step = %+v, want version 2 content Alice-2", basic)
	}
	if _, err := w.SaveStep("form-1", "unknown", "value"); !errors.Is(err, impl.ErrStepNotFound) {
		t.Fatalf("SaveStep(unknown) error = %v, want ErrStepNotFound", err)
	}
}

func TestAnswerTooLargeRejected(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")

	if _, err := w.SaveStep("form-1", "basic", strings.Repeat("a", 65)); !errors.Is(err, impl.ErrAnswerTooLarge) {
		t.Fatalf("SaveStep(oversized) error = %v, want ErrAnswerTooLarge", err)
	}
	draft, ok := w.CurrentDraft("form-1")
	if !ok {
		t.Fatal("draft missing after oversized answer")
	}
	basic := stepByName(t, draft.Steps, "basic")
	if basic.Version != 0 || basic.Content != "" {
		t.Fatalf("step after refused save = %+v, want version 0 empty", basic)
	}
}

func TestValidateStepFlags(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")
	saveStep(t, w, "form-1", "basic", "Alice")

	draft := validateStep(t, w, "form-1", "basic", true)
	basic := stepByName(t, draft.Steps, "basic")
	if !basic.Valid || basic.Version != 2 {
		t.Fatalf("validated step = %+v, want valid version 2", basic)
	}
	draft = validateStep(t, w, "form-1", "contact", false)
	contact := stepByName(t, draft.Steps, "contact")
	if contact.Valid {
		t.Fatalf("contact step = %+v, want invalid", contact)
	}
}

func TestSubmitRequiresAllStepsSaved(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")
	saveStep(t, w, "form-1", "basic", "Alice")
	validateStep(t, w, "form-1", "basic", true)

	_, err := w.Submit("form-1", 1000)
	var missing *impl.MissingStepsError
	if !errors.As(err, &missing) {
		t.Fatalf("Submit(incomplete) error = %v, want MissingStepsError", err)
	}
	if len(missing.Steps) != 1 || missing.Steps[0] != "contact" {
		t.Fatalf("missing steps = %v, want [contact]", missing.Steps)
	}
	if _, ok := w.LatestSnapshot("form-1"); ok {
		t.Fatal("snapshot created for incomplete submit, want none")
	}
	draft, ok := w.CurrentDraft("form-1")
	if !ok || draft.Status != impl.FormFilling {
		t.Fatalf("draft after refused submit = %+v/%v, want filling", draft, ok)
	}
}

func TestSubmitRequiresValidation(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")
	saveStep(t, w, "form-1", "basic", "Alice")
	saveStep(t, w, "form-1", "contact", "alice@example.com")
	validateStep(t, w, "form-1", "basic", true)

	_, err := w.Submit("form-1", 1000)
	var missing *impl.MissingStepsError
	if !errors.As(err, &missing) {
		t.Fatalf("Submit(unvalidated step) error = %v, want MissingStepsError", err)
	}
	if len(missing.Steps) != 1 || missing.Steps[0] != "contact" {
		t.Fatalf("missing steps = %v, want [contact]", missing.Steps)
	}
}

func TestSubmitFreezesSnapshot(t *testing.T) {
	w := newWizard()
	snapshot := completeForm(t, w, "form-1", 1000)

	if snapshot.Revision != 1 || snapshot.FrozenAt != 1000 {
		t.Fatalf("snapshot = revision %d frozen %d, want 1/1000", snapshot.Revision, snapshot.FrozenAt)
	}
	basic := stepByName(t, snapshot.Steps, "basic")
	if basic.Content != "Alice" {
		t.Fatalf("snapshot basic = %+v, want content Alice", basic)
	}
	contact := stepByName(t, snapshot.Steps, "contact")
	if contact.Content != "alice@example.com" || !contact.Valid {
		t.Fatalf("snapshot contact = %+v, want saved and valid", contact)
	}
	record, ok := w.Record("form-1")
	if !ok || record.Status != impl.FormSubmitted || record.Revision != 1 {
		t.Fatalf("record after submit = %+v/%v, want submitted/1", record, ok)
	}
}

func TestSaveAfterSubmitRejected(t *testing.T) {
	w := newWizard()
	completeForm(t, w, "form-1", 1000)

	if _, err := w.SaveStep("form-1", "basic", "Mallory"); !errors.Is(err, impl.ErrSnapshotImmutable) {
		t.Fatalf("SaveStep(after submit) error = %v, want ErrSnapshotImmutable", err)
	}
	if _, err := w.ValidateStep("form-1", "basic", true); !errors.Is(err, impl.ErrSnapshotImmutable) {
		t.Fatalf("ValidateStep(after submit) error = %v, want ErrSnapshotImmutable", err)
	}
	snapshot, ok := w.LatestSnapshot("form-1")
	if !ok {
		t.Fatal("snapshot missing after refused save")
	}
	basic := stepByName(t, snapshot.Steps, "basic")
	if basic.Content != "Alice" {
		t.Fatalf("snapshot basic after refused save = %+v, want Alice", basic)
	}
}

func TestReturnCreatesRevisionDraft(t *testing.T) {
	w := newWizard()
	completeForm(t, w, "form-1", 1000)

	draft, err := w.ReturnForRevision("form-1", "补充联系人邮箱")
	if err != nil {
		t.Fatalf("ReturnForRevision failed: %v", err)
	}
	if draft.Revision != 2 || draft.Status != impl.FormReturned {
		t.Fatalf("revision draft = revision %d status %q, want 2/returned", draft.Revision, draft.Status)
	}
	basic := stepByName(t, draft.Steps, "basic")
	if basic.Content != "Alice" {
		t.Fatalf("revision draft basic = %+v, want copied content Alice", basic)
	}
	record, ok := w.Record("form-1")
	if !ok || record.Status != impl.FormReturned || record.Revision != 2 {
		t.Fatalf("record after return = %+v/%v, want returned/2", record, ok)
	}
	snapshot, ok := w.LatestSnapshot("form-1")
	if !ok {
		t.Fatal("original snapshot missing after return")
	}
	if snapshot.Revision != 1 || stepByName(t, snapshot.Steps, "basic").Content != "Alice" {
		t.Fatalf("original snapshot after return = %+v, want revision 1 with Alice", snapshot)
	}
}

func TestReturnedDraftEditKeepsSnapshot(t *testing.T) {
	w := newWizard()
	completeForm(t, w, "form-1", 1000)
	if _, err := w.ReturnForRevision("form-1", "补充联系人邮箱"); err != nil {
		t.Fatalf("ReturnForRevision failed: %v", err)
	}

	saveStep(t, w, "form-1", "basic", "Alice-final")
	snapshot, ok := w.LatestSnapshot("form-1")
	if !ok {
		t.Fatal("snapshot missing after revision edit")
	}
	if stepByName(t, snapshot.Steps, "basic").Content != "Alice" {
		t.Fatalf("snapshot changed by revision edit: %+v", snapshot.Steps)
	}
	validateStep(t, w, "form-1", "basic", true)
	validateStep(t, w, "form-1", "contact", true)
	second := submitForm(t, w, "form-1", 2000)
	if second.Revision != 2 {
		t.Fatalf("second snapshot revision = %d, want 2", second.Revision)
	}
	if stepByName(t, second.Steps, "basic").Content != "Alice-final" {
		t.Fatalf("second snapshot basic = %+v, want Alice-final", stepByName(t, second.Steps, "basic"))
	}
	history := w.SnapshotHistory("form-1")
	if len(history) != 2 {
		t.Fatalf("snapshot history length = %d, want 2", len(history))
	}
	if history[0].Revision != 1 || stepByName(t, history[0].Steps, "basic").Content != "Alice" {
		t.Fatalf("first snapshot in history = %+v, want revision 1 with Alice", history[0])
	}
}

func TestApproveLocksForm(t *testing.T) {
	w := newWizard()
	completeForm(t, w, "form-1", 1000)

	record, err := w.Approve("form-1")
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if record.Status != impl.FormApproved {
		t.Fatalf("approved status = %q, want %q", record.Status, impl.FormApproved)
	}
	if _, err := w.SaveStep("form-1", "basic", "Mallory"); !errors.Is(err, impl.ErrSnapshotImmutable) {
		t.Fatalf("SaveStep(approved) error = %v, want ErrSnapshotImmutable", err)
	}
	if _, err := w.ReturnForRevision("form-1", "退回"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ReturnForRevision(approved) error = %v, want ErrStateConflict", err)
	}
	if _, err := w.Submit("form-1", 3000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Submit(approved) error = %v, want ErrStateConflict", err)
	}

	completeForm(t, w, "form-2", 1100)
	if _, err := w.Reject("form-2", "  "); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("Reject(blank reason) error = %v, want ErrReasonRequired", err)
	}
	rejected, err := w.Reject("form-2", "材料不全")
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.Status != impl.FormRejected || rejected.Reason != "材料不全" {
		t.Fatalf("rejected record = %+v, want rejected/材料不全", rejected)
	}
	if _, err := w.Approve("form-2"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Approve(rejected) error = %v, want ErrStateConflict", err)
	}
}

func TestApproveRequiresSubmitted(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")

	if _, err := w.Approve("form-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Approve(filling) error = %v, want ErrStateConflict", err)
	}
	if _, err := w.Reject("form-1", "材料不全"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Reject(filling) error = %v, want ErrStateConflict", err)
	}
}

func TestExportLoadRoundTrip(t *testing.T) {
	w := newWizard()
	completeForm(t, w, "form-1", 1000)
	startForm(t, w, "form-2")
	saveStep(t, w, "form-2", "basic", "Bob")

	data, err := w.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newWizard()
	if err := restored.Load(data); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	draft, ok := restored.CurrentDraft("form-1")
	if !ok || draft.Status != impl.FormSubmitted {
		t.Fatalf("restored form-1 draft = %+v/%v, want submitted", draft, ok)
	}
	snapshot, ok := restored.LatestSnapshot("form-1")
	if !ok || stepByName(t, snapshot.Steps, "basic").Content != "Alice" {
		t.Fatalf("restored form-1 snapshot = %+v/%v, want Alice", snapshot, ok)
	}
	draft, ok = restored.CurrentDraft("form-2")
	if !ok || draft.Status != impl.FormFilling || draft.Revision != 1 {
		t.Fatalf("restored form-2 draft = %+v/%v, want filling/1", draft, ok)
	}
	basic := stepByName(t, draft.Steps, "basic")
	if basic.Content != "Bob" || basic.Version != 1 {
		t.Fatalf("restored form-2 basic = %+v, want Bob/version 1", basic)
	}
}

func TestLoadMalformedSnapshot(t *testing.T) {
	w := newWizard()
	startForm(t, w, "form-1")

	if err := w.Load([]byte(`{"drafts":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Load(malformed) error = %v, want ErrBadSnapshot", err)
	}
	draft, ok := w.CurrentDraft("form-1")
	if !ok || draft.Revision != 1 || draft.Status != impl.FormFilling {
		t.Fatalf("draft after malformed load = %+v/%v, want filling/1", draft, ok)
	}
}
