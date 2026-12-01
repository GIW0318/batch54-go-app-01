package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-09"
)

var migrationBaseTime = time.Date(2026, 5, 12, 9, 30, 0, 0, time.UTC)

func newMigrationTestService(cfg impl.MigrationConfig) *impl.EventAggregateMigration {
	if cfg.SharedLaneID == "" {
		cfg.SharedLaneID = "shared"
	}
	if cfg.MaxLanes == 0 {
		cfg.MaxLanes = 8
	}
	if cfg.MaxTicketsPerAggregate == 0 {
		cfg.MaxTicketsPerAggregate = 10
	}
	if cfg.MaxConcurrentMigrations == 0 {
		cfg.MaxConcurrentMigrations = 4
	}
	svc := impl.NewEventAggregateMigration(cfg)
	svc.SetNow(migrationBaseTime)
	return svc
}

func mustAppendEvent(t *testing.T, svc *impl.EventAggregateMigration, aggregateID string, wantSeq int64) impl.AppendResult {
	t.Helper()
	result, err := svc.AppendEvent(aggregateID)
	if err != nil {
		t.Fatalf("AppendEvent(%q) failed: %v", aggregateID, err)
	}
	if result.Seq != wantSeq {
		t.Fatalf("AppendEvent(%q) seq = %d, want %d", aggregateID, result.Seq, wantSeq)
	}
	return result
}

func mustStartMigration(t *testing.T, svc *impl.EventAggregateMigration, aggregateID, targetLane string) impl.MigrationSession {
	t.Helper()
	session, err := svc.StartMigration(aggregateID, targetLane)
	if err != nil {
		t.Fatalf("StartMigration(%q,%q) failed: %v", aggregateID, targetLane, err)
	}
	return session
}

func mustRegisterTicket(t *testing.T, svc *impl.EventAggregateMigration, aggregateID string) impl.HandoffTicket {
	t.Helper()
	ticket, err := svc.RegisterTicket(aggregateID)
	if err != nil {
		t.Fatalf("RegisterTicket(%q) failed: %v", aggregateID, err)
	}
	return ticket
}

func mustConfirmTicket(t *testing.T, svc *impl.EventAggregateMigration, aggregateID string, seq int64) {
	t.Helper()
	if _, err := svc.DeliverTicket(aggregateID, seq); err != nil {
		t.Fatalf("DeliverTicket(%q,%d) failed: %v", aggregateID, seq, err)
	}
	if _, err := svc.ConfirmTicket(aggregateID, seq); err != nil {
		t.Fatalf("ConfirmTicket(%q,%d) failed: %v", aggregateID, seq, err)
	}
}

func mustAggregateRecord(t *testing.T, svc *impl.EventAggregateMigration, aggregateID string) impl.AggregateRecord {
	t.Helper()
	record, ok := svc.AggregateState(aggregateID)
	if !ok {
		t.Fatalf("AggregateState(%q) not found", aggregateID)
	}
	return record
}

func TestAppendAssignsPerAggregateSequence(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})

	first := mustAppendEvent(t, svc, "agg-1", 1)
	if first.LaneID != "shared" {
		t.Fatalf("append lane = %q, want shared", first.LaneID)
	}
	mustAppendEvent(t, svc, "agg-1", 2)
	mustAppendEvent(t, svc, "agg-2", 1)

	owner, err := svc.Owner("agg-1")
	if err != nil {
		t.Fatalf("Owner(agg-1) failed: %v", err)
	}
	if owner != "shared" {
		t.Fatalf("owner = %q, want shared", owner)
	}
	laneState, err := svc.LaneState("agg-1")
	if err != nil {
		t.Fatalf("LaneState(agg-1) failed: %v", err)
	}
	if laneState != impl.LaneStateAssignable {
		t.Fatalf("lane state = %q, want %q", laneState, impl.LaneStateAssignable)
	}
	if _, err := svc.AppendEvent("  "); !errors.Is(err, impl.ErrInvalidAggregate) {
		t.Fatalf("blank aggregate error = %v, want ErrInvalidAggregate", err)
	}
	if _, err := svc.Owner("missing"); !errors.Is(err, impl.ErrAggregateNotFound) {
		t.Fatalf("Owner(missing) error = %v, want ErrAggregateNotFound", err)
	}
}

