package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	defaultSharedLaneID            = "shared"
	defaultMaxLanes                = 8
	defaultMaxTicketsPerAggregate  = 10
	defaultMaxConcurrentMigrations = 4
	migrationSnapshotVersion       = 1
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

type aggregateData struct {
	record  AggregateRecord
	tickets map[int64]HandoffTicket
}

// EventAggregateMigration moves one aggregate between lanes without duplicate numbering.
type EventAggregateMigration struct {
	mu sync.RWMutex

	cfg         MigrationConfig
	now         time.Time
	aggregates  map[string]*aggregateData
	sessions    map[string]MigrationSession
	lanes       map[string]struct{}
	nextSession int64
}

type snapshotAggregate struct {
	Record  AggregateRecord `json:"record"`
	Tickets []HandoffTicket `json:"tickets"`
}

type migrationSnapshot struct {
	Version       int                 `json:"version"`
	NextSessionID int64               `json:"next_session_id"`
	Lanes         []string            `json:"lanes"`
	Aggregates    []snapshotAggregate `json:"aggregates"`
	Sessions      []MigrationSession  `json:"sessions"`
}

// NewEventAggregateMigration builds an empty migration service.
func NewEventAggregateMigration(cfg MigrationConfig) *EventAggregateMigration {
	cfg = normalizeConfig(cfg)
	m := &EventAggregateMigration{
		cfg:         cfg,
		aggregates:  make(map[string]*aggregateData),
		sessions:    make(map[string]MigrationSession),
		lanes:       make(map[string]struct{}),
		nextSession: 1,
	}
	m.lanes[cfg.SharedLaneID] = struct{}{}
	return m
}

func normalizeConfig(cfg MigrationConfig) MigrationConfig {
	if strings.TrimSpace(cfg.SharedLaneID) == "" {
		cfg.SharedLaneID = defaultSharedLaneID
	}
	if cfg.MaxLanes <= 0 {
		cfg.MaxLanes = defaultMaxLanes
	}
	if cfg.MaxTicketsPerAggregate <= 0 {
		cfg.MaxTicketsPerAggregate = defaultMaxTicketsPerAggregate
	}
	if cfg.MaxConcurrentMigrations <= 0 {
		cfg.MaxConcurrentMigrations = defaultMaxConcurrentMigrations
	}
	return cfg
}

// Config returns the effective migration budgets.
func (m *EventAggregateMigration) Config() MigrationConfig {
	return m.cfg
}

// SetNow moves the service clock used for session and ticket timestamps.
func (m *EventAggregateMigration) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func (m *EventAggregateMigration) currentTime() time.Time {
	if m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

// AppendEvent appends the next event of an aggregate on its owning lane.
func (m *EventAggregateMigration) AppendEvent(aggregateID string) (AppendResult, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return AppendResult{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		data = &aggregateData{
			record: AggregateRecord{
				AggregateID: aggregateID,
				State:       AggregateStateShared,
				LaneID:      m.cfg.SharedLaneID,
			},
			tickets: make(map[int64]HandoffTicket),
		}
		m.aggregates[aggregateID] = data
	}
	if data.record.Archived || data.record.State == AggregateStateArchived {
		return AppendResult{}, ErrAggregateArchived
	}
	if data.record.State == AggregateStatePreparing || data.record.State == AggregateStateDraining {
		return AppendResult{}, ErrMigrationInProgress
	}

	data.record.Seq++
	return AppendResult{
		AggregateID: aggregateID,
		LaneID:      data.record.LaneID,
		Seq:         data.record.Seq,
	}, nil
}

// StartMigration freezes the source lane for the aggregate and opens a session.
func (m *EventAggregateMigration) StartMigration(aggregateID, targetLane string) (MigrationSession, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return MigrationSession{}, ErrInvalidAggregate
	}
	if strings.TrimSpace(targetLane) == "" {
		return MigrationSession{}, ErrInvalidLane
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return MigrationSession{}, ErrAggregateNotFound
	}
	if data.record.Archived || data.record.State != AggregateStateShared {
		return MigrationSession{}, ErrStateConflict
	}
	if targetLane == data.record.LaneID {
		return MigrationSession{}, ErrInvalidLane
	}

	active := 0
	for _, session := range m.sessions {
		if session.State == SessionStatePreparing || session.State == SessionStateDraining {
			active++
		}
	}
	if active >= m.cfg.MaxConcurrentMigrations {
		return MigrationSession{}, ErrMigrationLimit
	}
	if _, known := m.lanes[targetLane]; !known && len(m.lanes) >= m.cfg.MaxLanes {
		return MigrationSession{}, ErrLaneLimit
	}

	m.lanes[targetLane] = struct{}{}
	now := m.currentTime()
	session := MigrationSession{
		SessionID:   fmt.Sprintf("migration-%d", m.nextSession),
		AggregateID: aggregateID,
		SourceLane:  data.record.LaneID,
		TargetLane:  targetLane,
		State:       SessionStatePreparing,
		StartedAt:   now,
	}
	m.nextSession++

	data.record.State = AggregateStatePreparing
	data.record.TargetLane = targetLane
	data.record.SessionID = session.SessionID
	m.sessions[aggregateID] = session
	return session, nil
}

