package task

import (
	"errors"
	"fmt"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidHold          = errors.New("invalid suspension hold")
	ErrInvalidTenant        = errors.New("invalid tenant")
	ErrTenantExists         = errors.New("tenant already exists")
	ErrHoldNotFound         = errors.New("suspension hold not found")
	ErrTenantNotFound       = errors.New("tenant not found")
	ErrTenantActive         = errors.New("tenant is already active")
	ErrHoldsRemain          = errors.New("tenant still has suspension holds")
	ErrRecoveryStale        = errors.New("recovery confirmation is stale")
	ErrRecoveryNotRequested = errors.New("recovery was not requested")
	ErrHoldLimit            = errors.New("tenant hold limit reached")
	ErrSourceLimit          = errors.New("tenant hold source limit reached")
	ErrWriteExists          = errors.New("background write already queued")
	ErrTenantSuspended      = errors.New("tenant is suspended")
	ErrTenantNotSuspended   = errors.New("tenant is not suspended")
	ErrBadSnapshot          = errors.New("malformed suspension snapshot")
)

// Tenant states.
const (
	TenantStateActive    = "active"
	TenantStateSuspended = "suspended"
)

// HoldConfig carries the hard limits of the suspension ledger.
type HoldConfig struct {
	MaxHoldsPerTenant         int
	MaxSourcesPerTenant       int
	ReadAllowedWhileSuspended bool
}

// HoldRecord is one suspension hold owned by an external source.
type HoldRecord struct {
	TenantID string
	Source   string
	HoldID   string
	Reason   string
	AddedAt  time.Time
}

// TenantSuspension is the aggregate suspension state of one tenant.
type TenantSuspension struct {
	TenantID         string
	State            string
	Holds            []HoldRecord
	Version          int
	SuspendedAt      time.Time
	ActivatedAt      time.Time
	LastSuspendedFor time.Duration
}

// RecoveryTicket records the hold version a recovery confirmation targets.
type RecoveryTicket struct {
	TenantID string
	Version  int
	IssuedAt time.Time
}

// Admission is the write or read verdict for one tenant request.
type Admission struct {
	Allowed   bool
	BlockedBy []HoldRecord
	Reason    string
}

// RecoveryError reports the holds that still block a recovery confirmation.
type RecoveryError struct {
	Remaining []HoldRecord
	Cause     error
}

// Error renders the rejected recovery message.
func (e *RecoveryError) Error() string {
	return fmt.Sprintf("recovery rejected: %v (%d remaining holds)", e.Cause, len(e.Remaining))
}

// Unwrap exposes the sentinel for errors.Is.
func (e *RecoveryError) Unwrap() error { return e.Cause }

// TenantSuspensionHolds tracks suspension holds and write admission.
type TenantSuspensionHolds struct {
	cfg HoldConfig
}

// NewTenantSuspensionHolds builds an empty suspension ledger.
func NewTenantSuspensionHolds(cfg HoldConfig) *TenantSuspensionHolds {
	return &TenantSuspensionHolds{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (g *TenantSuspensionHolds) Config() HoldConfig {
	return g.cfg
}

// SetNow moves the ledger clock.
func (g *TenantSuspensionHolds) SetNow(now time.Time) {
}

// CreateTenant registers one active tenant with an empty hold set.
func (g *TenantSuspensionHolds) CreateTenant(tenantID string) (TenantSuspension, error) {
	return TenantSuspension{}, errNotImplemented
}

// AddHold adds one hold; a repeated source and hold id is a no-op.
func (g *TenantSuspensionHolds) AddHold(tenantID, source, holdID, reason string) (HoldRecord, error) {
	return HoldRecord{}, errNotImplemented
}

// ClearHold removes one hold identified by its source and hold id.
func (g *TenantSuspensionHolds) ClearHold(tenantID, source, holdID string) (TenantSuspension, error) {
	return TenantSuspension{}, errNotImplemented
}

// Holds lists the current holds of a tenant in source order.
func (g *TenantSuspensionHolds) Holds(tenantID string) []HoldRecord {
	return nil
}

// RequestRecovery opens a recovery confirmation for an empty hold set.
func (g *TenantSuspensionHolds) RequestRecovery(tenantID string) (RecoveryTicket, error) {
	return RecoveryTicket{}, errNotImplemented
}

// ConfirmRecovery switches the tenant back to active for a matching version.
func (g *TenantSuspensionHolds) ConfirmRecovery(tenantID string, version int) (TenantSuspension, error) {
	return TenantSuspension{}, errNotImplemented
}

// AdmitWrite decides one write request against the current hold set.
func (g *TenantSuspensionHolds) AdmitWrite(tenantID, actor string) (Admission, error) {
	return Admission{}, errNotImplemented
}

// AdmitRead decides one read request against the read policy.
func (g *TenantSuspensionHolds) AdmitRead(tenantID string) (Admission, error) {
	return Admission{}, errNotImplemented
}

// QueueBackgroundWrite parks one write while the tenant is suspended.
func (g *TenantSuspensionHolds) QueueBackgroundWrite(tenantID, writeID string) (int, error) {
	return 0, errNotImplemented
}

// ListBlockedWrites lists parked writes in queue order.
func (g *TenantSuspensionHolds) ListBlockedWrites(tenantID string) []string {
	return nil
}

// ReleasePendingWrites releases parked writes in queue order after recovery.
func (g *TenantSuspensionHolds) ReleasePendingWrites(tenantID string) ([]string, error) {
	return nil, errNotImplemented
}

// SuspensionDuration reports how long the tenant has been suspended.
func (g *TenantSuspensionHolds) SuspensionDuration(tenantID string) (time.Duration, error) {
	return 0, errNotImplemented
}

// TenantState returns a copy of one tenant suspension record.
func (g *TenantSuspensionHolds) TenantState(tenantID string) (TenantSuspension, bool) {
	return TenantSuspension{}, false
}

// Snapshot serialises every tenant, hold and parked write.
func (g *TenantSuspensionHolds) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (g *TenantSuspensionHolds) Restore(data []byte) error {
	return errNotImplemented
}
