package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-09"
)

var sandboxBaseTime = time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC)

func newPipeline() *impl.TenantSandboxClone {
	c := impl.NewTenantSandboxClone(impl.SandboxConfig{
		MaxActiveSandboxesPerSource: 2,
		MaxSandboxTTL:               72 * time.Hour,
		SandboxEmailDomain:          "sandbox.example",
		IsolatedIntegrationHost:     "sandbox.integrations.internal",
	})
	c.SetNow(sandboxBaseTime)
	return c
}

func crmRecords() []impl.SourceRecord {
	return []impl.SourceRecord{
		{RecordID: "r-1", Values: map[string]string{"phone": "+1-555-0100", "email": "ana@corp.example", "plan": "gold"}},
		{RecordID: "r-2", Values: map[string]string{"phone": "+1-555-0101", "email": "bo@corp.example", "plan": "silver"}},
	}
}

func seedCRM(t *testing.T, c *impl.TenantSandboxClone) {
	t.Helper()
	for _, rule := range []struct {
		field     string
		sensitive bool
	}{{"phone", true}, {"email", true}, {"plan", false}} {
		if err := c.RegisterMaskRule("crm", rule.field, rule.sensitive); err != nil {
			t.Fatalf("RegisterMaskRule(crm,%s) failed: %v", rule.field, err)
		}
	}
	if err := c.LoadSourceDomain("t-prod", "crm", crmRecords()); err != nil {
		t.Fatalf("LoadSourceDomain(t-prod,crm) failed: %v", err)
	}
}

func mustRequestClone(t *testing.T, c *impl.TenantSandboxClone, cloneID, tenantID string, ttl time.Duration) impl.CloneJob {
	t.Helper()
	job, err := c.RequestClone(cloneID, tenantID, []string{"crm"}, ttl)
	if err != nil {
		t.Fatalf("RequestClone(%q,%q) failed: %v", cloneID, tenantID, err)
	}
	return job
}

func maskingClone(t *testing.T, c *impl.TenantSandboxClone) impl.CloneJob {
	t.Helper()
	mustRequestClone(t, c, "c-1", "t-prod", 24*time.Hour)
	if _, err := c.AdvanceSnapshot("c-1"); err != nil {
		t.Fatalf("first AdvanceSnapshot failed: %v", err)
	}
	job, err := c.AdvanceSnapshot("c-1")
	if err != nil {
		t.Fatalf("second AdvanceSnapshot failed: %v", err)
	}
	return job
}

func readyClone(t *testing.T, c *impl.TenantSandboxClone) impl.SandboxTenant {
	t.Helper()
	maskingClone(t, c)
	if _, err := c.MaskDomain("c-1", "crm"); err != nil {
		t.Fatalf("MaskDomain(crm) failed: %v", err)
	}
	if _, err := c.VerifyMasking("c-1", "crm"); err != nil {
		t.Fatalf("VerifyMasking(crm) failed: %v", err)
	}
	if _, err := c.ProvisionSandbox("c-1", "t-sbx-1"); err != nil {
		t.Fatalf("ProvisionSandbox failed: %v", err)
	}
	sandbox, err := c.MarkReady("c-1")
	if err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	return sandbox
}

func TestRequestCloneStartsRequested(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)

	job, err := c.RequestClone("c-1", "t-prod", []string{"crm"}, 24*time.Hour)
	if err != nil {
		t.Fatalf("RequestClone failed: %v", err)
	}
	if job.State != impl.CloneStateRequested {
		t.Fatalf("new clone state = %q, want %q", job.State, impl.CloneStateRequested)
	}
	if job.SourceTenantID != "t-prod" || job.TTL != 24*time.Hour {
		t.Fatalf("new clone = %+v, want t-prod / 24h", job)
	}
	if len(job.Domains) != 1 || job.Domains[0].Domain != "crm" {
		t.Fatalf("new clone domains = %+v, want one crm domain", job.Domains)
	}
	if job.Domains[0].State != impl.DomainStatePending {
		t.Fatalf("new domain state = %q, want %q", job.Domains[0].State, impl.DomainStatePending)
	}
	if !job.SnapshotAt.IsZero() {
		t.Fatalf("new clone snapshot time = %v, want zero", job.SnapshotAt)
	}
	if job.SandboxTenantID != "" {
		t.Fatalf("new clone sandbox = %q, want empty", job.SandboxTenantID)
	}
	stored, ok := c.CloneState("c-1")
	if !ok || stored.State != impl.CloneStateRequested {
		t.Fatalf("CloneState = %+v, want requested", stored)
	}
}

