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

const (
	snapshotFormat        = "gsb/batch54-go-app-tenant-06"
	snapshotSchemaVersion = 1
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

// snapshotDocument is the on-disk/exported representation of the module.
type snapshotDocument struct {
	Format        string            `json:"format"`
	SchemaVersion int               `json:"schema_version"`
	ExportedAt    time.Time         `json:"exported_at"`
	Services      []ServiceRegion   `json:"services"`
	Policies      []ResidencyPolicy `json:"policies"`
	Bindings      []ServiceBinding  `json:"bindings"`
}

// TenantResidencyBinding owns service registrations, policies and bindings.
//
// All shared state is guarded by mu. Policy publication and the full tenant
// revalidation run inside the same critical section, so observers can never see
// a tenant whose bindings mix old and new policy decisions.
type TenantResidencyBinding struct {
	mu       sync.Mutex
	cfg      ResidencyConfig
	now      time.Time
	services map[string]ServiceRegion
	policies map[string]ResidencyPolicy
	bindings map[string]map[string]*ServiceBinding
}

// NewTenantResidencyBinding builds an empty module with the given budgets.
func NewTenantResidencyBinding(cfg ResidencyConfig) *TenantResidencyBinding {
	return &TenantResidencyBinding{
		cfg:      cfg,
		now:      time.Now(),
		services: make(map[string]ServiceRegion),
		policies: make(map[string]ResidencyPolicy),
		bindings: make(map[string]map[string]*ServiceBinding),
	}
}

// Config returns the budgets the module was built with.
func (m *TenantResidencyBinding) Config() ResidencyConfig {
	return m.cfg
}

// SetNow moves the module clock used for binding timestamps.
func (m *TenantResidencyBinding) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func (m *TenantResidencyBinding) clockLocked() time.Time {
	if m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneService(spec ServiceRegion) ServiceRegion {
	return ServiceRegion{
		ServiceID:   spec.ServiceID,
		Regions:     cloneStrings(spec.Regions),
		DataClasses: cloneStrings(spec.DataClasses),
	}
}

func clonePolicy(policy ResidencyPolicy) ResidencyPolicy {
	return ResidencyPolicy{
		TenantID:             policy.TenantID,
		Version:              policy.Version,
		AllowedRegions:       cloneStrings(policy.AllowedRegions),
		ForbiddenDataClasses: cloneStrings(policy.ForbiddenDataClasses),
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func validateServiceSpec(spec ServiceRegion) error {
	if isBlank(spec.ServiceID) {
		return ErrInvalidService
	}
	if len(spec.Regions) == 0 {
		return ErrInvalidRegion
	}
	for _, region := range spec.Regions {
		if isBlank(region) {
			return ErrInvalidRegion
		}
	}
	if len(spec.DataClasses) == 0 {
		return ErrInvalidDataClass
	}
	for _, class := range spec.DataClasses {
		if isBlank(class) {
			return ErrInvalidDataClass
		}
	}
	return nil
}

func validatePolicySpec(policy ResidencyPolicy) error {
	if isBlank(policy.TenantID) {
		return ErrInvalidTenant
	}
	if policy.Version <= 0 {
		return ErrInvalidPolicy
	}
	return nil
}

// chooseRegion picks the service-declared region that the policy allows.
// The first overlap in service declaration order is fixed at request time.
func chooseRegion(service ServiceRegion, policy ResidencyPolicy) string {
	for _, region := range service.Regions {
		if containsString(policy.AllowedRegions, region) {
			return region
		}
	}
	return ""
}

// residencySatisfied reports whether a bound region/data class still meets both
// the immutable service declaration and the current tenant policy.
func residencySatisfied(service ServiceRegion, policy ResidencyPolicy, region, dataClass string) bool {
	if !containsString(service.Regions, region) {
		return false
	}
	if !containsString(service.DataClasses, dataClass) {
		return false
	}
	if !containsString(policy.AllowedRegions, region) {
		return false
	}
	if containsString(policy.ForbiddenDataClasses, dataClass) {
		return false
	}
	return true
}

// openingError performs the item-by-item opening checks for one candidate
// binding and returns the first residency error encountered.
func openingError(service ServiceRegion, policy ResidencyPolicy, region, dataClass string) error {
	if isBlank(dataClass) {
		return ErrInvalidDataClass
	}
	if !containsString(service.DataClasses, dataClass) {
		return ErrDataClassUnsupported
	}
	if containsString(policy.ForbiddenDataClasses, dataClass) {
		return ErrDataClassForbidden
	}
	if !containsString(service.Regions, region) || !containsString(policy.AllowedRegions, region) {
		return ErrRegionNotAllowed
	}
	return nil
}

func (m *TenantResidencyBinding) bindingLocked(tenantID, serviceID string) *ServiceBinding {
	if tenantBindings, ok := m.bindings[tenantID]; ok {
		return tenantBindings[serviceID]
	}
	return nil
}

func sortedServiceIDs(tenantBindings map[string]*ServiceBinding) []string {
	ids := make([]string, 0, len(tenantBindings))
	for serviceID := range tenantBindings {
		ids = append(ids, serviceID)
	}
	sort.Strings(ids)
	return ids
}

// RegisterService records the regions and data classes a service supports.
func (m *TenantResidencyBinding) RegisterService(spec ServiceRegion) (ServiceRegion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateServiceSpec(spec); err != nil {
		return ServiceRegion{}, err
	}
	if _, exists := m.services[spec.ServiceID]; exists {
		return ServiceRegion{}, ErrServiceExists
	}
	if len(m.services) >= m.cfg.MaxServices {
		return ServiceRegion{}, ErrServiceLimit
	}

	stored := cloneService(spec)
	m.services[stored.ServiceID] = stored
	return cloneService(stored), nil
}

// ServiceRegions returns one registered service declaration.
func (m *TenantResidencyBinding) ServiceRegions(serviceID string) (ServiceRegion, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	spec, ok := m.services[serviceID]
	if !ok {
		return ServiceRegion{}, false
	}
	return cloneService(spec), true
}

// SetPolicy installs a newer residency policy and re-evaluates the tenant.
// The policy commit and the full binding revalidation happen in one critical
// section, so the new version is visible together with all resulting states.
func (m *TenantResidencyBinding) SetPolicy(policy ResidencyPolicy) (ResidencyPolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validatePolicySpec(policy); err != nil {
		return ResidencyPolicy{}, err
	}
	tenantID := policy.TenantID
	if current, ok := m.policies[tenantID]; ok && policy.Version <= current.Version {
		return ResidencyPolicy{}, ErrStalePolicy
	}

	stored := clonePolicy(policy)
	m.policies[tenantID] = stored
	m.revalidateTenantLocked(tenantID, stored)
	return clonePolicy(stored), nil
}

// Policy returns the current policy of a tenant.
func (m *TenantResidencyBinding) Policy(tenantID string) (ResidencyPolicy, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	policy, ok := m.policies[tenantID]
	if !ok {
		return ResidencyPolicy{}, false
	}
	return clonePolicy(policy), true
}

// RequestBinding creates a requested binding after residency checks.
func (m *TenantResidencyBinding) RequestBinding(tenantID, serviceID, dataClass string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	policy, ok := m.policies[tenantID]
	if !ok {
		return ServiceBinding{}, ErrPolicyNotFound
	}
	service, ok := m.services[serviceID]
	if !ok {
		return ServiceBinding{}, ErrServiceNotFound
	}
	if isBlank(dataClass) {
		return ServiceBinding{}, ErrInvalidDataClass
	}
	if !containsString(service.DataClasses, dataClass) {
		return ServiceBinding{}, ErrDataClassUnsupported
	}
	if containsString(policy.ForbiddenDataClasses, dataClass) {
		return ServiceBinding{}, ErrDataClassForbidden
	}

	region := chooseRegion(service, policy)
	if region == "" {
		return ServiceBinding{}, ErrRegionNotAllowed
	}

	tenantBindings := m.bindings[tenantID]
	if existing := tenantBindings[serviceID]; existing != nil {
		return *existing, ErrBindingExists
	}
	if len(tenantBindings) >= m.cfg.MaxBindings {
		return ServiceBinding{}, ErrBindingLimit
	}

	binding := &ServiceBinding{
		TenantID:      tenantID,
		ServiceID:     serviceID,
		Region:        region,
		DataClass:     dataClass,
		State:         BindingStateRequested,
		PolicyVersion: policy.Version,
		HasData:       false,
		WritesBlocked: false,
		UpdatedAt:     m.clockLocked(),
	}
	if tenantBindings == nil {
		tenantBindings = make(map[string]*ServiceBinding)
		m.bindings[tenantID] = tenantBindings
	}
	tenantBindings[serviceID] = binding
	return *binding, nil
}

// ValidateBinding re-checks a requested binding against the current policy.
func (m *TenantResidencyBinding) ValidateBinding(tenantID, serviceID string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, ErrStateConflict
	}
	if binding.State != BindingStateRequested && binding.State != BindingStateValidated {
		return *binding, ErrStateConflict
	}

	policy, ok := m.policies[tenantID]
	if !ok {
		return *binding, ErrPolicyNotFound
	}
	service, ok := m.services[serviceID]
	if !ok {
		return *binding, ErrServiceNotFound
	}
	if err := openingError(service, policy, binding.Region, binding.DataClass); err != nil {
		return *binding, err
	}

	binding.State = BindingStateValidated
	binding.PolicyVersion = policy.Version
	binding.WritesBlocked = false
	binding.UpdatedAt = m.clockLocked()
	return *binding, nil
}

// EnableBinding turns a validated binding into an enabled one.
func (m *TenantResidencyBinding) EnableBinding(tenantID, serviceID string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, ErrStateConflict
	}
	if binding.State != BindingStateValidated {
		return *binding, ErrStateConflict
	}

	policy, ok := m.policies[tenantID]
	if !ok {
		return *binding, ErrPolicyNotFound
	}
	if binding.PolicyVersion != policy.Version {
		return *binding, ErrPolicyChanged
	}
	service, ok := m.services[serviceID]
	if !ok {
		return *binding, ErrServiceNotFound
	}
	if err := openingError(service, policy, binding.Region, binding.DataClass); err != nil {
		return *binding, err
	}

	binding.State = BindingStateEnabled
	binding.WritesBlocked = false
	binding.UpdatedAt = m.clockLocked()
	return *binding, nil
}

// Revalidate re-evaluates every binding of one tenant.
func (m *TenantResidencyBinding) Revalidate(tenantID string) (RevalidationResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	policy, ok := m.policies[tenantID]
	if !ok {
		return RevalidationResult{}, ErrPolicyNotFound
	}
	return m.revalidateTenantLocked(tenantID, policy), nil
}

// revalidateTenantLocked recomputes the live state of every binding of a
// tenant. Only enabled and restricted bindings can transition; requested,
// validated and disabled bindings keep their state and count as unchanged.
// The caller must hold m.mu.
func (m *TenantResidencyBinding) revalidateTenantLocked(tenantID string, policy ResidencyPolicy) RevalidationResult {
	result := RevalidationResult{
		TenantID:      tenantID,
		PolicyVersion: policy.Version,
	}
	tenantBindings := m.bindings[tenantID]
	now := m.clockLocked()

	for _, serviceID := range sortedServiceIDs(tenantBindings) {
		binding := tenantBindings[serviceID]
		service := m.services[serviceID]
		satisfied := residencySatisfied(service, policy, binding.Region, binding.DataClass)

		switch binding.State {
		case BindingStateEnabled:
			if satisfied {
				result.Unchanged++
				continue
			}
			binding.State = BindingStateRestricted
			binding.WritesBlocked = true
			binding.UpdatedAt = now
			result.Restricted = append(result.Restricted, serviceID)

		case BindingStateRestricted:
			if !satisfied {
				result.Unchanged++
				continue
			}
			binding.State = BindingStateEnabled
			binding.WritesBlocked = false
			binding.UpdatedAt = now
			result.Enabled = append(result.Enabled, serviceID)

		default:
			result.Unchanged++
		}
	}
	return result
}

// BindingState returns one binding record.
func (m *TenantResidencyBinding) BindingState(tenantID, serviceID string) (ServiceBinding, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, false
	}
	return *binding, true
}

// Bindings lists the bindings of one tenant in service-id order.
func (m *TenantResidencyBinding) Bindings(tenantID string) []ServiceBinding {
	m.mu.Lock()
	defer m.mu.Unlock()

	tenantBindings := m.bindings[tenantID]
	ids := sortedServiceIDs(tenantBindings)
	bindings := make([]ServiceBinding, 0, len(ids))
	for _, serviceID := range ids {
		bindings = append(bindings, *tenantBindings[serviceID])
	}
	return bindings
}

// MigrateData moves a binding's data to another region when policy allows it.
func (m *TenantResidencyBinding) MigrateData(tenantID, serviceID, targetRegion string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, ErrStateConflict
	}
	if binding.State != BindingStateEnabled {
		return *binding, ErrStateConflict
	}

	service, ok := m.services[serviceID]
	if !ok {
		return *binding, ErrServiceNotFound
	}
	if !containsString(service.Regions, targetRegion) {
		return *binding, ErrInvalidRegion
	}

	policy, ok := m.policies[tenantID]
	if !ok {
		return *binding, ErrPolicyNotFound
	}
	if !containsString(policy.AllowedRegions, targetRegion) {
		return *binding, ErrRegionNotAllowed
	}

	binding.Region = targetRegion
	binding.UpdatedAt = m.clockLocked()
	return *binding, nil
}

