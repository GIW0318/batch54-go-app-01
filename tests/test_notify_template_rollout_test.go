package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-notify-09"
)

func newNotifyRollout() *impl.NotifyTemplateRollout {
	return impl.NewNotifyTemplateRollout(impl.RolloutConfig{MaxVariants: 32})
}

func registerEmailContract(t *testing.T, r *impl.NotifyTemplateRollout) {
	t.Helper()
	contract, err := r.SetChannelContract("email", map[string]string{
		"name":    "string",
		"subject": "string",
	})
	if err != nil {
		t.Fatalf("SetChannelContract failed: %v", err)
	}
	if contract.Required["name"] != "string" {
		t.Fatalf("contract name type = %q, want string", contract.Required["name"])
	}
}

func mustDraftVariant(t *testing.T, r *impl.NotifyTemplateRollout, templateID, variantID, body string, variables map[string]string) impl.Variant {
	t.Helper()
	variant, err := r.DraftVariant(impl.VariantSpec{
		TemplateID: templateID,
		Channel:    "email",
		VariantID:  variantID,
		Body:       body,
		Variables:  variables,
	})
	if err != nil {
		t.Fatalf("DraftVariant(%q) failed: %v", variantID, err)
	}
	return variant
}

func mustValidateVariant(t *testing.T, r *impl.NotifyTemplateRollout, templateID, variantID string) impl.ContractReport {
	t.Helper()
	report, err := r.ValidateContract(templateID, "email", variantID)
	if err != nil {
		t.Fatalf("ValidateContract(%q) failed: %v", variantID, err)
	}
	if !report.Valid {
		t.Fatalf("ValidateContract(%q) reported invalid: %+v", variantID, report)
	}
	return report
}

func mustEnableCanary(t *testing.T, r *impl.NotifyTemplateRollout, templateID, variantID string, percent int) impl.Variant {
	t.Helper()
	variant, err := r.EnableCanary(templateID, "email", variantID, percent)
	if err != nil {
		t.Fatalf("EnableCanary(%q, %d) failed: %v", variantID, percent, err)
	}
	return variant
}

func mustPromote(t *testing.T, r *impl.NotifyTemplateRollout, templateID, variantID string) impl.Variant {
	t.Helper()
	variant, err := r.Promote(templateID, "email", variantID)
	if err != nil {
		t.Fatalf("Promote(%q) failed: %v", variantID, err)
	}
	return variant
}

func makeFullVariant(t *testing.T, r *impl.NotifyTemplateRollout, templateID, variantID, body string) {
	t.Helper()
	mustDraftVariant(t, r, templateID, variantID, body, map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, templateID, variantID)
	mustEnableCanary(t, r, templateID, variantID, 1)
	mustPromote(t, r, templateID, variantID)
}

func mustSend(t *testing.T, r *impl.NotifyTemplateRollout, templateID string, bucket int, vars map[string]any) impl.NotificationRecord {
	t.Helper()
	record, err := r.Send(impl.SendRequest{
		TemplateID: templateID,
		Channel:    "email",
		Recipient:  "user@example.com",
		Bucket:     bucket,
		Variables:  vars,
	})
	if err != nil {
		t.Fatalf("Send(bucket %d) failed: %v", bucket, err)
	}
	return record
}

func TestSetChannelContractValidations(t *testing.T) {
	r := newNotifyRollout()
	if _, err := r.SetChannelContract(" ", map[string]string{"name": "string"}); !errors.Is(err, impl.ErrInvalidChannel) {
		t.Fatalf("blank channel error = %v, want ErrInvalidChannel", err)
	}
	if _, err := r.SetChannelContract("email", nil); !errors.Is(err, impl.ErrInvalidContract) {
		t.Fatalf("empty contract error = %v, want ErrInvalidContract", err)
	}
	if _, err := r.SetChannelContract("email", map[string]string{"name": "date"}); !errors.Is(err, impl.ErrInvalidContract) {
		t.Fatalf("invalid type error = %v, want ErrInvalidContract", err)
	}
	registerEmailContract(t, r)
}

