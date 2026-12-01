package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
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
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	LeaseID  string `json:"lease_id,omitempty"`
	TenantID string `json:"tenant_id,omitempty"`
}

// TenantLease is one lease record keyed by resource, tenant and expiry.
type TenantLease struct {
	LeaseID         string    `json:"lease_id"`
	ResourceID      string    `json:"resource_id"`
	TenantID        string    `json:"tenant_id"`
	State           string    `json:"state"`
	RequestedAt     time.Time `json:"requested_at,omitempty"`
	GrantedAt       time.Time `json:"granted_at,omitempty"`
	ExpiresAt       time.Time `json:"expires_at,omitempty"`
	ReclaimDeadline time.Time `json:"reclaim_deadline,omitempty"`
	ReclaimedAt     time.Time `json:"reclaimed_at,omitempty"`
	RenewCount      int       `json:"renew_count"`
}

// ReclaimAck is the tenant receipt recorded against one reclaim.
type ReclaimAck struct {
	LeaseID    string    `json:"lease_id"`
	ResourceID string    `json:"resource_id"`
	TenantID   string    `json:"tenant_id"`
	AckedAt    time.Time `json:"acked_at"`
	Reclaimed  bool      `json:"reclaimed"`
}

// SweepResult reports how many leases moved during one expiry sweep.
type SweepResult struct {
	Expired   int
	Reclaimed int
}

type leaseSnapshot struct {
	Version   int           `json:"version"`
	Resources []Resource    `json:"resources"`
	Leases    []TenantLease `json:"leases"`
	Acks      []ReclaimAck  `json:"acks"`
}

// CoordTenantLeaseRegistry owns shared resources and their tenant leases.
type CoordTenantLeaseRegistry struct {
	mu           sync.RWMutex
	cfg          LeaseConfig
	now          time.Time
	resources    map[string]Resource
	leases       map[string]TenantLease
	acks         map[string]ReclaimAck
	nextLeaseSeq uint64
}

// NewCoordTenantLeaseRegistry builds an empty registry with the given limits.
func NewCoordTenantLeaseRegistry(cfg LeaseConfig) *CoordTenantLeaseRegistry {
	return &CoordTenantLeaseRegistry{
		cfg:       cfg,
		now:       time.Now(),
		resources: make(map[string]Resource),
		leases:    make(map[string]TenantLease),
		acks:      make(map[string]ReclaimAck),
	}
}

