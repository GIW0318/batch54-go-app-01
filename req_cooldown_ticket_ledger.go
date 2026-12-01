package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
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

// snapshotVersion tags the JSON envelope produced by Export.
const snapshotVersion = 1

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

// ledgerSnapshot is the full serialisable state of the ledger.
type ledgerSnapshot struct {
	Version     int                           `json:"version"`
	Generation  int                           `json:"generation"`
	Tickets     []CooldownTicket              `json:"tickets"`
	Redemptions map[string][]RedemptionRecord `json:"redemptions,omitempty"`
}

// ReqCooldownTicketLedger owns cooldown tickets and their redemption records.
type ReqCooldownTicketLedger struct {
	mu          sync.Mutex
	cfg         TicketConfig
	clock       time.Time
	generation  int
	tickets     map[string]*CooldownTicket
	order       []string
	redemptions map[string][]RedemptionRecord
}

// NewReqCooldownTicketLedger builds an empty ledger with the given budgets.
func NewReqCooldownTicketLedger(cfg TicketConfig) *ReqCooldownTicketLedger {
	return &ReqCooldownTicketLedger{
		cfg:         cfg,
		generation:  1,
		tickets:     make(map[string]*CooldownTicket),
		redemptions: make(map[string][]RedemptionRecord),
	}
}

// Config returns the budgets the ledger was built with.
func (l *ReqCooldownTicketLedger) Config() TicketConfig {
	return l.cfg
}

// SetNow moves the ledger clock.
func (l *ReqCooldownTicketLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.clock = now
}

// nowLocked returns the time used to adjudicate requests. A clock installed
// with SetNow keeps scenarios deterministic; without one the real wall clock
// is sampled at the moment the request is processed. The caller must hold mu.
func (l *ReqCooldownTicketLedger) nowLocked() time.Time {
	if l.clock.IsZero() {
		return time.Now()
	}
	return l.clock
}

// Generation returns the current ticket generation.
func (l *ReqCooldownTicketLedger) Generation() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// viewTicketState derives the state visible at now for a stored ticket.
// Durable terminal states (redeemed, revoked, expired) are preserved; active
// tickets are evaluated against their cooldown and expiry moments so inspection
// never consumes a ticket or shifts its cooldown start.
func viewTicketState(ticket *CooldownTicket, now time.Time) string {
	switch ticket.State {
	case TicketStateRedeemed, TicketStateRevoked, TicketStateExpired:
		return ticket.State
	}
	if now.After(ticket.ExpiresAt) {
		return TicketStateExpired
	}
	if now.Before(ticket.CooldownEndsAt) {
		return TicketStateCooling
	}
	return TicketStateRedeemable
}

// IssueTicket signs a new cooldown ticket after a rejection.
func (l *ReqCooldownTicketLedger) IssueTicket(spec TicketSpec) (CooldownTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if strings.TrimSpace(spec.TicketID) == "" {
		return CooldownTicket{}, ErrInvalidTicketID
	}
	if strings.TrimSpace(spec.TenantID) == "" ||
		strings.TrimSpace(spec.RouteID) == "" ||
		strings.TrimSpace(spec.Reason) == "" {
		return CooldownTicket{}, ErrInvalidTicketScope
	}
	if l.cfg.Cooldown <= 0 || l.cfg.Cooldown > l.cfg.MaxCooldown {
		return CooldownTicket{}, ErrInvalidCooldown
	}
	if _, exists := l.tickets[spec.TicketID]; exists {
		return CooldownTicket{}, ErrTicketExists
	}
	if len(l.tickets) >= l.cfg.MaxTickets {
		return CooldownTicket{}, ErrTicketLimit
	}

	now := l.nowLocked()
	ticket := &CooldownTicket{
		TicketID:       spec.TicketID,
		TenantID:       spec.TenantID,
		RouteID:        spec.RouteID,
		Reason:         spec.Reason,
		Generation:     l.generation,
		State:          TicketStateCooling,
		IssuedAt:       now,
		CooldownEndsAt: now.Add(l.cfg.Cooldown),
		ExpiresAt:      now.Add(l.cfg.TicketTTL),
	}
	l.tickets[ticket.TicketID] = ticket
	l.order = append(l.order, ticket.TicketID)
	if l.redemptions[ticket.TicketID] == nil {
		l.redemptions[ticket.TicketID] = make([]RedemptionRecord, 0)
	}
	return *ticket, nil
}

