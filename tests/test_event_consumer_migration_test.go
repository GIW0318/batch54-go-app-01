package task

import (
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-06"
)

var migrationBaseTime = time.Date(2026, 5, 11, 9, 30, 0, 0, time.UTC)

func newMigration() *impl.EventConsumerMigration {
	return impl.NewEventConsumerMigration(impl.MigrationConfig{
		BaseVersion:  "orders.v1",
		MaxConsumers: 500,
		MaxVersions:  20,
		MaxWindow:    14 * 24 * time.Hour,
	})
}

func registerMigrationVersion(t *testing.T, m *impl.EventConsumerMigration, version string) impl.ContractVersion {
	t.Helper()
	record, err := m.RegisterVersion(version)
	if err != nil {
		t.Fatalf("RegisterVersion(%q) failed: %v", version, err)
	}
	return record
}

func openMigrationWindow(t *testing.T, m *impl.EventConsumerMigration, version string, window time.Duration) impl.ContractVersion {
	t.Helper()
	record, err := m.OpenDualWindow(version, window)
	if err != nil {
		t.Fatalf("OpenDualWindow(%q) failed: %v", version, err)
	}
	return record
}

func registerMigrationConsumer(t *testing.T, m *impl.EventConsumerMigration, consumerID, version string) impl.ConsumerAdoption {
	t.Helper()
	adoption, err := m.RegisterConsumer(consumerID, version)
	if err != nil {
		t.Fatalf("RegisterConsumer(%q,%q) failed: %v", consumerID, version, err)
	}
	return adoption
}

func migrationDelivery(t *testing.T, m *impl.EventConsumerMigration, consumerID string) []string {
	t.Helper()
	versions, err := m.DeliveryVersions(consumerID)
	if err != nil {
		t.Fatalf("DeliveryVersions(%q) failed: %v", consumerID, err)
	}
	return versions
}

func TestRegisterVersionStartsCandidate(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	record := registerMigrationVersion(t, m, "orders.v2")
	if record.Version != "orders.v2" {
		t.Fatalf("version = %q, want orders.v2", record.Version)
	}
	if record.State != impl.VersionCandidate {
		t.Fatalf("state = %q, want %q", record.State, impl.VersionCandidate)
	}
	if record.ConsumerCount != 0 {
		t.Fatalf("consumer count = %d, want 0", record.ConsumerCount)
	}
	if !record.WindowDeadline.IsZero() {
		t.Fatalf("candidate window deadline = %v, want zero", record.WindowDeadline)
	}
}

func TestDuplicateVersionRejected(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	if _, err := m.RegisterVersion("orders.v2"); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate RegisterVersion error = %v, want ErrVersionExists", err)
	}
	if _, err := m.RegisterVersion("   "); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank RegisterVersion error = %v, want ErrInvalidVersion", err)
	}
}

func TestVersionLimitEnforced(t *testing.T) {
	m := impl.NewEventConsumerMigration(impl.MigrationConfig{
		BaseVersion:  "orders.v1",
		MaxConsumers: 10,
		MaxVersions:  2,
		MaxWindow:    time.Hour,
	})
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	registerMigrationVersion(t, m, "orders.v3")
	if _, err := m.RegisterVersion("orders.v4"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("third RegisterVersion error = %v, want ErrVersionLimit", err)
	}
}

func TestOpenDualWindowValidation(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	if _, err := m.OpenDualWindow("orders.v2", 0); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("zero window error = %v, want ErrInvalidWindow", err)
	}
	if _, err := m.OpenDualWindow("orders.v2", 15*24*time.Hour); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("oversized window error = %v, want ErrInvalidWindow", err)
	}
	record := openMigrationWindow(t, m, "orders.v2", time.Hour)
	if record.State != impl.VersionDualWriting {
		t.Fatalf("state after opening = %q, want %q", record.State, impl.VersionDualWriting)
	}
	wantDeadline := migrationBaseTime.Add(time.Hour)
	if !record.WindowDeadline.Equal(wantDeadline) {
		t.Fatalf("window deadline = %v, want %v", record.WindowDeadline, wantDeadline)
	}
}

func TestRegisterConsumerStartsDualReceive(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)

	adoption := registerMigrationConsumer(t, m, "billing", "orders.v2")
	if adoption.State != impl.ConsumerDualReceive {
		t.Fatalf("adoption state = %q, want %q", adoption.State, impl.ConsumerDualReceive)
	}
	if got := migrationDelivery(t, m, "billing"); !reflect.DeepEqual(got, []string{"orders.v1", "orders.v2"}) {
		t.Fatalf("delivery versions = %v, want [orders.v1 orders.v2]", got)
	}
	if got := len(m.AdoptionList("orders.v2")); got != 1 {
		t.Fatalf("adoption list length = %d, want 1", got)
	}
}