// RegisterTicket allocates the next reserved ticket number and registers a handoff ticket.
func (m *EventAggregateMigration) RegisterTicket(aggregateID string) (HandoffTicket, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return HandoffTicket{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return HandoffTicket{}, ErrAggregateNotFound
	}
	session, ok := m.sessions[aggregateID]
	if !ok || session.State != SessionStatePreparing || data.record.State != AggregateStatePreparing {
		return HandoffTicket{}, ErrNoMigration
	}
	if m.pendingTickets(data) >= m.cfg.MaxTicketsPerAggregate {
		return HandoffTicket{}, ErrTicketLimit
	}

	data.record.Seq++
	ticket := HandoffTicket{
		AggregateID:  aggregateID,
		Seq:          data.record.Seq,
		State:        TicketStateRegistered,
		RegisteredAt: m.currentTime(),
	}
	data.tickets[ticket.Seq] = ticket
	data.record.TicketCount = len(data.tickets)
	session.Tickets++
	m.sessions[aggregateID] = session
	return ticket, nil
}

func (m *EventAggregateMigration) pendingTickets(data *aggregateData) int {
	pending := 0
	for _, ticket := range data.tickets {
		if ticket.State == TicketStateRegistered || ticket.State == TicketStateDelivered {
			pending++
		}
	}
	return pending
}

func (m *EventAggregateMigration) activeSession(data *aggregateData) (MigrationSession, bool) {
	session, ok := m.sessions[data.record.AggregateID]
	if !ok {
		return MigrationSession{}, false
	}
	if session.State != SessionStatePreparing && session.State != SessionStateDraining {
		return MigrationSession{}, false
	}
	return session, true
}

// DeliverTicket marks a registered ticket as delivered to the target lane.
func (m *EventAggregateMigration) DeliverTicket(aggregateID string, seq int64) (HandoffTicket, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return HandoffTicket{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return HandoffTicket{}, ErrAggregateNotFound
	}
	ticket, ok := data.tickets[seq]
	if !ok {
		return HandoffTicket{}, ErrTicketNotFound
	}
	if ticket.State != TicketStateRegistered {
		return HandoffTicket{}, ErrTicketState
	}
	if _, ok := m.activeSession(data); !ok {
		return HandoffTicket{}, ErrNoMigration
	}

	ticket.State = TicketStateDelivered
	ticket.DeliveredAt = m.currentTime()
	data.tickets[seq] = ticket
	return ticket, nil
}

// ConfirmTicket marks a delivered ticket as confirmed by the target lane.
func (m *EventAggregateMigration) ConfirmTicket(aggregateID string, seq int64) (HandoffTicket, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return HandoffTicket{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return HandoffTicket{}, ErrAggregateNotFound
	}
	ticket, ok := data.tickets[seq]
	if !ok {
		return HandoffTicket{}, ErrTicketNotFound
	}
	if ticket.State != TicketStateDelivered {
		return HandoffTicket{}, ErrTicketState
	}
	if _, ok := m.activeSession(data); !ok {
		return HandoffTicket{}, ErrNoMigration
	}

	ticket.State = TicketStateConfirmed
	ticket.ConfirmedAt = m.currentTime()
	data.tickets[seq] = ticket
	return ticket, nil
}

