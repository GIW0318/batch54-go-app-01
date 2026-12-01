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
	mu       sync.Mutex
	cfg      ExpiryConfig
	now      time.Time
	plans    map[string]*DelayPlan
	verdicts map[string]Arbitration
	keyOrder map[string][]string
	keySeq   map[string]int
	released int
}

// NewEventExpiryArbiter builds an empty arbiter with the given budgets.
func NewEventExpiryArbiter(cfg ExpiryConfig) *EventExpiryArbiter {
	return &EventExpiryArbiter{
		cfg:      cfg,
		plans:    make(map[string]*DelayPlan),
		verdicts: make(map[string]Arbitration),
		keyOrder: make(map[string][]string),
		keySeq:   make(map[string]int),
	}
}

// Config returns the budgets the arbiter was built with.
func (a *EventExpiryArbiter) Config() ExpiryConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the arbiter clock.
func (a *EventExpiryArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// RegisterPlan admits one delayed event into a key.
func (a *EventExpiryArbiter) RegisterPlan(spec PlanSpec) (DelayPlan, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(spec.PlanID) == "" || strings.TrimSpace(spec.Key) == "" {
		return DelayPlan{}, ErrInvalidPlan
	}
	if _, exists := a.plans[spec.PlanID]; exists {
		return DelayPlan{}, ErrPlanExists
	}
	if spec.Delay <= 0 {
		return DelayPlan{}, ErrInvalidDelay
	}
	if a.cfg.MaxDelay > 0 && spec.Delay > a.cfg.MaxDelay {
		return DelayPlan{}, ErrDelayTooLong
	}
	if a.cfg.MaxPerKey > 0 && a.inFlightForKey(spec.Key) >= a.cfg.MaxPerKey {
		return DelayPlan{}, ErrKeyLimit
	}
	if a.cfg.MaxPlans > 0 && len(a.plans) >= a.cfg.MaxPlans {
		return DelayPlan{}, ErrGlobalLimit
	}

	now := a.clockNow()
	seq := a.keySeq[spec.Key] + 1
	plan := &DelayPlan{
		PlanID:       spec.PlanID,
		Key:          spec.Key,
		Seq:          seq,
		Version:      1,
		State:        PlanStatePending,
		DueAt:        now.Add(spec.Delay),
		RegisteredAt: now,
	}
	a.plans[plan.PlanID] = plan
	a.keySeq[spec.Key] = seq
	a.keyOrder[spec.Key] = append(a.keyOrder[spec.Key], plan.PlanID)
	return *plan, nil
}

// CancelPlan submits a cancellation carrying the plan version it observed.
func (a *EventExpiryArbiter) CancelPlan(planID string, seenVersion int, reason string) (Arbitration, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	plan, ok := a.plans[planID]
	if !ok {
		return Arbitration{}, ErrPlanNotFound
	}
	if verdict, done := a.verdicts[planID]; done {
		return verdict, ErrAlreadyArbitrated
	}
	if seenVersion != plan.Version {
		return Arbitration{}, ErrStaleVersion
	}

	verdict := Arbitration{
		PlanID:  planID,
		Version: plan.Version,
		Kind:    ArbitrationCancel,
		Reason:  reason,
		At:      a.clockNow(),
	}
	a.writeVerdict(plan, verdict, PlanStateCanceled)
	return verdict, nil
}

// TriggerExpiry submits an expiry carrying the plan version it observed.
func (a *EventExpiryArbiter) TriggerExpiry(planID string, seenVersion int) (Arbitration, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	plan, ok := a.plans[planID]
	if !ok {
		return Arbitration{}, ErrPlanNotFound
	}
	if verdict, done := a.verdicts[planID]; done {
		return verdict, ErrAlreadyArbitrated
	}
	if seenVersion != plan.Version {
		return Arbitration{}, ErrStaleVersion
	}

	verdict := Arbitration{
		PlanID:  planID,
		Version: plan.Version,
		Kind:    ArbitrationExpiry,
		At:      a.clockNow(),
	}
	a.writeVerdict(plan, verdict, PlanStatePendingRelease)
	return verdict, nil
}

// PlanVerdict returns the terminal arbitration of a plan.
func (a *EventExpiryArbiter) PlanVerdict(planID string) (Arbitration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	verdict, ok := a.verdicts[planID]
	return verdict, ok
}

// ClaimReleases hands out a prefix of one key's release queue.
func (a *EventExpiryArbiter) ClaimReleases(key string, max int) ([]ReleaseItem, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if max <= 0 {
		return nil, ErrInvalidClaim
	}

	now := a.clockNow()
	items := make([]ReleaseItem, 0)
	for _, planID := range a.keyOrder[key] {
		plan := a.plans[planID]
		if plan.State != PlanStatePendingRelease {
			if plan.State == PlanStatePending {
				break
			}
			continue
		}
		plan.State = PlanStateClaimed
		items = append(items, ReleaseItem{
			PlanID:       plan.PlanID,
			Key:          plan.Key,
			Seq:          plan.Seq,
			DueAt:        plan.DueAt,
			ReleaseState: PlanStateClaimed,
			ClaimedAt:    now,
		})
		if len(items) >= max {
			break
		}
	}
	return items, nil
}

// ConfirmRelease marks a claimed plan as released.
func (a *EventExpiryArbiter) ConfirmRelease(planID string) (DelayPlan, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	plan, ok := a.plans[planID]
	if !ok {
		return DelayPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStateReleased:
		return *plan, nil
	case PlanStateClaimed:
		plan.State = PlanStateReleased
		plan.ReleasedAt = a.clockNow()
		a.released++
		return *plan, nil
	default:
		return *plan, ErrNotReleasable
	}
}

// PendingClosure lists arbitrated plans that have not been released yet.
func (a *EventExpiryArbiter) PendingClosure() []DelayPlan {
	a.mu.Lock()
	defer a.mu.Unlock()

	closure := make([]DelayPlan, 0)
	for _, plan := range a.plans {
		if _, arbitrated := a.verdicts[plan.PlanID]; arbitrated && plan.State != PlanStateReleased {
			closure = append(closure, *plan)
		}
	}
	sort.Slice(closure, func(i, j int) bool {
		if closure[i].Key != closure[j].Key {
			return closure[i].Key < closure[j].Key
		}
		return closure[i].Seq < closure[j].Seq
	})
	return closure
}

// RecoverPending returns claimed but unconfirmed plans to the claimable state.
func (a *EventExpiryArbiter) RecoverPending() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	recovered := 0
	for _, plan := range a.plans {
		if plan.State == PlanStateClaimed {
			plan.State = PlanStatePendingRelease
			recovered++
		}
	}
	return recovered, nil
}

