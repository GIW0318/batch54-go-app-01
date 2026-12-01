package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	transcript   []string
	stats        SSEStats
	state        string
	lastID       int64
	open         *sseFrame
	backlog      []*sseFrame
	backlogBytes int64
	needsReset   bool
	resetReason  string
	drainStarted time.Time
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
		now:        time.Now(),
		epochStart: 1,
		nextID:     1,
		conns:      make(map[string]*sseConn),
	}
}

// Config returns the limits the writer was built with.
func (w *EventSseFrameWriter) Config() SSEConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// SetNow moves the writer clock used for blocking and draining.
func (w *EventSseFrameWriter) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
	for _, conn := range w.conns {
		w.refreshConn(conn)
	}
}

// OpenConnection registers a new outbound connection.
func (w *EventSseFrameWriter) OpenConnection(connID string) (SSEConnection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConnectionID(connID); err != nil {
		return SSEConnection{}, err
	}
	if _, ok := w.conns[connID]; ok {
		return SSEConnection{}, ErrConnectionExists
	}
	conn := &sseConn{state: ConnStateOnline}
	w.conns[connID] = conn
	return projectConnection(connID, conn), nil
}

// CloseConnection discards any partial frame and closes the connection.
func (w *EventSseFrameWriter) CloseConnection(connID string) (SSEConnection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEConnection{}, err
	}
	if conn.state == ConnStateClosed {
		return SSEConnection{}, ErrConnectionClosed
	}
	w.closeConnState(conn)
	return projectConnection(connID, conn), nil
}

// ConnectionState returns the current state of one connection.
func (w *EventSseFrameWriter) ConnectionState(connID string) (SSEConnection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEConnection{}, err
	}
	w.refreshConn(conn)
	return projectConnection(connID, conn), nil
}

// AllocateEventID returns the next monotonic event number.
func (w *EventSseFrameWriter) AllocateEventID() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.allocateEventIDLocked()
}

// RegisterEpochStart records the first event number of a restarted allocator.
func (w *EventSseFrameWriter) RegisterEpochStart(start int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if start <= w.tailID {
		return ErrEpochOverlap
	}
	w.epochStart = start
	w.nextID = start
	return nil
}

// WriteEvent writes one complete event frame on a connection.
func (w *EventSseFrameWriter) WriteEvent(connID, event string, data []string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}

	if conn.state == ConnStateWriting {
		prospective := newEventFrame(w.nextEventIDLocked(), event, data, false, w.now)
		if !w.backlogFits(conn, prospective.bytes) {
			return SSEFrame{}, ErrBacklogFull
		}
		frame := newEventFrame(w.allocateEventIDLocked(), event, data, false, w.now)
		conn.backlog = append(conn.backlog, frame)
		conn.backlogBytes += int64(frame.bytes)
		return publicFrame(frame), nil
	}

	// An aborted frame can leave already queued events behind. They were
	// accepted before this new event, so drain them (and any pending reset
	// marker) before writing the new frame.
	w.prepareEventWriter(conn)
	id := w.allocateEventIDLocked()
	frame := newEventFrame(id, event, data, true, w.now)
	return w.commitFrame(conn, frame), nil
}

// BeginFrame starts a frame and holds the connection writer.
func (w *EventSseFrameWriter) BeginFrame(connID, event string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.state == ConnStateWriting || conn.open != nil {
		return SSEFrame{}, ErrWriterBusy
	}

	w.prepareEventWriter(conn)
	id := w.allocateEventIDLocked()
	conn.open = newEventFrame(id, event, nil, false, w.now)
	conn.state = ConnStateWriting
	return publicFrame(conn.open), nil
}

// AppendData adds one data line to the open frame.
func (w *EventSseFrameWriter) AppendData(connID, data string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.open == nil {
		return SSEFrame{}, ErrNoOpenFrame
	}
	conn.open.data = append(conn.open.data, data)
	conn.open.bytes = frameBytes(frameLines(conn.open))
	return publicFrame(conn.open), nil
}

// CompleteFrame writes the terminating blank line of the open frame.
func (w *EventSseFrameWriter) CompleteFrame(connID string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.open == nil {
		return SSEFrame{}, ErrNoOpenFrame
	}

	frame := conn.open
	conn.open = nil
	conn.state = ConnStateOnline
	completed := w.commitFrame(conn, frame)
	w.flushBacklog(conn)
	return completed, nil
}