// Tickets lists the handoff tickets of an aggregate in ascending sequence.
func (m *EventAggregateMigration) Tickets(aggregateID string) []HandoffTicket {
	if strings.TrimSpace(aggregateID) == "" {
		return nil
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.aggregates[aggregateID]
	if !ok || len(data.tickets) == 0 {
		return nil
	}
	seqs := make([]int64, 0, len(data.tickets))
	for seq := range data.tickets {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })

	tickets := make([]HandoffTicket, 0, len(seqs))
	for _, seq := range seqs {
		tickets = append(tickets, data.tickets[seq])
	}
	return tickets
}

// Drain moves a preparing session to draining once every ticket is confirmed.
func (m *EventAggregateMigration) Drain(aggregateID string) (MigrationSession, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return MigrationSession{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return MigrationSession{}, ErrAggregateNotFound
	}
	session, ok := m.sessions[aggregateID]
	if !ok {
		return MigrationSession{}, ErrNoMigration
	}
	if session.State != SessionStatePreparing || data.record.State != AggregateStatePreparing {
		return MigrationSession{}, ErrStateConflict
	}
	if m.pendingTickets(data) != 0 {
		return MigrationSession{}, ErrTicketsPending
	}

	session.State = SessionStateDraining
	data.record.State = AggregateStateDraining
	m.sessions[aggregateID] = session
	return session, nil
}

// TakeOver hands the aggregate over to the target lane after draining.
func (m *EventAggregateMigration) TakeOver(aggregateID string) (AggregateRecord, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return AggregateRecord{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return AggregateRecord{}, ErrAggregateNotFound
	}
	session, ok := m.sessions[aggregateID]
	if !ok {
		return AggregateRecord{}, ErrNoMigration
	}
	if session.State != SessionStateDraining || data.record.State != AggregateStateDraining {
		return AggregateRecord{}, ErrStateConflict
	}
	if m.pendingTickets(data) != 0 {
		return AggregateRecord{}, ErrTicketsPending
	}

	data.record.State = AggregateStateMigrated
	data.record.LaneID = session.TargetLane
	data.record.TargetLane = session.TargetLane
	session.State = SessionStateMigrated
	session.ClosedAt = m.currentTime()
	m.sessions[aggregateID] = session
	return data.record, nil
}

// Rollback returns the aggregate to its source lane and hands back unconfirmed tickets.
func (m *EventAggregateMigration) Rollback(aggregateID string) (AggregateRecord, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return AggregateRecord{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return AggregateRecord{}, ErrAggregateNotFound
	}
	session, ok := m.sessions[aggregateID]
	if !ok {
		return AggregateRecord{}, ErrNoMigration
	}
	if session.State != SessionStatePreparing && session.State != SessionStateDraining {
		return AggregateRecord{}, ErrStateConflict
	}

	seqs := make([]int64, 0, len(data.tickets))
	for seq, ticket := range data.tickets {
		if ticket.State == TicketStateRegistered || ticket.State == TicketStateDelivered {
			seqs = append(seqs, seq)
		}
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	for _, seq := range seqs {
		ticket := data.tickets[seq]
		ticket.State = TicketStateReturned
		data.tickets[seq] = ticket
	}

	session.State = SessionStateRolledBack
	session.ClosedAt = m.currentTime()
	m.sessions[aggregateID] = session

	data.record.State = AggregateStateShared
	data.record.LaneID = m.cfg.SharedLaneID
	data.record.TargetLane = ""
	return data.record, nil
}

// Owner reports the lane a read request resolves to for the aggregate.
func (m *EventAggregateMigration) Owner(aggregateID string) (string, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return "", ErrInvalidAggregate
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return "", ErrAggregateNotFound
	}
	return data.record.LaneID, nil
}

