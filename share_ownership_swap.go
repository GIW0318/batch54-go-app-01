package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// AddMember adds one user to the organization membership set.
func (s *ShareOwnershipSwap) AddMember(userID string) error {
	return errNotImplemented
}

// RemoveMember removes one user from the organization membership set.
func (s *ShareOwnershipSwap) RemoveMember(userID string) error {
	return errNotImplemented
}

// IsMember reports whether one user is in the organization.
func (s *ShareOwnershipSwap) IsMember(userID string) bool {
	return false
}

// SetQuota caps how many resources one user may own after a swap.
func (s *ShareOwnershipSwap) SetQuota(userID string, maxResources int) error {
	return errNotImplemented
}

// SetOrgPolicy replaces the organization gate used at commit time.
func (s *ShareOwnershipSwap) SetOrgPolicy(policy OrgPolicy) error {
	return errNotImplemented
}

// RegisterResource creates one resource owned by an existing member.
func (s *ShareOwnershipSwap) RegisterResource(res Resource) error {
	return errNotImplemented
}

// ResourceByID returns one resource.
func (s *ShareOwnershipSwap) ResourceByID(resourceID string) (Resource, bool) {
	return Resource{}, false
}

// AddShare adds one collaborator entry to a resource.
func (s *ShareOwnershipSwap) AddShare(resourceID, userID, permission string) (ShareEntry, error) {
	return ShareEntry{}, errNotImplemented
}

// AddACLEntry adds one access-control row to a resource.
func (s *ShareOwnershipSwap) AddACLEntry(resourceID, userID, permission string) (ACLEntry, error) {
	return ACLEntry{}, errNotImplemented
}

// ListShares returns the share entries of one resource ordered by identifier.
func (s *ShareOwnershipSwap) ListShares(resourceID string) ([]ShareEntry, error) {
	return nil, errNotImplemented
}

// ListAclEntries returns the access-control rows of one resource ordered by identifier.
func (s *ShareOwnershipSwap) ListAclEntries(resourceID string) ([]ACLEntry, error) {
	return nil, errNotImplemented
}

// ProposeSwap records one ownership swap in the prechecking phase.
func (s *ShareOwnershipSwap) ProposeSwap(req SwapRequest) (SwapOrder, error) {
	return SwapOrder{}, errNotImplemented
}

// Precheck evaluates receiver membership, quota, policy and limits without writing.
func (s *ShareOwnershipSwap) Precheck(swapID string) (Eligibility, error) {
	return Eligibility{}, errNotImplemented
}

// SubmitSwap rechecks and applies the whole ownership swap in one transaction.
func (s *ShareOwnershipSwap) SubmitSwap(swapID string) (SwapOrder, error) {
	return SwapOrder{}, errNotImplemented
}

// CancelSwap abandons a prechecking swap without touching any resource state.
func (s *ShareOwnershipSwap) CancelSwap(swapID, reason string) (SwapOrder, error) {
	return SwapOrder{}, errNotImplemented
}

// GetReceipt returns the decision receipt of one swap.
func (s *ShareOwnershipSwap) GetReceipt(swapID string) (SwapReceipt, error) {
	return SwapReceipt{}, errNotImplemented
}

// OriginalOwnerEntries returns the post-swap entries still held by the former owner.
func (s *ShareOwnershipSwap) OriginalOwnerEntries(swapID string) ([]ShareEntry, error) {
	return nil, errNotImplemented
}
