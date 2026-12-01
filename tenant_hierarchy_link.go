package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTenantID  = errors.New("invalid tenant id")
	ErrTenantExists     = errors.New("tenant already registered")
	ErrTenantNotFound   = errors.New("tenant not found")
	ErrTenantLimit      = errors.New("tenant limit reached")
	ErrLinkExists       = errors.New("tenant already linked or pending")
	ErrNoPendingLink    = errors.New("tenant has no pending link request")
	ErrCycle            = errors.New("link would create a cycle")
	ErrChildLimit       = errors.New("direct child limit reached")
	ErrUnknownPolicyKey = errors.New("policy key not present in inherited snapshot")
	ErrOverrideLimit    = errors.New("local override limit reached")
	ErrPolicyLimit      = errors.New("policy key limit reached")
	ErrInvalidPolicy    = errors.New("invalid policy entry")
	ErrOverrideMissing  = errors.New("local override key missing from refreshed snapshot")
	ErrStateConflict    = errors.New("tenant state conflict")
	ErrBadSnapshot      = errors.New("malformed tenant snapshot")
)

// Tenant link lifecycle states.
const (
	TenantStateUnlinked = "unlinked"
	TenantStatePending  = "pending"
	TenantStateLinked   = "linked"
)

// TenantLinkConfig carries the hard limits of the hierarchy.
type TenantLinkConfig struct {
	MaxDirectChildren int
	MaxLocalOverrides int
	MaxTenants        int
	MaxPolicyKeys     int
}

// TenantNode is a registered tenant without its link edges.
type TenantNode struct {
	TenantID        string
	State           string
	ParentID        string
	SnapshotVersion int
}

// LinkRequest is one pending child-to-parent attach request.
type LinkRequest struct {
	TenantID    string
	ParentID    string
	State       string
	RequestedAt time.Time
}

// TenantLink is the current link view of one tenant.
type TenantLink struct {
	TenantID        string
	ParentID        string
	State           string
	SnapshotVersion int
	LocalOverrides  map[string]string
	ReadOnly        bool
}

// PolicyVersion is one published policy revision of a tenant.
type PolicyVersion struct {
	TenantID    string
	Version     int
	Policy      map[string]string
	PublishedAt time.Time
}

// PolicyView is the effective policy a tenant currently reads.
type PolicyView struct {
	TenantID string
	Version  int
	Policy   map[string]string
	ReadOnly bool
	Linked   bool
}

// TenantHierarchyLink owns tenants, parent links and frozen policy snapshots.
type TenantHierarchyLink struct {
	cfg TenantLinkConfig
	now time.Time
}

// NewTenantHierarchyLink builds an empty hierarchy with the given limits.
func NewTenantHierarchyLink(cfg TenantLinkConfig) *TenantHierarchyLink {
	return &TenantHierarchyLink{cfg: cfg}
}

// Config returns the limits the hierarchy was built with.
func (h *TenantHierarchyLink) Config() TenantLinkConfig {
	return h.cfg
}

// SetNow moves the hierarchy clock used for link requests.
func (h *TenantHierarchyLink) SetNow(now time.Time) {
	h.now = now
}

// RegisterTenant adds one tenant in unlinked state.
func (h *TenantHierarchyLink) RegisterTenant(tenantID string) (TenantNode, error) {
	return TenantNode{}, errNotImplemented
}

// RequestLink opens a pending child-to-parent attach request.
func (h *TenantHierarchyLink) RequestLink(tenantID, parentID string) (LinkRequest, error) {
	return LinkRequest{}, errNotImplemented
}

// ApproveLink accepts or rejects a pending attach request.
func (h *TenantHierarchyLink) ApproveLink(tenantID string, approve bool) (TenantLink, error) {
	return TenantLink{}, errNotImplemented
}

// PublishPolicy creates the next monotonic policy version of one tenant.
func (h *TenantHierarchyLink) PublishPolicy(tenantID string, policy map[string]string) (PolicyVersion, error) {
	return PolicyVersion{}, errNotImplemented
}

// InheritedPolicy returns the policy the tenant currently reads.
func (h *TenantHierarchyLink) InheritedPolicy(tenantID string) (PolicyView, error) {
	return PolicyView{}, errNotImplemented
}

// RefreshSnapshot replaces the child snapshot with the parent's latest version.
func (h *TenantHierarchyLink) RefreshSnapshot(tenantID string) (TenantLink, error) {
	return TenantLink{}, errNotImplemented
}

// SetLocalOverride records one child-local value on top of the snapshot.
func (h *TenantHierarchyLink) SetLocalOverride(tenantID, key, value string) (TenantLink, error) {
	return TenantLink{}, errNotImplemented
}

// Unlink detaches a child and keeps its last snapshot as a read-only copy.
func (h *TenantHierarchyLink) Unlink(tenantID string) (TenantLink, error) {
	return TenantLink{}, errNotImplemented
}

// WouldCycle reports whether attaching tenantID under parentID would create a cycle.
func (h *TenantHierarchyLink) WouldCycle(tenantID, parentID string) (bool, error) {
	return false, errNotImplemented
}

// Descendants lists every tenant below the given one, sorted by identifier.
func (h *TenantHierarchyLink) Descendants(tenantID string) []string {
	return nil
}

// TenantState returns the current link view of one tenant when it exists.
func (h *TenantHierarchyLink) TenantState(tenantID string) (TenantLink, bool) {
	return TenantLink{}, false
}

// Snapshot serialises tenants, links, policies and pending requests for recovery.
func (h *TenantHierarchyLink) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the hierarchy content with a snapshot payload.
func (h *TenantHierarchyLink) Restore(data []byte) error {
	return errNotImplemented
}