func TestUnregisteredConsumerKeepsOldVersion(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	if got := migrationDelivery(t, m, "warehouse"); !reflect.DeepEqual(got, []string{"orders.v1"}) {
		t.Fatalf("delivery versions = %v, want [orders.v1]", got)
	}
}

func TestSwitchConsumerOnlyAffectsItself(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	registerMigrationConsumer(t, m, "warehouse", "orders.v2")

	switched, err := m.SwitchConsumer("billing", "orders.v2")
	if err != nil {
		t.Fatalf("SwitchConsumer(billing) failed: %v", err)
	}
	if switched.State != impl.ConsumerSwitched {
		t.Fatalf("switched state = %q, want %q", switched.State, impl.ConsumerSwitched)
	}
	if got := migrationDelivery(t, m, "billing"); !reflect.DeepEqual(got, []string{"orders.v2"}) {
		t.Fatalf("billing delivery = %v, want [orders.v2]", got)
	}
	if got := migrationDelivery(t, m, "warehouse"); !reflect.DeepEqual(got, []string{"orders.v1", "orders.v2"}) {
		t.Fatalf("warehouse delivery = %v, want dual versions", got)
	}
	record, ok := m.VersionState("orders.v2")
	if !ok || record.State != impl.VersionDualWriting {
		t.Fatalf("version state = %+v, want dual_writing", record)
	}
}

func TestAllSwitchedMovesToSingleNew(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	if _, err := m.SwitchConsumer("billing", "orders.v2"); err != nil {
		t.Fatalf("SwitchConsumer failed: %v", err)
	}
	record, ok := m.VersionState("orders.v2")
	if !ok || record.State != impl.VersionSingleNew {
		t.Fatalf("version state = %+v, want single_new", record)
	}
}

func TestBlockedConsumerPreventsRetire(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	registerMigrationConsumer(t, m, "warehouse", "orders.v2")
	if _, err := m.MarkBlocked("billing", "orders.v2", "schema_mismatch"); err != nil {
		t.Fatalf("MarkBlocked failed: %v", err)
	}
	if _, err := m.SwitchConsumer("warehouse", "orders.v2"); err != nil {
		t.Fatalf("SwitchConsumer(warehouse) failed: %v", err)
	}

	result, err := m.RetireVersion("orders.v2")
	if !errors.Is(err, impl.ErrRetireBlocked) {
		t.Fatalf("RetireVersion error = %v, want ErrRetireBlocked", err)
	}
	if result.Retired {
		t.Fatal("blocked retirement reported Retired = true")
	}
	if len(result.ReasonCodes) != 1 || result.ReasonCodes[0] != impl.ReasonConsumerBlocked {
		t.Fatalf("reason codes = %v, want [%s]", result.ReasonCodes, impl.ReasonConsumerBlocked)
	}
	if len(result.Pending) != 1 || result.Pending[0] != "billing" {
		t.Fatalf("pending consumers = %v, want [billing]", result.Pending)
	}
	record, ok := m.VersionState("orders.v2")
	if !ok || record.State == impl.VersionRetired {
		t.Fatalf("version state = %+v, want not retired", record)
	}
}

func TestMarkBlockedRequiresReason(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")

	if _, err := m.MarkBlocked("billing", "orders.v2", "  "); !errors.Is(err, impl.ErrInvalidReasonCode) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReasonCode", err)
	}
	blocked, err := m.MarkBlocked("billing", "orders.v2", "schema_mismatch")
	if err != nil {
		t.Fatalf("MarkBlocked failed: %v", err)
	}
	if blocked.State != impl.ConsumerBlocked {
		t.Fatalf("blocked state = %q, want %q", blocked.State, impl.ConsumerBlocked)
	}
	if blocked.ReasonCode != "schema_mismatch" {
		t.Fatalf("blocked reason = %q, want schema_mismatch", blocked.ReasonCode)
	}
	if got := migrationDelivery(t, m, "billing"); !reflect.DeepEqual(got, []string{"orders.v1"}) {
		t.Fatalf("blocked delivery = %v, want [orders.v1]", got)
	}
}

func TestSwitchBlockedRejected(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	if _, err := m.MarkBlocked("billing", "orders.v2", "schema_mismatch"); err != nil {
		t.Fatalf("MarkBlocked failed: %v", err)
	}
	if _, err := m.SwitchConsumer("billing", "orders.v2"); !errors.Is(err, impl.ErrConsumerBlocked) {
		t.Fatalf("SwitchConsumer(blocked) error = %v, want ErrConsumerBlocked", err)
	}
}

