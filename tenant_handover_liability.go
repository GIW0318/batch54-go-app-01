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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTenant     = errors.New("invalid tenant")
	ErrInvalidOwner      = errors.New("invalid owner")
	ErrTenantExists      = errors.New("tenant already exists")
	ErrTenantNotFound    = errors.New("tenant not found")
	ErrInvalidHandover   = errors.New("invalid handover")
	ErrHandoverExists    = errors.New("handover already exists")
	ErrHandoverNotFound  = errors.New("handover not found")
	ErrHandoverPending   = errors.New("tenant already has a pending handover")
	ErrNotCurrentOwner   = errors.New("caller is not the current owner")
	ErrNotAdmin          = errors.New("successor is not a tenant administrator")
	ErrHandoverEffective = errors.New("handover is already effective")
	ErrStateConflict     = errors.New("handover state conflict")
	ErrInvalidUnits      = errors.New("invalid usage units")
	ErrInvalidAmount     = errors.New("invalid arrears amount")
	ErrBadSnapshot       = errors.New("malformed tenant liability snapshot")
)

// Handover states.
const (
	HandoverStateScheduled   = "scheduled"
	HandoverStateEffective   = "effective"
	HandoverStateWithdrawn   = "withdrawn"
	HandoverStateInvalidated = "invalidated"
)

// HandoverConfig anchors the billing calendar.
type HandoverConfig struct {
	CalendarAnchor time.Time
	Period         time.Duration
}

// Handover is one ownership transfer filing.
type Handover struct {
	ID          string
	TenantID    string
	FromOwner   string
	ToOwner     string
	FiledAt     time.Time
	EffectiveAt time.Time
	State       string
}

// LiabilityState is the current responsibility view of one tenant.
type LiabilityState struct {
	TenantID    string
	Owner       string
	Payer       string
	PeriodStart time.Time
	PeriodEnd   time.Time
	Arrears     map[string]int64
}

// UsageRecord is one metered usage entry.
type UsageRecord struct {
	TenantID string
	At       time.Time
	Units    int64
}

// UsageSplit divides usage at the handover boundary.
type UsageSplit struct {
	HandoverID   string
	Boundary     time.Time
	PriorOwner   string
	PriorUnits   int64
	CurrentOwner string
	CurrentUnits int64
}

type tenantRecord struct {
	id      string
	owner   string
	admins  map[string]bool
	usage   []UsageRecord
	arrears map[string]int64
}

type tenantSnapshot struct {
	TenantID string           `json:"tenant_id"`
	Owner    string           `json:"owner"`
	Admins   []string         `json:"admins"`
	Usage    []UsageRecord    `json:"usage"`
	Arrears  map[string]int64 `json:"arrears"`
}

type handoverSnapshot struct {
	Tenants   []tenantSnapshot `json:"tenants"`
	Handovers []Handover       `json:"handovers"`
	Now       time.Time        `json:"now"`
}

// TenantHandoverLiability schedules ownership handovers on billing boundaries.
type TenantHandoverLiability struct {
	mu        sync.Mutex
	cfg       HandoverConfig
	now       time.Time
	tenants   map[string]*tenantRecord
	handovers map[string]*Handover
	order     []string
}

// NewTenantHandoverLiability builds an empty liability ledger with a calendar.
func NewTenantHandoverLiability(cfg HandoverConfig) *TenantHandoverLiability {
	if cfg.Period <= 0 {
		cfg.Period = 30 * 24 * time.Hour
	}
	if cfg.CalendarAnchor.IsZero() {
		cfg.CalendarAnchor = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return &TenantHandoverLiability{
		cfg:       cfg,
		tenants:   make(map[string]*tenantRecord),
		handovers: make(map[string]*Handover),
	}
}

// Config returns the billing calendar.
func (t *TenantHandoverLiability) Config() HandoverConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// SetNow pins the ledger clock.
func (t *TenantHandoverLiability) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// clockNow returns the pinned clock, falling back to wall clock when unset.
// Callers must hold t.mu.
func (t *TenantHandoverLiability) clockNow() time.Time {
	if t.now.IsZero() {
		return time.Now()
	}
	return t.now
}

// CreateTenant registers a tenant with its first owner and administrator set.
func (t *TenantHandoverLiability) CreateTenant(tenantID, owner string, admins []string) (LiabilityState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return LiabilityState{}, ErrInvalidTenant
	}
	if strings.TrimSpace(owner) == "" {
		return LiabilityState{}, ErrInvalidOwner
	}
	if _, exists := t.tenants[tenantID]; exists {
		return LiabilityState{}, ErrTenantExists
	}

	roster := newAdminRoster(admins)
	// The first owner always holds the administrator role.
	roster[owner] = true

	rec := &tenantRecord{
		id:      tenantID,
		owner:   owner,
		admins:  roster,
		usage:   make([]UsageRecord, 0),
		arrears: make(map[string]int64),
	}
	t.tenants[tenantID] = rec

	return t.liabilityStateLocked(rec), nil
}