// InspectTicket returns the ticket with its current cooling status.
func (l *ReqCooldownTicketLedger) InspectTicket(ticketID string) (CooldownTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ticket, ok := l.tickets[ticketID]
	if !ok {
		return CooldownTicket{}, ErrTicketNotFound
	}
	snapshot := *ticket
	snapshot.State = viewTicketState(ticket, l.nowLocked())
	return snapshot, nil
}

// appendRecordLocked stores one audit receipt for a ticket. The caller must
// hold mu so ticket state and receipts commit together.
func (l *ReqCooldownTicketLedger) appendRecordLocked(record RedemptionRecord) {
	l.redemptions[record.TicketID] = append(l.redemptions[record.TicketID], record)
}

// Redeem consumes a ticket through the presented attempt.
func (l *ReqCooldownTicketLedger) Redeem(ticketID string, attempt RedemptionAttempt) (RedemptionRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowLocked()
	receipt := RedemptionRecord{
		TicketID:  ticketID,
		AttemptID: attempt.AttemptID,
		Reason:    attempt.Reason,
		At:        now,
	}

	if strings.TrimSpace(attempt.AttemptID) == "" {
		receipt.State = RedemptionStateRejected
		return receipt, ErrInvalidAttemptID
	}

	ticket, ok := l.tickets[ticketID]
	if !ok {
		receipt.State = RedemptionStateRejected
		return receipt, ErrTicketNotFound
	}

	// Terminal states are adjudicated first; a finished ticket can never be
	// consumed again regardless of the clock.
	switch ticket.State {
	case TicketStateRedeemed:
		receipt.State = RedemptionStateRejected
		l.appendRecordLocked(receipt)
		return receipt, ErrTicketRedeemed
	case TicketStateRevoked:
		receipt.State = RedemptionStateRejected
		l.appendRecordLocked(receipt)
		return receipt, ErrTicketRevoked
	case TicketStateExpired:
		receipt.State = RedemptionStateRejected
		l.appendRecordLocked(receipt)
		return receipt, ErrTicketExpired
	}

	// Expiry is enforced by time as well as by the periodic sweep.
	if now.After(ticket.ExpiresAt) {
		ticket.State = TicketStateExpired
		receipt.State = RedemptionStateRejected
		l.appendRecordLocked(receipt)
		return receipt, ErrTicketExpired
	}

	// The boundary is judged at processing time: now equal to CooldownEndsAt
	// means the cooldown has just ended and the ticket is redeemable.
	if now.Before(ticket.CooldownEndsAt) {
		receipt.State = RedemptionStateRejected
		l.appendRecordLocked(receipt)
		return receipt, ErrCoolingDown
	}

	// Scope is tenant, route and reason; report the first field that differs.
	if attempt.TenantID != ticket.TenantID {
		receipt.State = RedemptionStateRejected
		receipt.MismatchField = MismatchTenant
		l.appendRecordLocked(receipt)
		return receipt, ErrScopeMismatch
	}
	if attempt.RouteID != ticket.RouteID {
		receipt.State = RedemptionStateRejected
		receipt.MismatchField = MismatchRoute
		l.appendRecordLocked(receipt)
		return receipt, ErrScopeMismatch
	}
	if attempt.Reason != ticket.Reason {
		receipt.State = RedemptionStateRejected
		receipt.MismatchField = MismatchReason
		l.appendRecordLocked(receipt)
		return receipt, ErrScopeMismatch
	}

	// Single atomic commit point: ticket terminal state, redemption moment and
	// the one success receipt are published under the same critical section.
	ticket.State = TicketStateRedeemed
	ticket.RedeemedAt = now
	receipt.State = RedemptionStateSucceeded
	l.appendRecordLocked(receipt)
	return receipt, nil
}

// RevokeGeneration invalidates every unredeemed ticket of one generation.
func (l *ReqCooldownTicketLedger) RevokeGeneration(generation int) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if generation > l.generation {
		return 0, ErrUnknownGeneration
	}
	if generation < l.generation {
		return 0, nil
	}

	revoked := 0
	for _, id := range l.order {
		ticket := l.tickets[id]
		if ticket.Generation != generation {
			continue
		}
		// Every ticket that was never successfully redeemed belongs to the
		// revocation scope; redeemed tickets keep their state and receipts.
		if ticket.State == TicketStateRedeemed {
			continue
		}
		ticket.State = TicketStateRevoked
		revoked++
	}
	l.generation++
	return revoked, nil
}

