package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTicketID    = errors.New("invalid ticket id")
	ErrInvalidTicketScope = errors.New("invalid ticket scope")
	ErrInvalidCooldown    = errors.New("invalid cooldown")
	ErrInvalidAttemptID   = errors.New("invalid attempt id")
	ErrTicketExists       = errors.New("ticket already exists")
	ErrTicketNotFound     = errors.New("ticket not found")
	ErrTicketLimit        = errors.New("ticket limit reached")
	ErrCoolingDown        = errors.New("ticket still cooling down")
	ErrTicketRedeemed     = errors.New("ticket already redeemed")
	ErrTicketRevoked      = errors.New("ticket revoked")
	ErrTicketExpired      = errors.New("ticket expired")
	ErrScopeMismatch      = errors.New("ticket scope mismatch")
	ErrUnknownGeneration  = errors.New("unknown ticket generation")
	ErrBadSnapshot        = errors.New("malformed ticket ledger snapshot")
)

// Ticket lifecycle states reported by the ledger.
const (
	TicketStateIssued     = "issued"
	TicketStateCooling    = "cooling"
	TicketStateRedeemable = "redeemable"
	TicketStateRedeemed   = "redeemed"
	TicketStateExpired    = "expired"
	TicketStateRevoked    = "revoked"
)

// Redemption states reported on the audit records.
const (
	RedemptionStateSucceeded = "succeeded"
	RedemptionStateRejected  = "rejected"
)

// Scope fields reported when a redemption attempt does not match its ticket.
const (
	MismatchTenant = "tenant"
	MismatchRoute  = "route"
	MismatchReason = "reason"
)

// TicketConfig carries the cooldown budget and capacity of the ledger.
type TicketConfig struct {
	Cooldown    time.Duration
	TicketTTL   time.Duration
	MaxCooldown time.Duration
	MaxTickets  int
}

// TicketSpec is the request that asks for a cooldown ticket.
type TicketSpec struct {
	TicketID string
	TenantID string
	RouteID  string
	Reason   string
}

// CooldownTicket is the signed ticket handed back after a rejection.
type CooldownTicket struct {
	TicketID       string
	TenantID       string
	RouteID        string
	Reason         string
	Generation     int
	State          string
	IssuedAt       time.Time
	CooldownEndsAt time.Time
	ExpiresAt      time.Time
	RedeemedAt     time.Time
}

// RedemptionAttempt is the retry that presents a ticket.
type RedemptionAttempt struct {
	AttemptID string
	TenantID  string
	RouteID   string
	Reason    string
}

// RedemptionRecord keeps one redemption attempt for audit.
type RedemptionRecord struct {
	TicketID      string
	AttemptID     string
	State         string
	MismatchField string
	Reason        string
	At            time.Time
}

// ReqCooldownTicketLedger owns cooldown tickets and their redemption records.
type ReqCooldownTicketLedger struct {
	cfg TicketConfig
}

// NewReqCooldownTicketLedger builds an empty ledger with the given budgets.
func NewReqCooldownTicketLedger(cfg TicketConfig) *ReqCooldownTicketLedger {
	return &ReqCooldownTicketLedger{cfg: cfg}
}

// Config returns the budgets the ledger was built with.
func (l *ReqCooldownTicketLedger) Config() TicketConfig {
	return l.cfg
}

// SetNow moves the ledger clock.
func (l *ReqCooldownTicketLedger) SetNow(now time.Time) {
}

// Generation returns the current ticket generation.
func (l *ReqCooldownTicketLedger) Generation() int {
	return 0
}

// IssueTicket signs a new cooldown ticket after a rejection.
func (l *ReqCooldownTicketLedger) IssueTicket(spec TicketSpec) (CooldownTicket, error) {
	return CooldownTicket{}, errNotImplemented
}

// InspectTicket returns the ticket with its current cooling status.
func (l *ReqCooldownTicketLedger) InspectTicket(ticketID string) (CooldownTicket, error) {
	return CooldownTicket{}, errNotImplemented
}

// Redeem consumes a ticket through the presented attempt.
func (l *ReqCooldownTicketLedger) Redeem(ticketID string, attempt RedemptionAttempt) (RedemptionRecord, error) {
	return RedemptionRecord{}, errNotImplemented
}

// RevokeGeneration invalidates every unredeemed ticket of one generation.
func (l *ReqCooldownTicketLedger) RevokeGeneration(generation int) (int, error) {
	return 0, errNotImplemented
}

// ExpireDue marks tickets whose lifetime has elapsed as expired.
func (l *ReqCooldownTicketLedger) ExpireDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// TicketState returns a copy of one ticket.
func (l *ReqCooldownTicketLedger) TicketState(ticketID string) (CooldownTicket, bool) {
	return CooldownTicket{}, false
}

// Redemptions returns the redemption records of one ticket in arrival order.
func (l *ReqCooldownTicketLedger) Redemptions(ticketID string) []RedemptionRecord {
	return nil
}

// Count returns the number of tickets held by the ledger.
func (l *ReqCooldownTicketLedger) Count() int {
	return 0
}

// Export serialises the ledger for recovery.
func (l *ReqCooldownTicketLedger) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with an exported payload.
func (l *ReqCooldownTicketLedger) Restore(data []byte) error {
	return errNotImplemented
}