// SyncAdmins replaces the administrator roster of a tenant. The roster only
// governs successor eligibility; it never touches owner, payer or arrears.
// A scheduled handover whose successor leaves the roster is invalidated in
// the same critical section.
func (t *TenantHandoverLiability) SyncAdmins(tenantID string, admins []string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	rec, ok := t.tenants[tenantID]
	if !ok {
		return ErrTenantNotFound
	}

	rec.admins = newAdminRoster(admins)

	for _, h := range t.handovers {
		if h.TenantID != tenantID || h.State != HandoverStateScheduled {
			continue
		}
		if !rec.admins[h.ToOwner] {
			h.State = HandoverStateInvalidated
		}
	}
	return nil
}

// FileHandover schedules an ownership transfer for the next billing boundary.
func (t *TenantHandoverLiability) FileHandover(handoverID, tenantID, initiator, successor string) (Handover, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !trimAll(handoverID, tenantID, initiator, successor) {
		return Handover{}, ErrInvalidHandover
	}

	rec, ok := t.tenants[tenantID]
	if !ok {
		return Handover{}, ErrTenantNotFound
	}
	if _, exists := t.handovers[handoverID]; exists {
		return Handover{}, ErrHandoverExists
	}
	if initiator != rec.owner {
		return Handover{}, ErrNotCurrentOwner
	}
	if successor == initiator {
		return Handover{}, ErrInvalidHandover
	}
	if !rec.admins[successor] {
		return Handover{}, ErrNotAdmin
	}
	if t.pendingHandoverLocked(tenantID) != nil {
		return Handover{}, ErrHandoverPending
	}

	filedAt := t.clockNow()
	handover := &Handover{
		ID:          handoverID,
		TenantID:    tenantID,
		FromOwner:   rec.owner,
		ToOwner:     successor,
		FiledAt:     filedAt,
		EffectiveAt: t.boundaryAfter(filedAt),
		State:       HandoverStateScheduled,
	}
	t.handovers[handoverID] = handover
	t.order = append(t.order, handoverID)

	return *handover, nil
}

// Withdraw cancels a scheduled handover before its boundary.
func (t *TenantHandoverLiability) Withdraw(handoverID, actor string) (Handover, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	handover, ok := t.handovers[handoverID]
	if !ok {
		return Handover{}, ErrHandoverNotFound
	}
	rec, ok := t.tenants[handover.TenantID]
	if !ok {
		return Handover{}, ErrHandoverNotFound
	}
	// Only the sitting owner may withdraw, regardless of the handover state.
	if actor != rec.owner {
		return Handover{}, ErrNotCurrentOwner
	}

	switch handover.State {
	case HandoverStateScheduled:
		handover.State = HandoverStateWithdrawn
		return *handover, nil
	case HandoverStateEffective:
		return Handover{}, ErrHandoverEffective
	default: // withdrawn or invalidated
		return Handover{}, ErrStateConflict
	}
}

// ExecuteDue applies every scheduled handover whose boundary has arrived.
// Each handover commits exactly once: owner, payment responsibility and the
// successor administrator role switch at the same commit point.
func (t *TenantHandoverLiability) ExecuteDue(now time.Time) ([]Handover, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	due := make([]*Handover, 0)
	for _, handover := range t.handovers {
		if handover.State == HandoverStateScheduled && !handover.EffectiveAt.After(now) {
			due = append(due, handover)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if !due[i].EffectiveAt.Equal(due[j].EffectiveAt) {
			return due[i].EffectiveAt.Before(due[j].EffectiveAt)
		}
		return due[i].ID < due[j].ID
	})

	applied := make([]Handover, 0, len(due))
	for _, handover := range due {
		rec := t.tenants[handover.TenantID]
		if rec == nil {
			continue
		}
		// Single commit point for ownership, payer and admin role.
		rec.owner = handover.ToOwner
		rec.admins[handover.ToOwner] = true
		handover.State = HandoverStateEffective
		applied = append(applied, *handover)
	}
	return applied, nil
}

// HandoverState returns one handover filing.
func (t *TenantHandoverLiability) HandoverState(handoverID string) (Handover, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	handover, ok := t.handovers[handoverID]
	if !ok {
		return Handover{}, false
	}
	return *handover, true
}