func TestRequestCloneValidation(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)

	if _, err := c.RequestClone("  ", "t-prod", []string{"crm"}, time.Hour); !errors.Is(err, impl.ErrInvalidCloneID) {
		t.Fatalf("blank clone error = %v, want ErrInvalidCloneID", err)
	}
	if _, err := c.RequestClone("c-x", "  ", []string{"crm"}, time.Hour); !errors.Is(err, impl.ErrInvalidTenantID) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenantID", err)
	}
	if _, err := c.RequestClone("c-x", "t-prod", nil, time.Hour); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("empty domains error = %v, want ErrInvalidDomain", err)
	}
	if _, err := c.RequestClone("c-x", "t-prod", []string{"erp"}, time.Hour); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown domain error = %v, want ErrDomainNotFound", err)
	}
	if _, err := c.RequestClone("c-x", "t-prod", []string{"crm"}, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	if _, err := c.RequestClone("c-x", "t-prod", []string{"crm"}, 100*time.Hour); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("ttl beyond max error = %v, want ErrInvalidTTL", err)
	}
	mustRequestClone(t, c, "c-1", "t-prod", 24*time.Hour)
	if _, err := c.RequestClone("c-1", "t-prod", []string{"crm"}, 24*time.Hour); !errors.Is(err, impl.ErrCloneExists) {
		t.Fatalf("duplicate clone error = %v, want ErrCloneExists", err)
	}
}

func TestAdvanceSnapshotStagesToMasking(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	mustRequestClone(t, c, "c-1", "t-prod", 24*time.Hour)

	staged, err := c.AdvanceSnapshot("c-1")
	if err != nil {
		t.Fatalf("first AdvanceSnapshot failed: %v", err)
	}
	if staged.State != impl.CloneStateSnapshotting {
		t.Fatalf("state after first advance = %q, want %q", staged.State, impl.CloneStateSnapshotting)
	}
	if !staged.SnapshotAt.Equal(sandboxBaseTime) {
		t.Fatalf("snapshot time = %v, want %v", staged.SnapshotAt, sandboxBaseTime)
	}
	masked, err := c.AdvanceSnapshot("c-1")
	if err != nil {
		t.Fatalf("second AdvanceSnapshot failed: %v", err)
	}
	if masked.State != impl.CloneStateMasking {
		t.Fatalf("state after second advance = %q, want %q", masked.State, impl.CloneStateMasking)
	}
	if _, err := c.AdvanceSnapshot("c-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("third AdvanceSnapshot error = %v, want ErrStateConflict", err)
	}
	if _, err := c.AdvanceSnapshot("c-missing"); !errors.Is(err, impl.ErrCloneNotFound) {
		t.Fatalf("advance unknown clone error = %v, want ErrCloneNotFound", err)
	}
}

func TestMaskDomainRequiresSnapshotStage(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	mustRequestClone(t, c, "c-1", "t-prod", 24*time.Hour)

	if _, err := c.MaskDomain("c-1", "crm"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("mask before snapshot error = %v, want ErrStateConflict", err)
	}
	if _, err := c.AdvanceSnapshot("c-1"); err != nil {
		t.Fatalf("first AdvanceSnapshot after early mask failed: %v", err)
	}
	if _, err := c.AdvanceSnapshot("c-1"); err != nil {
		t.Fatalf("second AdvanceSnapshot after early mask failed: %v", err)
	}
	if _, err := c.MaskDomain("c-1", "erp"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("mask unknown domain error = %v, want ErrDomainNotFound", err)
	}
}

