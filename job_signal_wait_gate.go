package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	GateCloseDeadline          = "deadline_reached"
	DiscardReasonTimeout       = "gate_timed_out"
	DiscardReasonCancelled     = "gate_cancelled"
	DiscardReasonSignalExpired = "signal_ttl_expired"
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
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// nowLocked returns the injected clock, falling back to wall time. The caller
// must hold g.mu.
func (g *JobSignalWaitGate) nowLocked() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

func blankIdentifier(id string) bool {
	return strings.TrimSpace(id) == ""
}

func signalExpired(signal *Signal, now time.Time) bool {
	if signal.ExpiresAt.IsZero() {
		return false
	}
	return !now.Before(signal.ExpiresAt)
}

// discardCachedLocked moves every still-cached signal of a gate to discarded
// with the given reason. The caller must hold g.mu.
func (g *JobSignalWaitGate) discardCachedLocked(gateID, reason string) {
	for _, signal := range g.signals[gateID] {
		if signal.State == SignalCached {
			signal.State = SignalDiscarded
			signal.DiscardReason = reason
		}
	}
}

// OpenGate opens (or retries) the wait gate of a job phase.
func (g *JobSignalWaitGate) OpenGate(gateID, jobID string, timeout time.Duration) (SignalGate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(gateID) || blankIdentifier(jobID) {
		return SignalGate{}, ErrInvalidGate
	}
	if timeout < 0 || timeout > g.cfg.MaxTimeout {
		return SignalGate{}, ErrInvalidTimeout
	}
	if timeout == 0 {
		timeout = g.cfg.DefaultTimeout
	}
	now := g.nowLocked()

	if existing, ok := g.gates[gateID]; ok {
		switch existing.State {
		case GateWaiting, GateReleased:
			return *existing, ErrGateExists
		case GateTimedOut, GateCancelled:
			existing.JobID = jobID
			existing.State = GateWaiting
			existing.Attempt++
			existing.OpenedAt = now
			existing.Deadline = now.Add(timeout)
			existing.ReleasedBy = ""
			existing.CloseReason = ""
			g.signals[gateID] = make([]*Signal, 0)
			return *existing, nil
		default:
			return *existing, ErrGateExists
		}
	}

	gate := &SignalGate{
		ID:       gateID,
		JobID:    jobID,
		State:    GateWaiting,
		Attempt:  1,
		OpenedAt: now,
		Deadline: now.Add(timeout),
	}
	g.gates[gateID] = gate
	if _, ok := g.signals[gateID]; !ok {
		g.signals[gateID] = make([]*Signal, 0)
	}
	return *gate, nil
}

// DeliverSignal caches an externally delivered signal for a gate.
func (g *JobSignalWaitGate) DeliverSignal(gateID, signalID, payload string) (Signal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(gateID) || blankIdentifier(signalID) {
		return Signal{}, ErrInvalidSignal
	}
	now := g.nowLocked()
	records := g.signals[gateID]

	for _, record := range records {
		if record.ID == signalID {
			return *record, nil
		}
	}

	if gate, ok := g.gates[gateID]; ok {
		switch gate.State {
		case GateReleased, GateTimedOut, GateCancelled:
			return Signal{}, ErrGateClosed
		}
	}

	cachedCount := 0
	for _, record := range records {
		if record.State == SignalCached {
			cachedCount++
		}
	}
	if cachedCount >= g.cfg.MaxCachedSignals {
		return Signal{}, ErrSignalCacheFull
	}

	signal := &Signal{
		ID:         signalID,
		GateID:     gateID,
		Payload:    payload,
		State:      SignalCached,
		ReceivedAt: now,
		ExpiresAt:  now.Add(g.cfg.SignalTTL),
	}
	g.signals[gateID] = append(records, signal)
	return *signal, nil
}

// CachedSignals lists the signals still waiting in a gate cache.
func (g *JobSignalWaitGate) CachedSignals(gateID string) []Signal {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.signalsInStateLocked(gateID, SignalCached)
}

// DiscardedSignals lists the signals discarded from a gate cache.
func (g *JobSignalWaitGate) DiscardedSignals(gateID string) []Signal {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.signalsInStateLocked(gateID, SignalDiscarded)
}

func (g *JobSignalWaitGate) signalsInStateLocked(gateID, state string) []Signal {
	records := g.signals[gateID]
	result := make([]Signal, 0, len(records))
	for _, record := range records {
		if record.State == state {
			result = append(result, *record)
		}
	}
	return result
}

