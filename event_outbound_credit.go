package task

import (
	"errors"
	"strings"
	"sync"
	"time"
)

var (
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

// connState is the mutable per-connection ledger: queue, credits, tier.
type connState struct {
	conn         OutboundConnection
	entries      map[int]*QueueEntry
	order        []int
	stateIndex   map[string]int
	nextSeq      int
	usageEntries int
	usageBytes   int64
	mergedTotal  int
	stateCredit  int
	eventCredit  int
}

// EventOutboundCredit owns outbound queues and category credits per connection.
// All mutations run under one mutex so enqueue, coalesce, mark-sent, confirm
// and close share a single critical section.
type EventOutboundCredit struct {
	mu    sync.Mutex
	cfg   CreditConfig
	now   time.Time
	conns map[string]*connState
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
	return &EventOutboundCredit{cfg: cfg, conns: make(map[string]*connState)}
}

// Config returns the effective budgets.
func (e *EventOutboundCredit) Config() CreditConfig {
	return e.cfg
}

// SetNow moves the clock used for close handshake deadlines.
func (e *EventOutboundCredit) SetNow(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// RegisterConnection adds a connection in the normal state.
func (e *EventOutboundCredit) RegisterConnection(connID string) (OutboundConnection, error) {
	id := strings.TrimSpace(connID)
	if id == "" {
		return OutboundConnection{}, ErrInvalidConnID
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.conns[id]; ok {
		return OutboundConnection{}, ErrConnExists
	}
	conn := OutboundConnection{ID: id, State: ConnStateNormal}
	e.conns[id] = &connState{
		conn:        conn,
		entries:     make(map[int]*QueueEntry),
		stateIndex:  make(map[string]int),
		nextSeq:     1,
		stateCredit: e.cfg.CreditLimit,
		eventCredit: e.cfg.CreditLimit,
	}
	return conn, nil
}

// Enqueue adds one state update or event to a connection queue.
func (e *EventOutboundCredit) Enqueue(connID, key, category, value string, size int64) (EnqueueResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return EnqueueResult{}, ErrConnNotFound
	}
	switch c.conn.State {
	case ConnStateClosed:
		return EnqueueResult{}, ErrConnectionClosed
	case ConnStateClosing:
		return EnqueueResult{}, ErrConnectionClosing
	}
	if category != MsgCategoryState && category != MsgCategoryEvent {
		return EnqueueResult{}, ErrInvalidCategory
	}
	if size <= 0 || size > e.cfg.MaxEntryBytes {
		return EnqueueResult{}, ErrInvalidSize
	}
	if category == MsgCategoryState && e.statePausedLocked(c) {
		return EnqueueResult{}, ErrStatePaused
	}
	if category == MsgCategoryEvent && c.eventCredit <= 0 {
		return EnqueueResult{}, ErrCreditExhausted
	}
	if category == MsgCategoryState {
		if seq, ok := c.stateIndex[key]; ok {
			if entry := c.entries[seq]; entry != nil && entry.State == EntryStatePending {
				c.usageBytes += size - entry.Size
				entry.Value = value
				entry.Size = size
				entry.MergedCount++
				c.mergedTotal++
				e.refreshTierLocked(c)
				return EnqueueResult{Entry: *entry, Merged: true, Remaining: c.stateCredit}, nil
			}
		}
	}
	if c.usageEntries >= e.cfg.MaxEntries || c.usageBytes+size > e.cfg.MaxBytes {
		c.conn.State = ConnStateCongested
		return EnqueueResult{}, ErrQueueFull
	}
	entry := &QueueEntry{
		ConnID:      connID,
		Seq:         c.nextSeq,
		Key:         key,
		Category:    category,
		Value:       value,
		Size:        size,
		State:       EntryStatePending,
		MergedCount: 1,
		CreatedAt:   e.now,
	}
	c.nextSeq++
	c.entries[entry.Seq] = entry
	c.order = append(c.order, entry.Seq)
	c.usageEntries++
	c.usageBytes += size
	var remaining int
	if category == MsgCategoryState {
		c.stateCredit--
		c.stateIndex[key] = entry.Seq
		remaining = c.stateCredit
	} else {
		c.eventCredit--
		remaining = c.eventCredit
	}
	e.refreshTierLocked(c)
	return EnqueueResult{Entry: *entry, Remaining: remaining}, nil
}

// MarkSent moves a pending entry to the sent state.
func (e *EventOutboundCredit) MarkSent(connID string, seq int) (QueueEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return QueueEntry{}, ErrConnNotFound
	}
	if c.conn.State == ConnStateClosed {
		return QueueEntry{}, ErrConnectionClosed
	}
	entry, ok := c.entries[seq]
	if !ok {
		return QueueEntry{}, ErrEntryNotFound
	}
	switch entry.State {
	case EntryStateSent:
		return QueueEntry{}, ErrAlreadySent
	case EntryStateAcked:
		return QueueEntry{}, ErrAlreadySettled
	}
	entry.State = EntryStateSent
	entry.SentAt = e.now
	if entry.Category == MsgCategoryState {
		delete(c.stateIndex, entry.Key)
	}
	return *entry, nil
}

// ConfirmSent settles a sent entry and returns its credit exactly once.
func (e *EventOutboundCredit) ConfirmSent(connID string, seq int) (AckResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return AckResult{}, ErrConnNotFound
	}
	if c.conn.State == ConnStateClosed {
		return AckResult{}, ErrConnectionClosed
	}
	entry, ok := c.entries[seq]
	if !ok {
		return AckResult{}, ErrEntryNotFound
	}
	switch entry.State {
	case EntryStatePending:
		return AckResult{}, ErrNotSent
	case EntryStateAcked:
		return AckResult{}, ErrAlreadySettled
	}
	entry.State = EntryStateAcked
	entry.AckedAt = e.now
	if entry.Category == MsgCategoryState {
		c.stateCredit++
	} else {
		c.eventCredit++
	}
	c.usageEntries--
	c.usageBytes -= entry.Size
	for i, s := range c.order {
		if s == seq {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	e.refreshTierLocked(c)
	return AckResult{Seq: seq, Settled: true, Returned: true}, nil
}

// QueueUsage returns entry and byte occupancy plus merge totals.
func (e *EventOutboundCredit) QueueUsage(connID string) (Usage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return Usage{}, ErrConnNotFound
	}
	return Usage{Entries: c.usageEntries, Bytes: c.usageBytes, MergedTotal: c.mergedTotal}, nil
}

// CreditBalance returns the two category credits of a connection.
func (e *EventOutboundCredit) CreditBalance(connID string) (Balance, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return Balance{}, ErrConnNotFound
	}
	return Balance{StateCredit: c.stateCredit, EventCredit: c.eventCredit}, nil
}

