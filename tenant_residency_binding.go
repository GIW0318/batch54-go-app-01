package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTenant        = errors.New("invalid tenant id")
	ErrInvalidService       = errors.New("invalid service id")
	ErrInvalidRegion        = errors.New("invalid region")
	ErrInvalidDataClass     = errors.New("invalid data class")
	ErrInvalidPolicy        = errors.New("invalid residency policy")
	ErrServiceExists        = errors.New("service already registered")
	ErrServiceNotFound      = errors.New("service not registered")
	ErrServiceLimit         = errors.New("service limit reached")
	ErrPolicyNotFound       = errors.New("residency policy not found")
	ErrStalePolicy          = errors.New("policy version is not newer")
	ErrBindingExists        = errors.New("binding already exists")
	ErrBindingLimit         = errors.New("binding limit reached")
	ErrRegionNotAllowed     = errors.New("region not allowed")
	ErrDataClassForbidden   = errors.New("data class forbidden by policy")
	ErrDataClassUnsupported = errors.New("data class not supported by service")
	ErrPolicyChanged        = errors.New("policy changed since validation")
	ErrStateConflict        = errors.New("binding state conflict")
	ErrWritesBlocked        = errors.New("writes blocked by residency policy")
	ErrBadSnapshot          = errors.New("malformed residency snapshot")
)

// Binding states reported by the module.
const (
	BindingStateRequested  = "requested"
	BindingStateValidated  = "validated"
	BindingStateEnabled    = "enabled"
	BindingStateRestricted = "restricted"
	BindingStateDisabled   = "disabled"
)

// ResidencyConfig carries the registration budgets.
type ResidencyConfig struct {
	MaxServices int
	MaxBindings int
}

// ServiceRegion declares where a service is available and which data it handles.
type ServiceRegion struct {
	ServiceID   string
	Regions     []string
	DataClasses []string
}

// ResidencyPolicy is the per-tenant residency rule at a given version.
type ResidencyPolicy struct {
	TenantID             string
	Version              int
	AllowedRegions       []string
	ForbiddenDataClasses []string
}

// ServiceBinding binds one tenant to one service in one region.
type ServiceBinding struct {
	TenantID      string
	ServiceID     string
	Region        string
	DataClass     string
	State         string
	PolicyVersion int
	HasData       bool
	WritesBlocked bool
	UpdatedAt     time.Time
}

// RevalidationResult reports how a policy change touched the tenant's bindings.
type RevalidationResult struct {
	TenantID      string
	PolicyVersion int
	Restricted    []string
	Enabled       []string
	Unchanged     int
}

// TenantResidencyBinding owns service registrations, policies and bindings.
type TenantResidencyBinding struct {
	cfg ResidencyConfig
}

// NewTenantResidencyBinding builds an empty module with the given budgets.
func NewTenantResidencyBinding(cfg ResidencyConfig) *TenantResidencyBinding {
	return &TenantResidencyBinding{cfg: cfg}
}

// Config returns the budgets the module was built with.
func (m *TenantResidencyBinding) Config() ResidencyConfig {
	return m.cfg
}

// SetNow moves the module clock used for binding timestamps.
func (m *TenantResidencyBinding) SetNow(now time.Time) {
}

// RegisterService records the regions and data classes a service supports.
func (m *TenantResidencyBinding) RegisterService(spec ServiceRegion) (ServiceRegion, error) {
	return ServiceRegion{}, errNotImplemented
}

// ServiceRegions returns one registered service declaration.
func (m *TenantResidencyBinding) ServiceRegions(serviceID string) (ServiceRegion, bool) {
	return ServiceRegion{}, false
}

// SetPolicy installs a newer residency policy and re-evaluates the tenant.
func (m *TenantResidencyBinding) SetPolicy(policy ResidencyPolicy) (ResidencyPolicy, error) {
	return ResidencyPolicy{}, errNotImplemented
}

// Policy returns the current policy of a tenant.
func (m *TenantResidencyBinding) Policy(tenantID string) (ResidencyPolicy, bool) {
	return ResidencyPolicy{}, false
}

// RequestBinding creates a requested binding after residency checks.
func (m *TenantResidencyBinding) RequestBinding(tenantID, serviceID, dataClass string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// ValidateBinding re-checks a requested binding against the current policy.
func (m *TenantResidencyBinding) ValidateBinding(tenantID, serviceID string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// EnableBinding turns a validated binding into an enabled one.
func (m *TenantResidencyBinding) EnableBinding(tenantID, serviceID string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// Revalidate re-evaluates every binding of one tenant.
func (m *TenantResidencyBinding) Revalidate(tenantID string) (RevalidationResult, error) {
	return RevalidationResult{}, errNotImplemented
}

// BindingState returns one binding record.
func (m *TenantResidencyBinding) BindingState(tenantID, serviceID string) (ServiceBinding, bool) {
	return ServiceBinding{}, false
}

// Bindings lists the bindings of one tenant.
func (m *TenantResidencyBinding) Bindings(tenantID string) []ServiceBinding {
	return nil
}

// MigrateData moves a binding's data to another region when policy allows it.
func (m *TenantResidencyBinding) MigrateData(tenantID, serviceID, targetRegion string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// WriteData admits a write for an enabled binding.
func (m *TenantResidencyBinding) WriteData(tenantID, serviceID string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// ReadData admits a read for an enabled or restricted binding.
func (m *TenantResidencyBinding) ReadData(tenantID, serviceID string) (bool, error) {
	return false, errNotImplemented
}

// DisableBinding closes a binding while keeping its data.
func (m *TenantResidencyBinding) DisableBinding(tenantID, serviceID string) (ServiceBinding, error) {
	return ServiceBinding{}, errNotImplemented
}

// Snapshot serialises the module for recovery.
func (m *TenantResidencyBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (m *TenantResidencyBinding) Restore(data []byte) error {
	return errNotImplemented
}
