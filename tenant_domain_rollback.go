package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	ErrLimitExceeded   = errors.New("rollback hard limit exceeded")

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

type domainRecord struct {
	domainID  string
	retention time.Duration
	dependsOn []string
}

type planRecord struct {
	planID       string
	tenantID     string
	state        string
	domains      []PlanDomain
	missing      []string
	abortReason  string
	createdAt    time.Time
	appliedAt    time.Time
	conflict     bool
	conflictNote string
}

type tenantDomainRecord struct {
	objects     map[string]DomainObject
	writeCount  int
	lastWriteAt time.Time
}

type tenantRecord struct {
	domains    map[string]*tenantDomainRecord
	references []Reference
}

type executionKey struct {
	tenantID string
	domainID string
}

type domainUndo struct {
	// A checkpoint contains the complete object records and write metadata
	// for one tenant/domain. Undo replaces this record as a unit; it never
	// switches a tenant alias or replays a tenant-wide snapshot.
	exists      bool
	objects     map[string]DomainObject
	writeCount  int
	lastWriteAt time.Time
}

// TenantDomainRollback rolls back selected data domains of one tenant.
type TenantDomainRollback struct {
	cfg RollbackConfig

	// mu is the single state critical section. execMu serialises operations
	// which must observe or replace a whole plan execution.
	mu     sync.Mutex
	execMu sync.Mutex

	now     time.Time
	domains map[string]*domainRecord
	plans   map[string]*planRecord
	tenants map[string]*tenantRecord

	activeExecutions map[executionKey]string
}

// NewTenantDomainRollback builds an empty module with the given limits.
func NewTenantDomainRollback(cfg RollbackConfig) *TenantDomainRollback {
	return &TenantDomainRollback{
		cfg:              cfg,
		domains:          make(map[string]*domainRecord),
		plans:            make(map[string]*planRecord),
		tenants:          make(map[string]*tenantRecord),
		activeExecutions: make(map[executionKey]string),
	}
}

// Config returns the limits the module was built with.
func (c *TenantDomainRollback) Config() RollbackConfig {
	return c.cfg
}

// SetNow moves the module clock used for target and retention checks.
func (c *TenantDomainRollback) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// RegisterDomain registers a data domain and its retention window.
func (c *TenantDomainRollback) RegisterDomain(spec DomainSpec) (DataDomain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(spec.DomainID) == "" {
		return DataDomain{}, ErrInvalidDomainID
	}
	if spec.Retention <= 0 {
		return DataDomain{}, ErrInvalidRetention
	}
	if _, ok := c.domains[spec.DomainID]; ok {
		return DataDomain{}, ErrDomainExists
	}
	if c.cfg.MaxDomains > 0 && len(c.domains) >= c.cfg.MaxDomains {
		return DataDomain{}, ErrLimitExceeded
	}

	c.domains[spec.DomainID] = &domainRecord{
		domainID:  spec.DomainID,
		retention: spec.Retention,
	}
	return c.domainViewLocked(spec.DomainID), nil
}

// AddDependency declares that domainID references dependsOn.
func (c *TenantDomainRollback) AddDependency(domainID, dependsOn string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain, ok := c.domains[domainID]
	if !ok {
		return ErrDomainNotFound
	}
	if _, ok := c.domains[dependsOn]; !ok {
		return ErrDomainNotFound
	}
	if domainID == dependsOn || c.reachesLocked(dependsOn, domainID) {
		return ErrDependencyCycle
	}
	for _, existing := range domain.dependsOn {
		if existing == dependsOn {
			return ErrDependencyExists
		}
	}

	domain.dependsOn = append(domain.dependsOn, dependsOn)
	sort.Strings(domain.dependsOn)
	return nil
}

// DependencyClosure returns the full domain closure required by a plan.
func (c *TenantDomainRollback) DependencyClosure(planID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	plan, ok := c.plans[planID]
	if !ok {
		return nil, ErrPlanNotFound
	}
	selected := make(map[string]bool, len(plan.domains))
	for _, domain := range plan.domains {
		selected[domain.DomainID] = true
	}
	return c.closureLocked(selected), nil
}

// CreatePlan opens a rollback plan for one tenant.
func (c *TenantDomainRollback) CreatePlan(planID, tenantID string) (RollbackPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(planID) == "" {
		return RollbackPlan{}, ErrInvalidPlanID
	}
	if strings.TrimSpace(tenantID) == "" {
		return RollbackPlan{}, ErrInvalidTenantID
	}
	if _, ok := c.plans[planID]; ok {
		return RollbackPlan{}, ErrPlanExists
	}

	plan := &planRecord{
		planID:    planID,
		tenantID:  tenantID,
		state:     PlanStateDraft,
		createdAt: c.now,
	}
	c.plans[planID] = plan
	return copyPlan(plan), nil
}

