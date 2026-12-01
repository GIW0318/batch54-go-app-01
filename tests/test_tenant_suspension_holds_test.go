package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-02"
)

var holdBase = time.Date(2026, 7, 14, 8, 0, 0, 0, time.UTC)

func newHoldLedger() *impl.TenantSuspensionHolds {
	return impl.NewTenantSuspensionHolds(impl.HoldConfig{
		MaxHoldsPerTenant:         4,
		MaxSourcesPerTenant:       3,
		ReadAllowedWhileSuspended: false,
	})
}

func mustCreateTenant(t *testing.T, ledger *impl.TenantSuspensionHolds, tenantID string) impl.TenantSuspension {
	t.Helper()
	tenant, err := ledger.CreateTenant(tenantID)
	if err != nil {
		t.Fatalf("CreateTenant(%q) failed: %v", tenantID, err)
	}
	return tenant
}

func mustAddHold(t *testing.T, ledger *impl.TenantSuspensionHolds, tenantID, source, holdID, reason string) impl.HoldRecord {
	t.Helper()
	hold, err := ledger.AddHold(tenantID, source, holdID, reason)
	if err != nil {
		t.Fatalf("AddHold(%q, %q, %q) failed: %v", tenantID, source, holdID, err)
	}
	return hold
}

func TestAddHoldSuspendsTenantAndDeniesWrite(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")

	hold := mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	if hold.Source != "billing" || hold.HoldID != "inv-9" {
		t.Fatalf("hold = %+v, want billing/inv-9", hold)
	}
	tenant, ok := ledger.TenantState("tenant-1")
	if !ok {
		t.Fatal("TenantState(tenant-1) not found")
	}
	if tenant.State != impl.TenantStateSuspended {
		t.Fatalf("tenant state = %q, want %q", tenant.State, impl.TenantStateSuspended)
	}
	if tenant.Version != 1 {
		t.Fatalf("hold version = %d, want 1", tenant.Version)
	}
	if !tenant.SuspendedAt.Equal(holdBase) {
		t.Fatalf("suspended time = %v, want %v", tenant.SuspendedAt, holdBase)
	}
	if got := len(ledger.Holds("tenant-1")); got != 1 {
		t.Fatalf("hold count = %d, want 1", got)
	}
	admission, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if admission.Allowed {
		t.Fatal("write was admitted while suspended")
	}
	if len(admission.BlockedBy) != 1 || admission.BlockedBy[0].Source != "billing" || admission.BlockedBy[0].HoldID != "inv-9" {
		t.Fatalf("blocked by = %+v, want the billing/inv-9 hold", admission.BlockedBy)
	}
}

func TestActiveTenantAdmitsWritesAndReads(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	tenant := mustCreateTenant(t, ledger, "tenant-1")
	if tenant.State != impl.TenantStateActive || tenant.Version != 0 {
		t.Fatalf("new tenant = %+v, want active with version 0", tenant)
	}
	if !tenant.ActivatedAt.Equal(holdBase) {
		t.Fatalf("activated time = %v, want %v", tenant.ActivatedAt, holdBase)
	}
	write, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if !write.Allowed || len(write.BlockedBy) != 0 {
		t.Fatalf("active write admission = %+v, want allowed", write)
	}
	read, err := ledger.AdmitRead("tenant-1")
	if err != nil {
		t.Fatalf("AdmitRead failed: %v", err)
	}
	if !read.Allowed {
		t.Fatalf("active read admission = %+v, want allowed", read)
	}
}

func TestDuplicateHoldIsIdempotent(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")

	first := mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	second := mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "retried webhook")
	if !second.AddedAt.Equal(first.AddedAt) {
		t.Fatalf("duplicate hold added time = %v, want %v", second.AddedAt, first.AddedAt)
	}
	if got := len(ledger.Holds("tenant-1")); got != 1 {
		t.Fatalf("hold count = %d, want 1", got)
	}
	tenant, ok := ledger.TenantState("tenant-1")
	if !ok || tenant.Version != 1 {
		t.Fatalf("tenant version = %+v, want 1", tenant)
	}
}

func TestClearingLastHoldKeepsSuspensionUntilRecovery(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")

	tenant, err := ledger.ClearHold("tenant-1", "billing", "inv-9")
	if err != nil {
		t.Fatalf("ClearHold failed: %v", err)
	}
	if tenant.State != impl.TenantStateSuspended {
		t.Fatalf("tenant state after clearing last hold = %q, want %q", tenant.State, impl.TenantStateSuspended)
	}
	if len(tenant.Holds) != 0 {
		t.Fatalf("hold count after clear = %d, want 0", len(tenant.Holds))
	}
	if tenant.Version != 2 {
		t.Fatalf("hold version after clear = %d, want 2", tenant.Version)
	}
	admission, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if admission.Allowed {
		t.Fatal("write admitted before recovery confirmation")
	}
}