// PendingHandover returns the scheduled handover of a tenant.
func (t *TenantHandoverLiability) PendingHandover(tenantID string) (Handover, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	handover := t.pendingHandoverLocked(tenantID)
	if handover == nil {
		return Handover{}, false
	}
	return *handover, true
}

// History returns every handover of a tenant in filing order.
func (t *TenantHandoverLiability) History(tenantID string) []Handover {
	t.mu.Lock()
	defer t.mu.Unlock()

	history := make([]Handover, 0)
	for _, handover := range t.handovers {
		if handover.TenantID == tenantID {
			history = append(history, *handover)
		}
	}
	sortHandovers(history)
	return history
}

// RecordUsage appends one metered usage entry.
func (t *TenantHandoverLiability) RecordUsage(tenantID string, at time.Time, units int64) (UsageRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	rec, ok := t.tenants[tenantID]
	if !ok {
		return UsageRecord{}, ErrTenantNotFound
	}
	if units <= 0 {
		return UsageRecord{}, ErrInvalidUnits
	}

	record := UsageRecord{TenantID: tenantID, At: at, Units: units}
	rec.usage = append(rec.usage, record)
	return record, nil
}

// SplitUsage divides the usage of a handover between the two owners. Records
// are assigned by their own record timestamp: strictly before the boundary
// belongs to the prior owner; the boundary instant and everything after it
// belongs to the successor. Back-filled records are bucketed by timestamp,
// never by write order, and no estimation is ever performed.
func (t *TenantHandoverLiability) SplitUsage(handoverID string) (UsageSplit, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	handover, ok := t.handovers[handoverID]
	if !ok {
		return UsageSplit{}, ErrHandoverNotFound
	}
	rec, ok := t.tenants[handover.TenantID]
	if !ok {
		return UsageSplit{}, ErrTenantNotFound
	}

	boundary := handover.EffectiveAt
	split := UsageSplit{
		HandoverID:   handover.ID,
		Boundary:     boundary,
		PriorOwner:   handover.FromOwner,
		CurrentOwner: handover.ToOwner,
	}
	for _, record := range rec.usage {
		if record.At.Before(boundary) {
			split.PriorUnits += record.Units
		} else {
			split.CurrentUnits += record.Units
		}
	}
	return split, nil
}

// RecordArrears adds unpaid amount to the owner currently responsible for the
// tenant. Existing arrears stay attributed to the owner who booked them and
// never move with a handover.
func (t *TenantHandoverLiability) RecordArrears(tenantID string, amount int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	rec, ok := t.tenants[tenantID]
	if !ok {
		return ErrTenantNotFound
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}
	rec.arrears[rec.owner] += amount
	return nil
}

// Liability returns the current owner, payer and arrears of a tenant.
func (t *TenantHandoverLiability) Liability(tenantID string) (LiabilityState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	rec, ok := t.tenants[tenantID]
	if !ok {
		return LiabilityState{}, ErrTenantNotFound
	}
	return t.liabilityStateLocked(rec), nil
}

// Snapshot serialises tenants, handovers, usage and arrears as one atomic
// payload. The returned bytes are a self-contained, deterministic ledger view.
func (t *TenantHandoverLiability) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenantIDs := make([]string, 0, len(t.tenants))
	for tenantID := range t.tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)

	tenants := make([]tenantSnapshot, 0, len(tenantIDs))
	for _, tenantID := range tenantIDs {
		rec := t.tenants[tenantID]
		admins := make([]string, 0, len(rec.admins))
		for admin := range rec.admins {
			admins = append(admins, admin)
		}
		sort.Strings(admins)

		arrears := make(map[string]int64, len(rec.arrears))
		for owner, amount := range rec.arrears {
			arrears[owner] = amount
		}
		usage := make([]UsageRecord, len(rec.usage))
		copy(usage, rec.usage)

		tenants = append(tenants, tenantSnapshot{
			TenantID: tenantID,
			Owner:    rec.owner,
			Admins:   admins,
			Usage:    usage,
			Arrears:  arrears,
		})
	}

	handovers := make([]Handover, 0, len(t.handovers))
	for _, handover := range t.handovers {
		handovers = append(handovers, *handover)
	}
	sortHandovers(handovers)

	payload := handoverSnapshot{
		Tenants:   tenants,
		Handovers: handovers,
		Now:       t.clockNow(),
	}
	return json.Marshal(payload)
}

