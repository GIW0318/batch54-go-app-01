package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSubscription  = errors.New("invalid subscription request")
	ErrSubscriptionExists   = errors.New("subscription already exists")
	ErrSubscriptionNotFound = errors.New("subscription not found")
	ErrInvalidMemberID      = errors.New("invalid member id")
	ErrInvalidRole          = errors.New("invalid member role")
	ErrMemberExists         = errors.New("member already exists")
	ErrMemberLimit          = errors.New("member limit reached")
	ErrMemberNotFound       = errors.New("member not found")
	ErrNotMember            = errors.New("not a subscription member")
	ErrPermissionDenied     = errors.New("member role does not allow the action")
	ErrLastAdmin            = errors.New("subscription must keep one administrator")
	ErrChangeNotFound       = errors.New("membership change not found")
	ErrChangeNotPending     = errors.New("membership change is not pending")
	ErrChangeExpired        = errors.New("membership change expired")
	ErrStateConflict        = errors.New("subscription state conflict")
	ErrBadSnapshot          = errors.New("malformed membership snapshot")
)

// Member roles, from read-only to full control.
const (
	RoleView   = "view"
	RoleEdit   = "edit"
	RoleManage = "manage"
)

// Member states.
const (
	MemberStateInvited = "invited"
	MemberStateActive  = "active"
	MemberStateRemoved = "removed"
)

// Change ticket kinds and states.
const (
	ChangeKindInvite = "invite"
	ChangeKindRole   = "role"

	ChangeStatePending   = "pending"
	ChangeStateApplied   = "applied"
	ChangeStateWithdrawn = "withdrawn"
	ChangeStateExpired   = "expired"
	ChangeStateRejected  = "rejected"
)

// Subscription states.
const (
	SubStateOwned         = "owned"
	SubStateChangePending = "change_pending"
)

// Member actions checked by CanPerform.
const (
	ActionReadSubscription = "read_subscription"
	ActionEditFilter       = "edit_filter"
	ActionManageTarget     = "manage_target"
	ActionManageMembers    = "manage_members"
)

// MembershipConfig bounds one subscription membership table.
type MembershipConfig struct {
	MaxMembers int
	ChangeTTL  time.Duration
}

// Subscription is one tenant event subscription.
type Subscription struct {
	SubID          string
	TenantID       string
	OwnerID        string
	State          string
	MemberCount    int
	DeliveredCount int
	CreatedAt      time.Time
}

// Member is one accepted or invited subscription member.
type Member struct {
	SubID     string
	MemberID  string
	Role      string
	State     string
	ChangeID  string
	JoinedAt  time.Time
	UpdatedAt time.Time
}

// ChangeTicket is one pending membership change.
type ChangeTicket struct {
	ChangeID  string
	SubID     string
	MemberID  string
	ActorID   string
	Kind      string
	FromRole  string
	ToRole    string
	State     string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// EventSubscriptionMembership owns subscription members, roles and change tickets.
type EventSubscriptionMembership struct {
	cfg MembershipConfig
}

// NewEventSubscriptionMembership builds an empty membership service.
func NewEventSubscriptionMembership(cfg MembershipConfig) *EventSubscriptionMembership {
	return &EventSubscriptionMembership{cfg: cfg}
}

// Config returns the budgets the service was built with.
func (m *EventSubscriptionMembership) Config() MembershipConfig {
	return m.cfg
}

// SetNow moves the clock used for ticket expiry.
func (m *EventSubscriptionMembership) SetNow(now time.Time) {
}

// CreateSubscription opens a subscription with the owner as its first administrator.
func (m *EventSubscriptionMembership) CreateSubscription(subID, tenantID, ownerID string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// SubscriptionState returns one subscription by id.
func (m *EventSubscriptionMembership) SubscriptionState(subID string) (Subscription, bool) {
	return Subscription{}, false
}

// InviteMember opens an invitation ticket for a new member.
func (m *EventSubscriptionMembership) InviteMember(subID, actorID, inviteeID, role string) (ChangeTicket, error) {
	return ChangeTicket{}, errNotImplemented
}

// AcceptInvite activates an invited member through its invitation ticket.
func (m *EventSubscriptionMembership) AcceptInvite(subID, changeID string) (Member, error) {
	return Member{}, errNotImplemented
}

// SubmitChange opens a pending role change ticket for an existing member.
func (m *EventSubscriptionMembership) SubmitChange(subID, actorID, memberID, role string) (ChangeTicket, error) {
	return ChangeTicket{}, errNotImplemented
}

// ApplyChange applies a pending role change ticket.
func (m *EventSubscriptionMembership) ApplyChange(subID, changeID string) (ChangeTicket, error) {
	return ChangeTicket{}, errNotImplemented
}

// WithdrawChange withdraws a pending change ticket.
func (m *EventSubscriptionMembership) WithdrawChange(subID, changeID string) (ChangeTicket, error) {
	return ChangeTicket{}, errNotImplemented
}

// RemoveMember removes an active member immediately.
func (m *EventSubscriptionMembership) RemoveMember(subID, actorID, memberID string) (Member, error) {
	return Member{}, errNotImplemented
}

// TransferOwnership hands subscription ownership to another member.
func (m *EventSubscriptionMembership) TransferOwnership(subID, actorID, newOwnerID string) (Member, error) {
	return Member{}, errNotImplemented
}

// CanPerform reports whether a member may perform an action under its role.
func (m *EventSubscriptionMembership) CanPerform(subID, memberID, action string) (bool, error) {
	return false, errNotImplemented
}

// MemberRole returns one member record.
func (m *EventSubscriptionMembership) MemberRole(subID, memberID string) (Member, bool) {
	return Member{}, false
}

// Members lists the members of a subscription in join order.
func (m *EventSubscriptionMembership) Members(subID string) []Member {
	return nil
}

// TicketState returns one membership change ticket.
func (m *EventSubscriptionMembership) TicketState(subID, changeID string) (ChangeTicket, bool) {
	return ChangeTicket{}, false
}

// ExpireChanges withdraws pending tickets older than the configured TTL.
func (m *EventSubscriptionMembership) ExpireChanges(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes subscriptions, members and pending tickets.
func (m *EventSubscriptionMembership) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the membership service with a snapshot.
func (m *EventSubscriptionMembership) Restore(data []byte) error {
	return errNotImplemented
}
