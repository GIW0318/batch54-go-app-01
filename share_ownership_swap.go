package task

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidResource   = errors.New("invalid resource")
	ErrResourceExists    = errors.New("resource already registered")
	ErrResourceNotFound  = errors.New("resource not found")
	ErrMemberExists      = errors.New("member already present")
	ErrMemberNotFound    = errors.New("member not found")
	ErrInvalidSwap       = errors.New("invalid ownership swap")
	ErrSwapExists        = errors.New("swap already proposed")
	ErrSwapNotFound      = errors.New("ownership swap not found")
	ErrNotOwner          = errors.New("resource owner mismatch")
	ErrShareExists       = errors.New("share entry already present")
	ErrShareLimit        = errors.New("share entry limit reached")
	ErrInvalidPermission = errors.New("invalid permission")
	ErrACLLimit          = errors.New("acl entry limit reached")
	ErrIneligible        = errors.New("ownership swap is not eligible")
	ErrSwapState         = errors.New("ownership swap state conflict")
	ErrSwapNotCommitted  = errors.New("ownership swap is not committed")
	ErrInvalidQuota      = errors.New("invalid ownership quota")
)

// Share roles.
const (
	RoleOwner        = "owner"
	RoleCollaborator = "collaborator"
)

// Swap phases.
const (
	SwapPhasePrechecking = "prechecking"
	SwapPhaseCommitted   = "committed"
	SwapPhaseRejected    = "rejected"
	SwapPhaseCancelled   = "cancelled"
)

// Eligibility reasons.
const (
	ReasonOK            = "ok"
	ReasonPolicyDenied  = "policy_denied"
	ReasonMemberMissing = "member_missing"
	ReasonQuotaExceeded = "quota_exceeded"
	ReasonACLLimit      = "acl_limit"
	ReasonShareLimit    = "share_limit"
	ReasonRejected      = "rejected"
	ReasonCancelled     = "cancelled"
)

// SwapConfig carries the limits and the retained permission of a swap.
type SwapConfig struct {
	MaxSharesPerResource     int
	MaxACLEntriesPerResource int
	CollaboratorPermission   string
}

// OrgPolicy is the organization gate applied at commit time.
type OrgPolicy struct {
	AllowOwnershipSwap bool
	RequireMember      bool
}

// Resource is one shareable object and its current ownership.
type Resource struct {
	ID        string
	OwnerID   string
	ACLOwner  string
	CreatedAt time.Time
}

// ShareEntry is one share panel row of a resource.
type ShareEntry struct {
	ID         string
	ResourceID string
	UserID     string
	Role       string
	Permission string
}

// ACLEntry is one access-control record carrying an owner snapshot.
type ACLEntry struct {
	ID         string
	ResourceID string
	UserID     string
	OwnerID    string
	Permission string
}

// SwapRequest is the payload used to propose one ownership swap.
type SwapRequest struct {
	SwapID     string
	ResourceID string
	FromOwner  string
	ToOwner    string
}

// Eligibility is the qualification result of one swap.
type Eligibility struct {
	Allowed bool
	Reason  string
}

// SwapOrder is the state of one ownership swap.
type SwapOrder struct {
	SwapID         string
	ResourceID     string
	FromOwner      string
	ToOwner        string
	Phase          string
	Reason         string
	RetainedShares []ShareEntry
	ACLRewritten   int
	ProposedAt     time.Time
	CommittedAt    time.Time
}

// SwapReceipt is the read model returned after a swap reaches a decision.
type SwapReceipt struct {
	SwapID         string
	ResourceID     string
	FromOwner      string
	ToOwner        string
	Phase          string
	Reason         string
	RetainedShares []ShareEntry
	ACLRewritten   int
	CommittedAt    time.Time
}