// SameKeyOrder returns the plan identifiers of one key in registration order.
func (a *EventExpiryArbiter) SameKeyOrder(key string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	order := a.keyOrder[key]
	if len(order) == 0 {
		return []string{}
	}
	out := make([]string, len(order))
	copy(out, order)
	return out
}

// PlanState returns a copy of one plan.
func (a *EventExpiryArbiter) PlanState(planID string) (DelayPlan, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	plan, ok := a.plans[planID]
	if !ok {
		return DelayPlan{}, false
	}
	return *plan, true
}

// ReleaseCount returns how many plans have been released.
func (a *EventExpiryArbiter) ReleaseCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.released
}

// Export serialises the arbiter for recovery.
func (a *EventExpiryArbiter) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := arbiterSnapshot{
		Released: a.released,
		Plans:    make([]planSnapshot, 0, len(a.plans)),
	}
	for _, plan := range a.plans {
		entry := planSnapshot{Plan: *plan}
		if verdict, ok := a.verdicts[plan.PlanID]; ok {
			entry.Verdict = &verdict
		}
		snapshot.Plans = append(snapshot.Plans, entry)
	}
	sort.Slice(snapshot.Plans, func(i, j int) bool {
		if snapshot.Plans[i].Plan.Key != snapshot.Plans[j].Plan.Key {
			return snapshot.Plans[i].Plan.Key < snapshot.Plans[j].Plan.Key
		}
		return snapshot.Plans[i].Plan.Seq < snapshot.Plans[j].Plan.Seq
	})
	return json.Marshal(snapshot)
}

// Restore replaces the arbiter content with an exported payload.
func (a *EventExpiryArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snapshot arbiterSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	plans := make(map[string]*DelayPlan, len(snapshot.Plans))
	verdicts := make(map[string]Arbitration, len(snapshot.Plans))
	keyOrder := make(map[string][]string)
	keySeq := make(map[string]int)
	for _, entry := range snapshot.Plans {
		if strings.TrimSpace(entry.Plan.PlanID) == "" || strings.TrimSpace(entry.Plan.Key) == "" {
			return ErrBadSnapshot
		}
		if _, dup := plans[entry.Plan.PlanID]; dup {
			return ErrBadSnapshot
		}
		plan := entry.Plan
		plans[plan.PlanID] = &plan
		keyOrder[plan.Key] = append(keyOrder[plan.Key], plan.PlanID)
		if seq := plan.Seq; seq > keySeq[plan.Key] {
			keySeq[plan.Key] = seq
		}
		if entry.Verdict != nil {
			if entry.Verdict.PlanID != plan.PlanID {
				return ErrBadSnapshot
			}
			verdicts[plan.PlanID] = *entry.Verdict
		}
	}
	for key, order := range keyOrder {
		for idx, planID := range order {
			plan := plans[planID]
			if plan.Seq != idx+1 {
				return ErrBadSnapshot
			}
		}
		if keySeq[key] != len(order) {
			return ErrBadSnapshot
		}
	}

	a.plans = plans
	a.verdicts = verdicts
	a.keyOrder = keyOrder
	a.keySeq = keySeq
	a.released = snapshot.Released
	return nil
}

func (a *EventExpiryArbiter) clockNow() time.Time {
	if a.now.IsZero() {
		return time.Now()
	}
	return a.now
}

func (a *EventExpiryArbiter) inFlightForKey(key string) int {
	count := 0
	for _, planID := range a.keyOrder[key] {
		switch a.plans[planID].State {
		case PlanStateCanceled, PlanStateReleased:
		default:
			count++
		}
	}
	return count
}

func (a *EventExpiryArbiter) writeVerdict(plan *DelayPlan, verdict Arbitration, state string) {
	plan.State = state
	plan.ArbitratedAt = verdict.At
	a.verdicts[plan.PlanID] = verdict
}

type planSnapshot struct {
	Plan    DelayPlan
	Verdict *Arbitration
}

type arbiterSnapshot struct {
	Released int
	Plans    []planSnapshot
}