func TestMaskDomainMasksSensitiveFields(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	maskingClone(t, c)

	status, err := c.MaskDomain("c-1", "crm")
	if err != nil {
		t.Fatalf("MaskDomain(crm) failed: %v", err)
	}
	if status.State != impl.DomainStateMasked {
		t.Fatalf("masked domain state = %q, want %q", status.State, impl.DomainStateMasked)
	}
	if status.Records != 2 {
		t.Fatalf("masked domain records = %d, want 2", status.Records)
	}
	if status.MaskedFields != 2 {
		t.Fatalf("masked field count = %d, want 2", status.MaskedFields)
	}

	phone, ok := c.ReadSandboxField("c-1", "crm", "r-1", "phone")
	if !ok {
		t.Fatal("ReadSandboxField(r-1,phone) not found")
	}
	if phone != impl.MaskedValue {
		t.Fatalf("sandbox phone = %q, want %q", phone, impl.MaskedValue)
	}
	if phone == "+1-555-0100" {
		t.Fatal("sandbox phone still holds the source value")
	}
	plan, ok := c.ReadSandboxField("c-1", "crm", "r-2", "plan")
	if !ok || plan != "silver" {
		t.Fatalf("sandbox plan = %q/%v, want silver", plan, ok)
	}
	if _, ok := c.ReadSandboxField("c-1", "crm", "r-9", "phone"); ok {
		t.Fatal("ReadSandboxField(r-9) must not resolve")
	}
}

func TestMaskDomainBlocksUnregisteredField(t *testing.T) {
	c := newPipeline()
	for _, rule := range []struct {
		field     string
		sensitive bool
	}{{"phone", true}, {"email", true}, {"plan", false}} {
		if err := c.RegisterMaskRule("crm", rule.field, rule.sensitive); err != nil {
			t.Fatalf("RegisterMaskRule(crm,%s) failed: %v", rule.field, err)
		}
	}
	records := []impl.SourceRecord{
		{RecordID: "r-1", Values: map[string]string{"phone": "+1-555-0100", "email": "ana@corp.example", "plan": "gold", "member_ssn": "078-05-1120"}},
	}
	if err := c.LoadSourceDomain("t-prod", "crm", records); err != nil {
		t.Fatalf("LoadSourceDomain failed: %v", err)
	}
	maskingClone(t, c)

	if _, err := c.MaskDomain("c-1", "crm"); !errors.Is(err, impl.ErrUnregisteredField) {
		t.Fatalf("unregistered field error = %v, want ErrUnregisteredField", err)
	}
	job, ok := c.CloneState("c-1")
	if !ok {
		t.Fatal("CloneState(c-1) not found")
	}
	if job.State != impl.CloneStateMasking {
		t.Fatalf("clone state after blocked domain = %q, want masking", job.State)
	}
	if len(job.Domains) != 1 || job.Domains[0].State != impl.DomainStateBlocked {
		t.Fatalf("blocked domain status = %+v, want blocked", job.Domains)
	}
	if len(job.BlockedFields) != 1 || job.BlockedFields[0] != "member_ssn" {
		t.Fatalf("blocked fields = %v, want [member_ssn]", job.BlockedFields)
	}
	if _, err := c.VerifyMasking("c-1", "crm"); !errors.Is(err, impl.ErrDomainBlocked) {
		t.Fatalf("verify blocked domain error = %v, want ErrDomainBlocked", err)
	}

	if err := c.RegisterMaskRule("crm", "member_ssn", true); err != nil {
		t.Fatalf("RegisterMaskRule(crm,member_ssn) failed: %v", err)
	}
	status, err := c.MaskDomain("c-1", "crm")
	if err != nil {
		t.Fatalf("MaskDomain after rule registration failed: %v", err)
	}
	if status.State != impl.DomainStateMasked || status.MaskedFields != 3 {
		t.Fatalf("re-masked domain = %+v, want masked with 3 fields", status)
	}
}