// ShareOwnershipSwap owns resources, share entries, ACL rows and swap orders.
type ShareOwnershipSwap struct {
	mu sync.Mutex

	cfg       SwapConfig
	now       time.Time
	seq       int
	members   map[string]bool
	quotas    map[string]int
	policy    OrgPolicy
	resources map[string]Resource
	shares    map[string][]ShareEntry
	acls      map[string][]ACLEntry
	orders    map[string]SwapOrder
}

// NewShareOwnershipSwap builds an empty ownership service with the given limits.
func NewShareOwnershipSwap(cfg SwapConfig) *ShareOwnershipSwap {
	if cfg.MaxSharesPerResource <= 0 {
		cfg.MaxSharesPerResource = 100
	}
	if cfg.MaxACLEntriesPerResource <= 0 {
		cfg.MaxACLEntriesPerResource = 500
	}
	if cfg.CollaboratorPermission == "" {
		cfg.CollaboratorPermission = "edit"
	}
	return &ShareOwnershipSwap{
		cfg:       cfg,
		policy:    OrgPolicy{AllowOwnershipSwap: true, RequireMember: true},
		members:   make(map[string]bool),
		quotas:    make(map[string]int),
		resources: make(map[string]Resource),
		shares:    make(map[string][]ShareEntry),
		acls:      make(map[string][]ACLEntry),
		orders:    make(map[string]SwapOrder),
	}
}

// Config returns the limits the service was built with.
func (s *ShareOwnershipSwap) Config() SwapConfig {
	return s.cfg
}

// SetNow fixes the clock used for proposals and commits.
func (s *ShareOwnershipSwap) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func copyShareEntries(entries []ShareEntry) []ShareEntry {
	if entries == nil {
		return nil
	}
	copied := make([]ShareEntry, len(entries))
	copy(copied, entries)
	return copied
}

func copyACLEntries(entries []ACLEntry) []ACLEntry {
	if entries == nil {
		return nil
	}
	copied := make([]ACLEntry, len(entries))
	copy(copied, entries)
	return copied
}

func copySwapOrder(order SwapOrder) SwapOrder {
	order.RetainedShares = copyShareEntries(order.RetainedShares)
	return order
}

func sortedShareEntries(entries []ShareEntry) []ShareEntry {
	copied := copyShareEntries(entries)
	sort.SliceStable(copied, func(i, j int) bool {
		return copied[i].ID < copied[j].ID
	})
	return copied
}

func sortedACLEntries(entries []ACLEntry) []ACLEntry {
	copied := copyACLEntries(entries)
	sort.SliceStable(copied, func(i, j int) bool {
		return copied[i].ID < copied[j].ID
	})
	return copied
}

func (s *ShareOwnershipSwap) clockLocked() time.Time {
	if !s.now.IsZero() {
		return s.now
	}
	return time.Now()
}

func (s *ShareOwnershipSwap) nextEntryIDLocked(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s-%d", prefix, s.seq)
}

// AddMember adds one user to the organization membership set.
func (s *ShareOwnershipSwap) AddMember(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlankIdentifier(userID) {
		return ErrMemberNotFound
	}
	if s.members[userID] {
		return ErrMemberExists
	}
	s.members[userID] = true
	return nil
}

// RemoveMember removes one user from the organization membership set.
func (s *ShareOwnershipSwap) RemoveMember(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlankIdentifier(userID) || !s.members[userID] {
		return ErrMemberNotFound
	}
	delete(s.members, userID)
	return nil
}

// IsMember reports whether one user is in the organization.
func (s *ShareOwnershipSwap) IsMember(userID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.members[userID]
}