func TestStartMigrationFreezesOldLane(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)

	session := mustStartMigration(t, svc, "agg-1", "lane-a")
	if session.State != impl.SessionStatePreparing {
		t.Fatalf("session state = %q, want %q", session.State, impl.SessionStatePreparing)
	}
	if session.SourceLane != "shared" || session.TargetLane != "lane-a" {
		t.Fatalf("session routes = %+v, want shared -> lane-a", session)
	}
	record := mustAggregateRecord(t, svc, "agg-1")
	if record.State != impl.AggregateStatePreparing {
		t.Fatalf("aggregate state = %q, want %q", record.State, impl.AggregateStatePreparing)
	}
	if record.LaneID != "shared" {
		t.Fatalf("aggregate lane during preparation = %q, want shared", record.LaneID)
	}
	if laneState, err := svc.LaneState("agg-1"); err != nil || laneState != impl.LaneStateStopped {
		t.Fatalf("lane state = %q,%v want %q", laneState, err, impl.LaneStateStopped)
	}
	if _, err := svc.AppendEvent("agg-1"); !errors.Is(err, impl.ErrMigrationInProgress) {
		t.Fatalf("append during migration error = %v, want ErrMigrationInProgress", err)
	}
	if _, err := svc.StartMigration("agg-1", "lane-b"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second start error = %v, want ErrStateConflict", err)
	}
	if owner, err := svc.Owner("agg-1"); err != nil || owner != "shared" {
		t.Fatalf("owner during preparation = %q,%v want shared", owner, err)
	}
}

func TestStartMigrationValidation(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)

	if _, err := svc.StartMigration("  ", "lane-a"); !errors.Is(err, impl.ErrInvalidAggregate) {
		t.Fatalf("blank aggregate error = %v, want ErrInvalidAggregate", err)
	}
	if _, err := svc.StartMigration("agg-1", "   "); !errors.Is(err, impl.ErrInvalidLane) {
		t.Fatalf("blank target lane error = %v, want ErrInvalidLane", err)
	}
	if _, err := svc.StartMigration("agg-1", "shared"); !errors.Is(err, impl.ErrInvalidLane) {
		t.Fatalf("same lane target error = %v, want ErrInvalidLane", err)
	}
	if _, err := svc.StartMigration("missing", "lane-a"); !errors.Is(err, impl.ErrAggregateNotFound) {
		t.Fatalf("unknown aggregate error = %v, want ErrAggregateNotFound", err)
	}
	mustStartMigration(t, svc, "agg-1", "lane-a")
}

func TestRegisterTicketRequiresMigration(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustAppendEvent(t, svc, "agg-1", 3)

	if _, err := svc.RegisterTicket("agg-1"); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("register on shared lane error = %v, want ErrNoMigration", err)
	}
	mustStartMigration(t, svc, "agg-1", "lane-a")
	first := mustRegisterTicket(t, svc, "agg-1")
	if first.Seq != 4 {
		t.Fatalf("first ticket seq = %d, want 4 (after last event seq 3)", first.Seq)
	}
	if first.State != impl.TicketStateRegistered {
		t.Fatalf("first ticket state = %q, want %q", first.State, impl.TicketStateRegistered)
	}
	second := mustRegisterTicket(t, svc, "agg-1")
	if second.Seq != 5 {
		t.Fatalf("second ticket seq = %d, want 5", second.Seq)
	}
	if _, err := svc.RegisterTicket("missing"); !errors.Is(err, impl.ErrAggregateNotFound) {
		t.Fatalf("unknown aggregate ticket error = %v, want ErrAggregateNotFound", err)
	}
	if got := mustAggregateRecord(t, svc, "agg-1").TicketCount; got != 2 {
		t.Fatalf("ticket count = %d, want 2", got)
	}
}