// Restore replaces the ledger content with a snapshot payload. The payload is
// fully decoded and validated into fresh state before the live maps are
// swapped, so a corrupt payload returns ErrBadSnapshot and leaves the existing
// ledger untouched.
func (t *TenantHandoverLiability) Restore(data []byte) error {
	var payload handoverSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	restoredTenants := make(map[string]*tenantRecord, len(payload.Tenants))
	for _, snapTenant := range payload.Tenants {
		if strings.TrimSpace(snapTenant.TenantID) == "" || strings.TrimSpace(snapTenant.Owner) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredTenants[snapTenant.TenantID]; duplicate {
			return ErrBadSnapshot
		}

		roster := newAdminRoster(snapTenant.Admins)
		arrears := make(map[string]int64, len(snapTenant.Arrears))
		for owner, amount := range snapTenant.Arrears {
			arrears[owner] = amount
		}
		usage := make([]UsageRecord, len(snapTenant.Usage))
		copy(usage, snapTenant.Usage)

		restoredTenants[snapTenant.TenantID] = &tenantRecord{
			id:      snapTenant.TenantID,
			owner:   snapTenant.Owner,
			admins:  roster,
			usage:   usage,
			arrears: arrears,
		}
	}

	restoredHandovers := make(map[string]*Handover, len(payload.Handovers))
	for _, snapHandover := range payload.Handovers {
		if strings.TrimSpace(snapHandover.ID) == "" || strings.TrimSpace(snapHandover.TenantID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredHandovers[snapHandover.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, exists := restoredTenants[snapHandover.TenantID]; !exists {
			return ErrBadSnapshot
		}
		switch snapHandover.State {
		case HandoverStateScheduled, HandoverStateEffective, HandoverStateWithdrawn, HandoverStateInvalidated:
		default:
			return ErrBadSnapshot
		}
		handover := snapHandover
		restoredHandovers[snapHandover.ID] = &handover
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.tenants = restoredTenants
	t.handovers = restoredHandovers
	t.order = t.order[:0]
	for _, handover := range restoredHandovers {
		t.order = append(t.order, handover.ID)
	}
	if !payload.Now.IsZero() {
		t.now = payload.Now
	}
	return nil
}

// pendingHandoverLocked returns the single scheduled handover of a tenant, or
// nil when none exists. Callers must hold t.mu.
func (t *TenantHandoverLiability) pendingHandoverLocked(tenantID string) *Handover {
	var pending *Handover
	for _, handover := range t.handovers {
		if handover.TenantID == tenantID && handover.State == HandoverStateScheduled {
			if pending == nil || handover.FiledAt.Before(pending.FiledAt) ||
				(handover.FiledAt.Equal(pending.FiledAt) && handover.ID < pending.ID) {
				pending = handover
			}
		}
	}
	return pending
}

// liabilityStateLocked builds the immutable-for-callers liability view.
// Callers must hold t.mu.
func (t *TenantHandoverLiability) liabilityStateLocked(rec *tenantRecord) LiabilityState {
	periodStart, periodEnd := t.periodRange(t.clockNow())
	arrears := make(map[string]int64, len(rec.arrears))
	for owner, amount := range rec.arrears {
		arrears[owner] = amount
	}
	return LiabilityState{
		TenantID:    rec.id,
		Owner:       rec.owner,
		Payer:       rec.owner,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		Arrears:     arrears,
	}
}

// newAdminRoster deduplicates an administrator list and drops blank entries.
func newAdminRoster(admins []string) map[string]bool {
	roster := make(map[string]bool, len(admins))
	for _, admin := range admins {
		if strings.TrimSpace(admin) != "" {
			roster[admin] = true
		}
	}
	return roster
}

func (t *TenantHandoverLiability) boundaryAfter(ts time.Time) time.Time {
	anchor := t.cfg.CalendarAnchor
	period := t.cfg.Period
	if ts.Before(anchor) {
		return anchor
	}
	if ts.Equal(anchor) {
		return anchor.Add(period)
	}
	n := ts.Sub(anchor) / period
	return anchor.Add((n + 1) * period)
}

func (t *TenantHandoverLiability) periodRange(ts time.Time) (time.Time, time.Time) {
	anchor := t.cfg.CalendarAnchor
	period := t.cfg.Period
	if !ts.After(anchor) {
		return anchor, anchor.Add(period)
	}
	n := ts.Sub(anchor) / period
	start := anchor.Add(n * period)
	return start, start.Add(period)
}

func (t *TenantHandoverLiability) copyHandover(h *Handover) Handover {
	return *h
}

func sortHandovers(handovers []Handover) {
	sort.Slice(handovers, func(i, j int) bool {
		if !handovers[i].FiledAt.Equal(handovers[j].FiledAt) {
			return handovers[i].FiledAt.Before(handovers[j].FiledAt)
		}
		return handovers[i].ID < handovers[j].ID
	})
}

func trimAll(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func encodeTenantSnapshot(s handoverSnapshot) ([]byte, error) {
	return json.Marshal(s)
}