// SetQuota caps how many resources one user may own after a swap.
func (s *ShareOwnershipSwap) SetQuota(userID string, maxResources int) error {
	if maxResources < 0 {
		return ErrInvalidQuota
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.quotas[userID] = maxResources
	return nil
}

// SetOrgPolicy replaces the organization gate used at commit time.
func (s *ShareOwnershipSwap) SetOrgPolicy(policy OrgPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = policy
	return nil
}

// RegisterResource creates one resource owned by an existing member.
func (s *ShareOwnershipSwap) RegisterResource(res Resource) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlankIdentifier(res.ID) || isBlankIdentifier(res.OwnerID) {
		return ErrInvalidResource
	}
	if _, exists := s.resources[res.ID]; exists {
		return ErrResourceExists
	}
	if !s.members[res.OwnerID] {
		return ErrMemberNotFound
	}

	resource := res
	resource.ACLOwner = res.OwnerID
	if resource.CreatedAt.IsZero() {
		resource.CreatedAt = s.clockLocked()
	}
	s.resources[res.ID] = resource

	ownerEntry := ShareEntry{
		ID:         s.nextEntryIDLocked("share"),
		ResourceID: res.ID,
		UserID:     res.OwnerID,
		Role:       RoleOwner,
		Permission: RoleOwner,
	}
	s.shares[res.ID] = []ShareEntry{ownerEntry}
	return nil
}

// ResourceByID returns one resource.
func (s *ShareOwnershipSwap) ResourceByID(resourceID string) (Resource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.resources[resourceID]
	return resource, ok
}

// AddShare adds one collaborator entry to a resource.
func (s *ShareOwnershipSwap) AddShare(resourceID, userID, permission string) (ShareEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.resources[resourceID]; !ok {
		return ShareEntry{}, ErrResourceNotFound
	}
	if !s.members[userID] {
		return ShareEntry{}, ErrMemberNotFound
	}

	entries := s.shares[resourceID]
	for _, entry := range entries {
		if entry.UserID == userID {
			return ShareEntry{}, ErrShareExists
		}
	}
	if len(entries) >= s.cfg.MaxSharesPerResource {
		return ShareEntry{}, ErrShareLimit
	}

	entry := ShareEntry{
		ID:         s.nextEntryIDLocked("share"),
		ResourceID: resourceID,
		UserID:     userID,
		Role:       RoleCollaborator,
		Permission: permission,
	}
	s.shares[resourceID] = append(entries, entry)
	return entry, nil
}

// AddACLEntry adds one access-control row to a resource.
func (s *ShareOwnershipSwap) AddACLEntry(resourceID, userID, permission string) (ACLEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	resource, ok := s.resources[resourceID]
	if !ok {
		return ACLEntry{}, ErrResourceNotFound
	}

	entries := s.acls[resourceID]
	if len(entries) >= s.cfg.MaxACLEntriesPerResource {
		return ACLEntry{}, ErrACLLimit
	}

	entry := ACLEntry{
		ID:         s.nextEntryIDLocked("acl"),
		ResourceID: resourceID,
		UserID:     userID,
		OwnerID:    resource.ACLOwner,
		Permission: permission,
	}
	s.acls[resourceID] = append(entries, entry)
	return entry, nil
}

// ListShares returns the share entries of one resource ordered by identifier.
func (s *ShareOwnershipSwap) ListShares(resourceID string) ([]ShareEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedShareEntries(s.shares[resourceID]), nil
}

// ListAclEntries returns the access-control rows of one resource ordered by identifier.
func (s *ShareOwnershipSwap) ListAclEntries(resourceID string) ([]ACLEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedACLEntries(s.acls[resourceID]), nil
}

// ProposeSwap records one ownership swap in the prechecking phase.
func (s *ShareOwnershipSwap) ProposeSwap(req SwapRequest) (SwapOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlankIdentifier(req.SwapID) || isBlankIdentifier(req.ResourceID) ||
		isBlankIdentifier(req.FromOwner) || isBlankIdentifier(req.ToOwner) ||
		req.FromOwner == req.ToOwner {
		return SwapOrder{}, ErrInvalidSwap
	}
	if _, exists := s.orders[req.SwapID]; exists {
		return SwapOrder{}, ErrSwapExists
	}
	resource, ok := s.resources[req.ResourceID]
	if !ok {
		return SwapOrder{}, ErrResourceNotFound
	}
	if resource.OwnerID != req.FromOwner {
		return SwapOrder{}, ErrNotOwner
	}

	order := SwapOrder{
		SwapID:     req.SwapID,
		ResourceID: req.ResourceID,
		FromOwner:  req.FromOwner,
		ToOwner:    req.ToOwner,
		Phase:      SwapPhasePrechecking,
		ProposedAt: s.clockLocked(),
	}
	s.orders[req.SwapID] = order
	return copySwapOrder(order), nil
}