func TestVerifyMaskingRequiresMaskedDomain(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	maskingClone(t, c)

	if _, err := c.VerifyMasking("c-1", "crm"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("verify before mask error = %v, want ErrStateConflict", err)
	}
	if _, err := c.MaskDomain("c-1", "crm"); err != nil {
		t.Fatalf("MaskDomain failed: %v", err)
	}
	status, err := c.VerifyMasking("c-1", "crm")
	if err != nil {
		t.Fatalf("VerifyMasking failed: %v", err)
	}
	if status.State != impl.DomainStateVerified {
		t.Fatalf("verified domain state = %q, want %q", status.State, impl.DomainStateVerified)
	}
	if _, err := c.VerifyMasking("c-1", "crm"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second verify error = %v, want ErrStateConflict", err)
	}
}

func TestProvisionRequiresAllDomainsVerified(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	maskingClone(t, c)
	if _, err := c.MaskDomain("c-1", "crm"); err != nil {
		t.Fatalf("MaskDomain failed: %v", err)
	}

	if _, err := c.ProvisionSandbox("c-1", "t-sbx-1"); !errors.Is(err, impl.ErrDomainsPending) {
		t.Fatalf("provision with masked only error = %v, want ErrDomainsPending", err)
	}
	if _, err := c.VerifyMasking("c-1", "crm"); err != nil {
		t.Fatalf("VerifyMasking failed: %v", err)
	}
	sandbox, err := c.ProvisionSandbox("c-1", "t-sbx-1")
	if err != nil {
		t.Fatalf("ProvisionSandbox failed: %v", err)
	}
	if sandbox.State != impl.SandboxStateProvisioning {
		t.Fatalf("provisioned sandbox state = %q, want %q", sandbox.State, impl.SandboxStateProvisioning)
	}
	if sandbox.SandboxTenantID != "t-sbx-1" {
		t.Fatalf("provisioned sandbox id = %q, want t-sbx-1", sandbox.SandboxTenantID)
	}
	job, ok := c.CloneState("c-1")
	if !ok || job.State != impl.CloneStateProvisioning || job.SandboxTenantID != "t-sbx-1" {
		t.Fatalf("clone after provision = %+v, want provisioning with t-sbx-1", job)
	}
}

func TestMarkReadySetsExpiry(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	sandbox := readyClone(t, c)

	if sandbox.State != impl.SandboxStateReady {
		t.Fatalf("ready sandbox state = %q, want %q", sandbox.State, impl.SandboxStateReady)
	}
	wantExpiry := sandboxBaseTime.Add(24 * time.Hour)
	if !sandbox.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("sandbox expiry = %v, want %v", sandbox.ExpiresAt, wantExpiry)
	}
	job, ok := c.CloneState("c-1")
	if !ok || job.State != impl.CloneStateReady {
		t.Fatalf("clone state = %+v, want ready", job)
	}
	if _, err := c.MarkReady("c-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second MarkReady error = %v, want ErrStateConflict", err)
	}
}

func TestRegisterMemberRequiresProvisionedSandbox(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	maskingClone(t, c)

	if _, err := c.RegisterMember("c-1", "ana@corp.example"); !errors.Is(err, impl.ErrSandboxNotReady) {
		t.Fatalf("member before provisioning error = %v, want ErrSandboxNotReady", err)
	}
	if _, err := c.MaskDomain("c-1", "crm"); err != nil {
		t.Fatalf("MaskDomain failed: %v", err)
	}
	if _, err := c.VerifyMasking("c-1", "crm"); err != nil {
		t.Fatalf("VerifyMasking failed: %v", err)
	}
	if _, err := c.ProvisionSandbox("c-1", "t-sbx-1"); err != nil {
		t.Fatalf("ProvisionSandbox failed: %v", err)
	}
	if _, err := c.RegisterMember("c-1", "  "); !errors.Is(err, impl.ErrInvalidEmail) {
		t.Fatalf("blank email error = %v, want ErrInvalidEmail", err)
	}
	if _, err := c.RegisterMember("c-1", "not-an-email"); !errors.Is(err, impl.ErrInvalidEmail) {
		t.Fatalf("malformed email error = %v, want ErrInvalidEmail", err)
	}
	first, err := c.RegisterMember("c-1", "ana@corp.example")
	if err != nil {
		t.Fatalf("RegisterMember failed: %v", err)
	}
	if first.MemberID != "member-1" {
		t.Fatalf("first member id = %q, want member-1", first.MemberID)
	}
	if _, err := c.RegisterMember("c-1", "ana@corp.example"); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member error = %v, want ErrMemberExists", err)
	}
	second, err := c.RegisterMember("c-1", "bo@corp.example")
	if err != nil {
		t.Fatalf("second RegisterMember failed: %v", err)
	}
	if second.MemberID != "member-2" {
		t.Fatalf("second member id = %q, want member-2", second.MemberID)
	}
	sandbox, ok := c.SandboxState("c-1")
	if !ok || sandbox.MemberCount != 2 {
		t.Fatalf("sandbox member count = %+v, want 2", sandbox)
	}
}