// AbortFrame drops the whole open frame without advancing the cursor.
func (w *EventSseFrameWriter) AbortFrame(connID, reason string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.open == nil {
		return SSEFrame{}, ErrNoOpenFrame
	}

	aborted := conn.open
	conn.open = nil
	conn.state = ConnStateOnline
	conn.needsReset = true
	conn.resetReason = reason
	return publicFrame(aborted), nil
}

// WriteHeartbeat writes a control frame that consumes no event number.
func (w *EventSseFrameWriter) WriteHeartbeat(connID string) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.open != nil || conn.state == ConnStateWriting {
		return SSEFrame{}, ErrWriterBusy
	}
	w.flushBacklog(conn)

	frame := &sseFrame{
		kind:     FrameKindHeartbeat,
		event:    "heartbeat",
		bytes:    frameBytes([]string{": heartbeat", ""}),
		complete: true,
	}
	return w.commitFrame(conn, frame), nil
}

// WriteRetry writes a retry directive that consumes no event number.
func (w *EventSseFrameWriter) WriteRetry(connID string, retryMillis int) (SSEFrame, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEFrame{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return SSEFrame{}, err
	}
	if conn.open != nil || conn.state == ConnStateWriting {
		return SSEFrame{}, ErrWriterBusy
	}
	w.flushBacklog(conn)

	frame := &sseFrame{
		kind:     FrameKindRetry,
		event:    "retry",
		retryMS:  retryMillis,
		bytes:    frameBytes([]string{fmt.Sprintf("retry: %d", retryMillis), ""}),
		complete: true,
	}
	return w.commitFrame(conn, frame), nil
}

// Resume answers a Last-Event-ID resume request for one connection.
func (w *EventSseFrameWriter) Resume(connID string, lastEventID int64) (ResumeResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return ResumeResult{}, err
	}
	w.refreshConn(conn)
	if err := writableState(conn); err != nil {
		return ResumeResult{}, err
	}
	if lastEventID < 0 {
		return ResumeResult{}, ErrInvalidEventID
	}

	if lastEventID >= w.epochStart && lastEventID <= w.tailID {
		return ResumeResult{
			ConnectionID: connID,
			Action:       ResumeActionContinue,
			ResumeAfter:  lastEventID,
		}, nil
	}

	if conn.open != nil || conn.state == ConnStateWriting {
		return ResumeResult{}, ErrWriterBusy
	}
	marker := w.emitResetMarker(conn)
	return ResumeResult{
		ConnectionID: connID,
		Action:       ResumeActionReset,
		ResumeAfter:  w.tailID,
		ResetMarker:  marker,
		HasMarker:    true,
	}, nil
}

// LastCompleteEventID returns the last fully written event number.
func (w *EventSseFrameWriter) LastCompleteEventID(connID string) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return 0, err
	}
	return conn.lastID, nil
}

// Backlog reports queued frames and bytes of one connection.
func (w *EventSseFrameWriter) Backlog(connID string) (BacklogInfo, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return BacklogInfo{}, err
	}
	w.refreshConn(conn)
	return BacklogInfo{
		Frames:      len(conn.backlog),
		Bytes:       conn.backlogBytes,
		NextEventID: w.nextEventIDLocked(),
	}, nil
}

// Stats returns the write counters of one connection.
func (w *EventSseFrameWriter) Stats(connID string) (SSEStats, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return SSEStats{}, err
	}
	w.refreshConn(conn)
	return conn.stats, nil
}

// Transcript returns the lines already written to one connection.
func (w *EventSseFrameWriter) Transcript(connID string) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	conn, err := w.lookupConnection(connID)
	if err != nil {
		return nil, err
	}
	w.refreshConn(conn)
	return append([]string(nil), conn.transcript...), nil
}

