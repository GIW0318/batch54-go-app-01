package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConnID     = errors.New("invalid connection id")
	ErrConnExists        = errors.New("connection already registered")
	ErrConnNotFound      = errors.New("connection not found")
	ErrInvalidCategory   = errors.New("invalid message category")
	ErrInvalidSize       = errors.New("invalid message size")
	ErrEntryNotFound     = errors.New("queue entry not found")
	ErrNotSent           = errors.New("entry not marked sent")
	ErrAlreadySent       = errors.New("entry already marked sent")
	ErrAlreadySettled    = errors.New("entry already settled")
	ErrStatePaused       = errors.New("state updates paused")
	ErrCreditExhausted   = errors.New("event credit exhausted")
	ErrQueueFull         = errors.New("outbound queue limit reached")
	ErrConnectionClosing = errors.New("connection is closing")
	ErrConnectionClosed  = errors.New("connection is closed")
)

// Connection states under slow-consumer handling.
const (
	ConnStateNormal    = "normal"
	ConnStateLimited   = "limited"
	ConnStateCongested = "congested"
	ConnStateClosing   = "closing"
	ConnStateClosed    = "closed"
)

// Outbound message categories.
const (
	MsgCategoryState = "state"
	MsgCategoryEvent = "event"
)

// Queue entry states.
const (
	EntryStatePending = "pending"
	EntryStateSent    = "sent"
	EntryStateAcked   = "acked"
)

// CreditConfig carries the per-connection queue and credit budgets.
type CreditConfig struct {
	MaxEntries        int
	MaxBytes          int64
	CreditLimit       int
	CloseHandshake    time.Duration
	StatePausePercent int
	MaxEntryBytes     int64
}

// OutboundConnection is one WebSocket connection record.
type OutboundConnection struct {
	ID            string
	State         string
	ClosingSince  time.Time
	CloseDeadline time.Time
}

// QueueEntry is one outbound queue item.
type QueueEntry struct {
	ConnID      string
	Seq         int
	Key         string
	Category    string
	Value       string
	Size        int64
	State       string
	MergedCount int
	CreatedAt   time.Time
	SentAt      time.Time
	AckedAt     time.Time
}

// EnqueueResult reports the surviving entry and whether it was merged.
type EnqueueResult struct {
	Entry     QueueEntry
	Merged    bool
	Remaining int
}

// AckResult reports one confirmation and the credit it returned.
type AckResult struct {
	Seq      int
	Settled  bool
	Returned bool
}

// Usage is the queue occupancy of one connection.
type Usage struct {
	Entries     int
	Bytes       int64
	MergedTotal int
}

// Balance is the per-category credit of one connection.
type Balance struct {
	StateCredit int
	EventCredit int
}

// EventOutboundCredit owns outbound queues and category credits per connection.
type EventOutboundCredit struct {
	cfg CreditConfig
	now time.Time
}

// NewEventOutboundCredit builds an empty credit manager with the given budgets.
func NewEventOutboundCredit(cfg CreditConfig) *EventOutboundCredit {
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 512
	}
	if cfg.MaxBytes == 0 {
		cfg.MaxBytes = 4 << 20
	}
	if cfg.CreditLimit == 0 {
		cfg.CreditLimit = 256
	}
	if cfg.CloseHandshake == 0 {
		cfg.CloseHandshake = 10 * time.Second
	}
	if cfg.StatePausePercent == 0 {
		cfg.StatePausePercent = 20
	}
	if cfg.MaxEntryBytes == 0 {
		cfg.MaxEntryBytes = 1 << 20
	}
	return &EventOutboundCredit{cfg: cfg}
}

// Config returns the effective budgets.
func (e *EventOutboundCredit) Config() CreditConfig {
	return e.cfg
}

// SetNow moves the clock used for close handshake deadlines.
func (e *EventOutboundCredit) SetNow(now time.Time) {
	e.now = now
}

// RegisterConnection adds a connection in the normal state.
func (e *EventOutboundCredit) RegisterConnection(connID string) (OutboundConnection, error) {
	return OutboundConnection{}, errNotImplemented
}

// Enqueue adds one state update or event to a connection queue.
func (e *EventOutboundCredit) Enqueue(connID, key, category, value string, size int64) (EnqueueResult, error) {
	return EnqueueResult{}, errNotImplemented
}

// MarkSent moves a pending entry to the sent state.
func (e *EventOutboundCredit) MarkSent(connID string, seq int) (QueueEntry, error) {
	return QueueEntry{}, errNotImplemented
}

// ConfirmSent settles a sent entry and returns its credit exactly once.
func (e *EventOutboundCredit) ConfirmSent(connID string, seq int) (AckResult, error) {
	return AckResult{}, errNotImplemented
}

// QueueUsage returns entry and byte occupancy plus merge totals.
func (e *EventOutboundCredit) QueueUsage(connID string) (Usage, error) {
	return Usage{}, errNotImplemented
}

// CreditBalance returns the two category credits of a connection.
func (e *EventOutboundCredit) CreditBalance(connID string) (Balance, error) {
	return Balance{}, errNotImplemented
}

// TriggerDegrade re-evaluates the slow-consumer tier of a connection.
func (e *EventOutboundCredit) TriggerDegrade(connID string) (OutboundConnection, error) {
	return OutboundConnection{}, errNotImplemented
}

// CloseConnection starts the close handshake for a connection.
func (e *EventOutboundCredit) CloseConnection(connID string) (OutboundConnection, error) {
	return OutboundConnection{}, errNotImplemented
}

// ExpireClosing closes connections whose handshake deadline has passed.
func (e *EventOutboundCredit) ExpireClosing(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// ConnectionState returns a copy of a connection record.
func (e *EventOutboundCredit) ConnectionState(connID string) (OutboundConnection, bool) {
	return OutboundConnection{}, false
}

// Pending returns pending entries in sequence order, capped by limit.
func (e *EventOutboundCredit) Pending(connID string, limit int) []QueueEntry {
	return nil
}