// ConsumeSignal releases a waiting gate with its first pending signal.
func (g *JobSignalWaitGate) ConsumeSignal(gateID string) (Signal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	gate, ok := g.gates[gateID]
	if !ok {
		return Signal{}, ErrGateNotFound
	}
	switch gate.State {
	case GateReleased:
		return Signal{}, ErrGateReleased
	case GateTimedOut:
		return Signal{}, ErrGateExpired
	case GateCancelled:
		return Signal{}, ErrGateCancelled
	case GateWaiting:
	default:
		return Signal{}, ErrGateClosed
	}

	now := g.nowLocked()
	var chosen *Signal
	for _, record := range g.signals[gateID] {
		if record.State != SignalCached {
			continue
		}
		if signalExpired(record, now) {
			record.State = SignalDiscarded
			record.DiscardReason = DiscardReasonSignalExpired
			continue
		}
		chosen = record
		break
	}
	if chosen == nil {
		return Signal{}, ErrNoSignalPending
	}

	chosen.State = SignalConsumed
	gate.State = GateReleased
	gate.ReleasedBy = chosen.ID
	return *chosen, nil
}

// ExpireGate closes a waiting gate whose deadline has been reached.
func (g *JobSignalWaitGate) ExpireGate(gateID string) (SignalGate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	gate, ok := g.gates[gateID]
	if !ok {
		return SignalGate{}, ErrGateNotFound
	}
	switch gate.State {
	case GateTimedOut:
		return *gate, ErrGateExpired
	case GateReleased:
		return *gate, ErrGateReleased
	case GateCancelled:
		return *gate, ErrGateCancelled
	case GateWaiting:
		if g.nowLocked().Before(gate.Deadline) {
			return *gate, ErrNotDue
		}
		gate.State = GateTimedOut
		gate.CloseReason = GateCloseDeadline
		g.discardCachedLocked(gateID, DiscardReasonTimeout)
		return *gate, nil
	default:
		return *gate, ErrGateClosed
	}
}

// CancelGate closes a waiting gate and discards its cached signals.
func (g *JobSignalWaitGate) CancelGate(gateID, reason string) (SignalGate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	gate, ok := g.gates[gateID]
	if !ok {
		return SignalGate{}, ErrGateNotFound
	}
	switch gate.State {
	case GateCancelled:
		return *gate, ErrGateCancelled
	case GateReleased:
		return *gate, ErrGateReleased
	case GateTimedOut:
		return *gate, ErrGateExpired
	case GateWaiting:
		gate.State = GateCancelled
		gate.CloseReason = reason
		g.discardCachedLocked(gateID, DiscardReasonCancelled)
		return *gate, nil
	default:
		return *gate, ErrGateClosed
	}
}

// GateState returns a copy of the gate record.
func (g *JobSignalWaitGate) GateState(gateID string) (SignalGate, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	gate, ok := g.gates[gateID]
	if !ok {
		return SignalGate{}, false
	}
	return *gate, true
}

type gateSnapshot struct {
	Now     time.Time           `json:"now"`
	Gates   []SignalGate        `json:"gates"`
	Signals map[string][]Signal `json:"signals"`
}

// Snapshot serialises every gate and signal cache for recovery.
func (g *JobSignalWaitGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := gateSnapshot{
		Now:     g.nowLocked(),
		Gates:   make([]SignalGate, 0, len(g.gates)),
		Signals: make(map[string][]Signal, len(g.signals)),
	}
	gateIDs := make([]string, 0, len(g.gates))
	for gateID := range g.gates {
		gateIDs = append(gateIDs, gateID)
	}
	sort.Strings(gateIDs)
	for _, gateID := range gateIDs {
		snapshot.Gates = append(snapshot.Gates, *g.gates[gateID])
	}
	for gateID, records := range g.signals {
		copied := make([]Signal, 0, len(records))
		for _, record := range records {
			copied = append(copied, *record)
		}
		snapshot.Signals[gateID] = copied
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate content with a snapshot payload.
func (g *JobSignalWaitGate) Restore(data []byte) error {
	var snapshot gateSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	gates := make(map[string]*SignalGate, len(snapshot.Gates))
	for i := range snapshot.Gates {
		gate := snapshot.Gates[i]
		if gate.ID == "" {
			return ErrBadSnapshot
		}
		copied := gate
		gates[gate.ID] = &copied
	}
	signals := make(map[string][]*Signal, len(snapshot.Signals))
	for gateID, records := range snapshot.Signals {
		copiedRecords := make([]*Signal, 0, len(records))
		for i := range records {
			record := records[i]
			if record.ID == "" {
				return ErrBadSnapshot
			}
			copied := record
			copiedRecords = append(copiedRecords, &copied)
		}
		signals[gateID] = copiedRecords
	}

	g.gates = gates
	g.signals = signals
	return nil
}