// Snapshot serialises the allocator and every connection for recovery.
func (w *EventSseFrameWriter) Snapshot() ([]byte, error) {
	w.mu.Lock()
	snap := snapshot{
		Version:    snapshotVersion,
		Config:     w.cfg,
		Now:        w.now,
		EpochStart: w.epochStart,
		NextID:     w.nextID,
		TailID:     w.tailID,
	}
	ids := make([]string, 0, len(w.conns))
	for id := range w.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap.Connections = make([]connectionSnapshot, 0, len(ids))
	for _, id := range ids {
		conn := w.conns[id]
		w.refreshConn(conn)
		cs := connectionSnapshot{
			ID:           id,
			State:        conn.state,
			LastEventID:  conn.lastID,
			Stats:        conn.stats,
			Transcript:   append([]string(nil), conn.transcript...),
			BacklogBytes: conn.backlogBytes,
			NeedsReset:   conn.needsReset,
			ResetReason:  conn.resetReason,
			DrainStarted: conn.drainStarted,
		}
		if conn.open != nil {
			frame := frameSnapshotOf(conn.open)
			cs.Open = &frame
		}
		cs.Backlog = make([]frameSnapshot, 0, len(conn.backlog))
		for _, frame := range conn.backlog {
			cs.Backlog = append(cs.Backlog, frameSnapshotOf(frame))
		}
		snap.Connections = append(snap.Connections, cs)
	}
	w.mu.Unlock()

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the writer content with a snapshot payload.
func (w *EventSseFrameWriter) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return ErrBadSnapshot
	}

	conns := make(map[string]*sseConn, len(snap.Connections))
	for _, stored := range snap.Connections {
		conn := &sseConn{
			state:        stored.State,
			lastID:       stored.LastEventID,
			stats:        stored.Stats,
			transcript:   append([]string(nil), stored.Transcript...),
			backlog:      make([]*sseFrame, 0, len(stored.Backlog)),
			needsReset:   stored.NeedsReset,
			resetReason:  stored.ResetReason,
			drainStarted: stored.DrainStarted,
		}
		if stored.Open != nil {
			frame := frameFromSnapshot(*stored.Open)
			conn.open = &frame
		}
		for _, storedFrame := range stored.Backlog {
			frame := frameFromSnapshot(storedFrame)
			conn.backlog = append(conn.backlog, &frame)
			conn.backlogBytes += int64(frame.bytes)
		}
		conns[stored.ID] = conn
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = snap.Config
	w.now = snap.Now
	w.epochStart = snap.EpochStart
	w.nextID = snap.NextID
	w.tailID = snap.TailID
	w.conns = conns
	return nil
}

func validateConnectionID(connID string) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidConnectionID
	}
	return nil
}

func (w *EventSseFrameWriter) lookupConnection(connID string) (*sseConn, error) {
	if err := validateConnectionID(connID); err != nil {
		return nil, err
	}
	conn, ok := w.conns[connID]
	if !ok {
		return nil, ErrConnectionNotFound
	}
	return conn, nil
}

func writableState(conn *sseConn) error {
	switch conn.state {
	case ConnStateClosed:
		return ErrConnectionClosed
	case ConnStateDraining:
		return ErrConnectionDraining
	default:
		return nil
	}
}

func projectConnection(connID string, conn *sseConn) SSEConnection {
	out := SSEConnection{
		ID:            connID,
		State:         conn.state,
		LastEventID:   conn.lastID,
		BacklogFrames: len(conn.backlog),
		BacklogBytes:  conn.backlogBytes,
	}
	if conn.open != nil {
		out.OpenEventID = conn.open.id
	}
	return out
}

// refreshConn applies the wall-clock limits. The drain window starts when
// the frame first exceeded BlockTimeout, not when the timeout was observed;
// a late poll therefore cannot extend a connection's lifetime.
func (w *EventSseFrameWriter) refreshConn(conn *sseConn) {
	if conn == nil || conn.state == ConnStateClosed {
		return
	}
	if conn.state == ConnStateDraining {
		if w.drainDeadlineReached(conn) {
			w.closeConnState(conn)
		}
		return
	}
	if conn.state != ConnStateWriting || conn.open == nil || w.cfg.BlockTimeout < 0 {
		return
	}
	if w.now.Sub(conn.open.startedAt) <= w.cfg.BlockTimeout {
		return
	}

	conn.state = ConnStateDraining
	conn.drainStarted = conn.open.startedAt.Add(w.cfg.BlockTimeout)
	conn.backlog = nil
	conn.backlogBytes = 0
	if w.drainDeadlineReached(conn) {
		w.closeConnState(conn)
	}
}

func (w *EventSseFrameWriter) drainDeadlineReached(conn *sseConn) bool {
	if w.cfg.DrainTimeout <= 0 {
		return true
	}
	return !w.now.Before(conn.drainStarted.Add(w.cfg.DrainTimeout))
}

func (w *EventSseFrameWriter) closeConnState(conn *sseConn) {
	conn.state = ConnStateClosed
	conn.open = nil
	conn.backlog = nil
	conn.backlogBytes = 0
	conn.drainStarted = time.Time{}
}

func (w *EventSseFrameWriter) allocateEventIDLocked() int64 {
	id := w.nextEventIDLocked()
	w.nextID = id + 1
	if id > w.tailID {
		w.tailID = id
	}
	return id
}

func (w *EventSseFrameWriter) nextEventIDLocked() int64 {
	if w.nextID < w.epochStart {
		return w.epochStart
	}
	return w.nextID
}

