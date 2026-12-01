package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlan       = errors.New("invalid delay plan")
	ErrPlanExists        = errors.New("delay plan already exists")
	ErrPlanNotFound      = errors.New("delay plan not found")
	ErrInvalidDelay      = errors.New("invalid delay")
	ErrDelayTooLong      = errors.New("delay exceeds the configured maximum")
	ErrKeyLimit          = errors.New("per-key plan limit reached")
	ErrGlobalLimit       = errors.New("global plan limit reached")
	ErrAlreadyArbitrated = errors.New("plan already arbitrated")
	ErrStaleVersion      = errors.New("stale plan version")
	ErrInvalidClaim      = errors.New("invalid release batch size")
	ErrNotReleasable     = errors.New("plan is not claimed for release")
	ErrBadSnapshot       = errors.New("malformed arbiter snapshot")
)

// Plan states reported by the arbiter.
const (
	PlanStatePending        = "pending"
	PlanStateCanceled       = "canceled"
	PlanStatePendingRelease = "pending_release"
	PlanStateClaimed        = "claimed"
	PlanStateReleased       = "released"
)

// Arbitration outcomes. Exactly one is written per plan.
const (
	ArbitrationCancel = "cancel"
	ArbitrationExpiry = "expiry"
)

// ExpiryConfig carries the admission budgets of the arbiter.
type ExpiryConfig struct {
	MaxPerKey int
	MaxPlans  int
	MaxDelay  time.Duration
}

// PlanSpec is the registration request of one delayed event.
type PlanSpec struct {
	PlanID string
	Key    string
	Delay  time.Duration
}

// DelayPlan is one delayed event together with its arbitration state.
type DelayPlan struct {
	PlanID       string
	Key          string
	Seq          int
	Version      int
	State        string
	DueAt        time.Time
	RegisteredAt time.Time
	ArbitratedAt time.Time
	ReleasedAt   time.Time
}

// Arbitration is the single terminal result of a cancel/expiry race.
type Arbitration struct {
	PlanID  string
	Version int
	Kind    string
	Reason  string
	At      time.Time
}

// ReleaseItem is one entry handed out in a release batch.
type ReleaseItem struct {
	PlanID       string
	Key          string
	Seq          int
	DueAt        time.Time
	ReleaseState string
	ClaimedAt    time.Time
}

// EventExpiryArbiter owns delayed plans, their verdicts and release order.
type EventExpiryArbiter struct {
	cfg ExpiryConfig
}

// NewEventExpiryArbiter builds an empty arbiter with the given budgets.
func NewEventExpiryArbiter(cfg ExpiryConfig) *EventExpiryArbiter {
	return &EventExpiryArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *EventExpiryArbiter) Config() ExpiryConfig {
	return a.cfg
}

// SetNow moves the arbiter clock.
func (a *EventExpiryArbiter) SetNow(now time.Time) {
}

// RegisterPlan admits one delayed event into a key.
func (a *EventExpiryArbiter) RegisterPlan(spec PlanSpec) (DelayPlan, error) {
	return DelayPlan{}, errNotImplemented
}

// CancelPlan submits a cancellation carrying the plan version it observed.
func (a *EventExpiryArbiter) CancelPlan(planID string, seenVersion int, reason string) (Arbitration, error) {
	return Arbitration{}, errNotImplemented
}

// TriggerExpiry submits an expiry carrying the plan version it observed.
func (a *EventExpiryArbiter) TriggerExpiry(planID string, seenVersion int) (Arbitration, error) {
	return Arbitration{}, errNotImplemented
}

// PlanVerdict returns the terminal arbitration of a plan.
func (a *EventExpiryArbiter) PlanVerdict(planID string) (Arbitration, bool) {
	return Arbitration{}, false
}

// ClaimReleases hands out a prefix of one key's release queue.
func (a *EventExpiryArbiter) ClaimReleases(key string, max int) ([]ReleaseItem, error) {
	return nil, errNotImplemented
}

// ConfirmRelease marks a claimed plan as released.
func (a *EventExpiryArbiter) ConfirmRelease(planID string) (DelayPlan, error) {
	return DelayPlan{}, errNotImplemented
}

// PendingClosure lists arbitrated plans that have not been released yet.
func (a *EventExpiryArbiter) PendingClosure() []DelayPlan {
	return nil
}

// RecoverPending returns claimed but unconfirmed plans to the claimable state.
func (a *EventExpiryArbiter) RecoverPending() (int, error) {
	return 0, errNotImplemented
}

// SameKeyOrder returns the plan identifiers of one key in registration order.
func (a *EventExpiryArbiter) SameKeyOrder(key string) []string {
	return nil
}

// PlanState returns a copy of one plan.
func (a *EventExpiryArbiter) PlanState(planID string) (DelayPlan, bool) {
	return DelayPlan{}, false
}

// ReleaseCount returns how many plans have been released.
func (a *EventExpiryArbiter) ReleaseCount() int {
	return 0
}

// Export serialises the arbiter for recovery.
func (a *EventExpiryArbiter) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content with an exported payload.
func (a *EventExpiryArbiter) Restore(data []byte) error {
	return errNotImplemented
}