func TestDraftVariantValidations(t *testing.T) {
	r := newNotifyRollout()
	if _, err := r.DraftVariant(impl.VariantSpec{TemplateID: "t1", Channel: "email", VariantID: "v1", Body: "hi"}); !errors.Is(err, impl.ErrUnknownChannel) {
		t.Fatalf("draft before contract error = %v, want ErrUnknownChannel", err)
	}
	registerEmailContract(t, r)

	bad := impl.VariantSpec{TemplateID: "t1", Channel: "email", VariantID: "v1", Body: "hi", Variables: map[string]string{"name": "string", "subject": "string"}}
	blankTemplate := bad
	blankTemplate.TemplateID = " "
	if _, err := r.DraftVariant(blankTemplate); !errors.Is(err, impl.ErrInvalidVariant) {
		t.Fatalf("blank template error = %v, want ErrInvalidVariant", err)
	}
	blankBody := bad
	blankBody.Body = " "
	if _, err := r.DraftVariant(blankBody); !errors.Is(err, impl.ErrInvalidVariant) {
		t.Fatalf("blank body error = %v, want ErrInvalidVariant", err)
	}
	badType := bad
	badType.Variables = map[string]string{"name": "date", "subject": "string"}
	if _, err := r.DraftVariant(badType); !errors.Is(err, impl.ErrInvalidContract) {
		t.Fatalf("invalid variable type error = %v, want ErrInvalidContract", err)
	}
	variant := mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string", "subject": "string"})
	if variant.State != impl.VariantStateDraft {
		t.Fatalf("draft state = %q, want %q", variant.State, impl.VariantStateDraft)
	}
	if _, err := r.DraftVariant(bad); !errors.Is(err, impl.ErrVariantExists) {
		t.Fatalf("duplicate variant error = %v, want ErrVariantExists", err)
	}
}

func TestValidateContractMissingVariable(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string"})

	report, err := r.ValidateContract("t1", "email", "v1")
	if !errors.Is(err, impl.ErrContractInvalid) {
		t.Fatalf("missing variable error = %v, want ErrContractInvalid", err)
	}
	if report.Valid {
		t.Fatal("report marked valid despite missing variable")
	}
	if len(report.Missing) != 1 || report.Missing[0] != "subject" {
		t.Fatalf("missing variables = %v, want [subject]", report.Missing)
	}
	variant, ok := r.Variant("t1", "email", "v1")
	if !ok || variant.State != impl.VariantStateDraft {
		t.Fatalf("variant after rejected validation = %+v, want draft", variant)
	}
}

func TestValidateContractTypeMismatch(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string", "subject": "number"})

	report, err := r.ValidateContract("t1", "email", "v1")
	if !errors.Is(err, impl.ErrContractInvalid) {
		t.Fatalf("type mismatch error = %v, want ErrContractInvalid", err)
	}
	if len(report.Mismatched) != 1 || report.Mismatched[0] != "subject" {
		t.Fatalf("mismatched variables = %v, want [subject]", report.Mismatched)
	}
}

func TestEnableCanaryRequiresValidatedContract(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string", "subject": "string"})

	if _, err := r.EnableCanary("t1", "email", "v1", 10); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("canary before validation error = %v, want ErrStateConflict", err)
	}
	mustValidateVariant(t, r, "t1", "v1")
	variant := mustEnableCanary(t, r, "t1", "v1", 10)
	if variant.State != impl.VariantStateCanary {
		t.Fatalf("canary state = %q, want %q", variant.State, impl.VariantStateCanary)
	}
	rollout, ok := r.RolloutState("t1", "email")
	if !ok || rollout.CanaryVariant != "v1" || rollout.CanaryPercent != 10 {
		t.Fatalf("rollout after canary = %+v, want v1 at 10", rollout)
	}
}

