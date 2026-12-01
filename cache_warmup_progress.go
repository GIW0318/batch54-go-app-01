package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlanID    = errors.New("invalid warmup plan id")
	ErrInvalidWorkerID  = errors.New("invalid warmup worker id")
	ErrPlanExists       = errors.New("warmup plan already exists")
	ErrPlanNotFound     = errors.New("warmup plan not found")
	ErrEmptyPlan        = errors.New("warmup plan has no entries")
	ErrEntryLimit       = errors.New("warmup entry limit reached")
	ErrDuplicateKey     = errors.New("duplicate warmup entry key")
	ErrInvalidPriority  = errors.New("invalid warmup priority")
	ErrInvalidClaimSize = errors.New("invalid claim size")
	ErrStagedLimit      = errors.New("staged entry limit reached")
	ErrConcurrencyLimit = errors.New("claim concurrency limit reached")
	ErrPlanNotRunning   = errors.New("warmup plan is not running")
	ErrPlanAborted      = errors.New("warmup plan is aborted")
	ErrPlanNotAborted   = errors.New("warmup plan is not aborted")
	ErrTokenNotFound    = errors.New("warmup token not found")
	ErrTokenSettled     = errors.New("warmup token already settled")
	ErrTokenExpired     = errors.New("warmup token expired")
	ErrBadSnapshot      = errors.New("malformed warmup snapshot")
)

// Entry states of the warmup bitmap.
const (
	EntryStatePending   = "pending"
	EntryStateClaimed   = "claimed"
	EntryStateCommitted = "committed"
)

// Plan states.
const (
	PlanStateRunning   = "running"
	PlanStateThrottled = "throttled"
	PlanStateCompleted = "completed"
	PlanStateAborted   = "aborted"
)

// Token states.
const (
	TokenStateOpen    = "open"
	TokenStateSettled = "settled"
	TokenStateExpired = "expired"
)

// Warmup priorities; lower numbers are fetched first.
const (
	PriorityHigh = 1
	PriorityLow  = 2
)

const (
	defaultWarmupMaxEntries  = 50000
	defaultWarmupConcurrency = 16
	defaultWarmupMaxStaged   = 2000
	defaultWarmupTokenTTL    = 30 * time.Second
	throttledConcurrency     = 2
)

// WarmupConfig carries the hard limits of one warmup plan.
type WarmupConfig struct {
	MaxEntries  int
	Concurrency int
	MaxStaged   int
	TokenTTL    time.Duration
}

// WarmupEntry is one cache key with its fetch priority.
type WarmupEntry struct {
	Key      string
	Priority int
}

// WarmupPlan is the plan-level progress view.
type WarmupPlan struct {
	PlanID     string
	State      string
	Generation int
	Total      int
	Claimed    int
	Committed  int
}

// WarmupClaim is one lease handed to a fetch worker.
type WarmupClaim struct {
	TokenID    string
	PlanID     string
	Key        string
	Generation int
	Priority   int
	ExpiresAt  time.Time
}

// WarmupItemState is the atomically updated state of one entry.
type WarmupItemState struct {
	Key      string
	Priority int
	State    string
}

// PriorityProgress is one priority slice of the bitmap.
type PriorityProgress struct {
	Priority  int
	Pending   int
	Claimed   int
	Committed int
}

// WarmupBitmap is the entry-level progress of one plan.
type WarmupBitmap struct {
	PlanID     string
	Generation int
	Pending    int
	Claimed    int
	Committed  int
	Priorities []PriorityProgress
}

// WarmupToken is the settlement record of one claim.
type WarmupToken struct {
	TokenID    string
	PlanID     string
	Key        string
	Generation int
	State      string
	ExpiresAt  time.Time
}

// CacheWarmupProgress tracks warmup plans by entry state and leases fetches
// with generation-scoped tokens.
type CacheWarmupProgress struct {
	cfg WarmupConfig
	now time.Time
}

// NewCacheWarmupProgress builds an empty warmup coordinator.
func NewCacheWarmupProgress(cfg WarmupConfig) *CacheWarmupProgress {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultWarmupMaxEntries
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = defaultWarmupConcurrency
	}
	if cfg.MaxStaged <= 0 {
		cfg.MaxStaged = defaultWarmupMaxStaged
	}
	if cfg.TokenTTL <= 0 {
		cfg.TokenTTL = defaultWarmupTokenTTL
	}
	return &CacheWarmupProgress{cfg: cfg}
}

// Config returns the warmup budgets.
func (w *CacheWarmupProgress) Config() WarmupConfig {
	return w.cfg
}

// SetNow moves the coordinator clock.
func (w *CacheWarmupProgress) SetNow(now time.Time) {
	w.now = now
}

// CreatePlan seeds a running plan with all entries in pending state.
func (w *CacheWarmupProgress) CreatePlan(planID string, entries []WarmupEntry) (WarmupPlan, error) {
	return WarmupPlan{}, errNotImplemented
}

// ClaimBatch hands out up to max pending entries to one worker.
func (w *CacheWarmupProgress) ClaimBatch(planID, workerID string, max int) ([]WarmupClaim, error) {
	return nil, errNotImplemented
}

// CommitEntry commits one claimed entry and settles its token.
func (w *CacheWarmupProgress) CommitEntry(planID, tokenID string) (WarmupItemState, error) {
	return WarmupItemState{}, errNotImplemented
}

// ReportBackpressure switches the plan between throttled and running.
func (w *CacheWarmupProgress) ReportBackpressure(planID string, active bool) (WarmupPlan, error) {
	return WarmupPlan{}, errNotImplemented
}

// Bitmap returns the entry-level progress of one plan.
func (w *CacheWarmupProgress) Bitmap(planID string) (WarmupBitmap, error) {
	return WarmupBitmap{}, errNotImplemented
}

// AbortPlan stops a running plan and keeps the bitmap for a later resume.
func (w *CacheWarmupProgress) AbortPlan(planID, reason string) (WarmupPlan, error) {
	return WarmupPlan{}, errNotImplemented
}

// ResumePlan restarts an aborted plan from its bitmap.
func (w *CacheWarmupProgress) ResumePlan(planID string) (WarmupPlan, error) {
	return WarmupPlan{}, errNotImplemented
}

// PlanState returns the plan-level view.
func (w *CacheWarmupProgress) PlanState(planID string) (WarmupPlan, bool) {
	return WarmupPlan{}, false
}

// ExpireTokens reverts claimed-but-uncommitted entries whose tokens are due.
// Committed entries are never reverted by token expiry.
func (w *CacheWarmupProgress) ExpireTokens(planID string, limit int) (int, error) {
	return 0, errNotImplemented
}

// TokenState returns one token record.
func (w *CacheWarmupProgress) TokenState(tokenID string) (WarmupToken, bool) {
	return WarmupToken{}, false
}

// Snapshot serialises the coordinator for recovery.
func (w *CacheWarmupProgress) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the coordinator content with a snapshot payload.
func (w *CacheWarmupProgress) Restore(data []byte) error {
	return errNotImplemented
}
