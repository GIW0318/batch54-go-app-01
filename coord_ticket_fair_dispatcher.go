package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTeamID     = errors.New("invalid team id")
	ErrInvalidTicketID   = errors.New("invalid ticket id")
	ErrInvalidSkill      = errors.New("invalid skill")
	ErrInvalidPriority   = errors.New("invalid ticket priority")
	ErrInvalidCapacity   = errors.New("invalid team capacity")
	ErrInvalidConclusion = errors.New("invalid conclusion")
	ErrTeamExists        = errors.New("team already registered")
	ErrTeamNotFound      = errors.New("team not found")
	ErrTeamLimit         = errors.New("team limit reached")
	ErrTeamSkillMismatch = errors.New("team does not cover the ticket skill")
	ErrTeamAtCapacity    = errors.New("team is at capacity")
	ErrTicketExists      = errors.New("ticket already submitted")
	ErrTicketNotFound    = errors.New("ticket not found")
	ErrTicketLimit       = errors.New("ticket limit reached")
	ErrTicketState       = errors.New("ticket state conflict")
	ErrTicketResolved    = errors.New("ticket already resolved")
	ErrSameTeam          = errors.New("ticket is already held by that team")
	ErrNoPendingTickets  = errors.New("no pending tickets")
	ErrNoEligibleTeam    = errors.New("no eligible team for the pending ticket")
	ErrBadSnapshot       = errors.New("malformed dispatcher snapshot")
)

// Team states reported by the dispatcher.
const (
	TeamStateNormal   = "normal"
	TeamStateIsolated = "isolated"
)

// Ticket states reported by the dispatcher.
const (
	TicketStatePending    = "pending"
	TicketStateAssigned   = "assigned"
	TicketStateProcessing = "processing"
	TicketStateResolved   = "resolved"
)

// Assignment states reported by the dispatcher.
const (
	AssignmentStateActive      = "active"
	AssignmentStateTransferred = "transferred"
	AssignmentStateReturned    = "returned"
	AssignmentStateResolved    = "resolved"
)

// DispatchConfig carries the registration budgets.
type DispatchConfig struct {
	MaxTeams       int
	MaxOpenTickets int
}

// TeamSpec is the registration payload of one team.
type TeamSpec struct {
	TeamID   string
	Skills   []string
	Capacity int
}

// Team is one dispatch destination.
type Team struct {
	TeamID    string
	Skills    []string
	Capacity  int
	OpenCount int
	State     string
}

// Ticket is one item waiting for or held by a team.
type Ticket struct {
	TicketID    string
	Skill       string
	Priority    int
	State       string
	TeamID      string
	AssignSeq   int
	Conclusion  string
	SubmittedAt time.Time
}

// Assignment is one dispatch episode of a ticket.
type Assignment struct {
	AssignmentID string
	TicketID     string
	TeamID       string
	Seq          int
	State        string
	AssignedAt   time.Time
	EndedAt      time.Time
}

// CoordTicketFairDispatcher assigns pending tickets to the least loaded team.
type CoordTicketFairDispatcher struct {
	cfg DispatchConfig
}

// NewCoordTicketFairDispatcher builds an empty dispatcher with the given budgets.
func NewCoordTicketFairDispatcher(cfg DispatchConfig) *CoordTicketFairDispatcher {
	return &CoordTicketFairDispatcher{cfg: cfg}
}

// Config returns the budgets the dispatcher was built with.
func (d *CoordTicketFairDispatcher) Config() DispatchConfig {
	return d.cfg
}

// SetNow moves the dispatcher clock used for submission and assignment times.
func (d *CoordTicketFairDispatcher) SetNow(now time.Time) {
}

// RegisterTeam records a team's skills and open-ticket capacity.
func (d *CoordTicketFairDispatcher) RegisterTeam(spec TeamSpec) (Team, error) {
	return Team{}, errNotImplemented
}

// SubmitTicket puts one ticket into the pending pool.
func (d *CoordTicketFairDispatcher) SubmitTicket(ticketID, skill string, priority int) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// DispatchNext assigns the best pending ticket to the least loaded eligible team.
func (d *CoordTicketFairDispatcher) DispatchNext() (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// DispatchTicket assigns one specific ticket and is idempotent for a held ticket.
func (d *CoordTicketFairDispatcher) DispatchTicket(ticketID string) (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// StartWork moves an assigned ticket into processing.
func (d *CoordTicketFairDispatcher) StartWork(ticketID string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// ResolveTicket closes a ticket and releases the team's load.
func (d *CoordTicketFairDispatcher) ResolveTicket(ticketID, conclusion string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// TransferTicket moves a ticket to another team with lower load.
func (d *CoordTicketFairDispatcher) TransferTicket(ticketID, targetTeam string) (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// ReturnTicket puts a held ticket back into the pending pool.
func (d *CoordTicketFairDispatcher) ReturnTicket(ticketID, reason string) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// TeamState returns one team record.
func (d *CoordTicketFairDispatcher) TeamState(teamID string) (Team, bool) {
	return Team{}, false
}

// TicketState returns one ticket record.
func (d *CoordTicketFairDispatcher) TicketState(ticketID string) (Ticket, bool) {
	return Ticket{}, false
}

// PendingTickets lists the pending pool in dispatch order.
func (d *CoordTicketFairDispatcher) PendingTickets() []Ticket {
	return nil
}

// Teams lists the registered teams.
func (d *CoordTicketFairDispatcher) Teams() []Team {
	return nil
}

// Assignments lists the assignment history of one team.
func (d *CoordTicketFairDispatcher) Assignments(teamID string) []Assignment {
	return nil
}

// Snapshot serialises the dispatcher for recovery.
func (d *CoordTicketFairDispatcher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the dispatcher content with a snapshot payload.
func (d *CoordTicketFairDispatcher) Restore(data []byte) error {
	return errNotImplemented
}