func TestRequestRecoveryRejectedWhileHoldsRemain(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")

	_, err := ledger.RequestRecovery("tenant-1")
	if !errors.Is(err, impl.ErrHoldsRemain) {
		t.Fatalf("request recovery error = %v, want ErrHoldsRemain", err)
	}
	var recoveryErr *impl.RecoveryError
	if !errors.As(err, &recoveryErr) {
		t.Fatalf("request recovery error = %v, want *RecoveryError", err)
	}
	if len(recoveryErr.Remaining) != 2 {
		t.Fatalf("remaining holds = %d, want 2", len(recoveryErr.Remaining))
	}
}

func TestConfirmRecoveryActivatesAndRecordsDuration(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	ledger.SetNow(holdBase.Add(30 * time.Minute))
	if _, err := ledger.ClearHold("tenant-1", "billing", "inv-9"); err != nil {
		t.Fatalf("ClearHold failed: %v", err)
	}
	ticket, err := ledger.RequestRecovery("tenant-1")
	if err != nil {
		t.Fatalf("RequestRecovery failed: %v", err)
	}
	if ticket.Version != 2 {
		t.Fatalf("recovery ticket version = %d, want 2", ticket.Version)
	}
	if !ticket.IssuedAt.Equal(holdBase.Add(30 * time.Minute)) {
		t.Fatalf("recovery issued time = %v, want %v", ticket.IssuedAt, holdBase.Add(30*time.Minute))
	}
	tenant, err := ledger.ConfirmRecovery("tenant-1", ticket.Version)
	if err != nil {
		t.Fatalf("ConfirmRecovery failed: %v", err)
	}
	if tenant.State != impl.TenantStateActive {
		t.Fatalf("tenant state after confirmation = %q, want %q", tenant.State, impl.TenantStateActive)
	}
	if !tenant.ActivatedAt.Equal(holdBase.Add(30 * time.Minute)) {
		t.Fatalf("activated time = %v, want %v", tenant.ActivatedAt, holdBase.Add(30*time.Minute))
	}
	duration, err := ledger.SuspensionDuration("tenant-1")
	if err != nil {
		t.Fatalf("SuspensionDuration failed: %v", err)
	}
	if duration != 30*time.Minute {
		t.Fatalf("suspension duration = %v, want 30m", duration)
	}
	admission, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if !admission.Allowed {
		t.Fatal("write denied after recovery confirmation")
	}
}

func TestConfirmRecoveryRejectsStaleVersion(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	if _, err := ledger.ClearHold("tenant-1", "billing", "inv-9"); err != nil {
		t.Fatalf("ClearHold(billing) failed: %v", err)
	}
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")
	if _, err := ledger.ClearHold("tenant-1", "legal", "case-3"); err != nil {
		t.Fatalf("ClearHold(legal) failed: %v", err)
	}
	ticket, err := ledger.RequestRecovery("tenant-1")
	if err != nil {
		t.Fatalf("RequestRecovery failed: %v", err)
	}
	if ticket.Version != 4 {
		t.Fatalf("recovery ticket version = %d, want 4", ticket.Version)
	}
	if _, err := ledger.ConfirmRecovery("tenant-1", 2); !errors.Is(err, impl.ErrRecoveryStale) {
		t.Fatalf("stale confirmation error = %v, want ErrRecoveryStale", err)
	}
	tenant, ok := ledger.TenantState("tenant-1")
	if !ok || tenant.State != impl.TenantStateSuspended {
		t.Fatalf("tenant after stale confirmation = %+v, want suspended", tenant)
	}
}

