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
	ErrInvalidRequestID = errors.New("invalid request id")
	ErrUnknownLevel     = errors.New("shed level not configured")
	ErrRequestInFlight  = errors.New("request already admitted")
	ErrNotAdmitted      = errors.New("request is not in flight")
	ErrBadSnapshot      = errors.New("malformed shed level snapshot")
)

// Load-shedding levels, ordered from the least to the most restrictive.
const (
	LevelNormal   = "normal"
	LevelWatch    = "watch"
	LevelSevere   = "severe"
	LevelCritical = "critical"
)

// Admission limit items reported on a rejection.
const (
	LimitRatio    = "admit_ratio"
	LimitInFlight = "in_flight"
)

// ShedLevel is one row of the externally issued load-shedding table.
type ShedLevel struct {
	Level       string
	AdmitRatio  int
	MaxInFlight int
}

// ShedConfig carries the level table and the signal audit budget.
type ShedConfig struct {
	Levels     []ShedLevel
	MaxSignals int
}

// LevelSignal is one externally issued load-shedding level signal.
type LevelSignal struct {
	Generation uint64
	Level      string
	Source     string
	IssuedAt   time.Time
}

// SignalAck reports how a level signal was handled.
type SignalAck struct {
	Generation  uint64
	Level       string
	Applied     bool
	Reason      string
	EffectiveAt time.Time
}

// Admission is the verdict for one request entering the system.
type Admission struct {
	RequestID  string
	Admitted   bool
	Level      string
	LimitItem  string
	Reason     string
	InFlight   int
	Generation uint64
	DecidedAt  time.Time
}

// shedSnapshot is the on-wire form of a ReqShedLevelTable snapshot.
type shedSnapshot struct {
	Level        string         `json:"level"`
	Generation   uint64         `json:"generation"`
	InFlight     []string       `json:"in_flight"`
	RatioCredits map[string]int `json:"ratio_credits"`
	Signals      []LevelSignal  `json:"signals"`
}

// ReqShedLevelTable executes externally issued load-shedding levels.
type ReqShedLevelTable struct {
	mu         sync.RWMutex
	cfg        ShedConfig
	levels     map[string]ShedLevel
	ordered    []ShedLevel
	now        time.Time
	level      string
	generation uint64
	credits    map[string]int
	inFlight   map[string]struct{}
	signals    []LevelSignal
}

// NewReqShedLevelTable builds a table that starts at the normal level.
func NewReqShedLevelTable(cfg ShedConfig) *ReqShedLevelTable {
	copied := ShedConfig{
		Levels:     append([]ShedLevel(nil), cfg.Levels...),
		MaxSignals: cfg.MaxSignals,
	}
	ordered := append([]ShedLevel(nil), copied.Levels...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return levelRank(ordered[i].Level) < levelRank(ordered[j].Level)
	})
	levels := make(map[string]ShedLevel, len(ordered))
	credits := make(map[string]int, len(ordered))
	for _, row := range ordered {
		levels[row.Level] = row
		credits[row.Level] = 0
	}
	return &ReqShedLevelTable{
		cfg:      copied,
		levels:   levels,
		ordered:  ordered,
		now:      time.Now(),
		level:    LevelNormal,
		credits:  credits,
		inFlight: make(map[string]struct{}),
	}
}

// Config returns the level table the governor was built with.
func (t *ReqShedLevelTable) Config() ShedConfig {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return ShedConfig{
		Levels:     append([]ShedLevel(nil), t.cfg.Levels...),
		MaxSignals: t.cfg.MaxSignals,
	}
}

// SetNow moves the clock used for signal and admission timestamps.
func (t *ReqShedLevelTable) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// ApplySignal takes one externally issued level signal.
func (t *ReqShedLevelTable) ApplySignal(sig LevelSignal) (SignalAck, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	row, ok := t.levels[sig.Level]
	if !ok {
		return SignalAck{}, ErrUnknownLevel
	}

	ack := SignalAck{
		Generation: sig.Generation,
		Level:      sig.Level,
	}

	if sig.Generation <= t.generation {
		ack.Applied = false
		ack.Reason = "stale_generation"
	} else {
		t.level = row.Level
		t.generation = sig.Generation
		ack.Applied = true
		ack.EffectiveAt = t.now
	}

	t.appendAudit(sig)
	return ack, nil
}

// CurrentLevel returns the level currently enforced.
func (t *ReqShedLevelTable) CurrentLevel() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.level
}

// Generation returns the generation of the enforceable level.
func (t *ReqShedLevelTable) Generation() uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.generation
}

// Table returns the configured levels in severity order.
func (t *ReqShedLevelTable) Table() []ShedLevel {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append([]ShedLevel(nil), t.ordered...)
}

