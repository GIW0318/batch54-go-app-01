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
	ErrInvalidRequestID = errors.New("invalid request id")
	ErrEntryExists      = errors.New("request already tracked")
	ErrEntryNotFound    = errors.New("request not queued")
	ErrEntryState       = errors.New("request state conflict")
	ErrQueueFull        = errors.New("queue capacity reached")
	ErrQueueEmpty       = errors.New("queue is empty")
	ErrWindowState      = errors.New("overload window state conflict")
	ErrQueueNotEmpty    = errors.New("queue still holds entries")
	ErrBadSnapshot      = errors.New("malformed queue snapshot")
)

// Window states.
const (
	WindowStateNormal   = "normal"
	WindowStateOverload = "overload"
	WindowStateDraining = "draining"
)

// Entry states.
const (
	EntryStateQueued   = "queued"
	EntryStateDequeued = "dequeued"
	EntryStateExpired  = "expired"
	EntryStateCanceled = "canceled"
)

// Dequeue directions.
const (
	DequeueModeFifo = "fifo"
	DequeueModeLifo = "lifo"
)

// ExpireReasonMaxWait is reported for entries that waited past the limit.
const ExpireReasonMaxWait = "max_wait_exceeded"

// QueueConfig carries the queue budgets.
type QueueConfig struct {
	MaxEntries int
	MaxWait    time.Duration
}

// OverloadEntry is one queued request.
type OverloadEntry struct {
	RequestID  string
	State      string
	EnqueuedAt time.Time
	Reason     string
}

// OverloadWindow describes the current overload window.
type OverloadWindow struct {
	State     string
	Reason    string
	Sequence  int
	EnteredAt time.Time
	LeftAt    time.Time
}

// DequeueResult is the outcome of one dequeue attempt.
type DequeueResult struct {
	Entry  OverloadEntry
	Pruned []OverloadEntry
	Mode   string
}

type queueSnapshot struct {
	Window  OverloadWindow    `json:"window"`
	Seq     int               `json:"seq"`
	Entries []OverloadEntry   `json:"entries"`
	Seen    map[string]string `json:"seen"`
}

// ReqOverloadLifoQueue owns the queue, the overload window and the wait limit.
//
// Every operation takes q.mu for its whole duration, so enqueue, dequeue,
// window transitions and pruning are serialised inside one critical section.
// The dequeue direction is derived solely from the current window state and
// switching the window never rewrites an entry's enqueue timestamp or its
// position in enqueue order.
type ReqOverloadLifoQueue struct {
	mu      sync.Mutex
	cfg     QueueConfig
	now     time.Time
	seq     int
	window  OverloadWindow
	entries []OverloadEntry
	seen    map[string]string
	// size backs the Len() counter: Enqueue increments it, prune and
	// Cancel decrement it, and a successful Dequeue decrements it only
	// while an overload/draining window is active. entries stays the
	// source of truth for ordering, membership and all other reads.
	size int
}

// NewReqOverloadLifoQueue builds an empty queue with the given budgets.
func NewReqOverloadLifoQueue(cfg QueueConfig) *ReqOverloadLifoQueue {
	return &ReqOverloadLifoQueue{
		cfg:    cfg,
		window: OverloadWindow{State: WindowStateNormal},
		seen:   make(map[string]string),
		size:   0,
	}
}

