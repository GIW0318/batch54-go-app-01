package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTenant     = errors.New("invalid tenant")
	ErrTenantExists      = errors.New("tenant already registered")
	ErrTenantNotFound    = errors.New("tenant not found")
	ErrTenantLimit       = errors.New("tenant limit reached")
	ErrInvalidDomain     = errors.New("invalid domain")
	ErrDomainExists      = errors.New("domain already registered")
	ErrDomainNotFound    = errors.New("domain not found")
	ErrDomainLimit       = errors.New("domain limit reached")
	ErrUnknownDependency = errors.New("unknown domain dependency")
	ErrDependencyCycle   = errors.New("domain dependency cycle")
	ErrInvalidRetention  = errors.New("invalid retention period")
	ErrInvalidReason     = errors.New("invalid hold reason")
	ErrStateConflict     = errors.New("closure state conflict")
	ErrClosureComplete   = errors.New("closure already complete")
	ErrDomainErased      = errors.New("domain already erased")
	ErrBadSnapshot       = errors.New("malformed closure snapshot")
)

// Tenant lifecycle states.
const (
	TenantStateActive        = "active"
	TenantStateClosing       = "closing"
	TenantStateRetention     = "retention"
	TenantStateErasing       = "erasing"
	TenantStateClosed        = "closed"
	TenantStatePartiallyHeld = "partially_held"
)

// Data domain states.
const (
	DomainStateRetained = "retained"
	DomainStateEligible = "eligible"
	DomainStateErasing  = "erasing"
	DomainStateErased   = "erased"
	DomainStateHeld     = "held"
)

// ClosureConfig carries the hard limits of the module.
type ClosureConfig struct {
	MaxTenants int
	MaxDomains int
}

// DomainSpec is the registration payload of one data domain.
type DomainSpec struct {
	Name      string
	Retention time.Duration
	DependsOn []string
}

// TenantRecord is one tenant and its closure status.
type TenantRecord struct {
	TenantID  string
	State     string
	Frozen    bool
	ClosureAt time.Time
	ClosedAt  time.Time
}

// DomainState is one data domain with its retention and legal hold.
type DomainState struct {
	TenantID   string
	Name       string
	Retention  time.Duration
	DependsOn  []string
	State      string
	EligibleAt time.Time
	ErasedAt   time.Time
	HoldReason string
}

// EraseProgress reports one erasure advance.
type EraseProgress struct {
	TenantID    string
	Erased      []string
	Held        []string
	Skipped     []string
	TenantState string
}

// WithdrawResult reports how much of a closure withdrawal was restored.
type WithdrawResult struct {
	TenantID        string
	Full            bool
	RestoredDomains []string
	TenantState     string
}

// TenantClosureErasure owns tenants, data domains and their erasure state.
type TenantClosureErasure struct {
	cfg ClosureConfig
	now time.Time
}

// NewTenantClosureErasure builds an empty module with the given limits.
func NewTenantClosureErasure(cfg ClosureConfig) *TenantClosureErasure {
	return &TenantClosureErasure{cfg: cfg}
}

// Config returns the limits the module was built with.
func (t *TenantClosureErasure) Config() ClosureConfig {
	return t.cfg
}

// SetNow moves the module clock used for retention periods.
func (t *TenantClosureErasure) SetNow(now time.Time) {
	t.now = now
}

// RegisterTenant adds a tenant in the active state.
func (t *TenantClosureErasure) RegisterTenant(tenantID string) (TenantRecord, error) {
	return TenantRecord{}, errNotImplemented
}

// RegisterDomain adds one data domain with its retention and dependencies.
func (t *TenantClosureErasure) RegisterDomain(tenantID string, spec DomainSpec) (DomainState, error) {
	return DomainState{}, errNotImplemented
}

// SubmitClosure freezes tenant writes and starts the retention clock.
func (t *TenantClosureErasure) SubmitClosure(tenantID string) (TenantRecord, error) {
	return TenantRecord{}, errNotImplemented
}

// WithdrawClosure restores what has not been erased yet.
func (t *TenantClosureErasure) WithdrawClosure(tenantID string) (WithdrawResult, error) {
	return WithdrawResult{}, errNotImplemented
}

// AddLegalHold marks one domain as held.
func (t *TenantClosureErasure) AddLegalHold(tenantID, domain, reason string) (DomainState, error) {
	return DomainState{}, errNotImplemented
}

// ReleaseLegalHold releases one domain from its legal hold.
func (t *TenantClosureErasure) ReleaseLegalHold(tenantID, domain string) (DomainState, error) {
	return DomainState{}, errNotImplemented
}

// TenantWritable reports whether new writes may enter the tenant.
func (t *TenantClosureErasure) TenantWritable(tenantID string) (bool, error) {
	return false, errNotImplemented
}

// AdvanceErasure erases every domain whose retention and dependencies allow it.
func (t *TenantClosureErasure) AdvanceErasure(tenantID string) (EraseProgress, error) {
	return EraseProgress{}, errNotImplemented
}

// ClosureState returns one tenant record.
func (t *TenantClosureErasure) ClosureState(tenantID string) (TenantRecord, bool) {
	return TenantRecord{}, false
}

// DomainStates returns every domain of one tenant ordered by name.
func (t *TenantClosureErasure) DomainStates(tenantID string) ([]DomainState, error) {
	return nil, errNotImplemented
}

// ErasedDomains returns the names of erased domains in ascending order.
func (t *TenantClosureErasure) ErasedDomains(tenantID string) ([]string, error) {
	return nil, errNotImplemented
}

// Snapshot serialises tenants, domains and holds for recovery.
func (t *TenantClosureErasure) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (t *TenantClosureErasure) Restore(data []byte) error {
	return errNotImplemented
}