// LaneState reports how the owning lane treats the aggregate.
func (m *EventAggregateMigration) LaneState(aggregateID string) (string, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return "", ErrInvalidAggregate
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return "", ErrAggregateNotFound
	}
	switch data.record.State {
	case AggregateStateArchived:
		return LaneStateRetired, nil
	case AggregateStateMigrated:
		return LaneStateHandedOver, nil
	case AggregateStatePreparing, AggregateStateDraining:
		return LaneStateStopped, nil
	default:
		return LaneStateAssignable, nil
	}
}

// ArchiveAggregate retires an aggregate that has no migration in flight.
func (m *EventAggregateMigration) ArchiveAggregate(aggregateID string) (AggregateRecord, error) {
	if strings.TrimSpace(aggregateID) == "" {
		return AggregateRecord{}, ErrInvalidAggregate
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return AggregateRecord{}, ErrAggregateNotFound
	}
	if data.record.Archived || data.record.State == AggregateStateArchived {
		return AggregateRecord{}, ErrAggregateArchived
	}
	if data.record.State == AggregateStatePreparing || data.record.State == AggregateStateDraining {
		return AggregateRecord{}, ErrMigrationInProgress
	}
	if session, ok := m.sessions[aggregateID]; ok &&
		(session.State == SessionStatePreparing || session.State == SessionStateDraining) {
		return AggregateRecord{}, ErrMigrationInProgress
	}

	data.record.Archived = true
	data.record.State = AggregateStateArchived
	return data.record, nil
}

