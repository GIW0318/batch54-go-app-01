package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-coord-08"
)

func newParkingLot() *impl.CoordCommandParkingLot {
	return impl.NewCoordCommandParkingLot(impl.ParkingConfig{MaxParkedPerEntity: 8, MaxParkedTotal: 32})
}

func lockedParkingLot(t *testing.T) *impl.CoordCommandParkingLot {
	t.Helper()
	l := newParkingLot()
	if _, err := l.LockEntity("order-1", "migrate", 5); err != nil {
		t.Fatalf("LockEntity(order-1) failed: %v", err)
	}
	return l
}

func writableParkingLot(t *testing.T) *impl.CoordCommandParkingLot {
	t.Helper()
	l := lockedParkingLot(t)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity(order-1) failed: %v", err)
	}
	return l
}

func mustSubmit(t *testing.T, l *impl.CoordCommandParkingLot, entityID, commandID, payload string, expectedVersion int) impl.ParkedCommand {
	t.Helper()
	command, err := l.Submit(entityID, commandID, "change_address", payload, expectedVersion)
	if err != nil {
		t.Fatalf("Submit(%s) failed: %v", commandID, err)
	}
	return command
}

func TestSubmitParksCommandsInReceiveOrder(t *testing.T) {
	l := lockedParkingLot(t)

	first := mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	if first.Status != impl.CommandParked {
		t.Fatalf("first command status = %q, want %q", first.Status, impl.CommandParked)
	}
	if first.Sequence != 1 {
		t.Fatalf("first command sequence = %d, want 1", first.Sequence)
	}
	second := mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)
	if second.Status != impl.CommandParked {
		t.Fatalf("second command status = %q, want %q", second.Status, impl.CommandParked)
	}
	if second.Sequence != 2 {
		t.Fatalf("second command sequence = %d, want 2", second.Sequence)
	}
	pending := l.Pending("order-1")
	if len(pending) != 2 {
		t.Fatalf("pending count = %d, want 2", len(pending))
	}
	if pending[0].CommandID != "cmd-1" || pending[1].CommandID != "cmd-2" {
		t.Fatalf("pending order = %q,%q, want cmd-1,cmd-2", pending[0].CommandID, pending[1].CommandID)
	}
}

func TestSubmitValidation(t *testing.T) {
	l := newParkingLot()
	if _, err := l.Submit("order-1", "cmd-1", "change_address", "addr", 1); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("Submit(unknown entity) error = %v, want ErrEntityNotFound", err)
	}

	held := lockedParkingLot(t)
	if _, err := held.Submit("order-1", "  ", "change_address", "addr", 5); !errors.Is(err, impl.ErrInvalidCommandID) {
		t.Fatalf("Submit(blank command) error = %v, want ErrInvalidCommandID", err)
	}
	if _, err := held.Submit("order-1", "cmd-1", "", "addr", 5); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("Submit(blank kind) error = %v, want ErrInvalidKind", err)
	}
	if _, err := held.Submit("order-1", "cmd-1", "change_address", "addr", 0); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("Submit(version zero) error = %v, want ErrInvalidVersion", err)
	}
	mustSubmit(t, held, "order-1", "cmd-1", "addr", 5)
	if _, err := held.Submit("order-1", "cmd-1", "change_address", "addr-2", 5); !errors.Is(err, impl.ErrCommandExists) {
		t.Fatalf("Submit(duplicate command) error = %v, want ErrCommandExists", err)
	}
}

func TestParkingLimitPerEntity(t *testing.T) {
	l := impl.NewCoordCommandParkingLot(impl.ParkingConfig{MaxParkedPerEntity: 2, MaxParkedTotal: 10})
	if _, err := l.LockEntity("order-1", "migrate", 5); err != nil {
		t.Fatalf("LockEntity(order-1) failed: %v", err)
	}
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)
	if _, err := l.Submit("order-1", "cmd-3", "change_address", "addr-C", 7); !errors.Is(err, impl.ErrParkingLimit) {
		t.Fatalf("third Submit error = %v, want ErrParkingLimit", err)
	}
	if got := len(l.Pending("order-1")); got != 2 {
		t.Fatalf("pending count = %d, want 2", got)
	}
}

func TestReleaseRequiresWritableEntity(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)

	if _, err := l.ReleaseNext("order-1"); !errors.Is(err, impl.ErrEntityHeld) {
		t.Fatalf("ReleaseNext(held entity) error = %v, want ErrEntityHeld", err)
	}
	command, ok := l.CommandState("order-1", "cmd-1")
	if !ok {
		t.Fatal("cmd-1 not found after refused release")
	}
	if command.Status != impl.CommandParked {
		t.Fatalf("cmd-1 status = %q, want %q", command.Status, impl.CommandParked)
	}
}

