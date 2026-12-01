package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-04"
)

var billingClock = time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC)

func newBillingProfile() *impl.TenantBillingProfile {
	store := impl.NewTenantBillingProfile(impl.BillingConfig{RetentionPeriod: 24 * time.Hour})
	store.SetNow(billingClock)
	return store
}

func billingData(name, taxID string) impl.BillingData {
	return impl.BillingData{LegalName: name, TaxID: taxID, Address: "上海市黄浦区中山东一路 1 号"}
}

func createBillingDraft(t *testing.T, store *impl.TenantBillingProfile, tenantID, versionID, name, taxID string) impl.BillingProfile {
	t.Helper()
	profile, err := store.CreateDraft(tenantID, versionID, billingData(name, taxID))
	if err != nil {
		t.Fatalf("CreateDraft(%q,%q) failed: %v", tenantID, versionID, err)
	}
	return profile
}

func verifyBillingDraft(t *testing.T, store *impl.TenantBillingProfile, tenantID, versionID string) impl.BillingProfile {
	t.Helper()
	if _, err := store.SubmitForVerification(tenantID, versionID); err != nil {
		t.Fatalf("SubmitForVerification(%q,%q) failed: %v", tenantID, versionID, err)
	}
	profile, err := store.RecordVerification(tenantID, versionID, true, "tax-id-matched")
	if err != nil {
		t.Fatalf("RecordVerification(%q,%q) failed: %v", tenantID, versionID, err)
	}
	return profile
}

func activateBillingVersion(t *testing.T, store *impl.TenantBillingProfile, tenantID, versionID, name, taxID string) impl.BillingProfile {
	t.Helper()
	createBillingDraft(t, store, tenantID, versionID, name, taxID)
	verifyBillingDraft(t, store, tenantID, versionID)
	profile, err := store.Activate(tenantID, versionID)
	if err != nil {
		t.Fatalf("Activate(%q,%q) failed: %v", tenantID, versionID, err)
	}
	return profile
}

func findBillingVersion(t *testing.T, history []impl.BillingProfile, versionID string) impl.BillingProfile {
	t.Helper()
	for _, profile := range history {
		if profile.VersionID == versionID {
			return profile
		}
	}
	t.Fatalf("version %q not found in history %+v", versionID, history)
	return impl.BillingProfile{}
}

func TestCreateDraftStartsDraft(t *testing.T) {
	store := newBillingProfile()

	profile := createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	if profile.State != impl.BillingStateDraft {
		t.Fatalf("new profile state = %q, want draft", profile.State)
	}
	if profile.Version != 1 {
		t.Fatalf("new profile version = %d, want 1", profile.Version)
	}
	if profile.Data != billingData("Alpha 商贸", "91330000X1") {
		t.Fatalf("draft data = %+v", profile.Data)
	}
	if _, err := store.CreateDraft("t-a", "v1", billingData("Alpha 商贸", "91330000X1")); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}
	if _, err := store.CreateDraft("  ", "v2", billingData("Alpha 商贸", "91330000X2")); !errors.Is(err, impl.ErrInvalidTenantID) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenantID", err)
	}
	if _, err := store.CreateDraft("t-a", "", billingData("Alpha 商贸", "91330000X2")); !errors.Is(err, impl.ErrInvalidVersionID) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersionID", err)
	}
	if _, err := store.CreateDraft("t-a", "v2", billingData("Alpha 商贸", " ")); !errors.Is(err, impl.ErrInvalidTaxID) {
		t.Fatalf("blank tax id error = %v, want ErrInvalidTaxID", err)
	}
	second := createBillingDraft(t, store, "t-a", "v2", "Alpha 商贸", "91330000X2")
	if second.Version != 2 {
		t.Fatalf("second draft version = %d, want 2", second.Version)
	}
}

func TestSubmitHoldsTaxID(t *testing.T) {
	store := newBillingProfile()
	createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")

	submitted, err := store.SubmitForVerification("t-a", "v1")
	if err != nil {
		t.Fatalf("SubmitForVerification failed: %v", err)
	}
	if submitted.State != impl.BillingStateSubmitted {
		t.Fatalf("submitted state = %q, want submitted", submitted.State)
	}
	hold, ok := store.TaxIDHolder("91330000X1")
	if !ok {
		t.Fatal("tax id hold missing after submit")
	}
	if hold.TenantID != "t-a" || hold.VersionID != "v1" || hold.State != impl.HoldStateHeld {
		t.Fatalf("tax id hold = %+v, want t-a v1 held", hold)
	}
	if _, err := store.SubmitForVerification("t-a", "v1"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("second submit error = %v, want ErrVersionState", err)
	}
	if _, err := store.SubmitForVerification("t-a", "v-missing"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown version submit error = %v, want ErrVersionNotFound", err)
	}
}