// ExpireDue marks tickets whose lifetime has elapsed as expired.
func (l *ReqCooldownTicketLedger) ExpireDue(now time.Time) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	expired := 0
	for _, id := range l.order {
		ticket := l.tickets[id]
		if ticket.State == TicketStateRedeemed ||
			ticket.State == TicketStateRevoked ||
			ticket.State == TicketStateExpired {
			continue
		}
		if now.After(ticket.ExpiresAt) {
			ticket.State = TicketStateExpired
			expired++
		}
	}
	return expired, nil
}

// TicketState returns a copy of one ticket with its current derived state.
func (l *ReqCooldownTicketLedger) TicketState(ticketID string) (CooldownTicket, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ticket, ok := l.tickets[ticketID]
	if !ok {
		return CooldownTicket{}, false
	}
	snapshot := *ticket
	snapshot.State = viewTicketState(ticket, l.nowLocked())
	return snapshot, true
}

// Redemptions returns the redemption records of one ticket in arrival order.
func (l *ReqCooldownTicketLedger) Redemptions(ticketID string) []RedemptionRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	records := l.redemptions[ticketID]
	if len(records) == 0 {
		return nil
	}
	return append([]RedemptionRecord(nil), records...)
}

// Count returns the number of tickets held by the ledger.
func (l *ReqCooldownTicketLedger) Count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.tickets)
}

// Export serialises the ledger for recovery. The lock is held for the whole
// marshal so the payload never observes a half-updated ledger.
func (l *ReqCooldownTicketLedger) Export() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := ledgerSnapshot{
		Version:     snapshotVersion,
		Generation:  l.generation,
		Tickets:     make([]CooldownTicket, 0, len(l.order)),
		Redemptions: make(map[string][]RedemptionRecord, len(l.redemptions)),
	}
	for _, id := range l.order {
		ticket := l.tickets[id]
		snapshot.Tickets = append(snapshot.Tickets, *ticket)
		if records := l.redemptions[id]; len(records) > 0 {
			snapshot.Redemptions[id] = append([]RedemptionRecord(nil), records...)
		}
	}

	data, err := json.Marshal(&snapshot)
	if err != nil {
		return nil, fmt.Errorf("export cooldown ticket ledger: %w", err)
	}
	return data, nil
}

// decodeSnapshot parses and validates a payload without touching the live
// ledger, so a bad snapshot leaves the current content intact.
func decodeSnapshot(data []byte) (ledgerSnapshot, error) {
	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w", ErrBadSnapshot)
	}
	if snapshot.Generation < 1 {
		return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w: missing generation", ErrBadSnapshot)
	}

	seen := make(map[string]struct{}, len(snapshot.Tickets))
	for i := range snapshot.Tickets {
		ticket := &snapshot.Tickets[i]
		if strings.TrimSpace(ticket.TicketID) == "" {
			return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w: empty ticket id", ErrBadSnapshot)
		}
		if _, duplicated := seen[ticket.TicketID]; duplicated {
			return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w: duplicate ticket id", ErrBadSnapshot)
		}
		seen[ticket.TicketID] = struct{}{}
		if ticket.Generation < 1 {
			return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w: invalid ticket generation", ErrBadSnapshot)
		}
	}
	for ticketID := range snapshot.Redemptions {
		if _, known := seen[ticketID]; !known {
			return ledgerSnapshot{}, fmt.Errorf("decode cooldown ticket ledger snapshot: %w: receipt for unknown ticket", ErrBadSnapshot)
		}
	}
	return snapshot, nil
}

// Restore replaces the ledger content with an exported payload. The payload is
// fully decoded and validated first; the swap under the lock is all-or-nothing.
func (l *ReqCooldownTicketLedger) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	tickets := make(map[string]*CooldownTicket, len(snapshot.Tickets))
	order := make([]string, 0, len(snapshot.Tickets))
	for i := range snapshot.Tickets {
		ticket := snapshot.Tickets[i]
		tickets[ticket.TicketID] = &ticket
		order = append(order, ticket.TicketID)
	}
	redemptions := make(map[string][]RedemptionRecord, len(snapshot.Redemptions))
	for ticketID, records := range snapshot.Redemptions {
		redemptions[ticketID] = append([]RedemptionRecord(nil), records...)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.tickets = tickets
	l.order = order
	l.redemptions = redemptions
	l.generation = snapshot.Generation
	return nil
}
