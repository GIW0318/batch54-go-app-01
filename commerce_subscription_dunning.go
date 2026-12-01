package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSubscriptionID = errors.New("invalid subscription id")
	ErrInvalidPeriod         = errors.New("invalid billing period")
	ErrInvalidAmount         = errors.New("invalid charge amount")
	ErrSubscriptionNotFound  = errors.New("subscription not found")
	ErrPeriodNotFound        = errors.New("billing period not found")
	ErrPeriodPaid            = errors.New("billing period already paid")
	ErrChargeStarted         = errors.New("charge already registered for period")
	ErrRetryMismatch         = errors.New("retry attempt out of order")
	ErrRetryBudget           = errors.New("retry budget exhausted")
	ErrNoRetryScheduled      = errors.New("no retry scheduled")
	ErrGraceNotEnded         = errors.New("grace period has not ended")
	ErrStateConflict         = errors.New("dunning state conflict")
	ErrSuspended             = errors.New("subscription is suspended")
	ErrPaymentNotFound       = errors.New("payment not found")
	ErrPaymentReversed       = errors.New("payment already reversed")
	ErrPaymentExists         = errors.New("payment id already used")
	ErrBadSnapshot           = errors.New("malformed dunning snapshot")
)

// Subscription dunning states.
const (
	SubStateActive    = "active"
	SubStatePastDue   = "past_due"
	SubStateGrace     = "grace"
	SubStateSuspended = "suspended"
	SubStateCanceled  = "canceled"
)

// Entitlement levels granted by the subscription.
const (
	EntitlementFull  = "full"
	EntitlementBasic = "basic"
)

// DunningConfig carries the retry ladder and grace limits.
type DunningConfig struct {
	RetryLadder         []time.Duration
	GracePeriod         time.Duration
	MaxRetriesPerPeriod int
}

// Subscription is the dunning view of one subscriber.
type Subscription struct {
	SubID         string
	State         string
	CurrentPeriod string
	Entitlement   string
	GraceEndsAt   time.Time
	Reason        string
	UpdatedAt     time.Time
}

// PeriodState is the dunning state of one billing period.
type PeriodState struct {
	SubID       string
	Period      string
	State       string
	RetriesUsed int
	NextRetryAt time.Time
	GraceEndsAt time.Time
	Entitlement string
}

// RetryPlan is the next scheduled charge retry of one period.
type RetryPlan struct {
	SubID       string
	Period      string
	Attempt     int
	ScheduledAt time.Time
}

// ChargeResult is the outcome reported by a payment channel.
type ChargeResult struct {
	Success   bool
	Channel   string
	PaymentID string
	Amount    int64
	Failure   string
}

// Payment is one recorded charge in the period ledger.
type Payment struct {
	PaymentID  string
	SubID      string
	Period     string
	Channel    string
	Amount     int64
	RecordedAt time.Time
	Reversed   bool
}

// CommerceSubscriptionDunning owns subscriptions, periods and the retry ladder.
type CommerceSubscriptionDunning struct {
	cfg DunningConfig
}

// NewCommerceSubscriptionDunning builds an empty dunning book with the ladder.
func NewCommerceSubscriptionDunning(cfg DunningConfig) *CommerceSubscriptionDunning {
	return &CommerceSubscriptionDunning{cfg: cfg}
}

// Config returns the retry ladder and grace limits.
func (d *CommerceSubscriptionDunning) Config() DunningConfig {
	return d.cfg
}

// SetNow moves the clock used for retries, grace and payments.
func (d *CommerceSubscriptionDunning) SetNow(now time.Time) {
}

// RegisterChargeResult records the first charge outcome of a billing period.
func (d *CommerceSubscriptionDunning) RegisterChargeResult(subID, period string, result ChargeResult) (PeriodState, error) {
	return PeriodState{}, errNotImplemented
}

// SubscriptionState returns a copy of one subscription.
func (d *CommerceSubscriptionDunning) SubscriptionState(subID string) (Subscription, bool) {
	return Subscription{}, false
}

// PeriodStateFor returns a copy of one billing period.
func (d *CommerceSubscriptionDunning) PeriodStateFor(subID, period string) (PeriodState, bool) {
	return PeriodState{}, false
}

// ScheduleRetry returns the next retry plan of a period.
func (d *CommerceSubscriptionDunning) ScheduleRetry(subID, period string) (RetryPlan, error) {
	return RetryPlan{}, errNotImplemented
}

// RetryPlanFor reports whether a period currently has a retry plan.
func (d *CommerceSubscriptionDunning) RetryPlanFor(subID, period string) (RetryPlan, bool) {
	return RetryPlan{}, false
}

// ReportRetryResult records the outcome of a scheduled retry attempt.
func (d *CommerceSubscriptionDunning) ReportRetryResult(subID, period string, attempt int, result ChargeResult) (PeriodState, error) {
	return PeriodState{}, errNotImplemented
}

// Payments returns the charge ledger of a subscription in recording order.
func (d *CommerceSubscriptionDunning) Payments(subID string) []Payment {
	return nil
}

// EnterGrace moves a past-due period into the grace window.
func (d *CommerceSubscriptionDunning) EnterGrace(subID, period string) (PeriodState, error) {
	return PeriodState{}, errNotImplemented
}

// DowngradeEntitlements suspends a period whose grace window has ended.
func (d *CommerceSubscriptionDunning) DowngradeEntitlements(subID, period string) (PeriodState, error) {
	return PeriodState{}, errNotImplemented
}

// Suspend stops proactive charging for a subscription.
func (d *CommerceSubscriptionDunning) Suspend(subID, reason string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// Resume lifts a suspension explicitly; no historical entitlement is reissued.
func (d *CommerceSubscriptionDunning) Resume(subID string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// ReversePayment reverses one recorded payment and reopens its period.
func (d *CommerceSubscriptionDunning) ReversePayment(subID, paymentID string) (Payment, error) {
	return Payment{}, errNotImplemented
}

// Snapshot serialises the dunning book for recovery.
func (d *CommerceSubscriptionDunning) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the dunning book with a snapshot payload.
func (d *CommerceSubscriptionDunning) Restore(data []byte) error {
	return errNotImplemented
}