func TestRegisterTicketStaysMonotonicUnderLimit(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{MaxTicketsPerAggregate: 2})
	for seq := int64(1); seq <= 3; seq++ {
		mustAppendEvent(t, svc, "agg-1", seq)
	}
	mustStartMigration(t, svc, "agg-1", "lane-a")
	mustRegisterTicket(t, svc, "agg-1")
	last := mustRegisterTicket(t, svc, "agg-1")

	if _, err := svc.RegisterTicket("agg-1"); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("ticket beyond limit error = %v, want ErrTicketLimit", err)
	}
	tickets := svc.Tickets("agg-1")
	if len(tickets) != 2 || tickets[0].Seq >= tickets[1].Seq {
		t.Fatalf("tickets = %+v, want two tickets with increasing seq", tickets)
	}
	if tickets[1].Seq != last.Seq {
		t.Fatalf("last ticket seq = %d, want %d", tickets[1].Seq, last.Seq)
	}
	record := mustAggregateRecord(t, svc, "agg-1")
	if record.Seq != last.Seq {
		t.Fatalf("aggregate seq = %d, want %d after ticket block", record.Seq, last.Seq)
	}
	if _, err := svc.AppendEvent("agg-1"); !errors.Is(err, impl.ErrMigrationInProgress) {
		t.Fatalf("normal append during ticket block error = %v, want ErrMigrationInProgress", err)
	}
}

func TestDeliverAndConfirmTransitions(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	first := mustRegisterTicket(t, svc, "agg-1")
	second := mustRegisterTicket(t, svc, "agg-1")

	delivered, err := svc.DeliverTicket("agg-1", first.Seq)
	if err != nil {
		t.Fatalf("DeliverTicket(first) failed: %v", err)
	}
	if delivered.State != impl.TicketStateDelivered {
		t.Fatalf("delivered state = %q, want %q", delivered.State, impl.TicketStateDelivered)
	}
	if _, err := svc.DeliverTicket("agg-1", first.Seq); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("second deliver error = %v, want ErrTicketState", err)
	}
	if _, err := svc.ConfirmTicket("agg-1", second.Seq); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("confirm before deliver error = %v, want ErrTicketState", err)
	}
	if _, err := svc.ConfirmTicket("agg-1", first.Seq); err != nil {
		t.Fatalf("ConfirmTicket(first) failed: %v", err)
	}
	if _, err := svc.ConfirmTicket("agg-1", first.Seq); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("second confirm error = %v, want ErrTicketState", err)
	}
	if _, err := svc.DeliverTicket("agg-1", first.Seq); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("deliver confirmed error = %v, want ErrTicketState", err)
	}
	if _, err := svc.ConfirmTicket("agg-1", 99); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketNotFound", err)
	}
	tickets := svc.Tickets("agg-1")
	if len(tickets) != 2 || tickets[0].Seq != first.Seq || tickets[1].Seq != second.Seq {
		t.Fatalf("tickets = %+v, want seq %d then %d", tickets, first.Seq, second.Seq)
	}
	if tickets[0].State != impl.TicketStateConfirmed || tickets[1].State != impl.TicketStateRegistered {
		t.Fatalf("ticket states = %q,%q want confirmed,registered", tickets[0].State, tickets[1].State)
	}
}

func TestDrainRequiresConfirmedTickets(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	first := mustRegisterTicket(t, svc, "agg-1")
	second := mustRegisterTicket(t, svc, "agg-1")

	if _, err := svc.Drain("agg-1"); !errors.Is(err, impl.ErrTicketsPending) {
		t.Fatalf("drain with pending tickets error = %v, want ErrTicketsPending", err)
	}
	if state := mustAggregateRecord(t, svc, "agg-1").State; state != impl.AggregateStatePreparing {
		t.Fatalf("aggregate state after refused drain = %q, want preparing", state)
	}
	mustConfirmTicket(t, svc, "agg-1", first.Seq)
	if _, err := svc.Drain("agg-1"); !errors.Is(err, impl.ErrTicketsPending) {
		t.Fatalf("drain with one pending ticket error = %v, want ErrTicketsPending", err)
	}
	mustConfirmTicket(t, svc, "agg-1", second.Seq)
	session, err := svc.Drain("agg-1")
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if session.State != impl.SessionStateDraining {
		t.Fatalf("session state = %q, want %q", session.State, impl.SessionStateDraining)
	}
	if state := mustAggregateRecord(t, svc, "agg-1").State; state != impl.AggregateStateDraining {
		t.Fatalf("aggregate state = %q, want draining", state)
	}
	if _, err := svc.Drain("agg-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second drain error = %v, want ErrStateConflict", err)
	}
}