func TestSubmitRejectsTaxIDHeldByOtherTenant(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "a-v1", "Alpha 商贸", "91330000X1")
	createBillingDraft(t, store, "t-b", "b-v1", "Beta 科技", "91330000X1")

	if _, err := store.SubmitForVerification("t-b", "b-v1"); !errors.Is(err, impl.ErrTaxIDTaken) {
		t.Fatalf("submit of taken tax id error = %v, want ErrTaxIDTaken", err)
	}
	blocked := store.ProfileHistory("t-b")
	if len(blocked) != 1 || blocked[0].State != impl.BillingStateDraft {
		t.Fatalf("tenant B history after rejection = %+v, want one draft", blocked)
	}
	hold, ok := store.TaxIDHolder("91330000X1")
	if !ok || hold.TenantID != "t-a" || hold.State != impl.HoldStateConfirmed {
		t.Fatalf("holder after rejected submit = %+v, want tenant A confirmed", hold)
	}
}

func TestApprovedVerificationConfirmsHold(t *testing.T) {
	store := newBillingProfile()
	createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	if _, err := store.SubmitForVerification("t-a", "v1"); err != nil {
		t.Fatalf("SubmitForVerification failed: %v", err)
	}
	verified, err := store.RecordVerification("t-a", "v1", true, "registry-match")
	if err != nil {
		t.Fatalf("RecordVerification failed: %v", err)
	}
	if verified.State != impl.BillingStateVerified {
		t.Fatalf("verified state = %q, want verified", verified.State)
	}
	if verified.VerificationNote != "registry-match" {
		t.Fatalf("verification note = %q", verified.VerificationNote)
	}
	hold, ok := store.TaxIDHolder("91330000X1")
	if !ok || hold.State != impl.HoldStateConfirmed {
		t.Fatalf("hold after approval = %+v, want confirmed", hold)
	}
	if _, err := store.RecordVerification("t-a", "v1", true, "again"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("second verification error = %v, want ErrVersionState", err)
	}
}

func TestRejectedVerificationReleasesHold(t *testing.T) {
	store := newBillingProfile()
	createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	if _, err := store.SubmitForVerification("t-a", "v1"); err != nil {
		t.Fatalf("SubmitForVerification failed: %v", err)
	}
	rejected, err := store.RecordVerification("t-a", "v1", false, "name-mismatch")
	if err != nil {
		t.Fatalf("RecordVerification(false) failed: %v", err)
	}
	if rejected.State != impl.BillingStateDraft || rejected.VerificationNote != "name-mismatch" {
		t.Fatalf("rejected profile = %+v, want draft with reason", rejected)
	}
	hold, ok := store.TaxIDHolder("91330000X1")
	if !ok || hold.State != impl.HoldStateReleased {
		t.Fatalf("hold after rejection = %+v, want released", hold)
	}

	createBillingDraft(t, store, "t-b", "b-v1", "Beta 科技", "91330000X1")
	submitted, err := store.SubmitForVerification("t-b", "b-v1")
	if err != nil {
		t.Fatalf("tenant B submit after release failed: %v", err)
	}
	if submitted.State != impl.BillingStateSubmitted {
		t.Fatalf("tenant B state = %q, want submitted", submitted.State)
	}
	if hold, _ := store.TaxIDHolder("91330000X1"); hold.TenantID != "t-b" || hold.State != impl.HoldStateHeld {
		t.Fatalf("holder after tenant B submit = %+v", hold)
	}
}

func TestActivateRequiresVerified(t *testing.T) {
	store := newBillingProfile()
	createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")

	if _, err := store.Activate("t-a", "v1"); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("activate draft error = %v, want ErrNotVerified", err)
	}
	if _, err := store.SubmitForVerification("t-a", "v1"); err != nil {
		t.Fatalf("SubmitForVerification failed: %v", err)
	}
	if _, err := store.Activate("t-a", "v1"); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("activate submitted error = %v, want ErrNotVerified", err)
	}
	if _, ok := store.CurrentProfile("t-a"); ok {
		t.Fatal("tenant has an active profile before verification")
	}
}