func TestNewHoldAfterRecoverySuspendsAgain(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	ledger.SetNow(holdBase.Add(10 * time.Minute))
	if _, err := ledger.ClearHold("tenant-1", "billing", "inv-9"); err != nil {
		t.Fatalf("ClearHold failed: %v", err)
	}
	ticket, err := ledger.RequestRecovery("tenant-1")
	if err != nil {
		t.Fatalf("RequestRecovery failed: %v", err)
	}
	if _, err := ledger.ConfirmRecovery("tenant-1", ticket.Version); err != nil {
		t.Fatalf("ConfirmRecovery failed: %v", err)
	}

	ledger.SetNow(holdBase.Add(time.Hour))
	mustAddHold(t, ledger, "tenant-1", "compliance", "audit-7", "audit finding")
	tenant, ok := ledger.TenantState("tenant-1")
	if !ok || tenant.State != impl.TenantStateSuspended {
		t.Fatalf("tenant after new hold = %+v, want suspended again", tenant)
	}
	if !tenant.SuspendedAt.Equal(holdBase.Add(time.Hour)) {
		t.Fatalf("second suspension time = %v, want %v", tenant.SuspendedAt, holdBase.Add(time.Hour))
	}
	admission, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if admission.Allowed {
		t.Fatal("write admitted after a new compliance hold")
	}
	if len(admission.BlockedBy) != 1 || admission.BlockedBy[0].Source != "compliance" {
		t.Fatalf("blocked by = %+v, want compliance hold", admission.BlockedBy)
	}
}

func TestBlockedWriteListsEveryHold(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")

	admission, err := ledger.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("AdmitWrite failed: %v", err)
	}
	if admission.Allowed {
		t.Fatal("write admitted with two holds")
	}
	if len(admission.BlockedBy) != 2 {
		t.Fatalf("blocked hold count = %d, want 2", len(admission.BlockedBy))
	}
	if admission.BlockedBy[0].Source != "billing" || admission.BlockedBy[1].Source != "legal" {
		t.Fatalf("blocked sources = %q,%q, want billing,legal", admission.BlockedBy[0].Source, admission.BlockedBy[1].Source)
	}
	if admission.BlockedBy[0].HoldID != "inv-9" || admission.BlockedBy[1].HoldID != "case-3" {
		t.Fatalf("blocked hold ids = %q,%q, want inv-9,case-3", admission.BlockedBy[0].HoldID, admission.BlockedBy[1].HoldID)
	}
}

func TestReadPolicyWhileSuspended(t *testing.T) {
	strict := newHoldLedger()
	strict.SetNow(holdBase)
	mustCreateTenant(t, strict, "tenant-1")
	mustAddHold(t, strict, "tenant-1", "billing", "inv-9", "unpaid invoice")
	denied, err := strict.AdmitRead("tenant-1")
	if err != nil {
		t.Fatalf("strict AdmitRead failed: %v", err)
	}
	if denied.Allowed {
		t.Fatal("strict read policy admitted a read while suspended")
	}
	if len(denied.BlockedBy) != 1 || denied.BlockedBy[0].Source != "billing" {
		t.Fatalf("strict read blocked by = %+v, want billing hold", denied.BlockedBy)
	}

	lenient := impl.NewTenantSuspensionHolds(impl.HoldConfig{
		MaxHoldsPerTenant:         4,
		MaxSourcesPerTenant:       3,
		ReadAllowedWhileSuspended: true,
	})
	lenient.SetNow(holdBase)
	mustCreateTenant(t, lenient, "tenant-1")
	mustAddHold(t, lenient, "tenant-1", "billing", "inv-9", "unpaid invoice")
	allowed, err := lenient.AdmitRead("tenant-1")
	if err != nil {
		t.Fatalf("lenient AdmitRead failed: %v", err)
	}
	if !allowed.Allowed {
		t.Fatalf("lenient read admission = %+v, want allowed", allowed)
	}
	write, err := lenient.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("lenient AdmitWrite failed: %v", err)
	}
	if write.Allowed {
		t.Fatal("lenient policy admitted a write while suspended")
	}
}

func TestClearUnknownHoldRejected(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")

	if _, err := ledger.ClearHold("tenant-1", "billing", "inv-404"); !errors.Is(err, impl.ErrHoldNotFound) {
		t.Fatalf("unknown hold error = %v, want ErrHoldNotFound", err)
	}
	tenant, ok := ledger.TenantState("tenant-1")
	if !ok || tenant.Version != 1 || len(tenant.Holds) != 1 {
		t.Fatalf("tenant after failed clear = %+v, want version 1 with one hold", tenant)
	}
}

func TestHoldLimitPerTenant(t *testing.T) {
	ledger := impl.NewTenantSuspensionHolds(impl.HoldConfig{
		MaxHoldsPerTenant:         2,
		MaxSourcesPerTenant:       3,
		ReadAllowedWhileSuspended: false,
	})
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")

	if _, err := ledger.AddHold("tenant-1", "compliance", "audit-7", "audit finding"); !errors.Is(err, impl.ErrHoldLimit) {
		t.Fatalf("third hold error = %v, want ErrHoldLimit", err)
	}
	if got := len(ledger.Holds("tenant-1")); got != 2 {
		t.Fatalf("hold count = %d, want 2", got)
	}
}