func (w *EventSseFrameWriter) backlogFits(conn *sseConn, frameBytes int) bool {
	if w.cfg.MaxBacklogFrames >= 0 && len(conn.backlog)+1 > w.cfg.MaxBacklogFrames {
		return false
	}
	if w.cfg.MaxBacklogBytes >= 0 && conn.backlogBytes+int64(frameBytes) > w.cfg.MaxBacklogBytes {
		return false
	}
	return true
}

func (w *EventSseFrameWriter) prepareEventWriter(conn *sseConn) {
	if conn.needsReset {
		w.emitResetMarker(conn)
	}
	w.flushBacklog(conn)
}

func (w *EventSseFrameWriter) flushBacklog(conn *sseConn) {
	if len(conn.backlog) == 0 {
		return
	}
	if conn.needsReset {
		w.emitResetMarker(conn)
	}
	pending := conn.backlog
	conn.backlog = nil
	conn.backlogBytes = 0
	for _, frame := range pending {
		w.commitFrame(conn, frame)
	}
}

func (w *EventSseFrameWriter) emitResetMarker(conn *sseConn) SSEFrame {
	data := []string(nil)
	if conn.resetReason != "" {
		data = []string{conn.resetReason}
	}
	frame := &sseFrame{
		kind:     FrameKindReset,
		event:    "reset",
		data:     data,
		complete: true,
	}
	frame.bytes = frameBytes(frameLines(frame))
	conn.needsReset = false
	conn.resetReason = ""
	return w.commitFrame(conn, frame)
}

func (w *EventSseFrameWriter) commitFrame(conn *sseConn, frame *sseFrame) SSEFrame {
	lines := frameLines(frame)
	conn.transcript = append(conn.transcript, lines...)
	frame.bytes = frameBytes(lines)
	frame.complete = true
	conn.stats.FramesWritten++
	conn.stats.BytesWritten += int64(frame.bytes)

	switch frame.kind {
	case FrameKindEvent:
		conn.lastID = frame.id
		conn.stats.EventsDelivered++
	case FrameKindHeartbeat, FrameKindRetry:
		conn.stats.ControlFrames++
	case FrameKindReset:
		conn.stats.ResetMarkers++
	}
	return publicFrame(frame)
}

func newEventFrame(id int64, event string, data []string, complete bool, now time.Time) *sseFrame {
	frame := &sseFrame{
		kind:      FrameKindEvent,
		event:     event,
		id:        id,
		data:      append([]string(nil), data...),
		complete:  complete,
		startedAt: now,
	}
	frame.bytes = frameBytes(frameLines(frame))
	return frame
}

func frameLines(frame *sseFrame) []string {
	switch frame.kind {
	case FrameKindEvent:
		lines := []string{
			fmt.Sprintf("id: %d", frame.id),
			"event: " + frame.event,
		}
		for _, data := range frame.data {
			lines = append(lines, "data: "+data)
		}
		return append(lines, "")
	case FrameKindHeartbeat:
		return []string{": heartbeat", ""}
	case FrameKindRetry:
		return []string{fmt.Sprintf("retry: %d", frame.retryMS), ""}
	case FrameKindReset:
		lines := []string{"id: 0", "event: reset"}
		for _, data := range frame.data {
			lines = append(lines, "data: "+data)
		}
		return append(lines, "")
	default:
		return nil
	}
}

func frameBytes(lines []string) int {
	total := 0
	for _, line := range lines {
		total += len(line) + 1
	}
	return total
}

func publicFrame(frame *sseFrame) SSEFrame {
	return SSEFrame{
		Kind:     frame.kind,
		Event:    frame.event,
		EventID:  frame.id,
		Data:     append([]string(nil), frame.data...),
		RetryMS:  frame.retryMS,
		Bytes:    frame.bytes,
		Complete: frame.complete,
	}
}

const snapshotVersion = 1

type snapshot struct {
	Version     int                  `json:"version"`
	Config      SSEConfig            `json:"config"`
	Now         time.Time            `json:"now"`
	EpochStart  int64                `json:"epoch_start"`
	NextID      int64                `json:"next_id"`
	TailID      int64                `json:"tail_id"`
	Connections []connectionSnapshot `json:"connections"`
}

type connectionSnapshot struct {
	ID           string          `json:"id"`
	State        string          `json:"state"`
	LastEventID  int64           `json:"last_event_id"`
	Stats        SSEStats        `json:"stats"`
	Transcript   []string        `json:"transcript"`
	Backlog      []frameSnapshot `json:"backlog"`
	BacklogBytes int64           `json:"backlog_bytes"`
	Open         *frameSnapshot  `json:"open,omitempty"`
	NeedsReset   bool            `json:"needs_reset"`
	ResetReason  string          `json:"reset_reason"`
	DrainStarted time.Time       `json:"drain_started"`
}