// Config returns the limits and timings the registry was built with.
func (r *CoordTenantLeaseRegistry) Config() LeaseConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// SetNow moves the registry clock used for expiry decisions.
func (r *CoordTenantLeaseRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// RegisterResource adds a shared resource in idle state.
func (r *CoordTenantLeaseRegistry) RegisterResource(spec ResourceSpec) (Resource, error) {
	if isBlank(spec.ID) {
		return Resource{}, ErrInvalidResource
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.resources[spec.ID]; exists {
		return Resource{}, ErrResourceExists
	}
	if len(r.resources) >= r.cfg.MaxResources {
		return Resource{}, ErrResourceLimit
	}

	res := Resource{ID: spec.ID, Name: spec.Name, State: ResourceStateIdle}
	r.resources[res.ID] = res
	return res, nil
}

// RequestLease records a tenant application for one resource.
func (r *CoordTenantLeaseRegistry) RequestLease(resourceID, tenantID string) (TenantLease, error) {
	if isBlank(tenantID) {
		return TenantLease{}, ErrInvalidTenant
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.resources[resourceID]; !ok {
		return TenantLease{}, ErrResourceNotFound
	}
	if current, ok := r.currentLeaseForResourceLocked(resourceID); ok {
		return current, ErrResourceBusy
	}
	if r.activeLeaseCountLocked() >= r.cfg.MaxActive {
		return TenantLease{}, ErrLeaseLimit
	}

	lease := TenantLease{
		LeaseID:     r.newLeaseIDLocked(),
		ResourceID:  resourceID,
		TenantID:    tenantID,
		State:       LeaseStateApplying,
		RequestedAt: r.now,
	}
	r.leases[lease.LeaseID] = lease
	return lease, nil
}

// GrantLease turns an application into the single effective lease of a resource.
func (r *CoordTenantLeaseRegistry) GrantLease(resourceID, leaseID string) (TenantLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	lease, ok := r.leases[leaseID]
	if !ok {
		return TenantLease{}, ErrLeaseNotFound
	}
	res, ok := r.resources[resourceID]
	if !ok {
		return TenantLease{}, ErrResourceNotFound
	}
	if lease.ResourceID != resourceID || lease.State != LeaseStateApplying || res.State != ResourceStateIdle {
		return TenantLease{}, ErrStateConflict
	}
	if current, ok := r.currentLeaseForResourceLocked(resourceID); ok && current.LeaseID != leaseID {
		return TenantLease{}, ErrStateConflict
	}

	lease.State = LeaseStateGranted
	lease.GrantedAt = r.now
	lease.ExpiresAt = r.now.Add(r.cfg.LeaseTTL)
	lease.ReclaimDeadline = time.Time{}
	lease.ReclaimedAt = time.Time{}
	r.leases[leaseID] = lease

	res.State = ResourceStateLeased
	res.LeaseID = leaseID
	res.TenantID = lease.TenantID
	r.resources[resourceID] = res
	return lease, nil
}

// RenewLease extends a lease that is still before its expiry.
func (r *CoordTenantLeaseRegistry) RenewLease(leaseID, tenantID string) (TenantLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	lease, ok := r.leases[leaseID]
	if !ok {
		return TenantLease{}, ErrLeaseNotFound
	}
	if lease.TenantID != tenantID {
		return TenantLease{}, ErrTenantMismatch
	}

	switch lease.State {
	case LeaseStateGranted, LeaseStateRenewing:
		if !r.now.Before(lease.ExpiresAt) {
			return TenantLease{}, ErrLeaseExpired
		}
		lease.ExpiresAt = r.now.Add(r.cfg.LeaseTTL)
		lease.RenewCount++
		lease.State = LeaseStateRenewing
		r.leases[leaseID] = lease
		return lease, nil
	case LeaseStatePendingReclaim, LeaseStateReclaimed, LeaseStateReleased:
		return TenantLease{}, ErrLeaseExpired
	default:
		return TenantLease{}, ErrStateConflict
	}
}

// AcknowledgeReclaim accepts the tenant receipt of a reclaim.
func (r *CoordTenantLeaseRegistry) AcknowledgeReclaim(leaseID, tenantID string) (TenantLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	lease, ok := r.leases[leaseID]
	if !ok {
		return TenantLease{}, ErrLeaseNotFound
	}
	if lease.TenantID != tenantID {
		return TenantLease{}, ErrTenantMismatch
	}
	if lease.State != LeaseStatePendingReclaim {
		return TenantLease{}, ErrStateConflict
	}

	lease.State = LeaseStateReclaimed
	lease.ReclaimedAt = r.now
	r.leases[leaseID] = lease

	r.acks[leaseID] = ReclaimAck{
		LeaseID:    lease.LeaseID,
		ResourceID: lease.ResourceID,
		TenantID:   lease.TenantID,
		AckedAt:    r.now,
		Reclaimed:  true,
	}
	r.releaseResourceLocked(lease)
	return lease, nil
}

// ReleaseLease returns an active lease voluntarily.
func (r *CoordTenantLeaseRegistry) ReleaseLease(leaseID, tenantID string) (TenantLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	lease, ok := r.leases[leaseID]
	if !ok {
		return TenantLease{}, ErrLeaseNotFound
	}
	if lease.TenantID != tenantID {
		return TenantLease{}, ErrTenantMismatch
	}
	if lease.State != LeaseStateGranted && lease.State != LeaseStateRenewing {
		return TenantLease{}, ErrStateConflict
	}

	lease.State = LeaseStateReleased
	r.leases[leaseID] = lease
	r.releaseResourceLocked(lease)
	return lease, nil
}

// AckOf returns the reclaim receipt recorded for one lease.
func (r *CoordTenantLeaseRegistry) AckOf(leaseID string) (ReclaimAck, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ack, ok := r.acks[leaseID]
	return ack, ok
}

// SweepExpired advances due leases into pending reclaim and finishes grace periods.
func (r *CoordTenantLeaseRegistry) SweepExpired() (SweepResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var result SweepResult
	for _, leaseID := range r.sortedLeaseIDsLocked() {
		lease := r.leases[leaseID]
		switch lease.State {
		case LeaseStateGranted, LeaseStateRenewing:
			if !r.now.Before(lease.ExpiresAt) {
				lease.State = LeaseStatePendingReclaim
				lease.ReclaimDeadline = r.now.Add(r.cfg.GracePeriod)
				r.leases[leaseID] = lease
				if res, ok := r.resources[lease.ResourceID]; ok && res.LeaseID == leaseID {
					res.State = ResourceStatePendingReclaim
					r.resources[lease.ResourceID] = res
				}
				result.Expired++
			}
		case LeaseStatePendingReclaim:
			if !r.now.Before(lease.ReclaimDeadline) {
				lease.State = LeaseStateReclaimed
				lease.ReclaimedAt = r.now
				r.leases[leaseID] = lease
				r.releaseResourceLocked(lease)
				result.Reclaimed++
			}
		}
	}
	return result, nil
}

// ResourceState returns one resource record.
func (r *CoordTenantLeaseRegistry) ResourceState(resourceID string) (Resource, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res, ok := r.resources[resourceID]
	return res, ok
}

// LeaseState returns one lease record.
func (r *CoordTenantLeaseRegistry) LeaseState(leaseID string) (TenantLease, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	lease, ok := r.leases[leaseID]
	return lease, ok
}

// ActiveLease returns the lease currently attached to a resource.
func (r *CoordTenantLeaseRegistry) ActiveLease(resourceID string) (TenantLease, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	res, ok := r.resources[resourceID]
	if !ok || res.LeaseID == "" {
		return TenantLease{}, false
	}
	lease, ok := r.leases[res.LeaseID]
	if !ok || !isEffectiveLease(lease.State) {
		return TenantLease{}, false
	}
	return lease, true
}

// Leases returns every lease record ordered by lease identifier.
func (r *CoordTenantLeaseRegistry) Leases() []TenantLease {
	r.mu.RLock()
	defer r.mu.RUnlock()

	ids := r.sortedLeaseIDsLocked()
	leases := make([]TenantLease, 0, len(ids))
	for _, id := range ids {
		leases = append(leases, r.leases[id])
	}
	return leases
}

// Snapshot serialises resources and leases for recovery.
func (r *CoordTenantLeaseRegistry) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	resourceIDs := make([]string, 0, len(r.resources))
	for id := range r.resources {
		resourceIDs = append(resourceIDs, id)
	}
	sort.Strings(resourceIDs)

	leaseIDs := r.sortedLeaseIDsLocked()
	ackIDs := make([]string, 0, len(r.acks))
	for id := range r.acks {
		ackIDs = append(ackIDs, id)
	}
	sort.Strings(ackIDs)

	snapshot := leaseSnapshot{
		Version:   1,
		Resources: make([]Resource, 0, len(resourceIDs)),
		Leases:    make([]TenantLease, 0, len(leaseIDs)),
		Acks:      make([]ReclaimAck, 0, len(ackIDs)),
	}
	for _, id := range resourceIDs {
		snapshot.Resources = append(snapshot.Resources, r.resources[id])
	}
	for _, id := range leaseIDs {
		snapshot.Leases = append(snapshot.Leases, r.leases[id])
	}
	for _, id := range ackIDs {
		snapshot.Acks = append(snapshot.Acks, r.acks[id])
	}
	return json.Marshal(snapshot)
}

// Restore replaces the registry content with a snapshot payload.
func (r *CoordTenantLeaseRegistry) Restore(data []byte) error {
	var snapshot leaseSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot, r.cfg); err != nil {
		return ErrBadSnapshot
	}

	resources := make(map[string]Resource, len(snapshot.Resources))
	for _, res := range snapshot.Resources {
		resources[res.ID] = res
	}
	leases := make(map[string]TenantLease, len(snapshot.Leases))
	for _, lease := range snapshot.Leases {
		leases[lease.LeaseID] = lease
	}
	acks := make(map[string]ReclaimAck, len(snapshot.Acks))
	for _, ack := range snapshot.Acks {
		acks[ack.LeaseID] = ack
	}
	nextSeq := maxLeaseSequence(snapshot.Leases)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.resources = resources
	r.leases = leases
	r.acks = acks
	r.nextLeaseSeq = nextSeq
	return nil
}

func (r *CoordTenantLeaseRegistry) newLeaseIDLocked() string {
	for {
		r.nextLeaseSeq++
		leaseID := fmt.Sprintf("lease-%08d", r.nextLeaseSeq)
		if _, exists := r.leases[leaseID]; !exists {
			return leaseID
		}
	}
}

func (r *CoordTenantLeaseRegistry) activeLeaseCountLocked() int {
	count := 0
	for _, lease := range r.leases {
		if isNonTerminalLease(lease.State) {
			count++
		}
	}
	return count
}

func (r *CoordTenantLeaseRegistry) currentLeaseForResourceLocked(resourceID string) (TenantLease, bool) {
	var current TenantLease
	found := false
	for _, lease := range r.leases {
		if lease.ResourceID != resourceID || !isNonTerminalLease(lease.State) {
			continue
		}
		if !found || lease.LeaseID < current.LeaseID {
			current = lease
			found = true
		}
	}
	return current, found
}

func (r *CoordTenantLeaseRegistry) releaseResourceLocked(lease TenantLease) {
	res, ok := r.resources[lease.ResourceID]
	if !ok || res.LeaseID != lease.LeaseID {
		return
	}
	res.State = ResourceStateIdle
	res.LeaseID = ""
	res.TenantID = ""
	r.resources[res.ID] = res
}

func (r *CoordTenantLeaseRegistry) sortedLeaseIDsLocked() []string {
	ids := make([]string, 0, len(r.leases))
	for id := range r.leases {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func isNonTerminalLease(state string) bool {
	switch state {
	case LeaseStateApplying, LeaseStateGranted, LeaseStateRenewing, LeaseStatePendingReclaim:
		return true
	default:
		return false
	}
}

func isEffectiveLease(state string) bool {
	switch state {
	case LeaseStateGranted, LeaseStateRenewing, LeaseStatePendingReclaim:
		return true
	default:
		return false
	}
}

func isLeaseState(state string) bool {
	switch state {
	case LeaseStateApplying, LeaseStateGranted, LeaseStateRenewing,
		LeaseStatePendingReclaim, LeaseStateReclaimed, LeaseStateReleased:
		return true
	default:
		return false
	}
}

func isResourceState(state string) bool {
	switch state {
	case ResourceStateIdle, ResourceStateLeased, ResourceStatePendingReclaim:
		return true
	default:
		return false
	}
}

func validateSnapshot(snapshot *leaseSnapshot, cfg LeaseConfig) error {
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if len(snapshot.Resources) > cfg.MaxResources {
		return ErrBadSnapshot
	}

	resources := make(map[string]Resource, len(snapshot.Resources))
	for _, res := range snapshot.Resources {
		if isBlank(res.ID) || !isResourceState(res.State) {
			return ErrBadSnapshot
		}
		if _, exists := resources[res.ID]; exists {
			return ErrBadSnapshot
		}
		if res.State == ResourceStateIdle {
			if res.LeaseID != "" || res.TenantID != "" {
				return ErrBadSnapshot
			}
		} else if res.LeaseID == "" || res.TenantID == "" {
			return ErrBadSnapshot
		}
		resources[res.ID] = res
	}

	leases := make(map[string]TenantLease, len(snapshot.Leases))
	applyingByResource := make(map[string]string)
	effectiveByResource := make(map[string]string)
	activeCount := 0
	for _, lease := range snapshot.Leases {
		if isBlank(lease.LeaseID) || isBlank(lease.ResourceID) || isBlank(lease.TenantID) || !isLeaseState(lease.State) {
			return ErrBadSnapshot
		}
		if _, exists := leases[lease.LeaseID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := resources[lease.ResourceID]; !exists {
			return ErrBadSnapshot
		}
		if isNonTerminalLease(lease.State) {
			activeCount++
		}
		if lease.State == LeaseStateApplying {
			if _, exists := applyingByResource[lease.ResourceID]; exists {
				return ErrBadSnapshot
			}
			applyingByResource[lease.ResourceID] = lease.LeaseID
		}
		if isEffectiveLease(lease.State) {
			if _, exists := effectiveByResource[lease.ResourceID]; exists {
				return ErrBadSnapshot
			}
			effectiveByResource[lease.ResourceID] = lease.LeaseID
		}
		leases[lease.LeaseID] = lease
	}
	if activeCount > cfg.MaxActive {
		return ErrBadSnapshot
	}

	for _, res := range resources {
		effectiveLeaseID, hasEffective := effectiveByResource[res.ID]
		if res.State == ResourceStateIdle {
			if hasEffective {
				return ErrBadSnapshot
			}
			continue
		}
		if !hasEffective || effectiveLeaseID != res.LeaseID {
			return ErrBadSnapshot
		}
		lease := leases[res.LeaseID]
		if lease.ResourceID != res.ID || lease.TenantID != res.TenantID {
			return ErrBadSnapshot
		}
		switch lease.State {
		case LeaseStatePendingReclaim:
			if res.State != ResourceStatePendingReclaim {
				return ErrBadSnapshot
			}
		case LeaseStateGranted, LeaseStateRenewing:
			if res.State != ResourceStateLeased {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}

	for resourceID, leaseID := range effectiveByResource {
		lease := leases[leaseID]
		res := resources[resourceID]
		if res.LeaseID != lease.LeaseID || res.TenantID != lease.TenantID {
			return ErrBadSnapshot
		}
	}
	for resourceID, leaseID := range applyingByResource {
		lease := leases[leaseID]
		res := resources[resourceID]
		if res.State != ResourceStateIdle || res.LeaseID != "" || res.TenantID != "" || lease.ResourceID != res.ID {
			return ErrBadSnapshot
		}
	}

	acks := make(map[string]ReclaimAck, len(snapshot.Acks))
	for _, ack := range snapshot.Acks {
		if isBlank(ack.LeaseID) || isBlank(ack.ResourceID) || isBlank(ack.TenantID) {
			return ErrBadSnapshot
		}
		if _, exists := acks[ack.LeaseID]; exists {
			return ErrBadSnapshot
		}
		lease, exists := leases[ack.LeaseID]
		if !exists || lease.ResourceID != ack.ResourceID || lease.TenantID != ack.TenantID {
			return ErrBadSnapshot
		}
		acks[ack.LeaseID] = ack
	}
	return nil
}

func maxLeaseSequence(leases []TenantLease) uint64 {
	var max uint64
	for _, lease := range leases {
		if !strings.HasPrefix(lease.LeaseID, "lease-") {
			continue
		}
		sequence, err := strconv.ParseUint(strings.TrimPrefix(lease.LeaseID, "lease-"), 10, 64)
		if err == nil && sequence > max {
			max = sequence
		}
	}
	return max
}