func TestCanaryPercentBounds(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v1")

	for _, percent := range []int{-1, 0, 100, 101} {
		if _, err := r.EnableCanary("t1", "email", "v1", percent); !errors.Is(err, impl.ErrInvalidPercent) {
			t.Fatalf("canary percent %d error = %v, want ErrInvalidPercent", percent, err)
		}
	}
	mustEnableCanary(t, r, "t1", "v1", 30)
}

func TestCanaryTrafficSelection(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")
	mustEnableCanary(t, r, "t1", "v2", 30)

	vars := map[string]any{"name": "Alice", "subject": "Welcome"}
	canary := mustSend(t, r, "t1", 10, vars)
	if canary.VariantID != "v2" {
		t.Fatalf("bucket 10 variant = %q, want v2", canary.VariantID)
	}
	full := mustSend(t, r, "t1", 30, vars)
	if full.VariantID != "v1" {
		t.Fatalf("bucket 30 variant = %q, want v1", full.VariantID)
	}
	tail := mustSend(t, r, "t1", 99, vars)
	if tail.VariantID != "v1" {
		t.Fatalf("bucket 99 variant = %q, want v1", tail.VariantID)
	}
}

func TestPromoteRetiresPreviousFull(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")
	mustEnableCanary(t, r, "t1", "v2", 20)

	promoted := mustPromote(t, r, "t1", "v2")
	if promoted.State != impl.VariantStateFull {
		t.Fatalf("promoted state = %q, want %q", promoted.State, impl.VariantStateFull)
	}
	old, ok := r.Variant("t1", "email", "v1")
	if !ok || old.State != impl.VariantStateRetired {
		t.Fatalf("previous full variant = %+v, want retired", old)
	}
	rollout, ok := r.RolloutState("t1", "email")
	if !ok || rollout.ActiveVariant != "v2" || rollout.CanaryVariant != "" {
		t.Fatalf("rollout after promote = %+v, want v2 full and no canary", rollout)
	}
}

func TestPromoteRequiresCanary(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")

	if _, err := r.Promote("t1", "email", "v2"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("promote non-canary error = %v, want ErrStateConflict", err)
	}
}

func TestRollbackFutureTraffic(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")
	mustEnableCanary(t, r, "t1", "v2", 20)
	mustPromote(t, r, "t1", "v2")

	rolled, err := r.Rollback("t1", "email")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rolled.VariantID != "v1" || rolled.State != impl.VariantStateFull {
		t.Fatalf("rolled back variant = %+v, want v1 full", rolled)
	}
	v2, ok := r.Variant("t1", "email", "v2")
	if !ok || v2.State != impl.VariantStateRetired {
		t.Fatalf("v2 after rollback = %+v, want retired", v2)
	}
	sent := mustSend(t, r, "t1", 50, map[string]any{"name": "Alice", "subject": "Welcome"})
	if sent.VariantID != "v1" {
		t.Fatalf("send after rollback variant = %q, want v1", sent.VariantID)
	}
}

func TestHistoricalResendUsesSnapshot(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")
	mustEnableCanary(t, r, "t1", "v2", 20)
	original := mustSend(t, r, "t1", 10, map[string]any{"name": "Alice", "subject": "Welcome"})
	if original.VariantID != "v2" {
		t.Fatalf("original variant = %q, want v2", original.VariantID)
	}

	mustPromote(t, r, "t1", "v2")
	if _, err := r.Rollback("t1", "email"); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	resent, err := r.Resend(original.NotificationID)
	if err != nil {
		t.Fatalf("Resend failed: %v", err)
	}
	if resent.Text != original.Text || resent.VariantID != "v2" {
		t.Fatalf("resent record = %+v, want original v2 snapshot text", resent)
	}
	if resent.Snapshot.VariantID != "v2" {
		t.Fatalf("resent snapshot variant = %q, want v2", resent.Snapshot.VariantID)
	}
}