// SelectDomain adds one data domain with its own target time.
func (c *TenantDomainRollback) SelectDomain(planID, domainID string, target time.Time) (PlanDomain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	plan, ok := c.plans[planID]
	if !ok {
		return PlanDomain{}, ErrPlanNotFound
	}
	if plan.state != PlanStateDraft {
		return PlanDomain{}, ErrPlanState
	}
	if _, ok := c.domains[domainID]; !ok {
		return PlanDomain{}, ErrDomainNotFound
	}
	if target.IsZero() || target.After(c.now) {
		return PlanDomain{}, ErrInvalidTargetTime
	}
	for _, selected := range plan.domains {
		if selected.DomainID == domainID {
			return PlanDomain{}, ErrDuplicateSelection
		}
	}
	if c.cfg.MaxPlanDomains > 0 && len(plan.domains) >= c.cfg.MaxPlanDomains {
		return PlanDomain{}, ErrLimitExceeded
	}

	selected := PlanDomain{
		DomainID: domainID,
		Target:   target,
		State:    DomainStateSelected,
	}
	plan.domains = append(plan.domains, selected)
	plan.missing = nil
	return copyPlanDomain(selected), nil
}

// ValidatePlan checks closure completeness and retention windows.
func (c *TenantDomainRollback) ValidatePlan(planID string) (PlanValidation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	plan, ok := c.plans[planID]
	if !ok {
		return PlanValidation{}, ErrPlanNotFound
	}
	if plan.state != PlanStateDraft {
		return PlanValidation{PlanID: planID}, ErrPlanState
	}

	selected := make(map[string]bool, len(plan.domains))
	for _, domain := range plan.domains {
		selected[domain.DomainID] = true
	}
	closure := c.closureLocked(selected)

	missing := make([]string, 0)
	for _, domainID := range closure {
		if !selected[domainID] {
			missing = append(missing, domainID)
		}
	}
	plan.missing = append([]string(nil), missing...)
	validation := PlanValidation{
		PlanID:  planID,
		Closure: append([]string(nil), closure...),
		Missing: append([]string(nil), missing...),
	}
	if len(missing) != 0 {
		return validation, ErrClosureIncomplete
	}

	outside := make([]string, 0)
	for _, selectedDomain := range plan.domains {
		domain := c.domains[selectedDomain.DomainID]
		if domain == nil {
			continue
		}
		earliest := c.now.Add(-domain.retention)
		if selectedDomain.Target.Before(earliest) {
			outside = append(outside, selectedDomain.DomainID)
		}
	}
	sort.Strings(outside)
	plan.missing = nil
	validation.Missing = nil
	validation.OutsideRetention = append([]string(nil), outside...)
	if len(outside) != 0 {
		return validation, ErrOutsideRetention
	}

	validation.Complete = true
	plan.state = PlanStatePlanning
	return validation, nil
}

// PlanState returns a copy of the plan record.
func (c *TenantDomainRollback) PlanState(planID string) (RollbackPlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	plan, ok := c.plans[planID]
	if !ok {
		return RollbackPlan{}, false
	}
	return copyPlan(plan), true
}

// PutObject records one object in a tenant data domain.
func (c *TenantDomainRollback) PutObject(tenantID, domainID, objectID string) (DomainObject, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return DomainObject{}, ErrInvalidTenantID
	}
	if _, ok := c.domains[domainID]; !ok {
		return DomainObject{}, ErrDomainNotFound
	}
	if strings.TrimSpace(objectID) == "" {
		return DomainObject{}, ErrInvalidObjectID
	}

	tenantDomain := c.tenantDomainLocked(tenantID, domainID)
	if _, ok := tenantDomain.objects[objectID]; ok {
		return DomainObject{}, ErrObjectExists
	}
	if c.cfg.MaxObjectsPerDomain > 0 && len(tenantDomain.objects) >= c.cfg.MaxObjectsPerDomain {
		return DomainObject{}, ErrLimitExceeded
	}

	c.noteActiveWriteLocked(tenantID, domainID)
	object := DomainObject{
		DomainID:  domainID,
		ObjectID:  objectID,
		CreatedAt: c.now,
		Live:      true,
	}
	tenantDomain.objects[objectID] = object
	tenantDomain.writeCount++
	tenantDomain.lastWriteAt = c.now
	return object, nil
}

// RecordWrite bumps the write counter of a data domain.
func (c *TenantDomainRollback) RecordWrite(tenantID, domainID string) (DataDomain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return DataDomain{}, ErrInvalidTenantID
	}
	if _, ok := c.domains[domainID]; !ok {
		return DataDomain{}, ErrDomainNotFound
	}

	c.noteActiveWriteLocked(tenantID, domainID)
	tenantDomain := c.tenantDomainLocked(tenantID, domainID)
	tenantDomain.writeCount++
	tenantDomain.lastWriteAt = c.now
	return c.domainViewLocked(domainID), nil
}

