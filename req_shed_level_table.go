package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// ReqShedLevelTable executes externally issued load-shedding levels.
type ReqShedLevelTable struct {
	cfg ShedConfig
}

// NewReqShedLevelTable builds a table that starts at the normal level.
func NewReqShedLevelTable(cfg ShedConfig) *ReqShedLevelTable {
	return &ReqShedLevelTable{cfg: cfg}
}

// Config returns the level table the governor was built with.
func (t *ReqShedLevelTable) Config() ShedConfig {
	return t.cfg
}

// SetNow moves the clock used for signal and admission timestamps.
func (t *ReqShedLevelTable) SetNow(now time.Time) {
}

// ApplySignal takes one externally issued level signal.
func (t *ReqShedLevelTable) ApplySignal(sig LevelSignal) (SignalAck, error) {
	return SignalAck{}, errNotImplemented
}

// CurrentLevel returns the level currently enforced.
func (t *ReqShedLevelTable) CurrentLevel() string {
	return ""
}

// Generation returns the generation of the enforceable level.
func (t *ReqShedLevelTable) Generation() uint64 {
	return 0
}

// Table returns the configured levels in severity order.
func (t *ReqShedLevelTable) Table() []ShedLevel {
	return nil
}

// Admit decides whether one request may enter under the current level.
func (t *ReqShedLevelTable) Admit(reqID string) (Admission, error) {
	return Admission{}, errNotImplemented
}

// Release ends one admitted request and frees its in-flight slot.
func (t *ReqShedLevelTable) Release(reqID string) error {
	return errNotImplemented
}

// InFlight returns how many admitted requests are still running.
func (t *ReqShedLevelTable) InFlight() int {
	return 0
}

// Signals returns the signal audit trail in arrival order.
func (t *ReqShedLevelTable) Signals() []LevelSignal {
	return nil
}

// Snapshot serialises the level, counters and signal audit.
func (t *ReqShedLevelTable) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the table content with a snapshot payload.
func (t *ReqShedLevelTable) Restore(data []byte) error {
	return errNotImplemented
}