func TestReleaseExecutesHeadAndAdvancesVersion(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}

	first, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("first ReleaseNext failed: %v", err)
	}
	if first.CommandID != "cmd-1" || first.Status != impl.CommandExecuted {
		t.Fatalf("first released = %s/%q, want cmd-1/%q", first.CommandID, first.Status, impl.CommandExecuted)
	}
	entity, ok := l.EntityState("order-1")
	if !ok {
		t.Fatal("entity state missing after first release")
	}
	if entity.Version != 6 {
		t.Fatalf("entity version after first release = %d, want 6", entity.Version)
	}

	second, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("second ReleaseNext failed: %v", err)
	}
	if second.CommandID != "cmd-2" || second.Status != impl.CommandExecuted {
		t.Fatalf("second released = %s/%q, want cmd-2/%q", second.CommandID, second.Status, impl.CommandExecuted)
	}
	entity, _ = l.EntityState("order-1")
	if entity.Version != 7 {
		t.Fatalf("entity version after second release = %d, want 7", entity.Version)
	}
}

func TestVersionMismatchBlocksGroup(t *testing.T) {
	l := newParkingLot()
	if _, err := l.LockEntity("order-1", "migrate", 6); err != nil {
		t.Fatalf("LockEntity failed: %v", err)
	}
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}

	conflict, err := l.ReleaseNext("order-1")
	if !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("ReleaseNext(stale version) error = %v, want ErrVersionConflict", err)
	}
	if conflict.CommandID != "cmd-1" || conflict.Status != impl.CommandConflict {
		t.Fatalf("conflict command = %s/%q, want cmd-1/%q", conflict.CommandID, conflict.Status, impl.CommandConflict)
	}
	second, ok := l.CommandState("order-1", "cmd-2")
	if !ok {
		t.Fatal("cmd-2 missing after conflict")
	}
	if second.Status != impl.CommandParked {
		t.Fatalf("cmd-2 status = %q, want %q (must not jump the conflict)", second.Status, impl.CommandParked)
	}
	if _, err := l.ReleaseNext("order-1"); !errors.Is(err, impl.ErrGroupBlocked) {
		t.Fatalf("ReleaseNext(after conflict) error = %v, want ErrGroupBlocked", err)
	}
	second, _ = l.CommandState("order-1", "cmd-2")
	if second.Status != impl.CommandParked {
		t.Fatalf("cmd-2 status after blocked release = %q, want %q", second.Status, impl.CommandParked)
	}
}

func TestConflictCommandCannotBeCancelled(t *testing.T) {
	l := newParkingLot()
	if _, err := l.LockEntity("order-1", "migrate", 6); err != nil {
		t.Fatalf("LockEntity failed: %v", err)
	}
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}
	if _, err := l.ReleaseNext("order-1"); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("ReleaseNext(stale version) error = %v, want ErrVersionConflict", err)
	}

	if _, err := l.Cancel("order-1", "cmd-1"); !errors.Is(err, impl.ErrNotCancellable) {
		t.Fatalf("Cancel(conflict command) error = %v, want ErrNotCancellable", err)
	}
	command, _ := l.CommandState("order-1", "cmd-1")
	if command.Status != impl.CommandConflict {
		t.Fatalf("conflict command status = %q, want %q", command.Status, impl.CommandConflict)
	}
}

func TestCancelParkedCommandIsSkipped(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 5)
	if _, err := l.Cancel("order-1", "cmd-1"); err != nil {
		t.Fatalf("Cancel(cmd-1) failed: %v", err)
	}
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}

	released, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("ReleaseNext failed: %v", err)
	}
	if released.CommandID != "cmd-2" || released.Status != impl.CommandExecuted {
		t.Fatalf("released = %s/%q, want cmd-2/%q", released.CommandID, released.Status, impl.CommandExecuted)
	}
	cancelled, _ := l.CommandState("order-1", "cmd-1")
	if cancelled.Status != impl.CommandCancelled {
		t.Fatalf("cmd-1 status = %q, want %q", cancelled.Status, impl.CommandCancelled)
	}
}

func TestCancelExecutedRejected(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}
	if _, err := l.ReleaseNext("order-1"); err != nil {
		t.Fatalf("ReleaseNext failed: %v", err)
	}

	if _, err := l.Cancel("order-1", "cmd-1"); !errors.Is(err, impl.ErrNotCancellable) {
		t.Fatalf("Cancel(executed command) error = %v, want ErrNotCancellable", err)
	}
	command, _ := l.CommandState("order-1", "cmd-1")
	if command.Status != impl.CommandExecuted {
		t.Fatalf("executed command status = %q, want %q", command.Status, impl.CommandExecuted)
	}
}