// WriteData admits a write for an enabled binding.
func (m *TenantResidencyBinding) WriteData(tenantID, serviceID string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, ErrStateConflict
	}

	switch binding.State {
	case BindingStateEnabled:
		policy, ok := m.policies[tenantID]
		if !ok {
			return *binding, ErrPolicyNotFound
		}
		service := m.services[serviceID]
		if !residencySatisfied(service, policy, binding.Region, binding.DataClass) {
			binding.State = BindingStateRestricted
			binding.WritesBlocked = true
			binding.UpdatedAt = m.clockLocked()
			return *binding, ErrWritesBlocked
		}
		binding.HasData = true
		binding.UpdatedAt = m.clockLocked()
		return *binding, nil

	case BindingStateRestricted:
		binding.WritesBlocked = true
		return *binding, ErrWritesBlocked

	default:
		return *binding, ErrStateConflict
	}
}

// ReadData admits a read for an enabled or restricted binding.
func (m *TenantResidencyBinding) ReadData(tenantID, serviceID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return false, ErrStateConflict
	}
	if binding.State == BindingStateEnabled || binding.State == BindingStateRestricted {
		return true, nil
	}
	return false, ErrStateConflict
}

// DisableBinding closes a binding while keeping its data.
func (m *TenantResidencyBinding) DisableBinding(tenantID, serviceID string) (ServiceBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding := m.bindingLocked(tenantID, serviceID)
	if binding == nil {
		return ServiceBinding{}, ErrStateConflict
	}

	binding.State = BindingStateDisabled
	binding.WritesBlocked = false
	binding.UpdatedAt = m.clockLocked()
	return *binding, nil
}

