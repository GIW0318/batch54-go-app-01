package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey      = errors.New("invalid cache key")
	ErrKeyNotFound     = errors.New("cache key not tracked")
	ErrKeyLimit        = errors.New("tracked key limit reached")
	ErrReplicaNotFound = errors.New("replica not found")
	ErrReplicaLimit    = errors.New("replica limit reached")
	ErrBudgetExhausted = errors.New("replica budget exhausted")
	ErrNotCandidate    = errors.New("key is not a promotion candidate")
	ErrNotConfirmed    = errors.New("hotness not confirmed for three windows")
	ErrMinimumReplicas = errors.New("cannot shrink below the primary replica")
	ErrHotKeyLimit     = errors.New("hot key limit reached")
	ErrBadSnapshot     = errors.New("malformed sizer snapshot")
)

// Hotness states of one cache key.
const (
	HotStateObserve   = "observe"
	HotStateCandidate = "candidate"
	HotStateHot       = "hot"
)

// SizerConfig carries the hard limits and thresholds of the sizer.
type SizerConfig struct {
	Window             time.Duration
	PromoteRatio       float64
	DemoteRatio        float64
	ConfirmWindows     int
	MaxReplicasPerKey  int
	MaxTrackedKeys     int
	MaxHotKeys         int
	TotalReplicaBudget int
}

// WindowStat is one settled or in-progress observation window.
type WindowStat struct {
	Index  int64
	Hits   int
	Misses int
	Ratio  float64
}

// Replica is one read replica of a hot key.
type Replica struct {
	ReplicaID string
	Hits      int
	Misses    int
	Ratio     float64
}

// ReplicaSet is the current replica set of one key.
type ReplicaSet struct {
	Key      string
	State    string
	Replicas []Replica
}

// KeyHotness is the window history of one key.
type KeyHotness struct {
	Key     string
	State   string
	Windows []WindowStat
}

// BudgetStatus reports replica budget consumption and the waiting queue.
type BudgetStatus struct {
	Total     int
	Used      int
	Remaining int
	Waiting   []string
}

// CacheHotSetSizer owns access windows and replica sets of hot cache keys.
type CacheHotSetSizer struct {
	cfg SizerConfig
	now time.Time
}

// NewCacheHotSetSizer builds an empty sizer with the given limits.
func NewCacheHotSetSizer(cfg SizerConfig) *CacheHotSetSizer {
	return &CacheHotSetSizer{cfg: cfg}
}

// Config returns the limits the sizer was built with.
func (s *CacheHotSetSizer) Config() SizerConfig {
	return s.cfg
}

// SetNow moves the sizer clock that selects the current window.
func (s *CacheHotSetSizer) SetNow(now time.Time) {
	s.now = now
}

// RegisterAccess records one hit or miss for a key, optionally on one replica.
func (s *CacheHotSetSizer) RegisterAccess(key, replicaID string, hit bool) error {
	return errNotImplemented
}

// WindowStats returns the window history of one key, oldest first.
func (s *CacheHotSetSizer) WindowStats(key string) ([]WindowStat, error) {
	return nil, errNotImplemented
}

// SettleWindow closes every window that ended before the current one.
func (s *CacheHotSetSizer) SettleWindow(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Promote moves a confirmed candidate into hot state with only the primary replica.
func (s *CacheHotSetSizer) Promote(key string) (KeyHotness, error) {
	return KeyHotness{}, errNotImplemented
}

// ExpandOne adds exactly one replica to a hot key.
func (s *CacheHotSetSizer) ExpandOne(key string) (ReplicaSet, error) {
	return ReplicaSet{}, errNotImplemented
}

// ShrinkOne removes the replica with the lowest hit ratio from a hot key.
func (s *CacheHotSetSizer) ShrinkOne(key string) (ReplicaSet, error) {
	return ReplicaSet{}, errNotImplemented
}

// ReplicaSet returns the current replica set of one key.
func (s *CacheHotSetSizer) ReplicaSet(key string) (ReplicaSet, error) {
	return ReplicaSet{}, errNotImplemented
}

// BudgetRemaining reports replica budget consumption and waiting keys.
func (s *CacheHotSetSizer) BudgetRemaining() BudgetStatus {
	return BudgetStatus{}
}

// WaitingForBudget lists keys queued for budget, highest hit ratio first.
func (s *CacheHotSetSizer) WaitingForBudget() []string {
	return nil
}

// SweepCool drops observed keys that had no access in the recent windows.
func (s *CacheHotSetSizer) SweepCool(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serialises windows, states and replica sets for recovery.
func (s *CacheHotSetSizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the sizer content with a snapshot payload.
func (s *CacheHotSetSizer) Restore(data []byte) error {
	return errNotImplemented
}