// TriggerDegrade re-evaluates the slow-consumer tier of a connection.
func (e *EventOutboundCredit) TriggerDegrade(connID string) (OutboundConnection, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return OutboundConnection{}, ErrConnNotFound
	}
	e.refreshTierLocked(c)
	return c.conn, nil
}

// CloseConnection starts the close handshake for a connection.
func (e *EventOutboundCredit) CloseConnection(connID string) (OutboundConnection, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return OutboundConnection{}, ErrConnNotFound
	}
	if c.conn.State == ConnStateClosing || c.conn.State == ConnStateClosed {
		return c.conn, nil
	}
	c.conn.State = ConnStateClosing
	c.conn.ClosingSince = e.now
	c.conn.CloseDeadline = e.now.Add(e.cfg.CloseHandshake)
	return c.conn, nil
}

// ExpireClosing closes connections whose handshake deadline has passed.
func (e *EventOutboundCredit) ExpireClosing(now time.Time) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	closed := 0
	for _, c := range e.conns {
		if c.conn.State == ConnStateClosing && !c.conn.CloseDeadline.After(now) {
			c.conn.State = ConnStateClosed
			closed++
		}
	}
	return closed, nil
}

// ConnectionState returns a copy of a connection record.
func (e *EventOutboundCredit) ConnectionState(connID string) (OutboundConnection, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return OutboundConnection{}, false
	}
	return c.conn, true
}

// Pending returns pending entries in sequence order, capped by limit.
func (e *EventOutboundCredit) Pending(connID string, limit int) []QueueEntry {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.conns[connID]
	if !ok {
		return nil
	}
	var out []QueueEntry
	for _, seq := range c.order {
		entry := c.entries[seq]
		if entry.State != EntryStatePending {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, *entry)
	}
	return out
}

// statePausedLocked reports whether state credit fell below the pause floor.
func (e *EventOutboundCredit) statePausedLocked(c *connState) bool {
	return c.stateCredit*100 < e.cfg.CreditLimit*e.cfg.StatePausePercent
}

// refreshTierLocked recomputes the degrade tier. Closing and closed
// connections are terminal and never re-enter the degradation ladder.
func (e *EventOutboundCredit) refreshTierLocked(c *connState) {
	if c.conn.State == ConnStateClosing || c.conn.State == ConnStateClosed {
		return
	}
	switch {
	case c.eventCredit <= 0 || c.usageEntries >= e.cfg.MaxEntries || c.usageBytes >= e.cfg.MaxBytes:
		c.conn.State = ConnStateCongested
	case e.statePausedLocked(c):
		c.conn.State = ConnStateLimited
	default:
		c.conn.State = ConnStateNormal
	}
}
