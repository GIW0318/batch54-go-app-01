package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
type ReqOverloadLifoQueue struct {
	cfg     QueueConfig
	now     time.Time
	window  OverloadWindow
	entries []OverloadEntry
	seen    map[string]string
}

// NewReqOverloadLifoQueue builds an empty queue with the given budgets.
func NewReqOverloadLifoQueue(cfg QueueConfig) *ReqOverloadLifoQueue {
	return &ReqOverloadLifoQueue{cfg: cfg, seen: make(map[string]string)}
}

// Config returns the budgets the queue was built with.
func (q *ReqOverloadLifoQueue) Config() QueueConfig {
	return q.cfg
}

// SetNow moves the queue clock used for wait limits and window stamps.
func (q *ReqOverloadLifoQueue) SetNow(now time.Time) {
}

// Enqueue appends a request, rejecting blank and duplicate identifiers.
func (q *ReqOverloadLifoQueue) Enqueue(reqID string) (OverloadEntry, error) {
	return OverloadEntry{}, errNotImplemented
}

// Dequeue removes the next request and reports entries pruned on the way.
func (q *ReqOverloadLifoQueue) Dequeue() (DequeueResult, error) {
	return DequeueResult{}, errNotImplemented
}

// PeekOrder lists queued request identifiers in dequeue order.
func (q *ReqOverloadLifoQueue) PeekOrder() []string {
	return nil
}

// Cancel removes a queued request and marks it canceled.
func (q *ReqOverloadLifoQueue) Cancel(reqID string) (OverloadEntry, error) {
	return OverloadEntry{}, errNotImplemented
}

// PruneExpired removes queued requests that waited past the limit.
func (q *ReqOverloadLifoQueue) PruneExpired() []OverloadEntry {
	return nil
}

// EnterOverload opens an overload window from the normal state.
func (q *ReqOverloadLifoQueue) EnterOverload(reason string) (OverloadWindow, error) {
	return OverloadWindow{}, errNotImplemented
}

// ExitOverload closes the window and switches the queue to draining.
func (q *ReqOverloadLifoQueue) ExitOverload() (OverloadWindow, error) {
	return OverloadWindow{}, errNotImplemented
}

// FinishDrain ends draining once the queue is empty.
func (q *ReqOverloadLifoQueue) FinishDrain() (OverloadWindow, error) {
	return OverloadWindow{}, errNotImplemented
}

// Window returns the current window record.
func (q *ReqOverloadLifoQueue) Window() OverloadWindow {
	return OverloadWindow{}
}

// Entries returns the queued requests in enqueue order.
func (q *ReqOverloadLifoQueue) Entries() []OverloadEntry {
	return nil
}

// Len reports how many requests are queued.
func (q *ReqOverloadLifoQueue) Len() int {
	return 0
}

// Snapshot serialises the queue for recovery.
func (q *ReqOverloadLifoQueue) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the queue content with a snapshot payload.
func (q *ReqOverloadLifoQueue) Restore(data []byte) error {
	return errNotImplemented
}