// AggregateState returns a copy of the aggregate routing record.
func (m *EventAggregateMigration) AggregateState(aggregateID string) (AggregateRecord, bool) {
	if strings.TrimSpace(aggregateID) == "" {
		return AggregateRecord{}, false
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.aggregates[aggregateID]
	if !ok {
		return AggregateRecord{}, false
	}
	return data.record, true
}

// Session returns a copy of the migration session of an aggregate.
func (m *EventAggregateMigration) Session(aggregateID string) (MigrationSession, bool) {
	if strings.TrimSpace(aggregateID) == "" {
		return MigrationSession{}, false
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	session, ok := m.sessions[aggregateID]
	return session, ok
}

// Snapshot serialises aggregates, sessions, tickets and lane reservations.
func (m *EventAggregateMigration) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	lanes := make([]string, 0, len(m.lanes))
	for lane := range m.lanes {
		lanes = append(lanes, lane)
	}
	sort.Strings(lanes)

	aggregateIDs := make([]string, 0, len(m.aggregates))
	for aggregateID := range m.aggregates {
		aggregateIDs = append(aggregateIDs, aggregateID)
	}
	sort.Strings(aggregateIDs)

	aggregates := make([]snapshotAggregate, 0, len(aggregateIDs))
	for _, aggregateID := range aggregateIDs {
		data := m.aggregates[aggregateID]
		seqs := make([]int64, 0, len(data.tickets))
		for seq := range data.tickets {
			seqs = append(seqs, seq)
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		tickets := make([]HandoffTicket, 0, len(seqs))
		for _, seq := range seqs {
			tickets = append(tickets, data.tickets[seq])
		}
		aggregates = append(aggregates, snapshotAggregate{Record: data.record, Tickets: tickets})
	}

	sessionIDs := make([]string, 0, len(m.sessions))
	for aggregateID := range m.sessions {
		sessionIDs = append(sessionIDs, aggregateID)
	}
	sort.Strings(sessionIDs)
	sessions := make([]MigrationSession, 0, len(sessionIDs))
	for _, aggregateID := range sessionIDs {
		sessions = append(sessions, m.sessions[aggregateID])
	}

	payload := migrationSnapshot{
		Version:       migrationSnapshotVersion,
		NextSessionID: m.nextSession,
		Lanes:         lanes,
		Aggregates:    aggregates,
		Sessions:      sessions,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the migration service content with a snapshot payload.
func (m *EventAggregateMigration) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	aggregates, sessions, lanes, err := m.validateSnapshot(payload)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.aggregates = aggregates
	m.sessions = sessions
	m.lanes = lanes
	m.nextSession = payload.NextSessionID
	return nil
}

func decodeSnapshot(data []byte) (migrationSnapshot, error) {
	var payload migrationSnapshot
	if len(bytes.TrimSpace(data)) == 0 {
		return payload, errors.New("empty snapshot")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return payload, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return payload, errors.New("multiple snapshot payloads")
		}
		return payload, err
	}
	if payload.Version != migrationSnapshotVersion {
		return payload, fmt.Errorf("unsupported snapshot version %d", payload.Version)
	}
	if payload.NextSessionID <= 0 {
		return payload, errors.New("invalid next session id")
	}
	return payload, nil
}

func (m *EventAggregateMigration) validateSnapshot(payload migrationSnapshot) (map[string]*aggregateData, map[string]MigrationSession, map[string]struct{}, error) {
	lanes := make(map[string]struct{}, len(payload.Lanes))
	for _, lane := range payload.Lanes {
		if strings.TrimSpace(lane) == "" {
			return nil, nil, nil, errors.New("blank lane in snapshot")
		}
		if _, exists := lanes[lane]; exists {
			return nil, nil, nil, fmt.Errorf("duplicate lane %q", lane)
		}
		lanes[lane] = struct{}{}
	}
	if _, ok := lanes[m.cfg.SharedLaneID]; !ok {
		return nil, nil, nil, errors.New("shared lane missing from snapshot")
	}
	if len(lanes) > m.cfg.MaxLanes {
		return nil, nil, nil, errors.New("snapshot exceeds lane limit")
	}

	aggregates := make(map[string]*aggregateData, len(payload.Aggregates))
	activeSessions := 0
	for _, item := range payload.Aggregates {
		record := item.Record
		if strings.TrimSpace(record.AggregateID) == "" {
			return nil, nil, nil, errors.New("blank aggregate id in snapshot")
		}
		if _, exists := aggregates[record.AggregateID]; exists {
			return nil, nil, nil, fmt.Errorf("duplicate aggregate %q", record.AggregateID)
		}
		if !validAggregateState(record.State) {
			return nil, nil, nil, fmt.Errorf("invalid aggregate state %q", record.State)
		}
		if record.Archived != (record.State == AggregateStateArchived) {
			return nil, nil, nil, fmt.Errorf("inconsistent archived state for %q", record.AggregateID)
		}
		if _, ok := lanes[record.LaneID]; !ok {
			return nil, nil, nil, fmt.Errorf("unknown lane %q", record.LaneID)
		}
		if record.TargetLane != "" {
			if _, ok := lanes[record.TargetLane]; !ok {
				return nil, nil, nil, fmt.Errorf("unknown target lane %q", record.TargetLane)
			}
		}
		if record.Seq < 0 {
			return nil, nil, nil, fmt.Errorf("negative sequence for %q", record.AggregateID)
		}
		if record.TicketCount < 0 || record.TicketCount != len(item.Tickets) {
			return nil, nil, nil, fmt.Errorf("ticket count mismatch for %q", record.AggregateID)
		}

		data := &aggregateData{
			record:  record,
			tickets: make(map[int64]HandoffTicket, len(item.Tickets)),
		}
		pending := 0
		for _, ticket := range item.Tickets {
			if ticket.AggregateID != record.AggregateID {
				return nil, nil, nil, fmt.Errorf("ticket aggregate mismatch for %q", record.AggregateID)
			}
			if ticket.Seq <= 0 || ticket.Seq > record.Seq {
				return nil, nil, nil, fmt.Errorf("ticket sequence out of range for %q", record.AggregateID)
			}
			if !validTicketState(ticket.State) {
				return nil, nil, nil, fmt.Errorf("invalid ticket state %q", ticket.State)
			}
			if _, exists := data.tickets[ticket.Seq]; exists {
				return nil, nil, nil, fmt.Errorf("duplicate ticket %d for %q", ticket.Seq, record.AggregateID)
			}
			if ticket.State == TicketStateRegistered || ticket.State == TicketStateDelivered {
				pending++
			}
			data.tickets[ticket.Seq] = ticket
		}
		if pending > m.cfg.MaxTicketsPerAggregate {
			return nil, nil, nil, fmt.Errorf("snapshot exceeds ticket limit for %q", record.AggregateID)
		}
		aggregates[record.AggregateID] = data
	}

	sessions := make(map[string]MigrationSession, len(payload.Sessions))
	for _, session := range payload.Sessions {
		if strings.TrimSpace(session.SessionID) == "" {
			return nil, nil, nil, errors.New("blank session id in snapshot")
		}
		if _, exists := sessions[session.AggregateID]; exists {
			return nil, nil, nil, fmt.Errorf("duplicate session for %q", session.AggregateID)
		}
		data, ok := aggregates[session.AggregateID]
		if !ok {
			return nil, nil, nil, fmt.Errorf("session for unknown aggregate %q", session.AggregateID)
		}
		if !validSessionState(session.State) {
			return nil, nil, nil, fmt.Errorf("invalid session state %q", session.State)
		}
		if _, ok := lanes[session.SourceLane]; !ok {
			return nil, nil, nil, fmt.Errorf("unknown source lane %q", session.SourceLane)
		}
		if _, ok := lanes[session.TargetLane]; !ok {
			return nil, nil, nil, fmt.Errorf("unknown target lane %q", session.TargetLane)
		}
		if err := validateSessionRecord(session, data.record); err != nil {
			return nil, nil, nil, err
		}
		if session.State == SessionStatePreparing || session.State == SessionStateDraining {
			activeSessions++
		}
		sessions[session.AggregateID] = session
	}
	if activeSessions > m.cfg.MaxConcurrentMigrations {
		return nil, nil, nil, errors.New("snapshot exceeds concurrent migration limit")
	}

	for aggregateID, data := range aggregates {
		switch data.record.State {
		case AggregateStatePreparing, AggregateStateDraining:
			session, ok := sessions[aggregateID]
			if !ok {
				return nil, nil, nil, fmt.Errorf("missing active session for %q", aggregateID)
			}
			if data.record.SessionID != session.SessionID {
				return nil, nil, nil, fmt.Errorf("session id mismatch for %q", aggregateID)
			}
		case AggregateStateMigrated:
			session, ok := sessions[aggregateID]
			if !ok || session.State != SessionStateMigrated {
				return nil, nil, nil, fmt.Errorf("missing migrated session for %q", aggregateID)
			}
			if data.record.SessionID != session.SessionID {
				return nil, nil, nil, fmt.Errorf("session id mismatch for %q", aggregateID)
			}
		}
	}

	return aggregates, sessions, lanes, nil
}

func validateSessionRecord(session MigrationSession, record AggregateRecord) error {
	switch session.State {
	case SessionStatePreparing:
		if record.State != AggregateStatePreparing {
			return fmt.Errorf("preparing session has aggregate state %q", record.State)
		}
	case SessionStateDraining:
		if record.State != AggregateStateDraining {
			return fmt.Errorf("draining session has aggregate state %q", record.State)
		}
	case SessionStateMigrated:
		if record.State != AggregateStateMigrated && record.State != AggregateStateArchived {
			return fmt.Errorf("migrated session has aggregate state %q", record.State)
		}
	case SessionStateRolledBack:
		if record.State != AggregateStateShared && record.State != AggregateStateArchived {
			return fmt.Errorf("rolled-back session has aggregate state %q", record.State)
		}
	}
	if session.State == SessionStatePreparing || session.State == SessionStateDraining {
		if record.LaneID != session.SourceLane || record.TargetLane != session.TargetLane {
			return fmt.Errorf("session routes do not match aggregate %q", record.AggregateID)
		}
	}
	if session.State == SessionStateMigrated && record.LaneID != session.TargetLane {
		return fmt.Errorf("migrated aggregate is not on target lane %q", record.AggregateID)
	}
	return nil
}

func validAggregateState(state string) bool {
	switch state {
	case AggregateStateShared, AggregateStatePreparing, AggregateStateDraining, AggregateStateMigrated, AggregateStateArchived:
		return true
	default:
		return false
	}
}

func validTicketState(state string) bool {
	switch state {
	case TicketStateRegistered, TicketStateDelivered, TicketStateConfirmed, TicketStateReturned:
		return true
	default:
		return false
	}
}

func validSessionState(state string) bool {
	switch state {
	case SessionStatePreparing, SessionStateDraining, SessionStateMigrated, SessionStateRolledBack:
		return true
	default:
		return false
	}
}