// RecordReference records a cross domain pointer between two objects.
func (c *TenantDomainRollback) RecordReference(tenantID, fromDomain, fromObjectID, toDomain, toObjectID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(tenantID) == "" {
		return ErrInvalidTenantID
	}
	if _, ok := c.domains[fromDomain]; !ok {
		return ErrDomainNotFound
	}
	if _, ok := c.domains[toDomain]; !ok {
		return ErrDomainNotFound
	}
	if strings.TrimSpace(fromObjectID) == "" || strings.TrimSpace(toObjectID) == "" {
		return ErrInvalidObjectID
	}
	tenant := c.tenants[tenantID]
	if tenant == nil {
		return ErrObjectNotFound
	}
	from := tenant.domains[fromDomain]
	if from == nil {
		return ErrObjectNotFound
	}
	fromObject, ok := from.objects[fromObjectID]
	if !ok || !fromObject.Live {
		return ErrObjectNotFound
	}
	to := tenant.domains[toDomain]
	if to == nil {
		return ErrObjectNotFound
	}
	toObject, ok := to.objects[toObjectID]
	if !ok || !toObject.Live {
		return ErrObjectNotFound
	}

	reference := Reference{
		FromDomain:   fromDomain,
		FromObjectID: fromObjectID,
		ToDomain:     toDomain,
		ToObjectID:   toObjectID,
	}
	for _, existing := range tenant.references {
		if existing == reference {
			return nil
		}
	}
	c.noteActiveWriteLocked(tenantID, fromDomain)
	c.noteActiveWriteLocked(tenantID, toDomain)
	tenant.references = append(tenant.references, reference)
	return nil
}

// Objects returns the recorded objects of a tenant data domain.
func (c *TenantDomainRollback) Objects(tenantID, domainID string) []DomainObject {
	c.mu.Lock()
	defer c.mu.Unlock()

	tenant := c.tenants[tenantID]
	if tenant == nil {
		return nil
	}
	tenantDomain := tenant.domains[domainID]
	if tenantDomain == nil {
		return nil
	}
	objects := make([]DomainObject, 0, len(tenantDomain.objects))
	for _, object := range tenantDomain.objects {
		objects = append(objects, object)
	}
	sort.Slice(objects, func(i, j int) bool {
		return objects[i].ObjectID < objects[j].ObjectID
	})
	return objects
}

// References returns the recorded cross domain pointers of a tenant.
func (c *TenantDomainRollback) References(tenantID string) []Reference {
	c.mu.Lock()
	defer c.mu.Unlock()

	tenant := c.tenants[tenantID]
	if tenant == nil {
		return nil
	}
	return append([]Reference(nil), tenant.references...)
}

// Execute restores the selected domains and verifies cross domain references.
func (c *TenantDomainRollback) Execute(planID string) (RollbackPlan, error) {
	c.execMu.Lock()
	defer c.execMu.Unlock()

	c.mu.Lock()
	plan, ok := c.plans[planID]
	if !ok {
		c.mu.Unlock()
		return RollbackPlan{}, ErrPlanNotFound
	}
	if plan.state != PlanStatePlanning {
		result := copyPlan(plan)
		c.mu.Unlock()
		return result, ErrPlanState
	}

	selected := make(map[string]bool, len(plan.domains))
	targets := make(map[string]time.Time, len(plan.domains))
	undo := make(map[string]*domainUndo, len(plan.domains))
	var referenceUndo []Reference
	if tenant := c.tenants[plan.tenantID]; tenant != nil {
		referenceUndo = append([]Reference(nil), tenant.references...)
	}
	for _, planDomain := range plan.domains {
		selected[planDomain.DomainID] = true
		targets[planDomain.DomainID] = planDomain.Target
		undo[planDomain.DomainID] = c.captureDomainUndoLocked(plan.tenantID, planDomain.DomainID)
	}
	order, err := c.executionOrderLocked(selected)
	if err != nil {
		result := copyPlan(plan)
		c.mu.Unlock()
		return result, err
	}

	executedAt := c.now
	plan.state = PlanStateApplying
	plan.abortReason = ""
	plan.conflict = false
	plan.conflictNote = ""
	for i := range plan.domains {
		plan.domains[i].State = DomainStateRestoring
	}
	for domainID := range selected {
		c.activeExecutions[executionKey{tenantID: plan.tenantID, domainID: domainID}] = plan.planID
	}
	c.mu.Unlock()
	runtime.Gosched()

	for _, domainID := range order {
		c.mu.Lock()
		plan = c.plans[planID]
		if plan == nil || plan.state != PlanStateApplying {
			if plan != nil {
				reason := "plan state changed during execution"
				c.abortExecutionLocked(plan, undo, referenceUndo, reason)
			}
			result := copyPlan(plan)
			c.mu.Unlock()
			return result, ErrPlanState
		}

		if plan.conflict {
			reason := plan.conflictNote
			if reason == "" {
				reason = "data domain changed during execution"
			}
			c.abortExecutionLocked(plan, undo, referenceUndo, reason)
			result := copyPlan(plan)
			c.mu.Unlock()
			return result, ErrConcurrentWrite
		}
		if c.domainWriteChangedLocked(plan.tenantID, domainID, undo[domainID]) {
			reason := fmt.Sprintf("data domain %q changed during execution", domainID)
			plan.conflict = true
			plan.conflictNote = reason
			c.abortExecutionLocked(plan, undo, referenceUndo, reason)
			result := copyPlan(plan)
			c.mu.Unlock()
			return result, ErrConcurrentWrite
		}

		tenant := c.tenants[plan.tenantID]
		if tenant != nil {
			tenantDomain := tenant.domains[domainID]
			if tenantDomain != nil {
				target := targets[domainID]
				for objectID, object := range tenantDomain.objects {
					object.Live = !object.CreatedAt.After(target)
					tenantDomain.objects[objectID] = object
				}
			}
		}
		for i := range plan.domains {
			if plan.domains[i].DomainID == domainID {
				plan.domains[i].State = DomainStateRestored
				break
			}
		}
		c.mu.Unlock()
		runtime.Gosched()
	}

	c.mu.Lock()
	plan = c.plans[planID]
	if plan == nil {
		c.mu.Unlock()
		return RollbackPlan{}, ErrPlanNotFound
	}
	if plan.conflict {
		reason := plan.conflictNote
		if reason == "" {
			reason = "data domain changed during execution"
		}
		c.abortExecutionLocked(plan, undo, referenceUndo, reason)
		result := copyPlan(plan)
		c.mu.Unlock()
		return result, ErrConcurrentWrite
	}

	plan.state = PlanStateVerifying
	if broken := c.brokenReferencesLocked(plan.tenantID, selected); broken != "" {
		c.abortExecutionLocked(plan, undo, referenceUndo, broken)
		result := copyPlan(plan)
		c.mu.Unlock()
		return result, ErrReferenceBroken
	}

	plan.state = PlanStateApplied
	plan.appliedAt = executedAt
	c.clearActiveExecutionsLocked(plan)
	result := copyPlan(plan)
	c.mu.Unlock()
	return result, nil
}

