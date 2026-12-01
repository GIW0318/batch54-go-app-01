package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

type periodKey struct {
	subID  string
	period string
}

const dunningSnapshotVersion = 1

type dunningSnapshot struct {
	Version       int            `json:"version"`
	Subscriptions []Subscription `json:"subscriptions"`
	Periods       []PeriodState  `json:"periods"`
	Payments      []Payment      `json:"payments"`
}

// CommerceSubscriptionDunning owns subscriptions, periods and the retry ladder.
type CommerceSubscriptionDunning struct {
	mu       sync.Mutex
	cfg      DunningConfig
	now      time.Time
	subs     map[string]Subscription
	periods  map[string]map[string]PeriodState
	payments map[string][]Payment

	opMu          sync.Mutex
	downgradeSeen map[periodKey]uint64
}

// NewCommerceSubscriptionDunning builds an empty dunning book with the ladder.
func NewCommerceSubscriptionDunning(cfg DunningConfig) *CommerceSubscriptionDunning {
	cfg.RetryLadder = append([]time.Duration(nil), cfg.RetryLadder...)
	return &CommerceSubscriptionDunning{
		cfg:           cfg,
		now:           time.Now(),
		subs:          make(map[string]Subscription),
		periods:       make(map[string]map[string]PeriodState),
		payments:      make(map[string][]Payment),
		downgradeSeen: make(map[periodKey]uint64),
	}
}

// Config returns the retry ladder and grace limits.
func (d *CommerceSubscriptionDunning) Config() DunningConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.cfg
	cfg.RetryLadder = append([]time.Duration(nil), d.cfg.RetryLadder...)
	return cfg
}

// SetNow moves the clock used for retries, grace and payments.
func (d *CommerceSubscriptionDunning) SetNow(now time.Time) {
	d.mu.Lock()
	d.now = now
	d.mu.Unlock()
}

