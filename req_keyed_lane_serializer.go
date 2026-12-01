package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey      = errors.New("invalid lane key")
	ErrInvalidTicketID = errors.New("invalid ticket id")
	ErrTicketExists    = errors.New("ticket already exists")
	ErrTicketNotFound  = errors.New("ticket not found")
	ErrNotHead         = errors.New("ticket is not the lane head")
	ErrTicketState     = errors.New("ticket state conflict")
	ErrLaneNotFound    = errors.New("lane not found")
	ErrLaneLimit       = errors.New("lane limit reached")
	ErrLaneFull        = errors.New("lane ticket limit reached")
	ErrLaneBlocked     = errors.New("lane is blocked")
	ErrLaneNotEmpty    = errors.New("lane still has active tickets")
	ErrLaneReclaimed   = errors.New("lane already reclaimed")
	ErrInvalidPolicy   = errors.New("invalid failure policy")
	ErrInvalidReason   = errors.New("invalid reason")
	ErrStaleEpoch      = errors.New("stale lane epoch")
	ErrBadSnapshot     = errors.New("malformed lane snapshot")
)

// Lane states reported by the serializer.
const (
	LaneStateIdle      = "idle"
	LaneStateBusy      = "busy"
	LaneStateDraining  = "draining"
	LaneStateReclaimed = "reclaimed"
)

// Ticket states reported by the serializer.
const (
	TicketStateQueued    = "queued"
	TicketStateRunning   = "running"
	TicketStateCompleted = "completed"
	TicketStateFailed    = "failed"
	TicketStateSkipped   = "skipped"
	TicketStateCanceled  = "canceled"
)

// Failure policies applied when the head ticket of a lane fails.
const (
	FailurePolicyBlock = "block"
	FailurePolicySkip  = "skip"
)

// Audited callback actions.
const (
	AuditActionComplete = "complete"
	AuditActionFailHead = "fail_head"
	AuditActionCancel   = "cancel"
)

// LaneConfig carries the budgets of the serializer.
type LaneConfig struct {
	MaxTicketsPerLane    int
	MaxLanes             int
	DefaultFailurePolicy string
}

// LaneTicket is one request ticket queued inside a key lane.
type LaneTicket struct {
	Key         string
	TicketID    string
	State       string
	Position    int
	Epoch       int
	Reason      string
	SubmittedAt time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
}

// KeyLane is the serial lane of one business key.
type KeyLane struct {
	Key           string
	State         string
	Epoch         int
	HeadTicketID  string
	TicketCount   int
	InFlight      int
	FailurePolicy string
	BlockedReason string
	ReclaimedAt   time.Time
}

// LaneAdvance is the outcome of a head failure or cancellation.
type LaneAdvance struct {
	Key            string
	Epoch          int
	Policy         string
	FailedTicketID string
	Affected       []string
	Reason         string
}

// LaneEpoch is the generation switch of a reclaimed lane.
type LaneEpoch struct {
	Key         string
	Previous    int
	Current     int
	ReclaimedAt time.Time
}

// LaneAuditEntry records a callback, including stale ones that changed nothing.
type LaneAuditEntry struct {
	Key      string
	Epoch    int
	TicketID string
	Action   string
	Reason   string
	At       time.Time
	Applied  bool
}

// ReqKeyedLaneSerializer owns serial lanes keyed by business key.
type ReqKeyedLaneSerializer struct {
	cfg LaneConfig
}

// NewReqKeyedLaneSerializer builds an empty serializer with the given budgets.
func NewReqKeyedLaneSerializer(cfg LaneConfig) *ReqKeyedLaneSerializer {
	return &ReqKeyedLaneSerializer{cfg: cfg}
}

// Config returns the budgets the serializer was built with.
func (s *ReqKeyedLaneSerializer) Config() LaneConfig {
	return s.cfg
}

// SetNow moves the serializer clock used for ticket timestamps.
func (s *ReqKeyedLaneSerializer) SetNow(now time.Time) {
}

// Submit appends a ticket to the lane of the given business key.
func (s *ReqKeyedLaneSerializer) Submit(key, ticketID string) (LaneTicket, error) {
	return LaneTicket{}, errNotImplemented
}

// Head returns the current head ticket of a lane.
func (s *ReqKeyedLaneSerializer) Head(key string) (LaneTicket, bool) {
	return LaneTicket{}, false
}

// Complete finishes the running head ticket and advances the lane.
func (s *ReqKeyedLaneSerializer) Complete(key, ticketID string, epoch int) (LaneTicket, error) {
	return LaneTicket{}, errNotImplemented
}

// FailHead applies the failure policy to the running head ticket.
func (s *ReqKeyedLaneSerializer) FailHead(key, ticketID string, epoch int, reason string) (LaneAdvance, error) {
	return LaneAdvance{}, errNotImplemented
}

// SetFailurePolicy changes the policy applied to future head failures.
func (s *ReqKeyedLaneSerializer) SetFailurePolicy(key, policy string) error {
	return errNotImplemented
}

// CancelTicket removes a queued or blocked ticket from the lane.
func (s *ReqKeyedLaneSerializer) CancelTicket(key, ticketID string, epoch int, reason string) (LaneTicket, error) {
	return LaneTicket{}, errNotImplemented
}

// ReclaimLane advances the lane generation once no active ticket remains.
func (s *ReqKeyedLaneSerializer) ReclaimLane(key string) (LaneEpoch, error) {
	return LaneEpoch{}, errNotImplemented
}

// LaneState returns a copy of the lane record.
func (s *ReqKeyedLaneSerializer) LaneState(key string) (KeyLane, bool) {
	return KeyLane{}, false
}

// Tickets returns the tickets of a lane in submission order.
func (s *ReqKeyedLaneSerializer) Tickets(key string) []LaneTicket {
	return nil
}

// AuditLog returns the callback audit entries in arrival order.
func (s *ReqKeyedLaneSerializer) AuditLog() []LaneAuditEntry {
	return nil
}

// Snapshot serialises the serializer content for recovery.
func (s *ReqKeyedLaneSerializer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the serializer content with a snapshot payload.
func (s *ReqKeyedLaneSerializer) Restore(data []byte) error {
	return errNotImplemented
}