func TestWindowExpiryDemotesUnswitched(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", 30*time.Minute)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	registerMigrationConsumer(t, m, "warehouse", "orders.v2")
	if _, err := m.SwitchConsumer("billing", "orders.v2"); err != nil {
		t.Fatalf("SwitchConsumer(billing) failed: %v", err)
	}

	moved, err := m.ExpireDue(migrationBaseTime.Add(31 * time.Minute))
	if err != nil {
		t.Fatalf("ExpireDue failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("demoted consumers = %d, want 1", moved)
	}
	list := m.AdoptionList("orders.v2")
	for _, adoption := range list {
		if adoption.ConsumerID == "warehouse" && adoption.State != impl.ConsumerPendingMigration {
			t.Fatalf("warehouse state = %q, want %q", adoption.State, impl.ConsumerPendingMigration)
		}
	}
	if got := migrationDelivery(t, m, "warehouse"); !reflect.DeepEqual(got, []string{"orders.v1"}) {
		t.Fatalf("expired delivery = %v, want [orders.v1]", got)
	}
	result, err := m.RetireVersion("orders.v2")
	if !errors.Is(err, impl.ErrRetireBlocked) {
		t.Fatalf("RetireVersion after expiry error = %v, want ErrRetireBlocked", err)
	}
	if len(result.ReasonCodes) != 1 || result.ReasonCodes[0] != impl.ReasonPendingMigration {
		t.Fatalf("reason codes = %v, want [%s]", result.ReasonCodes, impl.ReasonPendingMigration)
	}
}

func TestRetireRequiresAllSwitched(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	registerMigrationConsumer(t, m, "warehouse", "orders.v2")
	for _, id := range []string{"billing", "warehouse"} {
		if _, err := m.SwitchConsumer(id, "orders.v2"); err != nil {
			t.Fatalf("SwitchConsumer(%s) failed: %v", id, err)
		}
	}
	result, err := m.RetireVersion("orders.v2")
	if err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}
	if !result.Retired || len(result.ReasonCodes) != 0 {
		t.Fatalf("retire result = %+v, want retired without reasons", result)
	}
	record, ok := m.VersionState("orders.v2")
	if !ok || record.State != impl.VersionRetired {
		t.Fatalf("version state = %+v, want retired", record)
	}
	if _, err := m.SwitchConsumer("billing", "orders.v2"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("switch on retired version error = %v, want ErrStateConflict", err)
	}
}

func TestSnapshotRestorePreservesMigration(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	registerMigrationConsumer(t, m, "billing", "orders.v2")
	registerMigrationConsumer(t, m, "warehouse", "orders.v2")
	if _, err := m.MarkBlocked("warehouse", "orders.v2", "schema_mismatch"); err != nil {
		t.Fatalf("MarkBlocked failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newMigration()
	restored.SetNow(migrationBaseTime.Add(10 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.VersionState("orders.v2")
	if !ok || record.State != impl.VersionDualWriting || record.ConsumerCount != 2 {
		t.Fatalf("restored version = %+v, want dual_writing with two consumers", record)
	}
	remaining, err := restored.WindowRemaining("orders.v2")
	if err != nil {
		t.Fatalf("WindowRemaining failed: %v", err)
	}
	if remaining != 50*time.Minute {
		t.Fatalf("remaining window = %v, want 50m", remaining)
	}
	if got := migrationDelivery(t, restored, "billing"); !reflect.DeepEqual(got, []string{"orders.v1", "orders.v2"}) {
		t.Fatalf("restored billing delivery = %v, want dual versions", got)
	}
	list := restored.AdoptionList("orders.v2")
	if len(list) != 2 {
		t.Fatalf("restored adoption list length = %d, want 2", len(list))
	}
	if list[0].ConsumerID != "billing" || list[1].ConsumerID != "warehouse" {
		t.Fatalf("restored adoption order = %v, want billing then warehouse", list)
	}
	if list[1].State != impl.ConsumerBlocked || list[1].ReasonCode != "schema_mismatch" {
		t.Fatalf("restored blocked consumer = %+v", list[1])
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	m := newMigration()
	m.SetNow(migrationBaseTime)
	registerMigrationVersion(t, m, "orders.v2")
	openMigrationWindow(t, m, "orders.v2", time.Hour)
	if err := m.Restore([]byte(`{"versions":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	record, ok := m.VersionState("orders.v2")
	if !ok || record.State != impl.VersionDualWriting {
		t.Fatalf("version after malformed restore = %+v, want dual_writing", record)
	}
}