func TestSourceLimitPerTenant(t *testing.T) {
	ledger := impl.NewTenantSuspensionHolds(impl.HoldConfig{
		MaxHoldsPerTenant:         8,
		MaxSourcesPerTenant:       2,
		ReadAllowedWhileSuspended: false,
	})
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")

	if _, err := ledger.AddHold("tenant-1", "compliance", "audit-7", "audit finding"); !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("third source error = %v, want ErrSourceLimit", err)
	}
}

func TestBackgroundWritesQueueAndRelease(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")

	firstPosition, err := ledger.QueueBackgroundWrite("tenant-1", "write-1")
	if err != nil {
		t.Fatalf("QueueBackgroundWrite(write-1) failed: %v", err)
	}
	if firstPosition != 1 {
		t.Fatalf("first write position = %d, want 1", firstPosition)
	}
	secondPosition, err := ledger.QueueBackgroundWrite("tenant-1", "write-2")
	if err != nil {
		t.Fatalf("QueueBackgroundWrite(write-2) failed: %v", err)
	}
	if secondPosition != 2 {
		t.Fatalf("second write position = %d, want 2", secondPosition)
	}
	if _, err := ledger.QueueBackgroundWrite("tenant-1", "write-1"); !errors.Is(err, impl.ErrWriteExists) {
		t.Fatalf("duplicate write error = %v, want ErrWriteExists", err)
	}
	blocked := ledger.ListBlockedWrites("tenant-1")
	if len(blocked) != 2 || blocked[0] != "write-1" || blocked[1] != "write-2" {
		t.Fatalf("blocked writes = %v, want [write-1 write-2]", blocked)
	}
	if _, err := ledger.ReleasePendingWrites("tenant-1"); !errors.Is(err, impl.ErrTenantSuspended) {
		t.Fatalf("release while suspended error = %v, want ErrTenantSuspended", err)
	}

	if _, err := ledger.ClearHold("tenant-1", "billing", "inv-9"); err != nil {
		t.Fatalf("ClearHold failed: %v", err)
	}
	ticket, err := ledger.RequestRecovery("tenant-1")
	if err != nil {
		t.Fatalf("RequestRecovery failed: %v", err)
	}
	if _, err := ledger.ConfirmRecovery("tenant-1", ticket.Version); err != nil {
		t.Fatalf("ConfirmRecovery failed: %v", err)
	}
	released, err := ledger.ReleasePendingWrites("tenant-1")
	if err != nil {
		t.Fatalf("ReleasePendingWrites failed: %v", err)
	}
	if len(released) != 2 || released[0] != "write-1" || released[1] != "write-2" {
		t.Fatalf("released writes = %v, want [write-1 write-2]", released)
	}
	again, err := ledger.ReleasePendingWrites("tenant-1")
	if err != nil {
		t.Fatalf("second ReleasePendingWrites failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second release = %v, want empty", again)
	}
}

func TestSnapshotRestoreSuspensionState(t *testing.T) {
	ledger := newHoldLedger()
	ledger.SetNow(holdBase)
	mustCreateTenant(t, ledger, "tenant-1")
	mustAddHold(t, ledger, "tenant-1", "billing", "inv-9", "unpaid invoice")
	mustAddHold(t, ledger, "tenant-1", "legal", "case-3", "legal hold")
	if _, err := ledger.QueueBackgroundWrite("tenant-1", "write-1"); err != nil {
		t.Fatalf("QueueBackgroundWrite failed: %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newHoldLedger()
	restored.SetNow(holdBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	tenant, ok := restored.TenantState("tenant-1")
	if !ok || tenant.State != impl.TenantStateSuspended || tenant.Version != 2 {
		t.Fatalf("restored tenant = %+v, want suspended version 2", tenant)
	}
	admission, err := restored.AdmitWrite("tenant-1", "app")
	if err != nil {
		t.Fatalf("restored AdmitWrite failed: %v", err)
	}
	if admission.Allowed || len(admission.BlockedBy) != 2 {
		t.Fatalf("restored admission = %+v, want denied by two holds", admission)
	}
	blocked := restored.ListBlockedWrites("tenant-1")
	if len(blocked) != 1 || blocked[0] != "write-1" {
		t.Fatalf("restored blocked writes = %v, want [write-1]", blocked)
	}
	if err := restored.Restore([]byte("not-a-suspension-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Holds("tenant-1")); got != 2 {
		t.Fatalf("hold count after corrupt restore = %d, want 2", got)
	}
}