type frameSnapshot struct {
	Kind      string    `json:"kind"`
	Event     string    `json:"event"`
	EventID   int64     `json:"event_id"`
	Data      []string  `json:"data"`
	RetryMS   int       `json:"retry_ms"`
	Bytes     int       `json:"bytes"`
	Complete  bool      `json:"complete"`
	StartedAt time.Time `json:"started_at"`
}

func frameSnapshotOf(frame *sseFrame) frameSnapshot {
	return frameSnapshot{
		Kind:      frame.kind,
		Event:     frame.event,
		EventID:   frame.id,
		Data:      append([]string(nil), frame.data...),
		RetryMS:   frame.retryMS,
		Bytes:     frame.bytes,
		Complete:  frame.complete,
		StartedAt: frame.startedAt,
	}
}

func frameFromSnapshot(stored frameSnapshot) sseFrame {
	frame := sseFrame{
		kind:      stored.Kind,
		event:     stored.Event,
		id:        stored.EventID,
		data:      append([]string(nil), stored.Data...),
		retryMS:   stored.RetryMS,
		complete:  stored.Complete,
		startedAt: stored.StartedAt,
	}
	frame.bytes = frameBytes(frameLines(&frame))
	return frame
}

func validateSnapshot(snap *snapshot) error {
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.EpochStart <= 0 || snap.TailID < 0 || snap.NextID <= snap.TailID || snap.NextID < snap.EpochStart {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snap.Connections))
	for _, conn := range snap.Connections {
		if validateConnectionID(conn.ID) != nil {
			return ErrBadSnapshot
		}
		if _, ok := seen[conn.ID]; ok {
			return ErrBadSnapshot
		}
		seen[conn.ID] = struct{}{}
		if !validConnectionState(conn.State) || conn.LastEventID < 0 || conn.LastEventID > snap.TailID {
			return ErrBadSnapshot
		}
		if conn.Stats.EventsDelivered < 0 || conn.Stats.ControlFrames < 0 || conn.Stats.ResetMarkers < 0 ||
			conn.Stats.FramesWritten < 0 || conn.Stats.BytesWritten < 0 {
			return ErrBadSnapshot
		}
		switch conn.State {
		case ConnStateClosed:
			if conn.Open != nil || len(conn.Backlog) != 0 || conn.BacklogBytes != 0 {
				return ErrBadSnapshot
			}
		case ConnStateOnline:
			if conn.Open != nil {
				return ErrBadSnapshot
			}
		case ConnStateWriting:
			if conn.Open == nil {
				return ErrBadSnapshot
			}
		case ConnStateDraining:
			if len(conn.Backlog) != 0 || conn.BacklogBytes != 0 {
				return ErrBadSnapshot
			}
		}
		if conn.Open != nil {
			if conn.Open.Bytes != frameBytes(frameLines(&sseFrame{
				kind:    conn.Open.Kind,
				event:   conn.Open.Event,
				id:      conn.Open.EventID,
				data:    conn.Open.Data,
				retryMS: conn.Open.RetryMS,
			})) {
				return ErrBadSnapshot
			}
			if err := validateEventFrame(*conn.Open, snap.TailID); err != nil {
				return ErrBadSnapshot
			}
		}
		var backlogBytes int64
		for _, frame := range conn.Backlog {
			if frame.Bytes != frameBytes(frameLines(&sseFrame{
				kind:    frame.Kind,
				event:   frame.Event,
				id:      frame.EventID,
				data:    frame.Data,
				retryMS: frame.RetryMS,
			})) {
				return ErrBadSnapshot
			}
			if err := validateEventFrame(frame, snap.TailID); err != nil {
				return ErrBadSnapshot
			}
			backlogBytes += int64(frameBytes(frameLines(&sseFrame{
				kind:    frame.Kind,
				event:   frame.Event,
				id:      frame.EventID,
				data:    frame.Data,
				retryMS: frame.RetryMS,
			})))
		}
		if backlogBytes != conn.BacklogBytes {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validConnectionState(state string) bool {
	switch state {
	case ConnStateOnline, ConnStateWriting, ConnStateDraining, ConnStateClosed:
		return true
	default:
		return false
	}
}

func validateEventFrame(frame frameSnapshot, tail int64) error {
	if frame.Kind != FrameKindEvent || frame.EventID <= 0 || frame.EventID > tail {
		return ErrBadSnapshot
	}
	if frame.Complete {
		return ErrBadSnapshot
	}
	return nil
}
