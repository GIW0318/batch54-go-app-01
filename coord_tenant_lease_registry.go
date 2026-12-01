package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidResource  = errors.New("invalid resource")
	ErrInvalidTenant    = errors.New("invalid tenant")
	ErrResourceExists   = errors.New("resource already registered")
	ErrResourceNotFound = errors.New("resource not found")
	ErrResourceLimit    = errors.New("resource limit reached")
	ErrResourceBusy     = errors.New("resource already leased")
	ErrLeaseNotFound    = errors.New("lease not found")
	ErrLeaseLimit       = errors.New("active lease limit reached")
	ErrLeaseExpired     = errors.New("lease expired")
	ErrTenantMismatch   = errors.New("lease tenant mismatch")
	ErrStateConflict    = errors.New("lease state conflict")
	ErrBadSnapshot      = errors.New("malformed lease registry snapshot")
)

// Lease lifecycle states.
const (
	LeaseStateApplying       = "applying"
	LeaseStateGranted        = "granted"
	LeaseStateRenewing       = "renewing"
	LeaseStatePendingReclaim = "pending_reclaim"
	LeaseStateReclaimed      = "reclaimed"
	LeaseStateReleased       = "released"
)

// Resource lifecycle states.
const (
	ResourceStateIdle           = "idle"
	ResourceStateLeased         = "leased"
	ResourceStatePendingReclaim = "pending_reclaim"
)

// LeaseConfig carries the hard limits and timings of the registry.
type LeaseConfig struct {
	LeaseTTL     time.Duration
	GracePeriod  time.Duration
	MaxResources int
	MaxActive    int
}

// ResourceSpec is the registration payload of one shared resource.
type ResourceSpec struct {
	ID   string
	Name string
}

// Resource is one shared resource and its current occupancy.
type Resource struct {
	ID       string
	Name     string
	State    string
	LeaseID  string
	TenantID string
}

// TenantLease is one lease record keyed by resource, tenant and expiry.
type TenantLease struct {
	LeaseID         string
	ResourceID      string
	TenantID        string
	State           string
	RequestedAt     time.Time
	GrantedAt       time.Time
	ExpiresAt       time.Time
	ReclaimDeadline time.Time
	ReclaimedAt     time.Time
	RenewCount      int
}

// ReclaimAck is the tenant receipt recorded against one reclaim.
type ReclaimAck struct {
	LeaseID    string
	ResourceID string
	TenantID   string
	AckedAt    time.Time
	Reclaimed  bool
}

// SweepResult reports how many leases moved during one expiry sweep.
type SweepResult struct {
	Expired   int
	Reclaimed int
}

// CoordTenantLeaseRegistry owns shared resources and their tenant leases.
type CoordTenantLeaseRegistry struct {
	cfg LeaseConfig
	now time.Time
}

// NewCoordTenantLeaseRegistry builds an empty registry with the given limits.
func NewCoordTenantLeaseRegistry(cfg LeaseConfig) *CoordTenantLeaseRegistry {
	return &CoordTenantLeaseRegistry{cfg: cfg}
}

// Config returns the limits and timings the registry was built with.
func (r *CoordTenantLeaseRegistry) Config() LeaseConfig {
	return r.cfg
}

// SetNow moves the registry clock used for expiry decisions.
func (r *CoordTenantLeaseRegistry) SetNow(now time.Time) {
	r.now = now
}

// RegisterResource adds a shared resource in idle state.
func (r *CoordTenantLeaseRegistry) RegisterResource(spec ResourceSpec) (Resource, error) {
	return Resource{}, errNotImplemented
}

// RequestLease records a tenant application for one resource.
func (r *CoordTenantLeaseRegistry) RequestLease(resourceID, tenantID string) (TenantLease, error) {
	return TenantLease{}, errNotImplemented
}

// GrantLease turns an application into the single effective lease of a resource.
func (r *CoordTenantLeaseRegistry) GrantLease(resourceID, leaseID string) (TenantLease, error) {
	return TenantLease{}, errNotImplemented
}

// RenewLease extends a lease that is still before its expiry.
func (r *CoordTenantLeaseRegistry) RenewLease(leaseID, tenantID string) (TenantLease, error) {
	return TenantLease{}, errNotImplemented
}

// AcknowledgeReclaim accepts the tenant receipt of a reclaim.
func (r *CoordTenantLeaseRegistry) AcknowledgeReclaim(leaseID, tenantID string) (TenantLease, error) {
	return TenantLease{}, errNotImplemented
}

// ReleaseLease returns an active lease voluntarily.
func (r *CoordTenantLeaseRegistry) ReleaseLease(leaseID, tenantID string) (TenantLease, error) {
	return TenantLease{}, errNotImplemented
}

// AckOf returns the reclaim receipt recorded for one lease.
func (r *CoordTenantLeaseRegistry) AckOf(leaseID string) (ReclaimAck, bool) {
	return ReclaimAck{}, false
}

// SweepExpired advances due leases into pending reclaim and finishes grace periods.
func (r *CoordTenantLeaseRegistry) SweepExpired() (SweepResult, error) {
	return SweepResult{}, errNotImplemented
}

// ResourceState returns one resource record.
func (r *CoordTenantLeaseRegistry) ResourceState(resourceID string) (Resource, bool) {
	return Resource{}, false
}

// LeaseState returns one lease record.
func (r *CoordTenantLeaseRegistry) LeaseState(leaseID string) (TenantLease, bool) {
	return TenantLease{}, false
}

// ActiveLease returns the lease currently attached to a resource.
func (r *CoordTenantLeaseRegistry) ActiveLease(resourceID string) (TenantLease, bool) {
	return TenantLease{}, false
}

// Leases returns every lease record ordered by lease identifier.
func (r *CoordTenantLeaseRegistry) Leases() []TenantLease {
	return nil
}

// Snapshot serialises resources and leases for recovery.
func (r *CoordTenantLeaseRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry content with a snapshot payload.
func (r *CoordTenantLeaseRegistry) Restore(data []byte) error {
	return errNotImplemented
}