// Snapshot serialises the module for recovery.
func (m *TenantResidencyBinding) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	document := snapshotDocument{
		Format:        snapshotFormat,
		SchemaVersion: snapshotSchemaVersion,
		ExportedAt:    m.clockLocked(),
	}

	for _, spec := range m.services {
		document.Services = append(document.Services, cloneService(spec))
	}
	sort.Slice(document.Services, func(i, j int) bool {
		return document.Services[i].ServiceID < document.Services[j].ServiceID
	})

	for _, policy := range m.policies {
		document.Policies = append(document.Policies, clonePolicy(policy))
	}
	sort.Slice(document.Policies, func(i, j int) bool {
		return document.Policies[i].TenantID < document.Policies[j].TenantID
	})

	for _, tenantBindings := range m.bindings {
		for _, binding := range tenantBindings {
			document.Bindings = append(document.Bindings, *binding)
		}
	}
	sort.Slice(document.Bindings, func(i, j int) bool {
		if document.Bindings[i].TenantID != document.Bindings[j].TenantID {
			return document.Bindings[i].TenantID < document.Bindings[j].TenantID
		}
		return document.Bindings[i].ServiceID < document.Bindings[j].ServiceID
	})

	data, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validBindingState(state string) bool {
	switch state {
	case BindingStateRequested, BindingStateValidated, BindingStateEnabled,
		BindingStateRestricted, BindingStateDisabled:
		return true
	default:
		return false
	}
}

