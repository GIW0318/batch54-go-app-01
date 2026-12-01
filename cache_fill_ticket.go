package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey     = errors.New("invalid cache key")
	ErrInvalidHolder  = errors.New("invalid fill holder")
	ErrInvalidValue   = errors.New("invalid fill value")
	ErrKeyFilled      = errors.New("cache key already filled")
	ErrWaiterLimit    = errors.New("waiter limit reached for key")
	ErrTicketNotFound = errors.New("fill ticket not found")
	ErrTicketState    = errors.New("fill ticket state conflict")
	ErrTicketExpired  = errors.New("fill ticket expired")
	ErrTicketRevoked  = errors.New("fill ticket revoked")
	ErrWaiterNotFound = errors.New("fill waiter not found")
	ErrBadSnapshot    = errors.New("malformed fill ticket snapshot")
)

// Fill ticket states.
const (
	TicketStateIssued    = "issued"
	TicketStateSubmitted = "submitted"
	TicketStateRevoked   = "revoked"
	TicketStateExpired   = "expired"
)

// Cache key states.
const (
	KeyStateMiss    = "miss"
	KeyStateFilling = "filling"
	KeyStateFilled  = "filled"
)

// Waiter states.
const (
	WaitStateQueued  = "queued"
	WaitStateGranted = "granted"
	WaitStateFilled  = "filled"
	WaitStateTimeout = "timeout"
	WaitStateRevoked = "revoked"
)

// TicketConfig carries the hard limits of the fill coordinator.
type TicketConfig struct {
	TicketTTL        time.Duration
	WaitTimeout      time.Duration
	MaxWaitersPerKey int
}

// FillTicket is one single-flight permission to fill a key.
type FillTicket struct {
	ID          string
	Key         string
	Holder      string
	State       string
	Value       string
	Version     int
	IssuedAt    time.Time
	ExpiresAt   time.Time
	SubmittedAt time.Time
	RevokedAt   time.Time
}

// TicketGrant is the reply to a fill request: either a ticket or a queue slot.
type TicketGrant struct {
	Granted  bool
	Ticket   FillTicket
	WaiterID string
	Position int
	Deadline time.Time
}

// WaitStatus reports where a queued request stands.
type WaitStatus struct {
	WaiterID string
	Key      string
	State    string
	Position int
	Ticket   FillTicket
}

// CacheFillTicket issues at most one fill ticket per key at a time.
type CacheFillTicket struct {
	cfg TicketConfig
}

// NewCacheFillTicket builds an empty fill coordinator.
func NewCacheFillTicket(cfg TicketConfig) *CacheFillTicket {
	return &CacheFillTicket{cfg: cfg}
}

// Config returns the limits the coordinator was built with.
func (g *CacheFillTicket) Config() TicketConfig {
	return g.cfg
}

// SetNow moves the coordinator clock.
func (g *CacheFillTicket) SetNow(now time.Time) {
}

// RequestTicket asks for the fill right on a key or joins its queue.
func (g *CacheFillTicket) RequestTicket(key, holder string) (TicketGrant, error) {
	return TicketGrant{}, errNotImplemented
}

// CheckWaiter reports the status of one queued request.
func (g *CacheFillTicket) CheckWaiter(waiterID string) (WaitStatus, error) {
	return WaitStatus{}, errNotImplemented
}

// SubmitFill commits the filled value and resolves the queue.
func (g *CacheFillTicket) SubmitFill(ticketID, value string) (FillTicket, error) {
	return FillTicket{}, errNotImplemented
}

// RevokeTicket voids a ticket and wakes the queue head.
func (g *CacheFillTicket) RevokeTicket(ticketID, reason string) (FillTicket, error) {
	return FillTicket{}, errNotImplemented
}

// DeleteKey voids every unfinished ticket of the key.
func (g *CacheFillTicket) DeleteKey(key string) (int, error) {
	return 0, errNotImplemented
}

// PurgeExpired expires overdue tickets and hands the key to the next waiter.
func (g *CacheFillTicket) PurgeExpired() (int, error) {
	return 0, errNotImplemented
}

// TicketState returns a copy of one fill ticket.
func (g *CacheFillTicket) TicketState(ticketID string) (FillTicket, bool) {
	return FillTicket{}, false
}

// KeyState reports the fill state of a key.
func (g *CacheFillTicket) KeyState(key string) (string, bool) {
	return "", false
}

// CachedValue returns the filled value of a key.
func (g *CacheFillTicket) CachedValue(key string) (string, bool) {
	return "", false
}

// Waiters lists the waiter identifiers of a key in queue order.
func (g *CacheFillTicket) Waiters(key string) []string {
	return nil
}

// Snapshot serialises tickets, keys and queues.
func (g *CacheFillTicket) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the coordinator content with a snapshot payload.
func (g *CacheFillTicket) Restore(data []byte) error {
	return errNotImplemented
}