func TestRestoreEntityHoldMatching(t *testing.T) {
	l := lockedParkingLot(t)

	if _, err := l.RestoreEntity("order-1", "lock"); !errors.Is(err, impl.ErrEntityNotHeld) {
		t.Fatalf("RestoreEntity(wrong reason) error = %v, want ErrEntityNotHeld", err)
	}
	entity, ok := l.EntityState("order-1")
	if !ok {
		t.Fatal("entity state missing after refused restore")
	}
	if entity.Status != impl.EntityMigrating {
		t.Fatalf("entity status = %q, want %q", entity.Status, impl.EntityMigrating)
	}

	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity(migrate) failed: %v", err)
	}
	entity, _ = l.EntityState("order-1")
	if entity.Status != impl.EntityWritable {
		t.Fatalf("entity status after restore = %q, want %q", entity.Status, impl.EntityWritable)
	}
	if entity.Version != 5 {
		t.Fatalf("entity version after restore = %d, want 5", entity.Version)
	}
}

func TestPendingOrderExcludesCancelled(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)
	mustSubmit(t, l, "order-1", "cmd-3", "addr-C", 6)
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}
	if _, err := l.ReleaseNext("order-1"); err != nil {
		t.Fatalf("ReleaseNext(cmd-1) failed: %v", err)
	}
	if _, err := l.Cancel("order-1", "cmd-2"); err != nil {
		t.Fatalf("Cancel(cmd-2) failed: %v", err)
	}

	pending := l.Pending("order-1")
	if len(pending) != 1 {
		t.Fatalf("pending count = %d, want 1", len(pending))
	}
	if pending[0].CommandID != "cmd-3" {
		t.Fatalf("pending head = %q, want cmd-3", pending[0].CommandID)
	}
	released, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("ReleaseNext(cmd-3) failed: %v", err)
	}
	if released.CommandID != "cmd-3" {
		t.Fatalf("released = %q, want cmd-3", released.CommandID)
	}
}

func TestSubmitWhileWritableIsReadyAndReleases(t *testing.T) {
	l := writableParkingLot(t)

	if _, err := l.ReleaseNext("order-1"); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("ReleaseNext(no pending) error = %v, want ErrNoPending", err)
	}
	command := mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	if command.Status != impl.CommandReady {
		t.Fatalf("command status = %q, want %q", command.Status, impl.CommandReady)
	}
	released, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("ReleaseNext failed: %v", err)
	}
	if released.Status != impl.CommandExecuted {
		t.Fatalf("released status = %q, want %q", released.Status, impl.CommandExecuted)
	}
}

func TestCloseParkingRejectsSubmit(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)

	if err := l.CloseParking(); err != nil {
		t.Fatalf("CloseParking failed: %v", err)
	}
	if got := l.ParkingState(); got != impl.ParkingClosed {
		t.Fatalf("parking state = %q, want %q", got, impl.ParkingClosed)
	}
	if _, err := l.Submit("order-1", "cmd-2", "change_address", "addr-B", 6); !errors.Is(err, impl.ErrParkingClosed) {
		t.Fatalf("Submit(closed parking) error = %v, want ErrParkingClosed", err)
	}
	if _, err := l.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("RestoreEntity failed: %v", err)
	}
	released, err := l.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("ReleaseNext after close failed: %v", err)
	}
	if released.CommandID != "cmd-1" {
		t.Fatalf("released = %q, want cmd-1", released.CommandID)
	}
}

func TestSnapshotRestoreParkingState(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)
	mustSubmit(t, l, "order-1", "cmd-2", "addr-B", 6)

	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newParkingLot()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending := restored.Pending("order-1")
	if len(pending) != 2 {
		t.Fatalf("restored pending count = %d, want 2", len(pending))
	}
	if pending[0].CommandID != "cmd-1" || pending[0].Sequence != 1 {
		t.Fatalf("restored first command = %s/%d, want cmd-1/1", pending[0].CommandID, pending[0].Sequence)
	}
	entity, ok := restored.EntityState("order-1")
	if !ok {
		t.Fatal("restored entity state missing")
	}
	if entity.Version != 5 || entity.Status != impl.EntityMigrating {
		t.Fatalf("restored entity = version %d status %q, want 5/migrating", entity.Version, entity.Status)
	}
	if _, err := restored.RestoreEntity("order-1", "migrate"); err != nil {
		t.Fatalf("restored RestoreEntity failed: %v", err)
	}
	released, err := restored.ReleaseNext("order-1")
	if err != nil {
		t.Fatalf("restored ReleaseNext failed: %v", err)
	}
	if released.CommandID != "cmd-1" {
		t.Fatalf("restored released = %q, want cmd-1", released.CommandID)
	}
}

func TestRestoreMalformedSnapshot(t *testing.T) {
	l := lockedParkingLot(t)
	mustSubmit(t, l, "order-1", "cmd-1", "addr-A", 5)

	if err := l.Restore([]byte(`{"entities":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	pending := l.Pending("order-1")
	if len(pending) != 1 {
		t.Fatalf("pending count after malformed restore = %d, want 1", len(pending))
	}
	entity, ok := l.EntityState("order-1")
	if !ok || entity.Version != 5 {
		t.Fatalf("entity after malformed restore = %+v, want version 5", entity)
	}
}
