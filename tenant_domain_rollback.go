package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidDomainID  = errors.New("invalid data domain id")
	ErrInvalidRetention = errors.New("invalid domain retention")
	ErrDomainExists     = errors.New("data domain already registered")
	ErrDomainNotFound   = errors.New("data domain not found")

	ErrDependencyCycle    = errors.New("domain dependency would form a cycle")
	ErrDependencyExists   = errors.New("domain dependency already declared")
	ErrDependencyNotFound = errors.New("domain dependency not declared")

	ErrInvalidPlanID   = errors.New("invalid rollback plan id")
	ErrInvalidTenantID = errors.New("invalid tenant id")
	ErrPlanExists      = errors.New("rollback plan already exists")
	ErrPlanNotFound    = errors.New("rollback plan not found")
	ErrPlanState       = errors.New("rollback plan state conflict")

	ErrInvalidTargetTime  = errors.New("invalid rollback target time")
	ErrDuplicateSelection = errors.New("data domain already selected")
	ErrOutsideRetention   = errors.New("rollback target outside domain retention")
	ErrClosureIncomplete  = errors.New("domain selection misses part of the dependency closure")

	ErrInvalidObjectID = errors.New("invalid domain object id")
	ErrObjectExists    = errors.New("domain object already exists")
	ErrObjectNotFound  = errors.New("domain object not found")
	ErrConcurrentWrite = errors.New("data domain changed during rollback")
	ErrReferenceBroken = errors.New("cross domain reference no longer resolves")

	ErrBadSnapshot = errors.New("malformed rollback snapshot")
)

// Rollback plan states.
const (
	PlanStateDraft     = "draft"
	PlanStatePlanning  = "planning"
	PlanStateApplying  = "applying"
	PlanStateVerifying = "verifying"
	PlanStateApplied   = "applied"
	PlanStateAborted   = "aborted"
)

// Data domain states, both at registration time and inside a plan.
const (
	DomainStateCurrent   = "current"
	DomainStateSelected  = "selected"
	DomainStateRestoring = "restoring"
	DomainStateRestored  = "restored"
	DomainStateUndone    = "undone"
)

// RollbackConfig carries the hard limits of the module.
type RollbackConfig struct {
	MaxDomains          int
	MaxPlanDomains      int
	MaxObjectsPerDomain int
}

// DomainSpec declares one data domain and how far back it can be restored.
type DomainSpec struct {
	DomainID  string
	Retention time.Duration
}

// DataDomain is a registered data domain with its dependency edges.
type DataDomain struct {
	DomainID    string
	Retention   time.Duration
	DependsOn   []string
	State       string
	ObjectCount int
	WriteCount  int
	LastWriteAt time.Time
}

// PlanDomain is one data domain selected into a rollback plan.
type PlanDomain struct {
	DomainID string
	Target   time.Time
	State    string
	PulledBy []string
}

// RollbackPlan is the unit of a partial tenant rollback.
type RollbackPlan struct {
	PlanID      string
	TenantID    string
	State       string
	Domains     []PlanDomain
	Missing     []string
	AbortReason string
	CreatedAt   time.Time
	AppliedAt   time.Time
}

// PlanValidation is the outcome of the planning checks.
type PlanValidation struct {
	PlanID           string
	Complete         bool
	Closure          []string
	Missing          []string
	OutsideRetention []string
}

// DomainObject is one object held by a tenant data domain.
type DomainObject struct {
	DomainID  string
	ObjectID  string
	CreatedAt time.Time
	Live      bool
}

// Reference is a cross domain pointer between two objects.
type Reference struct {
	FromDomain   string
	FromObjectID string
	ToDomain     string
	ToObjectID   string
}

// TenantDomainRollback rolls back selected data domains of one tenant.
type TenantDomainRollback struct {
	cfg RollbackConfig
}

// NewTenantDomainRollback builds an empty module with the given limits.
func NewTenantDomainRollback(cfg RollbackConfig) *TenantDomainRollback {
	return &TenantDomainRollback{cfg: cfg}
}

// Config returns the limits the module was built with.
func (c *TenantDomainRollback) Config() RollbackConfig {
	return c.cfg
}

// SetNow moves the module clock used for target and retention checks.
func (c *TenantDomainRollback) SetNow(now time.Time) {
}

// RegisterDomain registers a data domain and its retention window.
func (c *TenantDomainRollback) RegisterDomain(spec DomainSpec) (DataDomain, error) {
	return DataDomain{}, errNotImplemented
}

// AddDependency declares that domainID references dependsOn.
func (c *TenantDomainRollback) AddDependency(domainID, dependsOn string) error {
	return errNotImplemented
}

// DependencyClosure returns the full domain closure required by a plan.
func (c *TenantDomainRollback) DependencyClosure(planID string) ([]string, error) {
	return nil, errNotImplemented
}

// CreatePlan opens a rollback plan for one tenant.
func (c *TenantDomainRollback) CreatePlan(planID, tenantID string) (RollbackPlan, error) {
	return RollbackPlan{}, errNotImplemented
}

// SelectDomain adds one data domain with its own target time.
func (c *TenantDomainRollback) SelectDomain(planID, domainID string, target time.Time) (PlanDomain, error) {
	return PlanDomain{}, errNotImplemented
}

// ValidatePlan checks closure completeness and retention windows.
func (c *TenantDomainRollback) ValidatePlan(planID string) (PlanValidation, error) {
	return PlanValidation{}, errNotImplemented
}

// PlanState returns a copy of the plan record.
func (c *TenantDomainRollback) PlanState(planID string) (RollbackPlan, bool) {
	return RollbackPlan{}, false
}

// PutObject records one object in a tenant data domain.
func (c *TenantDomainRollback) PutObject(tenantID, domainID, objectID string) (DomainObject, error) {
	return DomainObject{}, errNotImplemented
}

// RecordWrite bumps the write counter of a data domain.
func (c *TenantDomainRollback) RecordWrite(tenantID, domainID string) (DataDomain, error) {
	return DataDomain{}, errNotImplemented
}

// RecordReference records a cross domain pointer between two objects.
func (c *TenantDomainRollback) RecordReference(tenantID, fromDomain, fromObjectID, toDomain, toObjectID string) error {
	return errNotImplemented
}

// Objects returns the live objects of a tenant data domain.
func (c *TenantDomainRollback) Objects(tenantID, domainID string) []DomainObject {
	return nil
}

// References returns the recorded cross domain pointers of a tenant.
func (c *TenantDomainRollback) References(tenantID string) []Reference {
	return nil
}

// Execute restores the selected domains and verifies cross domain references.
func (c *TenantDomainRollback) Execute(planID string) (RollbackPlan, error) {
	return RollbackPlan{}, errNotImplemented
}

// AbortPlan aborts a plan that has not been applied yet.
func (c *TenantDomainRollback) AbortPlan(planID, reason string) (RollbackPlan, error) {
	return RollbackPlan{}, errNotImplemented
}

// Snapshot serialises domains, plans and objects for recovery.
func (c *TenantDomainRollback) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (c *TenantDomainRollback) Restore(data []byte) error {
	return errNotImplemented
}