func TestTakeOverRequiresDrainedState(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	ticket := mustRegisterTicket(t, svc, "agg-1")
	mustConfirmTicket(t, svc, "agg-1", ticket.Seq)

	if _, err := svc.TakeOver("agg-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("takeover while preparing error = %v, want ErrStateConflict", err)
	}
	if _, err := svc.Drain("agg-1"); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	record, err := svc.TakeOver("agg-1")
	if err != nil {
		t.Fatalf("TakeOver failed: %v", err)
	}
	if record.State != impl.AggregateStateMigrated {
		t.Fatalf("aggregate state = %q, want migrated", record.State)
	}
	if _, err := svc.TakeOver("agg-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second takeover error = %v, want ErrStateConflict", err)
	}
}

func TestTakeOverContinuesSequenceOnNewLane(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustAppendEvent(t, svc, "agg-1", 3)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	first := mustRegisterTicket(t, svc, "agg-1")
	second := mustRegisterTicket(t, svc, "agg-1")
	mustConfirmTicket(t, svc, "agg-1", first.Seq)
	mustConfirmTicket(t, svc, "agg-1", second.Seq)
	if _, err := svc.Drain("agg-1"); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if _, err := svc.TakeOver("agg-1"); err != nil {
		t.Fatalf("TakeOver failed: %v", err)
	}

	owner, err := svc.Owner("agg-1")
	if err != nil || owner != "lane-a" {
		t.Fatalf("owner after takeover = %q,%v want lane-a", owner, err)
	}
	appended := mustAppendEvent(t, svc, "agg-1", second.Seq+1)
	if appended.LaneID != "lane-a" {
		t.Fatalf("append lane after takeover = %q, want lane-a", appended.LaneID)
	}
	tickets := svc.Tickets("agg-1")
	if len(tickets) != 2 {
		t.Fatalf("tickets after takeover = %+v, want 2 confirmed tickets", tickets)
	}
	for _, ticket := range tickets {
		if ticket.State != impl.TicketStateConfirmed {
			t.Fatalf("ticket %d state = %q, want confirmed and not resent", ticket.Seq, ticket.State)
		}
	}
	mustAppendEvent(t, svc, "agg-1", second.Seq+2)
}

func TestOwnerReadStaysOnOldLaneUntilTakeOver(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	ticket := mustRegisterTicket(t, svc, "agg-1")
	mustConfirmTicket(t, svc, "agg-1", ticket.Seq)

	if owner, err := svc.Owner("agg-1"); err != nil || owner != "shared" {
		t.Fatalf("owner before drain = %q,%v want shared", owner, err)
	}
	if _, err := svc.Drain("agg-1"); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if owner, err := svc.Owner("agg-1"); err != nil || owner != "shared" {
		t.Fatalf("owner after drain = %q,%v want shared", owner, err)
	}
	if laneState, err := svc.LaneState("agg-1"); err != nil || laneState != impl.LaneStateStopped {
		t.Fatalf("lane state after drain = %q,%v want stopped", laneState, err)
	}
	if _, err := svc.TakeOver("agg-1"); err != nil {
		t.Fatalf("TakeOver failed: %v", err)
	}
	if laneState, err := svc.LaneState("agg-1"); err != nil || laneState != impl.LaneStateHandedOver {
		t.Fatalf("lane state after takeover = %q,%v want handed_over", laneState, err)
	}
}

func TestRollbackReturnsTicketsInOrderAndResumes(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	for seq := int64(1); seq <= 3; seq++ {
		mustAppendEvent(t, svc, "agg-1", seq)
	}
	mustStartMigration(t, svc, "agg-1", "lane-a")
	first := mustRegisterTicket(t, svc, "agg-1")
	second := mustRegisterTicket(t, svc, "agg-1")
	third := mustRegisterTicket(t, svc, "agg-1")
	mustConfirmTicket(t, svc, "agg-1", first.Seq)
	mustConfirmTicket(t, svc, "agg-1", second.Seq)

	record, err := svc.Rollback("agg-1")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if record.State != impl.AggregateStateShared {
		t.Fatalf("aggregate state after rollback = %q, want shared", record.State)
	}
	if record.LaneID != "shared" {
		t.Fatalf("aggregate lane after rollback = %q, want shared", record.LaneID)
	}
	tickets := svc.Tickets("agg-1")
	if len(tickets) != 3 {
		t.Fatalf("tickets after rollback = %+v, want 3", tickets)
	}
	for i, ticket := range tickets {
		want := impl.TicketStateConfirmed
		if i == 2 {
			want = impl.TicketStateReturned
		}
		if ticket.State != want {
			t.Fatalf("ticket seq %d state = %q, want %q", ticket.Seq, ticket.State, want)
		}
	}
	appended := mustAppendEvent(t, svc, "agg-1", third.Seq+1)
	if appended.LaneID != "shared" {
		t.Fatalf("append lane after rollback = %q, want shared", appended.LaneID)
	}
	if laneState, err := svc.LaneState("agg-1"); err != nil || laneState != impl.LaneStateAssignable {
		t.Fatalf("lane state after rollback = %q,%v want assignable", laneState, err)
	}
}