func TestIntegrationResolutionIsolatesProduction(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	readyClone(t, c)

	prod, err := c.RegisterIntegration("c-1", "billing", "https://billing.prod.example/api")
	if err != nil {
		t.Fatalf("RegisterIntegration(billing) failed: %v", err)
	}
	if prod.Isolated {
		t.Fatal("production integration marked as isolated")
	}
	if _, err := c.ResolveIntegration("c-1", "billing"); !errors.Is(err, impl.ErrProductionIntegration) {
		t.Fatalf("resolve production error = %v, want ErrProductionIntegration", err)
	}

	iso, err := c.RegisterIntegration("c-1", "ledger", "https://sandbox.integrations.internal/ledger")
	if err != nil {
		t.Fatalf("RegisterIntegration(ledger) failed: %v", err)
	}
	if !iso.Isolated {
		t.Fatal("isolated integration not marked as isolated")
	}
	target, err := c.ResolveIntegration("c-1", "ledger")
	if err != nil {
		t.Fatalf("ResolveIntegration(ledger) failed: %v", err)
	}
	if target != "https://sandbox.integrations.internal/ledger" {
		t.Fatalf("resolved target = %q, want the isolated substitute", target)
	}
	if _, err := c.ResolveIntegration("c-1", "missing"); !errors.Is(err, impl.ErrIntegrationNotFound) {
		t.Fatalf("resolve unknown error = %v, want ErrIntegrationNotFound", err)
	}
}

func TestSandboxQuotaPerSource(t *testing.T) {
	c := impl.NewTenantSandboxClone(impl.SandboxConfig{
		MaxActiveSandboxesPerSource: 1,
		MaxSandboxTTL:               72 * time.Hour,
		SandboxEmailDomain:          "sandbox.example",
		IsolatedIntegrationHost:     "sandbox.integrations.internal",
	})
	c.SetNow(sandboxBaseTime)
	seedCRM(t, c)
	if err := c.LoadSourceDomain("t-other", "crm", crmRecords()); err != nil {
		t.Fatalf("LoadSourceDomain(t-other,crm) failed: %v", err)
	}
	readyClone(t, c)

	if _, err := c.RequestClone("c-2", "t-prod", []string{"crm"}, 24*time.Hour); !errors.Is(err, impl.ErrSandboxQuota) {
		t.Fatalf("second clone on source error = %v, want ErrSandboxQuota", err)
	}
	if _, err := c.RequestClone("c-3", "t-other", []string{"crm"}, 24*time.Hour); err != nil {
		t.Fatalf("clone on other source failed: %v", err)
	}
}

