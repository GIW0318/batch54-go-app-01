package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConnectionID = errors.New("invalid connection id")
	ErrConnectionExists    = errors.New("connection already exists")
	ErrConnectionNotFound  = errors.New("connection not found")
	ErrConnectionClosed    = errors.New("connection already closed")
	ErrConnectionDraining  = errors.New("connection is draining")
	ErrWriterBusy          = errors.New("connection writer is busy")
	ErrNoOpenFrame         = errors.New("connection has no frame in progress")
	ErrBacklogFull         = errors.New("connection backlog is full")
	ErrInvalidEventID      = errors.New("invalid event id")
	ErrEpochOverlap        = errors.New("event epoch overlaps the current tail")
	ErrInvalidFrame        = errors.New("invalid event frame")
	ErrBadSnapshot         = errors.New("malformed sse snapshot")
)

// Frame kinds.
const (
	FrameKindEvent     = "event"
	FrameKindHeartbeat = "heartbeat"
	FrameKindRetry     = "retry"
	FrameKindReset     = "reset"
)

// Connection states.
const (
	ConnStateOnline   = "online"
	ConnStateWriting  = "writing"
	ConnStateDraining = "draining"
	ConnStateClosed   = "closed"
)

// Resume actions.
const (
	ResumeActionContinue = "continue"
	ResumeActionReset    = "reset"
)

// SSEConfig carries the per-connection limits of the writer.
type SSEConfig struct {
	MaxBacklogFrames int
	MaxBacklogBytes  int64
	BlockTimeout     time.Duration
	DrainTimeout     time.Duration
}

// SSEFrame is one outbound frame of a connection.
type SSEFrame struct {
	Kind     string
	Event    string
	EventID  int64
	Data     []string
	RetryMS  int
	Bytes    int
	Complete bool
}

// SSEConnection is the externally visible state of one connection.
type SSEConnection struct {
	ID            string
	State         string
	LastEventID   int64
	OpenEventID   int64
	BacklogFrames int
	BacklogBytes  int64
}

// BacklogInfo reports the queued frames of one connection.
type BacklogInfo struct {
	Frames      int
	Bytes       int64
	NextEventID int64
}

// SSEStats counts what one connection has written.
type SSEStats struct {
	EventsDelivered int
	ControlFrames   int
	ResetMarkers    int
	FramesWritten   int
	BytesWritten    int64
}

// ResumeResult is the answer to a Last-Event-ID resume request.
type ResumeResult struct {
	ConnectionID string
	Action       string
	ResumeAfter  int64
	ResetMarker  SSEFrame
	HasMarker    bool
}

// EventSseFrameWriter owns the event allocator and every connection writer.
type EventSseFrameWriter struct {
	mu         sync.Mutex
	cfg        SSEConfig
	now        time.Time
	epochStart int64
	nextID     int64
	tailID     int64
	conns      map[string]*sseConn
}

type sseConn struct {
	transcript []string
	stats      SSEStats
	state      string
	lastID     int64
	open       *sseFrame
	backlog    []*sseFrame
	blockedAt  time.Time
	needsReset bool
}

type sseFrame struct {
	kind      string
	event     string
	id        int64
	data      []string
	retryMS   int
	bytes     int
	complete  bool
	startedAt time.Time
}

// NewEventSseFrameWriter creates an empty writer with the given limits.
func NewEventSseFrameWriter(cfg SSEConfig) *EventSseFrameWriter {
	return &EventSseFrameWriter{
		cfg:        cfg,
		epochStart: 1,
		nextID:     1,
		conns:      make(map[string]*sseConn),
	}
}

// Config returns the limits the writer was built with.
func (w *EventSseFrameWriter) Config() SSEConfig {
	return w.cfg
}

// SetNow moves the writer clock used for blocking and draining.
func (w *EventSseFrameWriter) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

// OpenConnection registers a new outbound connection.
func (w *EventSseFrameWriter) OpenConnection(connID string) (SSEConnection, error) {
	return SSEConnection{}, errNotImplemented
}

// CloseConnection discards any partial frame and closes the connection.
func (w *EventSseFrameWriter) CloseConnection(connID string) (SSEConnection, error) {
	return SSEConnection{}, errNotImplemented
}

// ConnectionState returns the current state of one connection.
func (w *EventSseFrameWriter) ConnectionState(connID string) (SSEConnection, error) {
	return SSEConnection{}, errNotImplemented
}

// AllocateEventID returns the next monotonic event number.
func (w *EventSseFrameWriter) AllocateEventID() int64 {
	return 0
}

// RegisterEpochStart records the first event number of a restarted allocator.
func (w *EventSseFrameWriter) RegisterEpochStart(start int64) error {
	return errNotImplemented
}

// WriteEvent writes one complete event frame on a connection.
func (w *EventSseFrameWriter) WriteEvent(connID, event string, data []string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// BeginFrame starts a frame and holds the connection writer.
func (w *EventSseFrameWriter) BeginFrame(connID, event string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// AppendData adds one data line to the open frame.
func (w *EventSseFrameWriter) AppendData(connID, data string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// CompleteFrame writes the terminating blank line of the open frame.
func (w *EventSseFrameWriter) CompleteFrame(connID string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// AbortFrame drops the whole open frame without advancing the cursor.
func (w *EventSseFrameWriter) AbortFrame(connID, reason string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// WriteHeartbeat writes a control frame that consumes no event number.
func (w *EventSseFrameWriter) WriteHeartbeat(connID string) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// WriteRetry writes a retry directive that consumes no event number.
func (w *EventSseFrameWriter) WriteRetry(connID string, retryMillis int) (SSEFrame, error) {
	return SSEFrame{}, errNotImplemented
}

// Resume answers a Last-Event-ID resume request for one connection.
func (w *EventSseFrameWriter) Resume(connID string, lastEventID int64) (ResumeResult, error) {
	return ResumeResult{}, errNotImplemented
}

// LastCompleteEventID returns the last fully written event number.
func (w *EventSseFrameWriter) LastCompleteEventID(connID string) (int64, error) {
	return 0, errNotImplemented
}

// Backlog reports queued frames and bytes of one connection.
func (w *EventSseFrameWriter) Backlog(connID string) (BacklogInfo, error) {
	return BacklogInfo{}, errNotImplemented
}

// Stats returns the write counters of one connection.
func (w *EventSseFrameWriter) Stats(connID string) (SSEStats, error) {
	return SSEStats{}, errNotImplemented
}

// Transcript returns the lines already written to one connection.
func (w *EventSseFrameWriter) Transcript(connID string) ([]string, error) {
	return nil, errNotImplemented
}

// Snapshot serialises the allocator and every connection for recovery.
func (w *EventSseFrameWriter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the writer content with a snapshot payload.
func (w *EventSseFrameWriter) Restore(data []byte) error {
	return errNotImplemented
}