// Config returns the budgets the queue was built with.
func (q *ReqOverloadLifoQueue) Config() QueueConfig {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// SetNow moves the queue clock used for wait limits and window stamps.
func (q *ReqOverloadLifoQueue) SetNow(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

// clockLocked returns the injected clock, falling back to wall clock when no
// explicit time has been set. Caller holds q.mu.
func (q *ReqOverloadLifoQueue) clockLocked() time.Time {
	if q.now.IsZero() {
		return time.Now()
	}
	return q.now
}

// modeLocked reports the dequeue direction for the current window state.
// Normal and draining use enqueue order (fifo); overload uses reverse
// enqueue order (lifo). Caller holds q.mu.
func (q *ReqOverloadLifoQueue) modeLocked() string {
	if q.window.State == WindowStateOverload {
		return DequeueModeLifo
	}
	return DequeueModeFifo
}

// expiredLocked reports whether an entry has waited strictly past MaxWait.
// Caller holds q.mu.
func (q *ReqOverloadLifoQueue) expiredLocked(entry OverloadEntry) bool {
	if entry.EnqueuedAt.IsZero() {
		return false
	}
	return q.clockLocked().Sub(entry.EnqueuedAt) > q.cfg.MaxWait
}

// pruneExpiredLocked removes every over-wait entry from the active queue and
// returns the removed entries in enqueue order. Each removed entry carries the
// expired terminal state, the max-wait reason and its original enqueue time.
// Caller holds q.mu.
func (q *ReqOverloadLifoQueue) pruneExpiredLocked() []OverloadEntry {
	if len(q.entries) == 0 {
		return nil
	}
	pruned := make([]OverloadEntry, 0)
	kept := make([]OverloadEntry, 0, len(q.entries))
	for _, entry := range q.entries {
		if !q.expiredLocked(entry) {
			kept = append(kept, entry)
			continue
		}
		entry.State = EntryStateExpired
		entry.Reason = ExpireReasonMaxWait
		q.seen[entry.RequestID] = EntryStateExpired
		q.size--
		pruned = append(pruned, entry)
	}
	q.entries = kept
	return pruned
}

// Enqueue appends a request, rejecting blank and duplicate identifiers.
func (q *ReqOverloadLifoQueue) Enqueue(reqID string) (OverloadEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if strings.TrimSpace(reqID) == "" {
		return OverloadEntry{}, ErrInvalidRequestID
	}
	if _, exists := q.seen[reqID]; exists {
		return OverloadEntry{}, ErrEntryExists
	}
	if len(q.entries) >= q.cfg.MaxEntries {
		return OverloadEntry{}, ErrQueueFull
	}

	entry := OverloadEntry{
		RequestID:  reqID,
		State:      EntryStateQueued,
		EnqueuedAt: q.clockLocked(),
	}
	q.entries = append(q.entries, entry)
	q.seen[reqID] = EntryStateQueued
	q.size++
	return entry, nil
}

// Dequeue removes the next request according to the current direction. All
// over-wait entries are pruned first; if nothing remains the call returns
// ErrQueueEmpty together with the pruned entries.
func (q *ReqOverloadLifoQueue) Dequeue() (DequeueResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	pruned := q.pruneExpiredLocked()
	mode := q.modeLocked()
	if len(q.entries) == 0 {
		return DequeueResult{Pruned: pruned, Mode: mode}, ErrQueueEmpty
	}

	index := 0
	if mode == DequeueModeLifo {
		index = len(q.entries) - 1
	}
	entry := q.entries[index]
	q.entries = append(q.entries[:index], q.entries[index+1:]...)

	entry.State = EntryStateDequeued
	entry.Reason = ""
	q.seen[entry.RequestID] = EntryStateDequeued
	if q.window.State != WindowStateNormal {
		q.size--
	}

	return DequeueResult{Entry: entry, Pruned: pruned, Mode: mode}, nil
}

// PeekOrder lists queued request identifiers in the current dequeue order.
func (q *ReqOverloadLifoQueue) PeekOrder() []string {
	q.mu.Lock()
	defer q.mu.Unlock()

	order := make([]string, 0, len(q.entries))
	if q.modeLocked() == DequeueModeLifo {
		for index := len(q.entries) - 1; index >= 0; index-- {
			order = append(order, q.entries[index].RequestID)
		}
		return order
	}
	for _, entry := range q.entries {
		order = append(order, entry.RequestID)
	}
	return order
}

// Cancel removes a queued request and marks it canceled. Identifiers that are
// no longer queued (never seen, dequeued or canceled) resolve to
// ErrEntryNotFound; identifiers that reached another terminal state such as
// expired resolve to ErrEntryState.
func (q *ReqOverloadLifoQueue) Cancel(reqID string) (OverloadEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	index := -1
	for i := range q.entries {
		if q.entries[i].RequestID == reqID {
			index = i
			break
		}
	}
	if index < 0 {
		state, known := q.seen[reqID]
		if !known || state == EntryStateDequeued || state == EntryStateCanceled {
			return OverloadEntry{}, ErrEntryNotFound
		}
		return OverloadEntry{}, ErrEntryState
	}

	entry := q.entries[index]
	q.entries = append(q.entries[:index], q.entries[index+1:]...)
	entry.State = EntryStateCanceled
	entry.Reason = ""
	q.seen[reqID] = EntryStateCanceled
	q.size--
	return entry, nil
}

// PruneExpired removes queued requests that waited past the limit and returns
// them in enqueue order. A second call returns an empty list.
func (q *ReqOverloadLifoQueue) PruneExpired() []OverloadEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pruneExpiredLocked()
}

// EnterOverload opens an overload window from the normal state.
func (q *ReqOverloadLifoQueue) EnterOverload(reason string) (OverloadWindow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.window.State != WindowStateNormal {
		return OverloadWindow{}, ErrWindowState
	}

	q.seq++
	now := q.clockLocked()
	q.window = OverloadWindow{
		State:     WindowStateOverload,
		Reason:    reason,
		Sequence:  q.seq,
		EnteredAt: now,
		LeftAt:    now,
	}
	return q.window, nil
}

// ExitOverload closes an overload window and moves the queue into draining
// with fifo dequeue order restored immediately.
func (q *ReqOverloadLifoQueue) ExitOverload() (OverloadWindow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.window.State != WindowStateOverload {
		return OverloadWindow{}, ErrWindowState
	}

	q.window.State = WindowStateDraining
	return q.window, nil
}

// FinishDrain returns the queue to normal once no queued entries remain.
func (q *ReqOverloadLifoQueue) FinishDrain() (OverloadWindow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.window.State != WindowStateDraining {
		return OverloadWindow{}, ErrWindowState
	}
	if len(q.entries) > 0 {
		return OverloadWindow{}, ErrQueueNotEmpty
	}

	q.window.State = WindowStateNormal
	return q.window, nil
}

// Window returns the current window record.
func (q *ReqOverloadLifoQueue) Window() OverloadWindow {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.window
}

// Entries returns the queued requests in enqueue order.
func (q *ReqOverloadLifoQueue) Entries() []OverloadEntry {
	q.mu.Lock()
	defer q.mu.Unlock()

	entries := make([]OverloadEntry, len(q.entries))
	copy(entries, q.entries)
	return entries
}

// Len reports how many requests are currently queued.
func (q *ReqOverloadLifoQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.size
}

// Snapshot serialises the window, sequence counter, queued entries and the
// set of seen identifiers for recovery.
func (q *ReqOverloadLifoQueue) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	snap := queueSnapshot{
		Window:  q.window,
		Seq:     q.seq,
		Entries: make([]OverloadEntry, len(q.entries)),
		Seen:    make(map[string]string, len(q.seen)),
	}
	copy(snap.Entries, q.entries)
	for reqID, state := range q.seen {
		snap.Seen[reqID] = state
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal queue snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the queue content with a snapshot payload. The payload is
// decoded and validated into local state first; any corruption returns
// ErrBadSnapshot and leaves the live queue untouched (all-or-nothing). The
// construction config and the injected clock are retained.
func (q *ReqOverloadLifoQueue) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	var snap queueSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	switch snap.Window.State {
	case WindowStateNormal, WindowStateOverload, WindowStateDraining:
	default:
		return ErrBadSnapshot
	}
	if snap.Seq < 0 || snap.Window.Sequence < 0 {
		return ErrBadSnapshot
	}

	entries := make([]OverloadEntry, 0, len(snap.Entries))
	seen := make(map[string]string, len(snap.Seen)+len(snap.Entries))
	for reqID, state := range snap.Seen {
		if strings.TrimSpace(reqID) == "" {
			return ErrBadSnapshot
		}
		seen[reqID] = state
	}

	seenIDs := make(map[string]struct{}, len(snap.Entries))
	for _, entry := range snap.Entries {
		if strings.TrimSpace(entry.RequestID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := seenIDs[entry.RequestID]; duplicate {
			return ErrBadSnapshot
		}
		seenIDs[entry.RequestID] = struct{}{}
		if entry.State == "" {
			entry.State = EntryStateQueued
		}
		if entry.State != EntryStateQueued {
			return ErrBadSnapshot
		}
		entries = append(entries, entry)
		seen[entry.RequestID] = EntryStateQueued
	}

	sequence := snap.Seq
	if snap.Window.Sequence > sequence {
		sequence = snap.Window.Sequence
	}

	q.window = snap.Window
	q.seq = sequence
	q.entries = entries
	q.seen = seen
	q.size = len(entries)
	return nil
}