// AbortPlan aborts a plan that has not been applied yet.
func (c *TenantDomainRollback) AbortPlan(planID, reason string) (RollbackPlan, error) {
	c.execMu.Lock()
	defer c.execMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()

	plan, ok := c.plans[planID]
	if !ok {
		return RollbackPlan{}, ErrPlanNotFound
	}
	if plan.state == PlanStateApplied || plan.state == PlanStateAborted {
		return copyPlan(plan), ErrPlanState
	}
	plan.state = PlanStateAborted
	plan.abortReason = reason
	plan.appliedAt = time.Time{}
	c.clearActiveExecutionsLocked(plan)
	return copyPlan(plan), nil
}

// Snapshot serialises domains, plans and objects for recovery.
func (c *TenantDomainRollback) Snapshot() ([]byte, error) {
	c.execMu.Lock()
	defer c.execMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := c.snapshotLocked()
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the module content with a snapshot payload.
func (c *TenantDomainRollback) Restore(data []byte) error {
	payload, domains, plans, tenants, err := c.decodeSnapshot(data)
	if err != nil {
		return err
	}

	c.execMu.Lock()
	defer c.execMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = payload.Now
	c.domains = domains
	c.plans = plans
	c.tenants = tenants
	c.activeExecutions = make(map[executionKey]string)
	return nil
}

func (c *TenantDomainRollback) reachesLocked(start, target string) bool {
	if start == target {
		return true
	}
	seen := make(map[string]bool)
	stack := []string{start}
	for len(stack) != 0 {
		last := len(stack) - 1
		current := stack[last]
		stack = stack[:last]
		if seen[current] {
			continue
		}
		seen[current] = true
		domain := c.domains[current]
		if domain == nil {
			continue
		}
		for _, next := range domain.dependsOn {
			if next == target {
				return true
			}
			stack = append(stack, next)
		}
	}
	return false
}

func (c *TenantDomainRollback) closureLocked(selected map[string]bool) []string {
	closure := make(map[string]bool)
	queue := make([]string, 0, len(selected))
	for domainID := range selected {
		closure[domainID] = true
		queue = append(queue, domainID)
	}
	for len(queue) != 0 {
		domainID := queue[0]
		queue = queue[1:]
		domain := c.domains[domainID]
		if domain == nil {
			continue
		}
		for _, dependency := range domain.dependsOn {
			if !closure[dependency] {
				closure[dependency] = true
				queue = append(queue, dependency)
			}
		}
	}

	dependents := make(map[string][]string)
	for domainID, domain := range c.domains {
		for _, dependency := range domain.dependsOn {
			dependents[dependency] = append(dependents[dependency], domainID)
		}
	}
	queue = queue[:0]
	for domainID := range selected {
		queue = append(queue, domainID)
	}
	for len(queue) != 0 {
		domainID := queue[0]
		queue = queue[1:]
		for _, dependent := range dependents[domainID] {
			if !closure[dependent] {
				closure[dependent] = true
				queue = append(queue, dependent)
			}
		}
	}

	result := make([]string, 0, len(closure))
	for domainID := range closure {
		result = append(result, domainID)
	}
	sort.Strings(result)
	return result
}

func (c *TenantDomainRollback) executionOrderLocked(selected map[string]bool) ([]string, error) {
	indegree := make(map[string]int, len(selected))
	dependents := make(map[string][]string, len(selected))
	for domainID := range selected {
		domain := c.domains[domainID]
		if domain == nil {
			continue
		}
		for _, dependency := range domain.dependsOn {
			if !selected[dependency] {
				continue
			}
			indegree[domainID]++
			dependents[dependency] = append(dependents[dependency], domainID)
		}
	}

	ready := make([]string, 0, len(selected))
	for domainID := range selected {
		if indegree[domainID] == 0 {
			ready = append(ready, domainID)
		}
	}
	sort.Strings(ready)

	order := make([]string, 0, len(selected))
	for len(ready) != 0 {
		domainID := ready[0]
		ready = ready[1:]
		order = append(order, domainID)
		next := dependents[domainID]
		sort.Strings(next)
		for _, dependent := range next {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				ready = append(ready, dependent)
				sort.Strings(ready)
			}
		}
	}
	if len(order) != len(selected) {
		return nil, ErrDependencyCycle
	}
	return order, nil
}

