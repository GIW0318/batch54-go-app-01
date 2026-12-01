package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidAggregate    = errors.New("invalid aggregate id")
	ErrInvalidLane         = errors.New("invalid lane id")
	ErrAggregateNotFound   = errors.New("aggregate not found")
	ErrAggregateArchived   = errors.New("aggregate archived")
	ErrStateConflict       = errors.New("migration state conflict")
	ErrMigrationInProgress = errors.New("migration in progress")
	ErrNoMigration         = errors.New("no migration session")
	ErrTicketNotFound      = errors.New("handoff ticket not found")
	ErrTicketLimit         = errors.New("handoff ticket limit reached")
	ErrTicketState         = errors.New("ticket state conflict")
	ErrTicketsPending      = errors.New("handoff tickets pending")
	ErrMigrationLimit      = errors.New("concurrent migration limit reached")
	ErrLaneLimit           = errors.New("lane limit reached")
	ErrBadSnapshot         = errors.New("malformed migration snapshot")
)

// Aggregate migration states.
const (
	AggregateStateShared    = "shared"
	AggregateStatePreparing = "preparing"
	AggregateStateDraining  = "draining"
	AggregateStateMigrated  = "migrated"
	AggregateStateArchived  = "archived"
)

// Lane states for one aggregate.
const (
	LaneStateAssignable = "assignable"
	LaneStateStopped    = "stopped"
	LaneStateHandedOver = "handed_over"
	LaneStateRetired    = "retired"
)

// Handoff ticket states.
const (
	TicketStateRegistered = "registered"
	TicketStateDelivered  = "delivered"
	TicketStateConfirmed  = "confirmed"
	TicketStateReturned   = "returned"
)

// Migration session states.
const (
	SessionStatePreparing  = "preparing"
	SessionStateDraining   = "draining"
	SessionStateMigrated   = "migrated"
	SessionStateRolledBack = "rolled_back"
)

// MigrationConfig carries the hard tops of the migration service.
type MigrationConfig struct {
	SharedLaneID            string
	MaxLanes                int
	MaxTicketsPerAggregate  int
	MaxConcurrentMigrations int
}

// AggregateRecord is the routing record of one aggregate.
type AggregateRecord struct {
	AggregateID string
	State       string
	LaneID      string
	TargetLane  string
	Seq         int64
	TicketCount int
	Archived    bool
	SessionID   string
}

// HandoffTicket is one in-flight event registered for handoff.
type HandoffTicket struct {
	AggregateID  string
	Seq          int64
	State        string
	RegisteredAt time.Time
	DeliveredAt  time.Time
	ConfirmedAt  time.Time
}

// MigrationSession is one aggregate migration from a source lane to a target lane.
type MigrationSession struct {
	SessionID   string
	AggregateID string
	SourceLane  string
	TargetLane  string
	State       string
	Tickets     int
	StartedAt   time.Time
	ClosedAt    time.Time
}

// AppendResult reports where an appended event landed.
type AppendResult struct {
	AggregateID string
	LaneID      string
	Seq         int64
}

// EventAggregateMigration moves one aggregate between lanes without duplicate numbering.
type EventAggregateMigration struct {
	cfg MigrationConfig
}

// NewEventAggregateMigration builds an empty migration service.
func NewEventAggregateMigration(cfg MigrationConfig) *EventAggregateMigration {
	return &EventAggregateMigration{cfg: cfg}
}

// Config returns the effective migration budgets.
func (m *EventAggregateMigration) Config() MigrationConfig {
	return m.cfg
}

// SetNow moves the service clock used for session and ticket timestamps.
func (m *EventAggregateMigration) SetNow(now time.Time) {
}

// AppendEvent appends the next event of an aggregate on its owning lane.
func (m *EventAggregateMigration) AppendEvent(aggregateID string) (AppendResult, error) {
	return AppendResult{}, errNotImplemented
}

// StartMigration freezes the source lane for the aggregate and opens a session.
func (m *EventAggregateMigration) StartMigration(aggregateID, targetLane string) (MigrationSession, error) {
	return MigrationSession{}, errNotImplemented
}

// RegisterTicket allocates the next reserved ticket number and registers a handoff ticket.
func (m *EventAggregateMigration) RegisterTicket(aggregateID string) (HandoffTicket, error) {
	return HandoffTicket{}, errNotImplemented
}

// DeliverTicket marks a registered ticket as delivered to the target lane.
func (m *EventAggregateMigration) DeliverTicket(aggregateID string, seq int64) (HandoffTicket, error) {
	return HandoffTicket{}, errNotImplemented
}

// ConfirmTicket marks a delivered ticket as confirmed by the target lane.
func (m *EventAggregateMigration) ConfirmTicket(aggregateID string, seq int64) (HandoffTicket, error) {
	return HandoffTicket{}, errNotImplemented
}

// Tickets lists the handoff tickets of an aggregate in ascending sequence.
func (m *EventAggregateMigration) Tickets(aggregateID string) []HandoffTicket {
	return nil
}

// Drain moves a preparing session to draining once every ticket is confirmed.
func (m *EventAggregateMigration) Drain(aggregateID string) (MigrationSession, error) {
	return MigrationSession{}, errNotImplemented
}

// TakeOver hands the aggregate over to the target lane after draining.
func (m *EventAggregateMigration) TakeOver(aggregateID string) (AggregateRecord, error) {
	return AggregateRecord{}, errNotImplemented
}

// Rollback returns the aggregate to its source lane and hands back unconfirmed tickets.
func (m *EventAggregateMigration) Rollback(aggregateID string) (AggregateRecord, error) {
	return AggregateRecord{}, errNotImplemented
}

// Owner reports the lane a read request resolves to for the aggregate.
func (m *EventAggregateMigration) Owner(aggregateID string) (string, error) {
	return "", errNotImplemented
}

// LaneState reports how the owning lane treats the aggregate.
func (m *EventAggregateMigration) LaneState(aggregateID string) (string, error) {
	return "", errNotImplemented
}

// ArchiveAggregate retires an aggregate that has no migration in flight.
func (m *EventAggregateMigration) ArchiveAggregate(aggregateID string) (AggregateRecord, error) {
	return AggregateRecord{}, errNotImplemented
}

// AggregateState returns a copy of the aggregate routing record.
func (m *EventAggregateMigration) AggregateState(aggregateID string) (AggregateRecord, bool) {
	return AggregateRecord{}, false
}

// Session returns a copy of the migration session of an aggregate.
func (m *EventAggregateMigration) Session(aggregateID string) (MigrationSession, bool) {
	return MigrationSession{}, false
}

// Snapshot serialises aggregates, sessions, tickets and lane reservations.
func (m *EventAggregateMigration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the migration service content with a snapshot payload.
func (m *EventAggregateMigration) Restore(data []byte) error {
	return errNotImplemented
}