func TestSendMissingVariable(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")

	if _, err := r.Send(impl.SendRequest{
		TemplateID: "t1",
		Channel:    "email",
		Recipient:  "user@example.com",
		Bucket:     50,
		Variables:  map[string]any{"name": "Alice"},
	}); !errors.Is(err, impl.ErrMissingVariable) {
		t.Fatalf("missing variable error = %v, want ErrMissingVariable", err)
	}
	if _, ok := r.Notification("notification-1"); ok {
		t.Fatal("notification record created despite missing variable")
	}
}

func TestSendTypeMismatch(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")

	if _, err := r.Send(impl.SendRequest{
		TemplateID: "t1",
		Channel:    "email",
		Recipient:  "user@example.com",
		Bucket:     50,
		Variables:  map[string]any{"name": 42, "subject": "Welcome"},
	}); !errors.Is(err, impl.ErrVariableType) {
		t.Fatalf("type mismatch error = %v, want ErrVariableType", err)
	}
}

func TestRenderPreviewDoesNotChangeState(t *testing.T) {
	r := newNotifyRollout()
	registerEmailContract(t, r)
	mustDraftVariant(t, r, "t1", "v1", "Hello {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v1")

	preview, err := r.RenderPreview("t1", "email", "v1", map[string]any{"name": "Alice", "subject": "Welcome"})
	if err != nil {
		t.Fatalf("RenderPreview failed: %v", err)
	}
	if preview.Text != "Hello Alice" {
		t.Fatalf("preview text = %q, want Hello Alice", preview.Text)
	}
	if _, err := r.RenderPreview("t1", "email", "v1", map[string]any{"name": "Alice"}); !errors.Is(err, impl.ErrMissingVariable) {
		t.Fatalf("preview missing variable error = %v, want ErrMissingVariable", err)
	}
	variant, ok := r.Variant("t1", "email", "v1")
	if !ok || variant.State != impl.VariantStateValidated {
		t.Fatalf("variant after preview = %+v, want validated", variant)
	}
}

func TestSnapshotRestoreAndBadData(t *testing.T) {
	cfg := impl.RolloutConfig{MaxVariants: 16}
	r := impl.NewNotifyTemplateRollout(cfg)
	if _, err := r.SetChannelContract("email", map[string]string{"name": "string", "subject": "string"}); err != nil {
		t.Fatalf("SetChannelContract failed: %v", err)
	}
	makeFullVariant(t, r, "t1", "v1", "v1 {{name}}")
	mustDraftVariant(t, r, "t1", "v2", "v2 {{name}}", map[string]string{"name": "string", "subject": "string"})
	mustValidateVariant(t, r, "t1", "v2")
	mustEnableCanary(t, r, "t1", "v2", 30)
	original := mustSend(t, r, "t1", 10, map[string]any{"name": "Alice", "subject": "Welcome"})

	payload, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("snapshot payload is empty")
	}
	restored := impl.NewNotifyTemplateRollout(cfg)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	rollout, ok := restored.RolloutState("t1", "email")
	if !ok || rollout.ActiveVariant != "v1" || rollout.CanaryVariant != "v2" || rollout.CanaryPercent != 30 {
		t.Fatalf("restored rollout = %+v, want v1 full with v2 at 30", rollout)
	}
	resent, err := restored.Resend(original.NotificationID)
	if err != nil {
		t.Fatalf("Resend after Restore failed: %v", err)
	}
	if resent.Text != original.Text || resent.VariantID != original.VariantID {
		t.Fatalf("restored resend = %+v, want original snapshot", resent)
	}

	if err := restored.Restore([]byte("broken-rollout-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Variant("t1", "email", "v1"); !ok {
		t.Fatal("variant lost after rejected Restore")
	}
}