// RegisterChargeResult records the first charge outcome of a billing period.
func (d *CommerceSubscriptionDunning) RegisterChargeResult(subID, period string, result ChargeResult) (PeriodState, error) {
	if err := validateSubPeriod(subID, period); err != nil {
		return PeriodState{}, err
	}
	if result.Amount <= 0 {
		return PeriodState{}, ErrInvalidAmount
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.subs == nil {
		d.subs = make(map[string]Subscription)
	}
	if d.periods == nil {
		d.periods = make(map[string]map[string]PeriodState)
	}
	if d.payments == nil {
		d.payments = make(map[string][]Payment)
	}

	p, exists := d.periods[subID][period]
	if exists {
		if d.hasUnreversedPaymentLocked(subID, period) {
			return PeriodState{}, ErrPeriodPaid
		}
		if !d.hasAnyPaymentLocked(subID, period) {
			return PeriodState{}, ErrChargeStarted
		}
	}

	sub, ok := d.subs[subID]
	if ok && sub.State == SubStateSuspended {
		return PeriodState{}, ErrSuspended
	}
	if result.Success {
		if err := d.checkPaymentIDLocked(subID, result.PaymentID); err != nil {
			return PeriodState{}, err
		}
	}

	if !ok {
		sub = Subscription{SubID: subID, Entitlement: EntitlementFull}
	}

	p = PeriodState{
		SubID:       subID,
		Period:      period,
		Entitlement: EntitlementFull,
	}
	sub.CurrentPeriod = period
	sub.GraceEndsAt = time.Time{}
	sub.UpdatedAt = d.now

	if result.Success {
		p.State = SubStateActive
		sub.State = SubStateActive
		sub.Entitlement = EntitlementFull
		sub.Reason = ""
		d.appendPaymentLocked(subID, period, result)
	} else {
		p.State = SubStatePastDue
		p.RetriesUsed = 0
		p.NextRetryAt = d.retryTimeAfter(0)
		sub.State = SubStatePastDue
		if sub.Entitlement == "" {
			sub.Entitlement = EntitlementFull
		}
		sub.Reason = result.Failure
	}

	d.periods[subID] = ensurePeriodMap(d.periods[subID])
	d.periods[subID][period] = p
	d.subs[subID] = sub
	return p, nil
}

// SubscriptionState returns a copy of one subscription.
func (d *CommerceSubscriptionDunning) SubscriptionState(subID string) (Subscription, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sub, ok := d.subs[subID]
	return sub, ok
}

// PeriodStateFor returns a copy of one billing period.
func (d *CommerceSubscriptionDunning) PeriodStateFor(subID, period string) (PeriodState, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.periods[subID][period]
	return p, ok
}

// ScheduleRetry returns the next retry plan of a period.
func (d *CommerceSubscriptionDunning) ScheduleRetry(subID, period string) (RetryPlan, error) {
	if err := validateSubPeriod(subID, period); err != nil {
		return RetryPlan{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return RetryPlan{}, ErrSubscriptionNotFound
	}
	if sub.State == SubStateSuspended {
		return RetryPlan{}, ErrSuspended
	}
	p, ok := d.periods[subID][period]
	if !ok {
		return RetryPlan{}, ErrPeriodNotFound
	}
	if p.State == SubStateSuspended {
		return RetryPlan{}, ErrSuspended
	}
	if p.State != SubStatePastDue && p.State != SubStateGrace {
		return RetryPlan{}, ErrNoRetryScheduled
	}
	if d.hasUnreversedPaymentLocked(subID, period) {
		return RetryPlan{}, ErrNoRetryScheduled
	}
	if p.RetriesUsed < 0 || p.RetriesUsed >= d.maxRetryAttempts() || p.RetriesUsed >= len(d.cfg.RetryLadder) {
		return RetryPlan{}, ErrNoRetryScheduled
	}
	if p.NextRetryAt.IsZero() {
		p.NextRetryAt = d.retryTimeAfter(p.RetriesUsed)
		if p.NextRetryAt.IsZero() {
			return RetryPlan{}, ErrNoRetryScheduled
		}
		d.periods[subID][period] = p
	}
	return RetryPlan{
		SubID:       subID,
		Period:      period,
		Attempt:     p.RetriesUsed + 1,
		ScheduledAt: p.NextRetryAt,
	}, nil
}

// RetryPlanFor reports whether a period currently has a retry plan.
func (d *CommerceSubscriptionDunning) RetryPlanFor(subID, period string) (RetryPlan, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok || sub.State == SubStateSuspended {
		return RetryPlan{}, false
	}
	p, ok := d.periods[subID][period]
	if !ok || p.State == SubStateSuspended || p.NextRetryAt.IsZero() {
		return RetryPlan{}, false
	}
	if p.RetriesUsed < 0 || p.RetriesUsed >= d.maxRetryAttempts() || p.RetriesUsed >= len(d.cfg.RetryLadder) {
		return RetryPlan{}, false
	}
	if d.hasUnreversedPaymentLocked(subID, period) {
		return RetryPlan{}, false
	}
	return RetryPlan{
		SubID:       subID,
		Period:      period,
		Attempt:     p.RetriesUsed + 1,
		ScheduledAt: p.NextRetryAt,
	}, true
}

// ReportRetryResult records the outcome of a scheduled retry attempt.
func (d *CommerceSubscriptionDunning) ReportRetryResult(subID, period string, attempt int, result ChargeResult) (PeriodState, error) {
	if err := validateSubPeriod(subID, period); err != nil {
		return PeriodState{}, err
	}
	if result.Success && result.Amount <= 0 {
		return PeriodState{}, ErrInvalidAmount
	}

	key := periodKey{subID: subID, period: period}
	epochAtEntry := d.downgradeEpoch(key)

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return PeriodState{}, ErrSubscriptionNotFound
	}
	p, ok := d.periods[subID][period]
	if !ok {
		return PeriodState{}, ErrPeriodNotFound
	}
	if d.hasUnreversedPaymentLocked(subID, period) {
		return PeriodState{}, ErrPeriodPaid
	}
	if sub.State == SubStateSuspended && !result.Success {
		return PeriodState{}, ErrSuspended
	}
	if attempt != p.RetriesUsed+1 {
		return PeriodState{}, ErrRetryMismatch
	}
	if sub.State != SubStateSuspended && p.State != SubStatePastDue && p.State != SubStateGrace {
		if p.State == SubStateSuspended {
			return PeriodState{}, ErrSuspended
		}
		return PeriodState{}, ErrStateConflict
	}
	if p.RetriesUsed >= d.maxRetryAttempts() && !(sub.State == SubStateSuspended && result.Success) {
		return PeriodState{}, ErrRetryBudget
	}

	if result.Success {
		if err := d.checkPaymentIDLocked(subID, result.PaymentID); err != nil {
			return PeriodState{}, err
		}
		d.appendPaymentLocked(subID, period, result)
		if attempt > d.maxRetryAttempts() {
			p.RetriesUsed = d.maxRetryAttempts()
		} else {
			p.RetriesUsed = attempt
		}
		p.NextRetryAt = time.Time{}

		if sub.State == SubStateSuspended {
			p.State = SubStateSuspended
			if p.Entitlement == "" {
				p.Entitlement = sub.Entitlement
			}
			if d.downgradeEpoch(key) != epochAtEntry {
				p.State = SubStateActive
				p.GraceEndsAt = time.Time{}
				p.Entitlement = EntitlementFull
				sub.State = SubStateActive
				sub.Entitlement = EntitlementFull
				sub.GraceEndsAt = time.Time{}
				sub.Reason = ""
			}
		} else {
			p.State = SubStateActive
			p.GraceEndsAt = time.Time{}
			p.Entitlement = EntitlementFull
			sub.State = SubStateActive
			sub.Entitlement = EntitlementFull
			sub.GraceEndsAt = time.Time{}
			sub.Reason = ""
		}
		sub.CurrentPeriod = period
		sub.UpdatedAt = d.now
	} else {
		p.RetriesUsed = attempt
		p.NextRetryAt = d.retryTimeAfter(attempt)
	}

	d.periods[subID][period] = p
	d.subs[subID] = sub
	return p, nil
}

// Payments returns the charge ledger of a subscription in recording order.
func (d *CommerceSubscriptionDunning) Payments(subID string) []Payment {
	d.mu.Lock()
	defer d.mu.Unlock()
	src := d.payments[subID]
	if len(src) == 0 {
		return nil
	}
	dst := make([]Payment, len(src))
	copy(dst, src)
	return dst
}

// EnterGrace moves a past-due period into the grace window.
func (d *CommerceSubscriptionDunning) EnterGrace(subID, period string) (PeriodState, error) {
	if err := validateSubPeriod(subID, period); err != nil {
		return PeriodState{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return PeriodState{}, ErrSubscriptionNotFound
	}
	p, ok := d.periods[subID][period]
	if !ok {
		return PeriodState{}, ErrPeriodNotFound
	}
	if sub.State == SubStateSuspended || p.State == SubStateSuspended {
		return PeriodState{}, ErrSuspended
	}
	if p.State != SubStatePastDue || d.hasUnreversedPaymentLocked(subID, period) {
		return PeriodState{}, ErrStateConflict
	}

	p.State = SubStateGrace
	p.GraceEndsAt = d.now.Add(d.cfg.GracePeriod)
	p.Entitlement = EntitlementFull
	sub.State = SubStateGrace
	sub.CurrentPeriod = period
	sub.Entitlement = EntitlementFull
	sub.GraceEndsAt = p.GraceEndsAt
	sub.UpdatedAt = d.now

	d.periods[subID][period] = p
	d.subs[subID] = sub
	return p, nil
}

// DowngradeEntitlements suspends a period whose grace window has ended.
func (d *CommerceSubscriptionDunning) DowngradeEntitlements(subID, period string) (PeriodState, error) {
	if err := validateSubPeriod(subID, period); err != nil {
		return PeriodState{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return PeriodState{}, ErrSubscriptionNotFound
	}
	p, ok := d.periods[subID][period]
	if !ok {
		return PeriodState{}, ErrPeriodNotFound
	}
	if sub.State == SubStateSuspended || p.State == SubStateSuspended {
		return PeriodState{}, ErrSuspended
	}
	if p.State != SubStateGrace {
		return PeriodState{}, ErrStateConflict
	}
	if d.now.Before(p.GraceEndsAt) {
		return PeriodState{}, ErrGraceNotEnded
	}

	p.State = SubStateSuspended
	p.Entitlement = EntitlementBasic
	p.NextRetryAt = time.Time{}
	sub.State = SubStateSuspended
	sub.CurrentPeriod = period
	sub.Entitlement = EntitlementBasic
	sub.GraceEndsAt = p.GraceEndsAt
	sub.UpdatedAt = d.now

	d.periods[subID][period] = p
	d.subs[subID] = sub
	d.recordDowngrade(periodKey{subID: subID, period: period})
	return p, nil
}

// Suspend stops proactive charging for a subscription.
func (d *CommerceSubscriptionDunning) Suspend(subID, reason string) (Subscription, error) {
	if strings.TrimSpace(subID) == "" {
		return Subscription{}, ErrInvalidSubscriptionID
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if sub.State == SubStateSuspended {
		return sub, nil
	}

	sub.State = SubStateSuspended
	sub.Reason = reason
	sub.GraceEndsAt = time.Time{}
	sub.UpdatedAt = d.now
	for period, p := range d.periods[subID] {
		if p.State == SubStatePastDue || p.State == SubStateGrace {
			p.State = SubStateSuspended
			p.NextRetryAt = time.Time{}
			p.Entitlement = sub.Entitlement
			d.periods[subID][period] = p
		}
	}
	d.subs[subID] = sub
	return sub, nil
}

// Resume lifts a suspension explicitly; no historical entitlement is reissued.
func (d *CommerceSubscriptionDunning) Resume(subID string) (Subscription, error) {
	if strings.TrimSpace(subID) == "" {
		return Subscription{}, ErrInvalidSubscriptionID
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	sub, ok := d.subs[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if sub.State != SubStateSuspended {
		return Subscription{}, ErrStateConflict
	}

	sub.State = SubStateActive
	sub.Entitlement = EntitlementFull
	sub.GraceEndsAt = time.Time{}
	sub.Reason = ""
	sub.UpdatedAt = d.now
	d.subs[subID] = sub
	return sub, nil
}

// ReversePayment reverses one recorded payment and reopens its period.
func (d *CommerceSubscriptionDunning) ReversePayment(subID, paymentID string) (Payment, error) {
	if strings.TrimSpace(subID) == "" {
		return Payment{}, ErrInvalidSubscriptionID
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	ledger := d.payments[subID]
	index := -1
	for i := range ledger {
		if ledger[i].PaymentID == paymentID {
			index = i
			break
		}
	}
	if index < 0 {
		return Payment{}, ErrPaymentNotFound
	}
	if ledger[index].Reversed {
		return Payment{}, ErrPaymentReversed
	}

	ledger[index].Reversed = true
	d.payments[subID] = ledger
	payment := ledger[index]
	period := payment.Period

	sub, hasSub := d.subs[subID]
	p, hasPeriod := d.periods[subID][period]
	if !hasPeriod {
		p = PeriodState{
			SubID:       subID,
			Period:      period,
			RetriesUsed: 0,
		}
	}
	p.State = SubStatePastDue
	p.GraceEndsAt = time.Time{}
	p.NextRetryAt = d.retryTimeAfter(p.RetriesUsed)
	if hasSub && sub.State != SubStateSuspended {
		p.Entitlement = EntitlementFull
	}
	if p.Entitlement == "" {
		p.Entitlement = EntitlementFull
	}
	d.periods[subID] = ensurePeriodMap(d.periods[subID])
	d.periods[subID][period] = p

	if hasSub {
		if sub.State != SubStateSuspended {
			sub.State = SubStatePastDue
			sub.CurrentPeriod = period
			sub.Entitlement = EntitlementFull
			sub.GraceEndsAt = time.Time{}
			sub.UpdatedAt = d.now
			d.subs[subID] = sub
		}
	}
	return payment, nil
}

// Snapshot serialises the dunning book for recovery.
func (d *CommerceSubscriptionDunning) Snapshot() ([]byte, error) {
	d.mu.Lock()
	snapshot := dunningSnapshot{Version: dunningSnapshotVersion}

	subIDs := make([]string, 0, len(d.subs))
	for subID := range d.subs {
		subIDs = append(subIDs, subID)
	}
	sort.Strings(subIDs)

	for _, subID := range subIDs {
		snapshot.Subscriptions = append(snapshot.Subscriptions, d.subs[subID])

		periods := make([]string, 0, len(d.periods[subID]))
		for period := range d.periods[subID] {
			periods = append(periods, period)
		}
		sort.Strings(periods)
		for _, period := range periods {
			snapshot.Periods = append(snapshot.Periods, d.periods[subID][period])
		}
		snapshot.Payments = append(snapshot.Payments, d.payments[subID]...)
	}
	d.mu.Unlock()

	return json.Marshal(snapshot)
}

// Restore replaces the dunning book with a snapshot payload.
func (d *CommerceSubscriptionDunning) Restore(data []byte) error {
	snapshot, err := decodeDunningSnapshot(data)
	if err != nil {
		return err
	}

	subs := make(map[string]Subscription, len(snapshot.Subscriptions))
	for _, sub := range snapshot.Subscriptions {
		if _, exists := subs[sub.SubID]; exists {
			return ErrBadSnapshot
		}
		subs[sub.SubID] = sub
	}

	periods := make(map[string]map[string]PeriodState)
	for _, p := range snapshot.Periods {
		if _, exists := subs[p.SubID]; !exists {
			return ErrBadSnapshot
		}
		periods[p.SubID] = ensurePeriodMap(periods[p.SubID])
		if _, exists := periods[p.SubID][p.Period]; exists {
			return ErrBadSnapshot
		}
		periods[p.SubID][p.Period] = p
	}

	payments := make(map[string][]Payment)
	paymentIDs := make(map[string]map[string]struct{})
	unreversedPeriods := make(map[periodKey]struct{})
	for _, payment := range snapshot.Payments {
		if _, exists := subs[payment.SubID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := periods[payment.SubID][payment.Period]; !exists {
			return ErrBadSnapshot
		}
		if payment.PaymentID != "" {
			ids := ensureStringSet(paymentIDs[payment.SubID])
			if _, exists := ids[payment.PaymentID]; exists {
				return ErrBadSnapshot
			}
			ids[payment.PaymentID] = struct{}{}
			paymentIDs[payment.SubID] = ids
		}
		if !payment.Reversed {
			key := periodKey{subID: payment.SubID, period: payment.Period}
			if _, exists := unreversedPeriods[key]; exists {
				return ErrBadSnapshot
			}
			unreversedPeriods[key] = struct{}{}
		}
		payments[payment.SubID] = append(payments[payment.SubID], payment)
	}

	d.mu.Lock()
	d.subs = subs
	d.periods = periods
	d.payments = payments
	d.mu.Unlock()

	d.opMu.Lock()
	d.downgradeSeen = make(map[periodKey]uint64)
	d.opMu.Unlock()
	return nil
}

func validateSubPeriod(subID, period string) error {
	if strings.TrimSpace(subID) == "" {
		return ErrInvalidSubscriptionID
	}
	if strings.TrimSpace(period) == "" {
		return ErrInvalidPeriod
	}
	return nil
}

func ensurePeriodMap(periods map[string]PeriodState) map[string]PeriodState {
	if periods == nil {
		return make(map[string]PeriodState)
	}
	return periods
}

func ensureStringSet(set map[string]struct{}) map[string]struct{} {
	if set == nil {
		return make(map[string]struct{})
	}
	return set
}

func (d *CommerceSubscriptionDunning) maxRetryAttempts() int {
	if d.cfg.MaxRetriesPerPeriod < 0 {
		return 0
	}
	return d.cfg.MaxRetriesPerPeriod
}

func (d *CommerceSubscriptionDunning) retryTimeAfter(used int) time.Time {
	if used < 0 || used >= d.maxRetryAttempts() || used >= len(d.cfg.RetryLadder) {
		return time.Time{}
	}
	return d.now.Add(d.cfg.RetryLadder[used])
}

func (d *CommerceSubscriptionDunning) hasUnreversedPaymentLocked(subID, period string) bool {
	for _, payment := range d.payments[subID] {
		if payment.Period == period && !payment.Reversed {
			return true
		}
	}
	return false
}

func (d *CommerceSubscriptionDunning) hasAnyPaymentLocked(subID, period string) bool {
	for _, payment := range d.payments[subID] {
		if payment.Period == period {
			return true
		}
	}
	return false
}

func (d *CommerceSubscriptionDunning) checkPaymentIDLocked(subID, paymentID string) error {
	if paymentID == "" {
		return nil
	}
	for _, payment := range d.payments[subID] {
		if payment.PaymentID == paymentID {
			return ErrPaymentExists
		}
	}
	return nil
}

func (d *CommerceSubscriptionDunning) appendPaymentLocked(subID, period string, result ChargeResult) {
	d.payments[subID] = append(d.payments[subID], Payment{
		PaymentID:  result.PaymentID,
		SubID:      subID,
		Period:     period,
		Channel:    result.Channel,
		Amount:     result.Amount,
		RecordedAt: d.now,
	})
}

func (d *CommerceSubscriptionDunning) downgradeEpoch(key periodKey) uint64 {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	return d.downgradeSeen[key]
}

func (d *CommerceSubscriptionDunning) recordDowngrade(key periodKey) {
	d.opMu.Lock()
	d.downgradeSeen[key]++
	d.opMu.Unlock()
}

func decodeDunningSnapshot(data []byte) (dunningSnapshot, error) {
	var snapshot dunningSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return dunningSnapshot{}, ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return dunningSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Version != dunningSnapshotVersion {
		return dunningSnapshot{}, ErrBadSnapshot
	}
	for _, sub := range snapshot.Subscriptions {
		if strings.TrimSpace(sub.SubID) == "" {
			return dunningSnapshot{}, ErrBadSnapshot
		}
	}
	for _, p := range snapshot.Periods {
		if strings.TrimSpace(p.SubID) == "" || strings.TrimSpace(p.Period) == "" {
			return dunningSnapshot{}, ErrBadSnapshot
		}
	}
	for _, payment := range snapshot.Payments {
		if strings.TrimSpace(payment.SubID) == "" || strings.TrimSpace(payment.Period) == "" {
			return dunningSnapshot{}, ErrBadSnapshot
		}
	}
	return snapshot, nil
}