func (s *ShareOwnershipSwap) eligibilityLocked(order SwapOrder) Eligibility {
	if !s.policy.AllowOwnershipSwap {
		return Eligibility{Allowed: false, Reason: ReasonPolicyDenied}
	}
	if !s.members[order.ToOwner] {
		return Eligibility{Allowed: false, Reason: ReasonMemberMissing}
	}

	if quota, configured := s.quotas[order.ToOwner]; configured {
		ownedResources := 0
		for _, resource := range s.resources {
			if resource.OwnerID == order.ToOwner {
				ownedResources++
			}
		}
		if ownedResources+1 > quota {
			return Eligibility{Allowed: false, Reason: ReasonQuotaExceeded}
		}
	}

	aclEntries := s.acls[order.ResourceID]
	if len(aclEntries) > s.cfg.MaxACLEntriesPerResource {
		return Eligibility{Allowed: false, Reason: ReasonACLLimit}
	}

	shareEntries := s.shares[order.ResourceID]
	receiverHasEntry := false
	for _, entry := range shareEntries {
		if entry.UserID == order.ToOwner {
			receiverHasEntry = true
			break
		}
	}
	if len(shareEntries) > s.cfg.MaxSharesPerResource ||
		(!receiverHasEntry && len(shareEntries)+1 > s.cfg.MaxSharesPerResource) {
		return Eligibility{Allowed: false, Reason: ReasonShareLimit}
	}

	return Eligibility{Allowed: true, Reason: ReasonOK}
}

// Precheck evaluates receiver membership, quota, policy and limits without writing.
func (s *ShareOwnershipSwap) Precheck(swapID string) (Eligibility, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, ok := s.orders[swapID]
	if !ok {
		return Eligibility{}, ErrSwapNotFound
	}
	return s.eligibilityLocked(order), nil
}

func (s *ShareOwnershipSwap) rejectOrderLocked(swapID, reason string) SwapOrder {
	order := s.orders[swapID]
	order.Phase = SwapPhaseRejected
	order.Reason = reason
	s.orders[swapID] = order
	return copySwapOrder(order)
}

