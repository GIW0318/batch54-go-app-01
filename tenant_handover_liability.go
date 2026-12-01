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
	return t.cfg
}

// SetNow pins the ledger clock.
func (t *TenantHandoverLiability) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// CreateTenant registers a tenant with its first owner and administrator set.
func (t *TenantHandoverLiability) CreateTenant(tenantID, owner string, admins []string) (LiabilityState, error) {
	return LiabilityState{}, errNotImplemented
}

// SyncAdmins replaces the administrator roster of a tenant.
func (t *TenantHandoverLiability) SyncAdmins(tenantID string, admins []string) error {
	return errNotImplemented
}

// FileHandover schedules an ownership transfer for the next billing boundary.
func (t *TenantHandoverLiability) FileHandover(handoverID, tenantID, initiator, successor string) (Handover, error) {
	return Handover{}, errNotImplemented
}

// Withdraw cancels a scheduled handover before its boundary.
func (t *TenantHandoverLiability) Withdraw(handoverID, actor string) (Handover, error) {
	return Handover{}, errNotImplemented
}

// ExecuteDue applies every scheduled handover whose boundary has arrived.
func (t *TenantHandoverLiability) ExecuteDue(now time.Time) ([]Handover, error) {
	return nil, errNotImplemented
}

// HandoverState returns one handover filing.
func (t *TenantHandoverLiability) HandoverState(handoverID string) (Handover, bool) {
	return Handover{}, false
}

// PendingHandover returns the scheduled handover of a tenant.
func (t *TenantHandoverLiability) PendingHandover(tenantID string) (Handover, bool) {
	return Handover{}, false
}

// History returns every handover of a tenant in filing order.
func (t *TenantHandoverLiability) History(tenantID string) []Handover {
	return nil
}

// RecordUsage appends one metered usage entry.
func (t *TenantHandoverLiability) RecordUsage(tenantID string, at time.Time, units int64) (UsageRecord, error) {
	return UsageRecord{}, errNotImplemented
}

// SplitUsage divides the usage of a handover between the two owners.
func (t *TenantHandoverLiability) SplitUsage(handoverID string) (UsageSplit, error) {
	return UsageSplit{}, errNotImplemented
}

// RecordArrears adds unpaid amount to the current owner of a tenant.
func (t *TenantHandoverLiability) RecordArrears(tenantID string, amount int64) error {
	return errNotImplemented
}

// Liability returns the current owner, payer and arrears of a tenant.
func (t *TenantHandoverLiability) Liability(tenantID string) (LiabilityState, error) {
	return LiabilityState{}, errNotImplemented
}

// Snapshot serialises tenants, handovers, usage and arrears.
func (t *TenantHandoverLiability) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (t *TenantHandoverLiability) Restore(data []byte) error {
	return errNotImplemented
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
