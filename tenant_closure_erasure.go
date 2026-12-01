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

type tenantData struct {
	id        string
	state     string
	frozen    bool
	closureAt time.Time
	closedAt  time.Time
	domains   map[string]*domainData
}

type domainData struct {
	name       string
	retention  time.Duration
	dependsOn  []string
	state      string
	eligibleAt time.Time
	erasedAt   time.Time
	holdReason string
}

// TenantClosureErasure owns tenants, data domains and their erasure state.
type TenantClosureErasure struct {
	mu      sync.RWMutex
	cfg     ClosureConfig
	now     time.Time
	tenants map[string]*tenantData
}

// NewTenantClosureErasure builds an empty module with the given limits.
func NewTenantClosureErasure(cfg ClosureConfig) *TenantClosureErasure {
	return &TenantClosureErasure{cfg: cfg, tenants: make(map[string]*tenantData)}
}

// Config returns the limits the module was built with.
func (t *TenantClosureErasure) Config() ClosureConfig {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cfg
}

// SetNow moves the module clock used for retention periods.
func (t *TenantClosureErasure) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// RegisterTenant adds a tenant in the active state.
func (t *TenantClosureErasure) RegisterTenant(tenantID string) (TenantRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return TenantRecord{}, ErrInvalidTenant
	}
	if t.tenants == nil {
		t.tenants = make(map[string]*tenantData)
	}
	if _, ok := t.tenants[tenantID]; ok {
		return TenantRecord{}, ErrTenantExists
	}
	if len(t.tenants) >= t.cfg.MaxTenants {
		return TenantRecord{}, ErrTenantLimit
	}

	tenant := &tenantData{
		id:      tenantID,
		state:   TenantStateActive,
		domains: make(map[string]*domainData),
	}
	t.tenants[tenantID] = tenant
	return tenant.record(), nil
}

// RegisterDomain adds one data domain with its retention and dependencies.
func (t *TenantClosureErasure) RegisterDomain(tenantID string, spec DomainSpec) (DomainState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return DomainState{}, ErrTenantNotFound
	}
	if tenant.state != TenantStateActive && tenant.state != TenantStatePartiallyHeld {
		return DomainState{}, ErrStateConflict
	}
	if strings.TrimSpace(spec.Name) == "" {
		return DomainState{}, ErrInvalidDomain
	}
	if spec.Retention <= 0 {
		return DomainState{}, ErrInvalidRetention
	}
	if _, exists := tenant.domains[spec.Name]; exists {
		return DomainState{}, ErrDomainExists
	}

	dependencies := cloneStrings(spec.DependsOn)
	for _, dependency := range dependencies {
		if dependency == spec.Name {
			return DomainState{}, ErrDependencyCycle
		}
	}
	for _, dependency := range dependencies {
		if _, exists := tenant.domains[dependency]; !exists {
			return DomainState{}, ErrUnknownDependency
		}
	}
	if len(tenant.domains) >= t.cfg.MaxDomains {
		return DomainState{}, ErrDomainLimit
	}

	domain := &domainData{
		name:      spec.Name,
		retention: spec.Retention,
		dependsOn: dependencies,
		state:     DomainStateRetained,
	}
	tenant.domains[spec.Name] = domain
	return domain.stateFor(tenant.id), nil
}

// SubmitClosure freezes tenant writes and starts the retention clock.
func (t *TenantClosureErasure) SubmitClosure(tenantID string) (TenantRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return TenantRecord{}, ErrTenantNotFound
	}
	if tenant.state != TenantStateActive && tenant.state != TenantStatePartiallyHeld {
		return TenantRecord{}, ErrStateConflict
	}

	tenant.state = TenantStateClosing
	tenant.frozen = true
	tenant.closureAt = t.now
	tenant.closedAt = time.Time{}

	for _, domain := range tenant.domains {
		if domain.state == DomainStateErased {
			continue
		}
		domain.eligibleAt = tenant.closureAt.Add(domain.retention)
		if domain.state != DomainStateHeld {
			domain.state = DomainStateRetained
		}
	}
	return tenant.record(), nil
}