func (c *TenantDomainRollback) domainViewLocked(domainID string) DataDomain {
	domain := c.domains[domainID]
	if domain == nil {
		return DataDomain{}
	}
	view := DataDomain{
		DomainID:  domain.domainID,
		Retention: domain.retention,
		DependsOn: append([]string(nil), domain.dependsOn...),
		State:     DomainStateCurrent,
	}
	for _, tenant := range c.tenants {
		tenantDomain := tenant.domains[domainID]
		if tenantDomain == nil {
			continue
		}
		view.ObjectCount += len(tenantDomain.objects)
		view.WriteCount += tenantDomain.writeCount
		if tenantDomain.lastWriteAt.After(view.LastWriteAt) {
			view.LastWriteAt = tenantDomain.lastWriteAt
		}
	}
	return view
}

func (c *TenantDomainRollback) tenantDomainLocked(tenantID, domainID string) *tenantDomainRecord {
	tenant := c.tenants[tenantID]
	if tenant == nil {
		tenant = &tenantRecord{domains: make(map[string]*tenantDomainRecord)}
		c.tenants[tenantID] = tenant
	}
	tenantDomain := tenant.domains[domainID]
	if tenantDomain == nil {
		tenantDomain = &tenantDomainRecord{objects: make(map[string]DomainObject)}
		tenant.domains[domainID] = tenantDomain
	}
	return tenantDomain
}

func (c *TenantDomainRollback) noteActiveWriteLocked(tenantID, domainID string) {
	planID, ok := c.activeExecutions[executionKey{tenantID: tenantID, domainID: domainID}]
	if !ok {
		return
	}
	plan := c.plans[planID]
	if plan != nil {
		plan.conflict = true
		if plan.conflictNote == "" {
			plan.conflictNote = fmt.Sprintf("data domain %q changed during execution", domainID)
		}
	}
}

func (c *TenantDomainRollback) captureDomainUndoLocked(tenantID, domainID string) *domainUndo {
	tenant := c.tenants[tenantID]
	if tenant == nil {
		return &domainUndo{}
	}
	tenantDomain := tenant.domains[domainID]
	if tenantDomain == nil {
		return &domainUndo{}
	}
	objects := make(map[string]DomainObject, len(tenantDomain.objects))
	for objectID, object := range tenantDomain.objects {
		objects[objectID] = object
	}
	return &domainUndo{
		exists:      true,
		objects:     objects,
		writeCount:  tenantDomain.writeCount,
		lastWriteAt: tenantDomain.lastWriteAt,
	}
}

func (c *TenantDomainRollback) domainWriteChangedLocked(tenantID, domainID string, undo *domainUndo) bool {
	tenant := c.tenants[tenantID]
	if tenant == nil {
		return undo != nil && undo.exists
	}
	tenantDomain := tenant.domains[domainID]
	if tenantDomain == nil {
		return undo != nil && undo.exists
	}
	if undo == nil {
		return true
	}
	if !undo.exists {
		return true
	}
	return tenantDomain.writeCount != undo.writeCount
}

func (c *TenantDomainRollback) undoExecutionLocked(tenantID string, undo map[string]*domainUndo) {
	tenant := c.tenants[tenantID]
	for domainID, snapshot := range undo {
		if snapshot == nil {
			continue
		}
		if !snapshot.exists {
			if tenant != nil {
				delete(tenant.domains, domainID)
			}
			continue
		}
		if tenant == nil {
			tenant = &tenantRecord{domains: make(map[string]*tenantDomainRecord)}
			c.tenants[tenantID] = tenant
		}
		tenantDomain := tenant.domains[domainID]
		if tenantDomain == nil {
			tenantDomain = &tenantDomainRecord{objects: make(map[string]DomainObject)}
			tenant.domains[domainID] = tenantDomain
		}
		objects := make(map[string]DomainObject, len(snapshot.objects))
		for objectID, object := range snapshot.objects {
			objects[objectID] = object
		}
		tenantDomain.objects = objects
		tenantDomain.writeCount = snapshot.writeCount
		tenantDomain.lastWriteAt = snapshot.lastWriteAt
	}
}

func (c *TenantDomainRollback) abortExecutionLocked(plan *planRecord, undo map[string]*domainUndo, references []Reference, reason string) {
	c.undoExecutionLocked(plan.tenantID, undo)
	if tenant := c.tenants[plan.tenantID]; tenant != nil {
		tenant.references = append([]Reference(nil), references...)
	}
	plan.state = PlanStateAborted
	plan.abortReason = reason
	plan.appliedAt = time.Time{}
	plan.conflict = false
	plan.conflictNote = ""
	for i := range plan.domains {
		plan.domains[i].State = DomainStateUndone
	}
	c.clearActiveExecutionsLocked(plan)
}

func (c *TenantDomainRollback) clearActiveExecutionsLocked(plan *planRecord) {
	for key, planID := range c.activeExecutions {
		if planID == plan.planID {
			delete(c.activeExecutions, key)
		}
	}
}