// Admit decides whether one request may enter under the current level.
func (t *ReqShedLevelTable) Admit(reqID string) (Admission, error) {
	if strings.TrimSpace(reqID) == "" {
		return Admission{}, ErrInvalidRequestID
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	row := t.levels[t.level]
	decision := Admission{
		RequestID:  reqID,
		Level:      row.Level,
		Generation: t.generation,
		DecidedAt:  t.now,
	}

	if _, dup := t.inFlight[reqID]; dup {
		return Admission{}, ErrRequestInFlight
	}

	if len(t.inFlight) >= row.MaxInFlight {
		decision.Admitted = false
		decision.LimitItem = LimitInFlight
		decision.InFlight = len(t.inFlight)
		decision.Reason = fmt.Sprintf("level %s rejected by limit %s: in-flight %d reached cap %d",
			row.Level, LimitInFlight, len(t.inFlight), row.MaxInFlight)
		return decision, nil
	}

	t.credits[row.Level] += row.AdmitRatio
	if t.credits[row.Level] < 100 {
		decision.Admitted = false
		decision.LimitItem = LimitRatio
		decision.InFlight = len(t.inFlight)
		decision.Reason = fmt.Sprintf("level %s rejected by limit %s: admit ratio %d below threshold",
			row.Level, LimitRatio, row.AdmitRatio)
		return decision, nil
	}

	t.credits[row.Level] -= 100
	t.inFlight[reqID] = struct{}{}
	decision.Admitted = true
	decision.InFlight = len(t.inFlight)
	return decision, nil
}

// Release ends one admitted request and frees its in-flight slot.
func (t *ReqShedLevelTable) Release(reqID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.inFlight[reqID]; !ok {
		return ErrNotAdmitted
	}
	delete(t.inFlight, reqID)
	return nil
}

// InFlight returns how many admitted requests are still running.
func (t *ReqShedLevelTable) InFlight() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.inFlight)
}

// Signals returns the signal audit trail in arrival order.
func (t *ReqShedLevelTable) Signals() []LevelSignal {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append([]LevelSignal(nil), t.signals...)
}

// Snapshot serialises the level, counters and signal audit.
func (t *ReqShedLevelTable) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	inFlight := make([]string, 0, len(t.inFlight))
	for reqID := range t.inFlight {
		inFlight = append(inFlight, reqID)
	}
	sort.Strings(inFlight)

	credits := make(map[string]int, len(t.credits))
	for level, credit := range t.credits {
		credits[level] = credit
	}

	payload := shedSnapshot{
		Level:        t.level,
		Generation:   t.generation,
		InFlight:     inFlight,
		RatioCredits: credits,
		Signals:      append([]LevelSignal(nil), t.signals...),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the table content with a snapshot payload.
func (t *ReqShedLevelTable) Restore(data []byte) error {
	var payload shedSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	row, ok := t.levels[payload.Level]
	if !ok {
		return fmt.Errorf("%w: unknown level %q", ErrBadSnapshot, payload.Level)
	}

	inFlight := make(map[string]struct{}, len(payload.InFlight))
	for _, reqID := range payload.InFlight {
		if strings.TrimSpace(reqID) == "" {
			return fmt.Errorf("%w: blank request id", ErrBadSnapshot)
		}
		inFlight[reqID] = struct{}{}
	}
	if row.MaxInFlight > 0 && len(inFlight) > row.MaxInFlight {
		return fmt.Errorf("%w: in-flight %d exceeds cap %d", ErrBadSnapshot, len(inFlight), row.MaxInFlight)
	}

	credits := make(map[string]int, len(t.ordered))
	for _, configured := range t.ordered {
		credits[configured.Level] = 0
	}
	for level, credit := range payload.RatioCredits {
		if _, ok := t.levels[level]; !ok {
			return fmt.Errorf("%w: unknown level %q in ratio credits", ErrBadSnapshot, level)
		}
		if credit < 0 || credit >= 100 {
			return fmt.Errorf("%w: ratio credit %d out of range", ErrBadSnapshot, credit)
		}
		credits[level] = credit
	}

	signals := append([]LevelSignal(nil), payload.Signals...)
	for _, sig := range signals {
		if _, ok := t.levels[sig.Level]; !ok {
			return fmt.Errorf("%w: unknown level %q in audit", ErrBadSnapshot, sig.Level)
		}
	}
	if t.cfg.MaxSignals > 0 && len(signals) > t.cfg.MaxSignals {
		signals = append([]LevelSignal(nil), signals[len(signals)-t.cfg.MaxSignals:]...)
	}

	t.level = row.Level
	t.generation = payload.Generation
	t.inFlight = inFlight
	t.credits = credits
	t.signals = signals
	return nil
}

// appendAudit records one signal, dropping the oldest entry past the budget.
func (t *ReqShedLevelTable) appendAudit(sig LevelSignal) {
	if t.cfg.MaxSignals <= 0 {
		return
	}
	t.signals = append(t.signals, sig)
	if len(t.signals) > t.cfg.MaxSignals {
		t.signals = append([]LevelSignal(nil), t.signals[len(t.signals)-t.cfg.MaxSignals:]...)
	}
}

// levelRank orders configured rows from least to most restrictive.
func levelRank(level string) int {
	switch level {
	case LevelNormal:
		return 0
	case LevelWatch:
		return 1
	case LevelSevere:
		return 2
	case LevelCritical:
		return 3
	default:
		return len(level) + 100
	}
}