// WithdrawClosure restores what has not been erased yet.
func (t *TenantClosureErasure) WithdrawClosure(tenantID string) (WithdrawResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return WithdrawResult{}, ErrTenantNotFound
	}
	switch tenant.state {
	case TenantStateClosing, TenantStateRetention, TenantStateErasing:
	default:
		if tenant.state == TenantStateClosed {
			return WithdrawResult{}, ErrClosureComplete
		}
		return WithdrawResult{}, ErrStateConflict
	}

	erasedCount := 0
	restored := make([]string, 0, len(tenant.domains))
	for name, domain := range tenant.domains {
		if domain.state == DomainStateErased {
			erasedCount++
			continue
		}
		restored = append(restored, name)
	}
	sort.Strings(restored)
	if len(tenant.domains) > 0 && erasedCount == len(tenant.domains) {
		return WithdrawResult{}, ErrClosureComplete
	}

	tenant.frozen = false
	tenant.closureAt = time.Time{}
	tenant.closedAt = time.Time{}
	if erasedCount == 0 {
		tenant.state = TenantStateActive
		for _, domain := range tenant.domains {
			domain.state = DomainStateRetained
			domain.eligibleAt = time.Time{}
			domain.erasedAt = time.Time{}
			domain.holdReason = ""
		}
		return WithdrawResult{
			TenantID:        tenant.id,
			Full:            true,
			RestoredDomains: restored,
			TenantState:     tenant.state,
		}, nil
	}

	tenant.state = TenantStatePartiallyHeld
	for _, domain := range tenant.domains {
		if domain.state == DomainStateErased {
			continue
		}
		domain.eligibleAt = time.Time{}
		if domain.state != DomainStateHeld {
			domain.state = DomainStateRetained
		}
	}
	return WithdrawResult{
		TenantID:        tenant.id,
		Full:            false,
		RestoredDomains: restored,
		TenantState:     tenant.state,
	}, nil
}

// AddLegalHold marks one domain as held.
func (t *TenantClosureErasure) AddLegalHold(tenantID, domain, reason string) (DomainState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return DomainState{}, ErrTenantNotFound
	}
	state, ok := tenant.domains[domain]
	if !ok {
		return DomainState{}, ErrDomainNotFound
	}
	if state.state == DomainStateErased {
		return DomainState{}, ErrDomainErased
	}
	if state.state == DomainStateHeld {
		return DomainState{}, ErrStateConflict
	}
	if strings.TrimSpace(reason) == "" {
		return DomainState{}, ErrInvalidReason
	}

	state.state = DomainStateHeld
	state.holdReason = reason
	return state.stateFor(tenant.id), nil
}

// ReleaseLegalHold releases one domain from its legal hold.
func (t *TenantClosureErasure) ReleaseLegalHold(tenantID, domain string) (DomainState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return DomainState{}, ErrTenantNotFound
	}
	state, ok := tenant.domains[domain]
	if !ok {
		return DomainState{}, ErrDomainNotFound
	}
	if state.state != DomainStateHeld {
		return DomainState{}, ErrStateConflict
	}

	state.state = DomainStateRetained
	state.holdReason = ""
	return state.stateFor(tenant.id), nil
}

// TenantWritable reports whether new writes may enter the tenant.
func (t *TenantClosureErasure) TenantWritable(tenantID string) (bool, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return false, ErrTenantNotFound
	}
	writable := !tenant.frozen && (tenant.state == TenantStateActive || tenant.state == TenantStatePartiallyHeld)
	return writable, nil
}

// AdvanceErasure erases every domain whose retention and dependencies allow it.
func (t *TenantClosureErasure) AdvanceErasure(tenantID string) (EraseProgress, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return EraseProgress{}, ErrTenantNotFound
	}
	if tenant.state == TenantStateActive || tenant.state == TenantStatePartiallyHeld {
		return EraseProgress{}, ErrStateConflict
	}

	progress := EraseProgress{
		TenantID: tenantID,
		Erased:   make([]string, 0),
		Held:     make([]string, 0),
		Skipped:  make([]string, 0),
	}
	if tenant.state == TenantStateClosed {
		progress.TenantState = tenant.state
		return progress, nil
	}

	for _, name := range tenant.topologicalOrder() {
		domain := tenant.domains[name]
		if domain.state == DomainStateErased {
			continue
		}
		if domain.state == DomainStateHeld {
			progress.Held = append(progress.Held, name)
			continue
		}

		dependenciesErased := true
		for _, dependency := range uniqueStrings(domain.dependsOn) {
			if tenant.domains[dependency].state != DomainStateErased {
				dependenciesErased = false
				break
			}
		}
		if !dependenciesErased {
			if !domain.eligibleAt.IsZero() && !t.now.Before(domain.eligibleAt) {
				domain.state = DomainStateEligible
			} else {
				domain.state = DomainStateRetained
			}
			progress.Skipped = append(progress.Skipped, name)
			continue
		}
		if domain.eligibleAt.IsZero() || t.now.Before(domain.eligibleAt) {
			domain.state = DomainStateRetained
			continue
		}

		domain.state = DomainStateErased
		domain.erasedAt = t.now
		progress.Erased = append(progress.Erased, name)
	}

	sort.Strings(progress.Held)
	sort.Strings(progress.Skipped)
	tenant.refreshState(t.now)
	progress.TenantState = tenant.state
	return progress, nil
}