func (c *TenantDomainRollback) brokenReferencesLocked(tenantID string, selected map[string]bool) string {
	tenant := c.tenants[tenantID]
	if tenant == nil {
		return ""
	}
	broken := make([]string, 0)
	for _, reference := range tenant.references {
		if !selected[reference.ToDomain] {
			continue
		}
		fromDomain := tenant.domains[reference.FromDomain]
		if fromDomain == nil {
			continue
		}
		fromObject, ok := fromDomain.objects[reference.FromObjectID]
		if !ok || !fromObject.Live {
			continue
		}
		toDomain := tenant.domains[reference.ToDomain]
		toObject, ok := DomainObject{}, false
		if toDomain != nil {
			toObject, ok = toDomain.objects[reference.ToObjectID]
		}
		if !ok || !toObject.Live {
			broken = append(broken, fmt.Sprintf(
				"%s/%s -> %s/%s",
				reference.FromDomain,
				reference.FromObjectID,
				reference.ToDomain,
				reference.ToObjectID,
			))
		}
	}
	if len(broken) == 0 {
		return ""
	}
	return "cross-domain reference broken: " + strings.Join(broken, ", ")
}

func copyPlan(plan *planRecord) RollbackPlan {
	if plan == nil {
		return RollbackPlan{}
	}
	result := RollbackPlan{
		PlanID:      plan.planID,
		TenantID:    plan.tenantID,
		State:       plan.state,
		Missing:     append([]string(nil), plan.missing...),
		AbortReason: plan.abortReason,
		CreatedAt:   plan.createdAt,
		AppliedAt:   plan.appliedAt,
	}
	result.Domains = make([]PlanDomain, len(plan.domains))
	for i, domain := range plan.domains {
		result.Domains[i] = copyPlanDomain(domain)
	}
	return result
}

func copyPlanDomain(domain PlanDomain) PlanDomain {
	domain.PulledBy = append([]string(nil), domain.PulledBy...)
	return domain
}

type rollbackSnapshot struct {
	Version int              `json:"version"`
	Now     time.Time        `json:"now"`
	Domains []snapshotDomain `json:"domains"`
	Plans   []snapshotPlan   `json:"plans"`
	Tenants []snapshotTenant `json:"tenants"`
}

type snapshotDomain struct {
	DomainID  string        `json:"domain_id"`
	Retention time.Duration `json:"retention"`
	DependsOn []string      `json:"depends_on,omitempty"`
}