// validateSnapshotDocument checks a payload before any live state is replaced.
func validateSnapshotDocument(document *snapshotDocument) error {
	serviceSpecs := make(map[string]ServiceRegion, len(document.Services))
	for _, spec := range document.Services {
		if err := validateServiceSpec(spec); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := serviceSpecs[spec.ServiceID]; duplicate {
			return ErrBadSnapshot
		}
		serviceSpecs[spec.ServiceID] = cloneService(spec)
	}

	tenantIDs := make(map[string]struct{}, len(document.Policies))
	for _, policy := range document.Policies {
		if err := validatePolicySpec(policy); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := tenantIDs[policy.TenantID]; duplicate {
			return ErrBadSnapshot
		}
		tenantIDs[policy.TenantID] = struct{}{}
	}

	bindingKeys := make(map[string]struct{}, len(document.Bindings))
	for _, binding := range document.Bindings {
		if isBlank(binding.TenantID) || isBlank(binding.ServiceID) ||
			isBlank(binding.Region) || isBlank(binding.DataClass) {
			return ErrBadSnapshot
		}
		if !validBindingState(binding.State) || binding.PolicyVersion <= 0 {
			return ErrBadSnapshot
		}
		key := binding.TenantID + "\x00" + binding.ServiceID
		if _, duplicate := bindingKeys[key]; duplicate {
			return ErrBadSnapshot
		}
		bindingKeys[key] = struct{}{}

		if _, ok := tenantIDs[binding.TenantID]; !ok {
			return ErrBadSnapshot
		}
		service, ok := serviceSpecs[binding.ServiceID]
		if !ok {
			return ErrBadSnapshot
		}
		if !containsString(service.Regions, binding.Region) ||
			!containsString(service.DataClasses, binding.DataClass) {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Restore replaces the module content with a snapshot payload. The payload is
// fully decoded and validated before the live state is touched, so a corrupt
// snapshot leaves the module unchanged.
func (m *TenantResidencyBinding) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrBadSnapshot
	}
	if document.Format != snapshotFormat || document.SchemaVersion != snapshotSchemaVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshotDocument(&document); err != nil {
		return ErrBadSnapshot
	}

	services := make(map[string]ServiceRegion, len(document.Services))
	for _, spec := range document.Services {
		services[spec.ServiceID] = cloneService(spec)
	}

	policies := make(map[string]ResidencyPolicy, len(document.Policies))
	for _, policy := range document.Policies {
		policies[policy.TenantID] = clonePolicy(policy)
	}

	bindings := make(map[string]map[string]*ServiceBinding)
	for index := range document.Bindings {
		binding := document.Bindings[index]
		tenantBindings := bindings[binding.TenantID]
		if tenantBindings == nil {
			tenantBindings = make(map[string]*ServiceBinding)
			bindings[binding.TenantID] = tenantBindings
		}
		bindingCopy := binding
		tenantBindings[binding.ServiceID] = &bindingCopy
	}

	m.services = services
	m.policies = policies
	m.bindings = bindings
	return nil
}