func TestActivateSupersedesPreviousVersion(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	store.SetNow(billingClock.Add(2 * time.Hour))
	second := activateBillingVersion(t, store, "t-a", "v2", "Alpha 商贸", "91330000X2")
	if second.State != impl.BillingStateActive {
		t.Fatalf("second version state = %q, want active", second.State)
	}
	current, ok := store.CurrentProfile("t-a")
	if !ok || current.VersionID != "v2" {
		t.Fatalf("current profile = %+v, want v2", current)
	}
	history := store.ProfileHistory("t-a")
	first := findBillingVersion(t, history, "v1")
	if first.State != impl.BillingStateSuperseded || first.SupersededAt.IsZero() {
		t.Fatalf("first version after supersede = %+v", first)
	}
	if hold, ok := store.TaxIDHolder("91330000X1"); !ok || hold.State != impl.HoldStateReleased {
		t.Fatalf("old tax id hold = %+v, want released", hold)
	}
	if hold, ok := store.TaxIDHolder("91330000X2"); !ok || hold.TenantID != "t-a" || hold.State != impl.HoldStateConfirmed {
		t.Fatalf("new tax id hold = %+v, want tenant A confirmed", hold)
	}
}

func TestOnlyOneActiveVersion(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	store.SetNow(billingClock.Add(time.Hour))
	activateBillingVersion(t, store, "t-a", "v2", "Alpha 商贸", "91330000X2")

	history := store.ProfileHistory("t-a")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	active := 0
	for _, profile := range history {
		if profile.State == impl.BillingStateActive {
			active++
			if profile.VersionID != "v2" {
				t.Fatalf("active version = %q, want v2", profile.VersionID)
			}
		}
	}
	if active != 1 {
		t.Fatalf("active version count = %d, want 1", active)
	}
}

func TestInvoiceKeepsSnapshot(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	invoice, err := store.IssueInvoice("t-a", "inv-1")
	if err != nil {
		t.Fatalf("IssueInvoice failed: %v", err)
	}
	if invoice.Data.LegalName != "Alpha 商贸" || invoice.VersionID != "v1" {
		t.Fatalf("invoice = %+v, want Alpha snapshot of v1", invoice)
	}

	store.SetNow(billingClock.Add(time.Hour))
	activateBillingVersion(t, store, "t-a", "v2", "Alpha 控股", "91330000X2")
	after, ok := store.Invoice("t-a", "inv-1")
	if !ok {
		t.Fatal("invoice lost after profile replacement")
	}
	if after.Data.LegalName != "Alpha 商贸" || after.VersionID != "v1" {
		t.Fatalf("invoice after replacement = %+v, want original snapshot", after)
	}
	if current, _ := store.CurrentProfile("t-a"); current.Data.LegalName != "Alpha 控股" {
		t.Fatalf("current profile name = %q, want updated name", current.Data.LegalName)
	}
	if _, err := store.IssueInvoice("t-a", "inv-1"); !errors.Is(err, impl.ErrInvoiceExists) {
		t.Fatalf("duplicate invoice error = %v, want ErrInvoiceExists", err)
	}
}

func TestProfileAtHistoricalTime(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	firstMoment := billingClock.Add(time.Minute)
	store.SetNow(billingClock.Add(2 * time.Hour))
	activateBillingVersion(t, store, "t-a", "v2", "Alpha 控股", "91330000X2")

	first, ok := store.ProfileAt("t-a", firstMoment)
	if !ok || first.VersionID != "v1" {
		t.Fatalf("profile at first moment = %+v, want v1", first)
	}
	second, ok := store.ProfileAt("t-a", billingClock.Add(3*time.Hour))
	if !ok || second.VersionID != "v2" {
		t.Fatalf("profile at later moment = %+v, want v2", second)
	}
	if _, ok := store.ProfileAt("t-a", billingClock.Add(-time.Minute)); ok {
		t.Fatal("profile found before any activation")
	}
}

func TestRetireProfileReleasesTaxID(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")

	retired, err := store.RetireProfile("t-a")
	if err != nil {
		t.Fatalf("RetireProfile failed: %v", err)
	}
	if retired.State != impl.BillingStateSuperseded {
		t.Fatalf("retired profile state = %q, want superseded", retired.State)
	}
	if _, ok := store.CurrentProfile("t-a"); ok {
		t.Fatal("tenant still has an active profile after retirement")
	}
	if hold, ok := store.TaxIDHolder("91330000X1"); !ok || hold.State != impl.HoldStateReleased {
		t.Fatalf("hold after retirement = %+v, want released", hold)
	}
	createBillingDraft(t, store, "t-b", "b-v1", "Beta 科技", "91330000X1")
	if _, err := store.SubmitForVerification("t-b", "b-v1"); err != nil {
		t.Fatalf("tenant B submit after release failed: %v", err)
	}
	if historical, ok := store.ProfileAt("t-a", billingClock.Add(time.Minute)); !ok || historical.VersionID != "v1" {
		t.Fatalf("historical profile after retirement = %+v", historical)
	}
	if _, err := store.RetireProfile("t-a"); !errors.Is(err, impl.ErrNoActiveProfile) {
		t.Fatalf("second retirement error = %v, want ErrNoActiveProfile", err)
	}
}