type snapshotPlan struct {
	PlanID      string       `json:"plan_id"`
	TenantID    string       `json:"tenant_id"`
	State       string       `json:"state"`
	Domains     []PlanDomain `json:"domains,omitempty"`
	Missing     []string     `json:"missing,omitempty"`
	AbortReason string       `json:"abort_reason,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	AppliedAt   time.Time    `json:"applied_at"`
}

type snapshotTenant struct {
	TenantID   string                 `json:"tenant_id"`
	Domains    []snapshotTenantDomain `json:"domains,omitempty"`
	References []Reference            `json:"references,omitempty"`
}

type snapshotTenantDomain struct {
	DomainID    string         `json:"domain_id"`
	WriteCount  int            `json:"write_count"`
	LastWriteAt time.Time      `json:"last_write_at"`
	Objects     []DomainObject `json:"objects,omitempty"`
}

func (c *TenantDomainRollback) snapshotLocked() rollbackSnapshot {
	payload := rollbackSnapshot{Version: 1, Now: c.now}

	domainIDs := make([]string, 0, len(c.domains))
	for domainID := range c.domains {
		domainIDs = append(domainIDs, domainID)
	}
	sort.Strings(domainIDs)
	for _, domainID := range domainIDs {
		domain := c.domains[domainID]
		payload.Domains = append(payload.Domains, snapshotDomain{
			DomainID:  domain.domainID,
			Retention: domain.retention,
			DependsOn: append([]string(nil), domain.dependsOn...),
		})
	}

	planIDs := make([]string, 0, len(c.plans))
	for planID := range c.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)
	for _, planID := range planIDs {
		plan := c.plans[planID]
		record := copyPlan(plan)
		payload.Plans = append(payload.Plans, snapshotPlan{
			PlanID:      record.PlanID,
			TenantID:    record.TenantID,
			State:       record.State,
			Domains:     record.Domains,
			Missing:     record.Missing,
			AbortReason: record.AbortReason,
			CreatedAt:   record.CreatedAt,
			AppliedAt:   record.AppliedAt,
		})
	}

	tenantIDs := make([]string, 0, len(c.tenants))
	for tenantID := range c.tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)
	for _, tenantID := range tenantIDs {
		tenant := c.tenants[tenantID]
		record := snapshotTenant{TenantID: tenantID}
		tenantDomainIDs := make([]string, 0, len(tenant.domains))
		for domainID := range tenant.domains {
			tenantDomainIDs = append(tenantDomainIDs, domainID)
		}
		sort.Strings(tenantDomainIDs)
		for _, domainID := range tenantDomainIDs {
			tenantDomain := tenant.domains[domainID]
			objects := make([]DomainObject, 0, len(tenantDomain.objects))
			for _, object := range tenantDomain.objects {
				objects = append(objects, object)
			}
			sort.Slice(objects, func(i, j int) bool {
				return objects[i].ObjectID < objects[j].ObjectID
			})
			record.Domains = append(record.Domains, snapshotTenantDomain{
				DomainID:    domainID,
				WriteCount:  tenantDomain.writeCount,
				LastWriteAt: tenantDomain.lastWriteAt,
				Objects:     objects,
			})
		}
		record.References = append([]Reference(nil), tenant.references...)
		payload.Tenants = append(payload.Tenants, record)
	}
	return payload
}

func (c *TenantDomainRollback) decodeSnapshot(data []byte) (rollbackSnapshot, map[string]*domainRecord, map[string]*planRecord, map[string]*tenantRecord, error) {
	var payload rollbackSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return payload, nil, nil, nil, badSnapshot("invalid json: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return payload, nil, nil, nil, badSnapshot("trailing snapshot data")
	}
	if payload.Version != 1 {
		return payload, nil, nil, nil, badSnapshot("unsupported snapshot version %d", payload.Version)
	}
	if c.cfg.MaxDomains > 0 && len(payload.Domains) > c.cfg.MaxDomains {
		return payload, nil, nil, nil, badSnapshot("too many data domains")
	}

	domains := make(map[string]*domainRecord, len(payload.Domains))
	for _, snapshot := range payload.Domains {
		if strings.TrimSpace(snapshot.DomainID) == "" {
			return payload, nil, nil, nil, badSnapshot("blank data domain id")
		}
		if snapshot.Retention <= 0 {
			return payload, nil, nil, nil, badSnapshot("non-positive retention for %q", snapshot.DomainID)
		}
		if _, exists := domains[snapshot.DomainID]; exists {
			return payload, nil, nil, nil, badSnapshot("duplicate data domain %q", snapshot.DomainID)
		}
		dependencies := append([]string(nil), snapshot.DependsOn...)
		sort.Strings(dependencies)
		seenDependencies := make(map[string]bool, len(dependencies))
		for _, dependency := range dependencies {
			if dependency == snapshot.DomainID || seenDependencies[dependency] {
				return payload, nil, nil, nil, badSnapshot("invalid dependency on %q", dependency)
			}
			seenDependencies[dependency] = true
		}
		domains[snapshot.DomainID] = &domainRecord{
			domainID:  snapshot.DomainID,
			retention: snapshot.Retention,
			dependsOn: dependencies,
		}
	}
	for _, domain := range domains {
		for _, dependency := range domain.dependsOn {
			if _, ok := domains[dependency]; !ok {
				return payload, nil, nil, nil, badSnapshot("unknown dependency %q", dependency)
			}
		}
	}
	if snapshotHasDependencyCycle(domains) {
		return payload, nil, nil, nil, badSnapshot("dependency cycle")
	}

	plans := make(map[string]*planRecord, len(payload.Plans))
	for _, snapshot := range payload.Plans {
		if strings.TrimSpace(snapshot.PlanID) == "" || strings.TrimSpace(snapshot.TenantID) == "" {
			return payload, nil, nil, nil, badSnapshot("blank plan or tenant id")
		}
		if _, exists := plans[snapshot.PlanID]; exists {
			return payload, nil, nil, nil, badSnapshot("duplicate plan %q", snapshot.PlanID)
		}
		if !validPlanState(snapshot.State) {
			return payload, nil, nil, nil, badSnapshot("invalid plan state %q", snapshot.State)
		}
		if c.cfg.MaxPlanDomains > 0 && len(snapshot.Domains) > c.cfg.MaxPlanDomains {
			return payload, nil, nil, nil, badSnapshot("too many plan domains")
		}
		seenDomains := make(map[string]bool, len(snapshot.Domains))
		planDomains := make([]PlanDomain, 0, len(snapshot.Domains))
		for _, planDomain := range snapshot.Domains {
			if _, ok := domains[planDomain.DomainID]; !ok {
				return payload, nil, nil, nil, badSnapshot("unknown plan domain %q", planDomain.DomainID)
			}
			if seenDomains[planDomain.DomainID] {
				return payload, nil, nil, nil, badSnapshot("duplicate plan domain %q", planDomain.DomainID)
			}
			seenDomains[planDomain.DomainID] = true
			if planDomain.Target.IsZero() || !validPlanDomainState(planDomain.State) {
				return payload, nil, nil, nil, badSnapshot("invalid plan domain %q", planDomain.DomainID)
			}
			planDomain.PulledBy = append([]string(nil), planDomain.PulledBy...)
			planDomains = append(planDomains, planDomain)
		}
		seenMissing := make(map[string]bool, len(snapshot.Missing))
		for _, missing := range snapshot.Missing {
			if _, ok := domains[missing]; !ok || seenMissing[missing] {
				return payload, nil, nil, nil, badSnapshot("invalid missing domain %q", missing)
			}
			seenMissing[missing] = true
		}
		plans[snapshot.PlanID] = &planRecord{
			planID:      snapshot.PlanID,
			tenantID:    snapshot.TenantID,
			state:       snapshot.State,
			domains:     planDomains,
			missing:     append([]string(nil), snapshot.Missing...),
			abortReason: snapshot.AbortReason,
			createdAt:   snapshot.CreatedAt,
			appliedAt:   snapshot.AppliedAt,
		}
	}

	tenants := make(map[string]*tenantRecord, len(payload.Tenants))
	for _, snapshot := range payload.Tenants {
		if strings.TrimSpace(snapshot.TenantID) == "" {
			return payload, nil, nil, nil, badSnapshot("blank tenant id")
		}
		if _, exists := tenants[snapshot.TenantID]; exists {
			return payload, nil, nil, nil, badSnapshot("duplicate tenant %q", snapshot.TenantID)
		}
		tenant := &tenantRecord{
			domains:    make(map[string]*tenantDomainRecord),
			references: append([]Reference(nil), snapshot.References...),
		}
		for _, domainSnapshot := range snapshot.Domains {
			if _, ok := domains[domainSnapshot.DomainID]; !ok {
				return payload, nil, nil, nil, badSnapshot("unknown tenant data domain %q", domainSnapshot.DomainID)
			}
			if _, exists := tenant.domains[domainSnapshot.DomainID]; exists {
				return payload, nil, nil, nil, badSnapshot("duplicate tenant data domain %q", domainSnapshot.DomainID)
			}
			if domainSnapshot.WriteCount < 0 {
				return payload, nil, nil, nil, badSnapshot("negative write count")
			}
			if c.cfg.MaxObjectsPerDomain > 0 && len(domainSnapshot.Objects) > c.cfg.MaxObjectsPerDomain {
				return payload, nil, nil, nil, badSnapshot("too many objects in %q", domainSnapshot.DomainID)
			}
			tenantDomain := &tenantDomainRecord{
				objects:     make(map[string]DomainObject, len(domainSnapshot.Objects)),
				writeCount:  domainSnapshot.WriteCount,
				lastWriteAt: domainSnapshot.LastWriteAt,
			}
			for _, object := range domainSnapshot.Objects {
				if strings.TrimSpace(object.ObjectID) == "" || object.DomainID != domainSnapshot.DomainID {
					return payload, nil, nil, nil, badSnapshot("invalid object in %q", domainSnapshot.DomainID)
				}
				if _, exists := tenantDomain.objects[object.ObjectID]; exists {
					return payload, nil, nil, nil, badSnapshot("duplicate object %q", object.ObjectID)
				}
				tenantDomain.objects[object.ObjectID] = object
			}
			tenant.domains[domainSnapshot.DomainID] = tenantDomain
		}

		seenReferences := make(map[Reference]bool, len(tenant.references))
		for _, reference := range tenant.references {
			if strings.TrimSpace(reference.FromObjectID) == "" || strings.TrimSpace(reference.ToObjectID) == "" {
				return payload, nil, nil, nil, badSnapshot("blank reference object id")
			}
			if _, ok := domains[reference.FromDomain]; !ok {
				return payload, nil, nil, nil, badSnapshot("unknown reference source domain")
			}
			if _, ok := domains[reference.ToDomain]; !ok {
				return payload, nil, nil, nil, badSnapshot("unknown reference target domain")
			}
			from := tenant.domains[reference.FromDomain]
			if from == nil {
				return payload, nil, nil, nil, badSnapshot("missing reference source domain data")
			}
			if _, ok := from.objects[reference.FromObjectID]; !ok {
				return payload, nil, nil, nil, badSnapshot("missing reference source object")
			}
			to := tenant.domains[reference.ToDomain]
			if to == nil {
				return payload, nil, nil, nil, badSnapshot("missing reference target domain data")
			}
			if _, ok := to.objects[reference.ToObjectID]; !ok {
				return payload, nil, nil, nil, badSnapshot("missing reference target object")
			}
			if seenReferences[reference] {
				return payload, nil, nil, nil, badSnapshot("duplicate reference")
			}
			seenReferences[reference] = true
		}
		tenants[snapshot.TenantID] = tenant
	}
	return payload, domains, plans, tenants, nil
}

func badSnapshot(_ string, _ ...any) error {
	return ErrBadSnapshot
}

func validPlanState(state string) bool {
	switch state {
	case PlanStateDraft, PlanStatePlanning, PlanStateApplying, PlanStateVerifying, PlanStateApplied, PlanStateAborted:
		return true
	default:
		return false
	}
}

func validPlanDomainState(state string) bool {
	switch state {
	case DomainStateSelected, DomainStateRestoring, DomainStateRestored, DomainStateUndone:
		return true
	default:
		return false
	}
}

func snapshotHasDependencyCycle(domains map[string]*domainRecord) bool {
	visiting := make(map[string]bool)
	visited := make(map[string]bool)
	var visit func(string) bool
	visit = func(domainID string) bool {
		if visiting[domainID] {
			return true
		}
		if visited[domainID] {
			return false
		}
		visiting[domainID] = true
		domain := domains[domainID]
		if domain != nil {
			for _, dependency := range domain.dependsOn {
				if visit(dependency) {
					return true
				}
			}
		}
		visiting[domainID] = false
		visited[domainID] = true
		return false
	}
	for domainID := range domains {
		if visit(domainID) {
			return true
		}
	}
	return false
}