func TestRenewSandboxAndExpireDue(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	readyClone(t, c)

	c.SetNow(sandboxBaseTime.Add(time.Hour))
	renewed, err := c.RenewSandbox("c-1", 48*time.Hour)
	if err != nil {
		t.Fatalf("RenewSandbox failed: %v", err)
	}
	wantExpiry := sandboxBaseTime.Add(time.Hour).Add(48 * time.Hour)
	if !renewed.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("renewed expiry = %v, want %v", renewed.ExpiresAt, wantExpiry)
	}
	if _, err := c.RenewSandbox("c-1", 96*time.Hour); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("renew beyond max error = %v, want ErrInvalidTTL", err)
	}

	due := wantExpiry.Add(time.Minute)
	if got := c.ExpireSandboxes(due); got != 1 {
		t.Fatalf("ExpireSandboxes = %d, want 1", got)
	}
	sandbox, ok := c.SandboxState("c-1")
	if !ok || sandbox.State != impl.SandboxStateExpired {
		t.Fatalf("sandbox after expiry = %+v, want expired", sandbox)
	}
	job, ok := c.CloneState("c-1")
	if !ok || job.State != impl.CloneStateExpired {
		t.Fatalf("clone after expiry = %+v, want expired", job)
	}
	if _, err := c.RenewSandbox("c-1", time.Hour); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("renew expired sandbox error = %v, want ErrStateConflict", err)
	}
	if got := c.ExpireSandboxes(due); got != 0 {
		t.Fatalf("second ExpireSandboxes = %d, want 0", got)
	}
}

func TestReclaimSandboxKeepsSourceRecords(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	readyClone(t, c)
	if _, err := c.RegisterMember("c-1", "ana@corp.example"); err != nil {
		t.Fatalf("RegisterMember failed: %v", err)
	}
	before := c.SourceRecordCount("t-prod", "crm")
	if before != 2 {
		t.Fatalf("source record count = %d, want 2", before)
	}

	reclaimed, err := c.ReclaimSandbox("c-1", "retention-ended")
	if err != nil {
		t.Fatalf("ReclaimSandbox failed: %v", err)
	}
	if reclaimed.State != impl.SandboxStateReclaimed {
		t.Fatalf("reclaimed state = %q, want %q", reclaimed.State, impl.SandboxStateReclaimed)
	}
	if reclaimed.ReclaimedReason != "retention-ended" {
		t.Fatalf("reclaimed reason = %q, want retention-ended", reclaimed.ReclaimedReason)
	}
	if got := c.SourceRecordCount("t-prod", "crm"); got != before {
		t.Fatalf("source record count after reclaim = %d, want %d", got, before)
	}
	if _, err := c.RegisterMember("c-1", "bo@corp.example"); !errors.Is(err, impl.ErrSandboxNotReady) {
		t.Fatalf("member after reclaim error = %v, want ErrSandboxNotReady", err)
	}
	if _, err := c.ReclaimSandbox("c-1", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second reclaim error = %v, want ErrStateConflict", err)
	}
}

func TestSnapshotRestoreKeepsReadySandbox(t *testing.T) {
	c := newPipeline()
	seedCRM(t, c)
	readyClone(t, c)
	if _, err := c.RegisterMember("c-1", "ana@corp.example"); err != nil {
		t.Fatalf("RegisterMember failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPipeline()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	sandbox, ok := restored.SandboxState("c-1")
	if !ok {
		t.Fatal("restored SandboxState(c-1) not found")
	}
	if sandbox.State != impl.SandboxStateReady {
		t.Fatalf("restored sandbox state = %q, want ready", sandbox.State)
	}
	if !sandbox.ExpiresAt.Equal(sandboxBaseTime.Add(24 * time.Hour)) {
		t.Fatalf("restored expiry = %v, want base+24h", sandbox.ExpiresAt)
	}
	if sandbox.MemberCount != 1 {
		t.Fatalf("restored member count = %d, want 1", sandbox.MemberCount)
	}
	job, ok := restored.CloneState("c-1")
	if !ok || job.State != impl.CloneStateReady {
		t.Fatalf("restored clone = %+v, want ready", job)
	}
	value, ok := restored.ReadSandboxField("c-1", "crm", "r-1", "email")
	if !ok || value != impl.MaskedValue {
		t.Fatalf("restored sandbox email = %q/%v, want %q", value, ok, impl.MaskedValue)
	}
	if got := restored.SourceRecordCount("t-prod", "crm"); got != 2 {
		t.Fatalf("restored source records = %d, want 2", got)
	}

	if err := restored.Restore([]byte(`{"clones":[{"clone_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.SandboxState("c-1"); !ok {
		t.Fatal("sandbox lost after malformed restore")
	}
}