// ClosureState returns one tenant record.
func (t *TenantClosureErasure) ClosureState(tenantID string) (TenantRecord, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return TenantRecord{}, false
	}
	return tenant.record(), true
}

// DomainStates returns every domain of one tenant ordered by name.
func (t *TenantClosureErasure) DomainStates(tenantID string) ([]DomainState, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return nil, ErrTenantNotFound
	}
	names := tenant.domainNames()
	states := make([]DomainState, 0, len(names))
	for _, name := range names {
		states = append(states, tenant.domains[name].stateFor(tenant.id))
	}
	return states, nil
}

// ErasedDomains returns the names of erased domains in ascending order.
func (t *TenantClosureErasure) ErasedDomains(tenantID string) ([]string, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	tenant, ok := t.tenants[tenantID]
	if !ok {
		return nil, ErrTenantNotFound
	}
	names := make([]string, 0)
	for name, domain := range tenant.domains {
		if domain.state == DomainStateErased {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

type closureSnapshot struct {
	Version int              `json:"version"`
	Tenants []tenantSnapshot `json:"tenants"`
}

type tenantSnapshot struct {
	TenantID  string           `json:"tenant_id"`
	State     string           `json:"state"`
	Frozen    bool             `json:"frozen"`
	ClosureAt time.Time        `json:"closure_at"`
	ClosedAt  time.Time        `json:"closed_at"`
	Domains   []domainSnapshot `json:"domains"`
}

type domainSnapshot struct {
	Name       string        `json:"name"`
	Retention  time.Duration `json:"retention"`
	DependsOn  []string      `json:"depends_on"`
	State      string        `json:"state"`
	EligibleAt time.Time     `json:"eligible_at"`
	ErasedAt   time.Time     `json:"erased_at"`
	HoldReason string        `json:"hold_reason"`
}

// Snapshot serialises tenants, domains and holds for recovery.
func (t *TenantClosureErasure) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	tenantIDs := make([]string, 0, len(t.tenants))
	for tenantID := range t.tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)

	snapshot := closureSnapshot{
		Version: 1,
		Tenants: make([]tenantSnapshot, 0, len(tenantIDs)),
	}
	for _, tenantID := range tenantIDs {
		tenant := t.tenants[tenantID]
		record := tenant.record()
		item := tenantSnapshot{
			TenantID:  record.TenantID,
			State:     record.State,
			Frozen:    record.Frozen,
			ClosureAt: record.ClosureAt,
			ClosedAt:  record.ClosedAt,
			Domains:   make([]domainSnapshot, 0, len(tenant.domains)),
		}
		for _, name := range tenant.domainNames() {
			domain := tenant.domains[name]
			item.Domains = append(item.Domains, domainSnapshot{
				Name:       domain.name,
				Retention:  domain.retention,
				DependsOn:  cloneStrings(domain.dependsOn),
				State:      domain.state,
				EligibleAt: domain.eligibleAt,
				ErasedAt:   domain.erasedAt,
				HoldReason: domain.holdReason,
			})
		}
		snapshot.Tenants = append(snapshot.Tenants, item)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the module content with a snapshot payload.
func (t *TenantClosureErasure) Restore(data []byte) error {
	var snapshot closureSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEnd(decoder); err != nil || snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if snapshot.Tenants == nil {
		return ErrBadSnapshot
	}

	cfg := t.Config()
	if len(snapshot.Tenants) > cfg.MaxTenants {
		return ErrBadSnapshot
	}
	restored := make(map[string]*tenantData, len(snapshot.Tenants))
	for _, item := range snapshot.Tenants {
		if strings.TrimSpace(item.TenantID) == "" || !validTenantState(item.State) || item.Domains == nil {
			return ErrBadSnapshot
		}
		if _, exists := restored[item.TenantID]; exists {
			return ErrBadSnapshot
		}
		if len(item.Domains) > cfg.MaxDomains {
			return ErrBadSnapshot
		}

		tenant := &tenantData{
			id:        item.TenantID,
			state:     item.State,
			frozen:    item.Frozen,
			closureAt: item.ClosureAt,
			closedAt:  item.ClosedAt,
			domains:   make(map[string]*domainData, len(item.Domains)),
		}
		for _, domainItem := range item.Domains {
			if strings.TrimSpace(domainItem.Name) == "" || domainItem.Retention <= 0 {
				return ErrBadSnapshot
			}
			if _, exists := tenant.domains[domainItem.Name]; exists {
				return ErrBadSnapshot
			}
			if !validDomainState(domainItem.State) {
				return ErrBadSnapshot
			}
			if domainItem.State == DomainStateHeld && strings.TrimSpace(domainItem.HoldReason) == "" {
				return ErrBadSnapshot
			}
			if domainItem.State != DomainStateHeld && domainItem.HoldReason != "" {
				return ErrBadSnapshot
			}
			if domainItem.State != DomainStateErased && !domainItem.ErasedAt.IsZero() {
				return ErrBadSnapshot
			}
			tenant.domains[domainItem.Name] = &domainData{
				name:       domainItem.Name,
				retention:  domainItem.Retention,
				dependsOn:  cloneStrings(domainItem.DependsOn),
				state:      domainItem.State,
				eligibleAt: domainItem.EligibleAt,
				erasedAt:   domainItem.ErasedAt,
				holdReason: domainItem.HoldReason,
			}
		}
		for name, domain := range tenant.domains {
			for _, dependency := range uniqueStrings(domain.dependsOn) {
				if dependency == name {
					return ErrBadSnapshot
				}
				if _, exists := tenant.domains[dependency]; !exists {
					return ErrBadSnapshot
				}
			}
		}
		if tenant.hasDependencyCycle() {
			return ErrBadSnapshot
		}
		restored[item.TenantID] = tenant
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.tenants = restored
	return nil
}

func (t *tenantData) record() TenantRecord {
	return TenantRecord{
		TenantID:  t.id,
		State:     t.state,
		Frozen:    t.frozen,
		ClosureAt: t.closureAt,
		ClosedAt:  t.closedAt,
	}
}

func (t *tenantData) refreshState(now time.Time) {
	if allErased(t.domains) {
		if t.state != TenantStateClosed {
			t.state = TenantStateClosed
			t.frozen = true
			t.closedAt = now
		}
		return
	}

	for _, domain := range t.domains {
		if domain.state == DomainStateErased {
			t.state = TenantStateErasing
			t.closedAt = time.Time{}
			return
		}
	}
	for _, domain := range t.domains {
		if domain.state == DomainStateHeld {
			t.state = TenantStateErasing
			t.closedAt = time.Time{}
			return
		}
		if !domain.eligibleAt.IsZero() && !now.Before(domain.eligibleAt) {
			t.state = TenantStateErasing
			t.closedAt = time.Time{}
			return
		}
	}
	t.state = TenantStateRetention
	t.closedAt = time.Time{}
}

func (t *tenantData) domainNames() []string {
	names := make([]string, 0, len(t.domains))
	for name := range t.domains {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (t *tenantData) topologicalOrder() []string {
	names := t.domainNames()
	indegree := make(map[string]int, len(names))
	for _, name := range names {
		indegree[name] = len(uniqueStrings(t.domains[name].dependsOn))
	}

	order := make([]string, 0, len(names))
	visited := make(map[string]bool, len(names))
	for len(order) < len(names) {
		progressed := false
		for _, name := range names {
			if visited[name] || indegree[name] != 0 {
				continue
			}
			visited[name] = true
			order = append(order, name)
			for _, candidate := range names {
				if visited[candidate] {
					continue
				}
				for _, dependency := range uniqueStrings(t.domains[candidate].dependsOn) {
					if dependency == name {
						indegree[candidate]--
						break
					}
				}
			}
			progressed = true
			break
		}
		if !progressed {
			for _, name := range names {
				if !visited[name] {
					order = append(order, name)
				}
			}
			break
		}
	}
	return order
}

func (t *tenantData) hasDependencyCycle() bool {
	names := t.domainNames()
	visiting := make(map[string]bool, len(names))
	visited := make(map[string]bool, len(names))
	var visit func(string) bool
	visit = func(name string) bool {
		if visiting[name] {
			return true
		}
		if visited[name] {
			return false
		}
		visiting[name] = true
		for _, dependency := range uniqueStrings(t.domains[name].dependsOn) {
			if visit(dependency) {
				return true
			}
		}
		visiting[name] = false
		visited[name] = true
		return false
	}
	for _, name := range names {
		if visit(name) {
			return true
		}
	}
	return false
}

func (d *domainData) stateFor(tenantID string) DomainState {
	return DomainState{
		TenantID:   tenantID,
		Name:       d.name,
		Retention:  d.retention,
		DependsOn:  cloneStrings(d.dependsOn),
		State:      d.state,
		EligibleAt: d.eligibleAt,
		ErasedAt:   d.erasedAt,
		HoldReason: d.holdReason,
	}
}

func allErased(domains map[string]*domainData) bool {
	for _, domain := range domains {
		if domain.state != DomainStateErased {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func uniqueStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}
	return unique
}

func validTenantState(state string) bool {
	switch state {
	case TenantStateActive, TenantStateClosing, TenantStateRetention, TenantStateErasing, TenantStateClosed, TenantStatePartiallyHeld:
		return true
	default:
		return false
	}
}

func validDomainState(state string) bool {
	switch state {
	case DomainStateRetained, DomainStateEligible, DomainStateErasing, DomainStateErased, DomainStateHeld:
		return true
	default:
		return false
	}
}

func ensureJSONEnd(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	return nil
}