func TestRollbackRejectedAfterTakeOver(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	if _, err := svc.Rollback("agg-1"); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("rollback without session error = %v, want ErrNoMigration", err)
	}
	mustStartMigration(t, svc, "agg-1", "lane-a")
	if _, err := svc.Drain("agg-1"); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if _, err := svc.TakeOver("agg-1"); err != nil {
		t.Fatalf("TakeOver failed: %v", err)
	}
	if _, err := svc.Rollback("agg-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("rollback after takeover error = %v, want ErrStateConflict", err)
	}
	if state := mustAggregateRecord(t, svc, "agg-1").State; state != impl.AggregateStateMigrated {
		t.Fatalf("aggregate state after refused rollback = %q, want migrated", state)
	}
}

func TestMigrationAndLaneLimits(t *testing.T) {
	limited := newMigrationTestService(impl.MigrationConfig{MaxConcurrentMigrations: 1})
	mustAppendEvent(t, limited, "agg-1", 1)
	mustAppendEvent(t, limited, "agg-2", 1)
	mustStartMigration(t, limited, "agg-1", "lane-a")
	if _, err := limited.StartMigration("agg-2", "lane-b"); !errors.Is(err, impl.ErrMigrationLimit) {
		t.Fatalf("second concurrent migration error = %v, want ErrMigrationLimit", err)
	}

	lanes := newMigrationTestService(impl.MigrationConfig{MaxLanes: 2})
	mustAppendEvent(t, lanes, "agg-1", 1)
	mustAppendEvent(t, lanes, "agg-2", 1)
	mustStartMigration(t, lanes, "agg-1", "lane-a")
	if _, err := lanes.StartMigration("agg-2", "lane-b"); !errors.Is(err, impl.ErrLaneLimit) {
		t.Fatalf("migration beyond lane limit error = %v, want ErrLaneLimit", err)
	}
}

func TestSnapshotRestoreKeepsSessionAndTickets(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)
	mustAppendEvent(t, svc, "agg-1", 2)
	mustStartMigration(t, svc, "agg-1", "lane-a")
	ticket := mustRegisterTicket(t, svc, "agg-1")
	mustConfirmTicket(t, svc, "agg-1", ticket.Seq)

	data, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMigrationTestService(impl.MigrationConfig{})
	restored.SetNow(migrationBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record := mustAggregateRecord(t, restored, "agg-1")
	if record.State != impl.AggregateStatePreparing || record.LaneID != "shared" || record.TargetLane != "lane-a" {
		t.Fatalf("restored record = %+v, want preparing on shared towards lane-a", record)
	}
	tickets := restored.Tickets("agg-1")
	if len(tickets) != 1 || tickets[0].State != impl.TicketStateConfirmed {
		t.Fatalf("restored tickets = %+v, want one confirmed", tickets)
	}
	if _, err := restored.Drain("agg-1"); err != nil {
		t.Fatalf("restored Drain failed: %v", err)
	}
	if _, err := restored.TakeOver("agg-1"); err != nil {
		t.Fatalf("restored TakeOver failed: %v", err)
	}
	appended := mustAppendEvent(t, restored, "agg-1", ticket.Seq+1)
	if appended.LaneID != "lane-a" {
		t.Fatalf("restored append lane = %q, want lane-a", appended.LaneID)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	svc := newMigrationTestService(impl.MigrationConfig{})
	mustAppendEvent(t, svc, "agg-1", 1)

	if err := svc.Restore([]byte(`{"aggregates":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore malformed error = %v, want ErrBadSnapshot", err)
	}
	record := mustAggregateRecord(t, svc, "agg-1")
	if record.State != impl.AggregateStateShared || record.Seq != 1 {
		t.Fatalf("record after malformed restore = %+v, want shared seq 1", record)
	}
	mustAppendEvent(t, svc, "agg-1", 2)
}