func TestCloseTenantBlocksChanges(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")

	closure, err := store.CloseTenant("t-a")
	if err != nil {
		t.Fatalf("CloseTenant failed: %v", err)
	}
	if closure.TenantID != "t-a" {
		t.Fatalf("closure tenant = %q, want t-a", closure.TenantID)
	}
	if !closure.RetainUntil.Equal(billingClock.Add(24 * time.Hour)) {
		t.Fatalf("retain until = %v, want %v", closure.RetainUntil, billingClock.Add(24*time.Hour))
	}
	if _, err := store.CreateDraft("t-a", "v2", billingData("Alpha 商贸", "91330000X2")); !errors.Is(err, impl.ErrTenantClosed) {
		t.Fatalf("draft after close error = %v, want ErrTenantClosed", err)
	}
	if _, err := store.SubmitForVerification("t-a", "v1"); !errors.Is(err, impl.ErrTenantClosed) {
		t.Fatalf("submit after close error = %v, want ErrTenantClosed", err)
	}
	if _, err := store.Activate("t-a", "v1"); !errors.Is(err, impl.ErrTenantClosed) {
		t.Fatalf("activate after close error = %v, want ErrTenantClosed", err)
	}
	if _, err := store.CloseTenant("t-a"); !errors.Is(err, impl.ErrTenantClosed) {
		t.Fatalf("second CloseTenant error = %v, want ErrTenantClosed", err)
	}
}

func TestVerificationRequiresSubmitted(t *testing.T) {
	store := newBillingProfile()
	createBillingDraft(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	if _, err := store.RecordVerification("t-a", "v1", true, "early"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("verification of draft error = %v, want ErrVersionState", err)
	}
	verifyBillingDraft(t, store, "t-a", "v1")
	if _, err := store.RecordVerification("t-a", "v1", false, "late"); !errors.Is(err, impl.ErrVersionState) {
		t.Fatalf("verification of verified version error = %v, want ErrVersionState", err)
	}
}

func TestSnapshotRestoreKeepsActiveAndHolds(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")
	if _, err := store.IssueInvoice("t-a", "inv-1"); err != nil {
		t.Fatalf("IssueInvoice failed: %v", err)
	}
	data, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newBillingProfile()
	restored.SetNow(billingClock.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, ok := restored.CurrentProfile("t-a")
	if !ok || current.VersionID != "v1" {
		t.Fatalf("restored current profile = %+v, want v1", current)
	}
	if hold, ok := restored.TaxIDHolder("91330000X1"); !ok || hold.State != impl.HoldStateConfirmed {
		t.Fatalf("restored hold = %+v, want confirmed", hold)
	}
	if invoice, ok := restored.Invoice("t-a", "inv-1"); !ok || invoice.Data.LegalName != "Alpha 商贸" {
		t.Fatalf("restored invoice = %+v", invoice)
	}

	createBillingDraft(t, restored, "t-a", "v2", "Alpha 控股", "91330000X2")
	verifyBillingDraft(t, restored, "t-a", "v2")
	if _, err := restored.Activate("t-a", "v2"); err != nil {
		t.Fatalf("restored Activate failed: %v", err)
	}
	history := restored.ProfileHistory("t-a")
	if first := findBillingVersion(t, history, "v1"); first.State != impl.BillingStateSuperseded {
		t.Fatalf("restored v1 after replacement = %q, want superseded", first.State)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	store := newBillingProfile()
	activateBillingVersion(t, store, "t-a", "v1", "Alpha 商贸", "91330000X1")

	if err := store.Restore([]byte(`{"versions":[{"tenant_id":"t-a"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	current, ok := store.CurrentProfile("t-a")
	if !ok || current.VersionID != "v1" {
		t.Fatalf("profile after malformed restore = %+v, want v1", current)
	}
	if hold, ok := store.TaxIDHolder("91330000X1"); !ok || hold.State != impl.HoldStateConfirmed {
		t.Fatalf("hold after malformed restore = %+v", hold)
	}
}
