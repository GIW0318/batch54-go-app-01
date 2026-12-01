package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidGate     = errors.New("invalid signal gate")
	ErrInvalidTimeout  = errors.New("invalid gate timeout")
	ErrGateExists      = errors.New("signal gate already exists")
	ErrGateNotFound    = errors.New("signal gate not found")
	ErrInvalidSignal   = errors.New("invalid signal")
	ErrSignalCacheFull = errors.New("signal cache is full")
	ErrNoSignalPending = errors.New("no pending signal")
	ErrGateReleased    = errors.New("signal gate already released")
	ErrGateExpired     = errors.New("signal gate already timed out")
	ErrGateCancelled   = errors.New("signal gate already cancelled")
	ErrGateClosed      = errors.New("signal gate already closed")
	ErrNotDue          = errors.New("gate deadline not reached")
	ErrBadSnapshot     = errors.New("malformed gate snapshot")
)

// Signal gate states.
const (
	GateWaiting   = "waiting"
	GateReleased  = "released"
	GateTimedOut  = "timed_out"
	GateCancelled = "cancelled"
)

// Cached signal states.
const (
	SignalCached    = "cached"
	SignalConsumed  = "consumed"
	SignalDiscarded = "discarded"
)

// Close and discard reasons recorded on gates and cached signals.
const (
	GateCloseDeadline      = "deadline_reached"
	DiscardReasonTimeout   = "gate_timed_out"
	DiscardReasonCancelled = "gate_cancelled"
)

// GateConfig carries the hard limits of the wait gate.
type GateConfig struct {
	MaxCachedSignals int
	DefaultTimeout   time.Duration
	MaxTimeout       time.Duration
	SignalTTL        time.Duration
}

// Signal is one external confirmation delivered towards a gate.
type Signal struct {
	ID            string
	GateID        string
	Payload       string
	State         string
	ReceivedAt    time.Time
	ExpiresAt     time.Time
	DiscardReason string
}

// SignalGate is the wait gate of one job phase.
type SignalGate struct {
	ID          string
	JobID       string
	State       string
	Attempt     int
	OpenedAt    time.Time
	Deadline    time.Time
	ReleasedBy  string
	CloseReason string
}

// JobSignalWaitGate owns wait gates and their early signal caches.
type JobSignalWaitGate struct {
	mu      sync.Mutex
	cfg     GateConfig
	now     time.Time
	gates   map[string]*SignalGate
	signals map[string][]*Signal
}

// NewJobSignalWaitGate builds an empty gate registry with the given limits.
func NewJobSignalWaitGate(cfg GateConfig) *JobSignalWaitGate {
	return &JobSignalWaitGate{
		cfg:     cfg,
		gates:   make(map[string]*SignalGate),
		signals: make(map[string][]*Signal),
	}
}

// Config returns the limits the gate was built with.
func (g *JobSignalWaitGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the gate clock.
func (g *JobSignalWaitGate) SetNow(now time.Time) {
}

// OpenGate opens (or retries) the wait gate of a job phase.
func (g *JobSignalWaitGate) OpenGate(gateID, jobID string, timeout time.Duration) (SignalGate, error) {
	return SignalGate{}, errNotImplemented
}

// DeliverSignal caches an externally delivered signal for a gate.
func (g *JobSignalWaitGate) DeliverSignal(gateID, signalID, payload string) (Signal, error) {
	return Signal{}, errNotImplemented
}

// CachedSignals lists the signals still waiting in a gate cache.
func (g *JobSignalWaitGate) CachedSignals(gateID string) []Signal {
	return nil
}

// DiscardedSignals lists the signals discarded from a gate cache.
func (g *JobSignalWaitGate) DiscardedSignals(gateID string) []Signal {
	return nil
}

// ConsumeSignal releases a waiting gate with its first pending signal.
func (g *JobSignalWaitGate) ConsumeSignal(gateID string) (Signal, error) {
	return Signal{}, errNotImplemented
}

// ExpireGate closes a waiting gate whose deadline has been reached.
func (g *JobSignalWaitGate) ExpireGate(gateID string) (SignalGate, error) {
	return SignalGate{}, errNotImplemented
}

// CancelGate closes a waiting gate and discards its cached signals.
func (g *JobSignalWaitGate) CancelGate(gateID, reason string) (SignalGate, error) {
	return SignalGate{}, errNotImplemented
}

// GateState returns a copy of the gate record.
func (g *JobSignalWaitGate) GateState(gateID string) (SignalGate, bool) {
	return SignalGate{}, false
}

type gateSnapshot struct {
	Now     time.Time           `json:"now"`
	Gates   []SignalGate        `json:"gates"`
	Signals map[string][]Signal `json:"signals"`
}

// Snapshot serialises every gate and signal cache for recovery.
func (g *JobSignalWaitGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate content with a snapshot payload.
func (g *JobSignalWaitGate) Restore(data []byte) error {
	return errNotImplemented
}