// SubmitSwap rechecks and applies the whole ownership swap in one transaction.
func (s *ShareOwnershipSwap) SubmitSwap(swapID string) (SwapOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, ok := s.orders[swapID]
	if !ok {
		return SwapOrder{}, ErrSwapNotFound
	}

	switch order.Phase {
	case SwapPhaseCommitted:
		return copySwapOrder(order), nil
	case SwapPhaseRejected, SwapPhaseCancelled:
		return copySwapOrder(order), ErrIneligible
	case SwapPhasePrechecking:
	default:
		return copySwapOrder(order), ErrSwapState
	}

	eligibility := s.eligibilityLocked(order)
	if !eligibility.Allowed {
		return s.rejectOrderLocked(swapID, eligibility.Reason), ErrIneligible
	}

	resource, ok := s.resources[order.ResourceID]
	if !ok || resource.OwnerID != order.FromOwner || resource.ACLOwner != order.FromOwner {
		return s.rejectOrderLocked(swapID, ErrNotOwner.Error()), ErrNotOwner
	}

	plannedShares := copyShareEntries(s.shares[order.ResourceID])
	formerOwnerFound := false
	receiverEntryFound := false
	for index := range plannedShares {
		switch plannedShares[index].UserID {
		case order.FromOwner:
			formerOwnerFound = true
			plannedShares[index].Role = RoleCollaborator
			plannedShares[index].Permission = s.cfg.CollaboratorPermission
		case order.ToOwner:
			receiverEntryFound = true
			plannedShares[index].Role = RoleOwner
			plannedShares[index].Permission = RoleOwner
		}
	}

	if !formerOwnerFound {
		return s.rejectOrderLocked(swapID, ErrNotOwner.Error()), ErrNotOwner
	}
	if !receiverEntryFound {
		if len(plannedShares) >= s.cfg.MaxSharesPerResource {
			return s.rejectOrderLocked(swapID, ReasonShareLimit), ErrIneligible
		}
		plannedShares = append(plannedShares, ShareEntry{
			ID:         s.nextEntryIDLocked("share"),
			ResourceID: order.ResourceID,
			UserID:     order.ToOwner,
			Role:       RoleOwner,
			Permission: RoleOwner,
		})
	}

	plannedACLs := copyACLEntries(s.acls[order.ResourceID])
	if len(plannedACLs) > s.cfg.MaxACLEntriesPerResource {
		return s.rejectOrderLocked(swapID, ReasonACLLimit), ErrIneligible
	}
	aclRewritten := len(plannedACLs)
	for index := range plannedACLs {
		plannedACLs[index].OwnerID = order.ToOwner
	}

	committedAt := s.clockLocked()
	newResource := resource
	newResource.OwnerID = order.ToOwner
	newResource.ACLOwner = order.ToOwner

	resultShares := sortedShareEntries(plannedShares)
	resultACLs := sortedACLEntries(plannedACLs)

	committedOrder := order
	committedOrder.Phase = SwapPhaseCommitted
	committedOrder.Reason = ""
	committedOrder.RetainedShares = copyShareEntries(resultShares)
	committedOrder.ACLRewritten = aclRewritten
	committedOrder.CommittedAt = committedAt

	s.resources[order.ResourceID] = newResource
	s.shares[order.ResourceID] = resultShares
	s.acls[order.ResourceID] = resultACLs
	s.orders[swapID] = committedOrder

	return copySwapOrder(committedOrder), nil
}

// CancelSwap abandons a prechecking swap without touching any resource state.
func (s *ShareOwnershipSwap) CancelSwap(swapID, reason string) (SwapOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, ok := s.orders[swapID]
	if !ok {
		return SwapOrder{}, ErrSwapNotFound
	}
	if order.Phase == SwapPhaseCancelled {
		return copySwapOrder(order), nil
	}
	if order.Phase != SwapPhasePrechecking {
		return copySwapOrder(order), ErrSwapState
	}

	order.Phase = SwapPhaseCancelled
	order.Reason = reason
	s.orders[swapID] = order
	return copySwapOrder(order), nil
}

// GetReceipt returns the decision receipt of one swap.
func (s *ShareOwnershipSwap) GetReceipt(swapID string) (SwapReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, ok := s.orders[swapID]
	if !ok {
		return SwapReceipt{}, ErrSwapNotFound
	}
	return SwapReceipt{
		SwapID:         order.SwapID,
		ResourceID:     order.ResourceID,
		FromOwner:      order.FromOwner,
		ToOwner:        order.ToOwner,
		Phase:          order.Phase,
		Reason:         order.Reason,
		RetainedShares: copyShareEntries(order.RetainedShares),
		ACLRewritten:   order.ACLRewritten,
		CommittedAt:    order.CommittedAt,
	}, nil
}

// OriginalOwnerEntries returns the post-swap entries still held by the former owner.
func (s *ShareOwnershipSwap) OriginalOwnerEntries(swapID string) ([]ShareEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, ok := s.orders[swapID]
	if !ok {
		return nil, ErrSwapNotFound
	}
	if order.Phase != SwapPhaseCommitted {
		return nil, ErrSwapNotCommitted
	}

	var entries []ShareEntry
	for _, entry := range s.shares[order.ResourceID] {
		if entry.UserID == order.FromOwner {
			entries = append(entries, entry)
		}
	}
	return sortedShareEntries(entries), nil
}
