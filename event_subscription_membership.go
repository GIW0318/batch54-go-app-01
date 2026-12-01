package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	defaultMaxMembers     = 100
	defaultChangeTTL      = 7 * 24 * time.Hour
	snapshotFormatVersion = 1
	changeIDPrefix        = "membership-change-"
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

type subscriptionState struct {
	subscription Subscription
	members      map[string]*Member
	memberOrder  []string
	tickets      map[string]*ChangeTicket
	ticketOrder  []string
}

type membershipSnapshot struct {
	FormatVersion int                    `json:"format_version"`
	NextChangeID  uint64                 `json:"next_change_id"`
	Subscriptions []subscriptionSnapshot `json:"subscriptions"`
}

type subscriptionSnapshot struct {
	Subscription Subscription   `json:"subscription"`
	Members      []Member       `json:"members"`
	Tickets      []ChangeTicket `json:"tickets"`
}

// EventSubscriptionMembership owns subscription members, roles and change tickets.
type EventSubscriptionMembership struct {
	mu sync.Mutex

	cfg          MembershipConfig
	now          time.Time
	clockSet     bool
	nextChangeID uint64

	subscriptions     map[string]*subscriptionState
	subscriptionOrder []string
}

// NewEventSubscriptionMembership builds an empty membership service.
func NewEventSubscriptionMembership(cfg MembershipConfig) *EventSubscriptionMembership {
	if cfg.MaxMembers <= 0 {
		cfg.MaxMembers = defaultMaxMembers
	}
	if cfg.ChangeTTL <= 0 {
		cfg.ChangeTTL = defaultChangeTTL
	}
	return &EventSubscriptionMembership{
		cfg:           cfg,
		subscriptions: make(map[string]*subscriptionState),
	}
}

// Config returns the budgets the service was built with.
func (m *EventSubscriptionMembership) Config() MembershipConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetNow moves the clock used for ticket expiry.
func (m *EventSubscriptionMembership) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
	m.clockSet = true
}

func (m *EventSubscriptionMembership) clockNowLocked() time.Time {
	if m.clockSet {
		return m.now
	}
	return time.Now().UTC()
}

func (m *EventSubscriptionMembership) newChangeIDLocked() string {
	m.nextChangeID++
	return fmt.Sprintf("%s%d", changeIDPrefix, m.nextChangeID)
}

func (m *EventSubscriptionMembership) subscriptionLocked(subID string) (*subscriptionState, error) {
	state, ok := m.subscriptions[subID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrSubscriptionNotFound, subID)
	}
	return state, nil
}

func blankID(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validRole(role string) bool {
	switch role {
	case RoleView, RoleEdit, RoleManage:
		return true
	default:
		return false
	}
}

func validMemberState(state string) bool {
	switch state {
	case MemberStateInvited, MemberStateActive, MemberStateRemoved:
		return true
	default:
		return false
	}
}

func validTicketKind(kind string) bool {
	return kind == ChangeKindInvite || kind == ChangeKindRole
}

func validTicketState(state string) bool {
	switch state {
	case ChangeStatePending, ChangeStateApplied, ChangeStateWithdrawn,
		ChangeStateExpired, ChangeStateRejected:
		return true
	default:
		return false
	}
}

func validSubscriptionState(state string) bool {
	return state == SubStateOwned || state == SubStateChangePending
}

func roleLevel(role string) int {
	switch role {
	case RoleView:
		return 1
	case RoleEdit:
		return 2
	case RoleManage:
		return 3
	default:
		return 0
	}
}

func actionLevel(action string) int {
	switch action {
	case ActionReadSubscription:
		return roleLevel(RoleView)
	case ActionEditFilter:
		return roleLevel(RoleEdit)
	case ActionManageTarget, ActionManageMembers:
		return roleLevel(RoleManage)
	default:
		return 0
	}
}

func countActiveMembers(members map[string]*Member) int {
	count := 0
	for _, member := range members {
		if member.State == MemberStateActive {
			count++
		}
	}
	return count
}

func countOccupiedMembers(members map[string]*Member) int {
	count := 0
	for _, member := range members {
		if member.State == MemberStateActive || member.State == MemberStateInvited {
			count++
		}
	}
	return count
}

func countActiveAdmins(members map[string]*Member) int {
	count := 0
	for _, member := range members {
		if member.State == MemberStateActive && member.Role == RoleManage {
			count++
		}
	}
	return count
}

func (s *subscriptionState) refreshLocked() {
	pending := false
	for _, ticket := range s.tickets {
		if ticket.State == ChangeStatePending {
			pending = true
			break
		}
	}
	s.subscription.MemberCount = countActiveMembers(s.members)
	if pending {
		s.subscription.State = SubStateChangePending
	} else {
		s.subscription.State = SubStateOwned
	}
}

func requireActiveAdminLocked(s *subscriptionState, actorID string) (*Member, error) {
	actor, ok := s.members[actorID]
	if !ok || actor.State == MemberStateRemoved || actor.State == MemberStateInvited {
		return nil, ErrNotMember
	}
	if actor.State != MemberStateActive || actor.Role != RoleManage {
		return nil, ErrPermissionDenied
	}
	return actor, nil
}

// CreateSubscription opens a subscription with the owner as its first administrator.
func (m *EventSubscriptionMembership) CreateSubscription(subID, tenantID, ownerID string) (Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	if blankID(subID) || blankID(tenantID) || blankID(ownerID) {
		return Subscription{}, ErrInvalidSubscription
	}
	if _, exists := m.subscriptions[subID]; exists {
		return Subscription{}, ErrSubscriptionExists
	}

	owner := &Member{
		SubID:     subID,
		MemberID:  ownerID,
		Role:      RoleManage,
		State:     MemberStateActive,
		JoinedAt:  now,
		UpdatedAt: now,
	}
	subscription := Subscription{
		SubID:       subID,
		TenantID:    tenantID,
		OwnerID:     ownerID,
		State:       SubStateOwned,
		MemberCount: 1,
		CreatedAt:   now,
	}
	state := &subscriptionState{
		subscription: subscription,
		members:      map[string]*Member{ownerID: owner},
		memberOrder:  []string{ownerID},
		tickets:      make(map[string]*ChangeTicket),
	}
	m.subscriptions[subID] = state
	m.subscriptionOrder = append(m.subscriptionOrder, subID)
	return state.subscription, nil
}

// SubscriptionState returns one subscription by id.
func (m *EventSubscriptionMembership) SubscriptionState(subID string) (Subscription, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subscriptions[subID]
	if !ok {
		return Subscription{}, false
	}
	return state.subscription, true
}

// InviteMember opens an invitation ticket for a new member.
func (m *EventSubscriptionMembership) InviteMember(subID, actorID, inviteeID, role string) (ChangeTicket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	if !validRole(role) {
		return ChangeTicket{}, ErrInvalidRole
	}
	if blankID(inviteeID) {
		return ChangeTicket{}, ErrInvalidMemberID
	}
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return ChangeTicket{}, err
	}
	if _, err := requireActiveAdminLocked(state, actorID); err != nil {
		return ChangeTicket{}, err
	}

	if existing, ok := state.members[inviteeID]; ok {
		if existing.State == MemberStateActive || existing.State == MemberStateInvited {
			return ChangeTicket{}, ErrMemberExists
		}
	}
	if countOccupiedMembers(state.members) >= m.cfg.MaxMembers {
		return ChangeTicket{}, ErrMemberLimit
	}

	ticket := &ChangeTicket{
		ChangeID:  m.newChangeIDLocked(),
		SubID:     subID,
		MemberID:  inviteeID,
		ActorID:   actorID,
		Kind:      ChangeKindInvite,
		ToRole:    role,
		State:     ChangeStatePending,
		CreatedAt: now,
		ExpiresAt: now.Add(m.cfg.ChangeTTL),
	}
	state.tickets[ticket.ChangeID] = ticket
	state.ticketOrder = append(state.ticketOrder, ticket.ChangeID)

	if existing, ok := state.members[inviteeID]; ok && existing.State == MemberStateRemoved {
		existing.Role = role
		existing.State = MemberStateInvited
		existing.ChangeID = ticket.ChangeID
		existing.UpdatedAt = now
	} else {
		member := &Member{
			SubID:     subID,
			MemberID:  inviteeID,
			Role:      role,
			State:     MemberStateInvited,
			ChangeID:  ticket.ChangeID,
			UpdatedAt: now,
		}
		state.members[inviteeID] = member
		state.memberOrder = append(state.memberOrder, inviteeID)
	}

	state.refreshLocked()
	return *ticket, nil
}

// AcceptInvite activates an invited member through its invitation ticket.
func (m *EventSubscriptionMembership) AcceptInvite(subID, changeID string) (Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return Member{}, err
	}
	ticket, ok := state.tickets[changeID]
	if !ok {
		return Member{}, fmt.Errorf("%w: %s", ErrChangeNotFound, changeID)
	}
	if ticket.Kind != ChangeKindInvite || ticket.State != ChangeStatePending {
		return Member{}, ErrChangeNotPending
	}
	if !now.Before(ticket.ExpiresAt) {
		return Member{}, ErrChangeExpired
	}
	if !validRole(ticket.ToRole) {
		return Member{}, ErrInvalidRole
	}
	member, ok := state.members[ticket.MemberID]
	if !ok || member.State != MemberStateInvited || member.ChangeID != ticket.ChangeID {
		return Member{}, ErrChangeNotPending
	}

	member.State = MemberStateActive
	member.Role = ticket.ToRole
	member.JoinedAt = now
	member.UpdatedAt = now
	ticket.State = ChangeStateApplied
	state.refreshLocked()
	return *member, nil
}

// SubmitChange opens a pending role change ticket for an existing member.
func (m *EventSubscriptionMembership) SubmitChange(subID, actorID, memberID, role string) (ChangeTicket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	if !validRole(role) {
		return ChangeTicket{}, ErrInvalidRole
	}
	if blankID(memberID) {
		return ChangeTicket{}, ErrInvalidMemberID
	}
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return ChangeTicket{}, err
	}
	if _, err := requireActiveAdminLocked(state, actorID); err != nil {
		return ChangeTicket{}, err
	}
	target, ok := state.members[memberID]
	if !ok || target.State != MemberStateActive {
		return ChangeTicket{}, ErrMemberNotFound
	}
	for _, ticket := range state.tickets {
		if ticket.Kind == ChangeKindRole && ticket.State == ChangeStatePending && ticket.MemberID == memberID {
			return ChangeTicket{}, ErrStateConflict
		}
	}
	if target.Role == RoleManage && role != RoleManage && countActiveAdmins(state.members) == 1 {
		return ChangeTicket{}, ErrLastAdmin
	}

	ticket := &ChangeTicket{
		ChangeID:  m.newChangeIDLocked(),
		SubID:     subID,
		MemberID:  memberID,
		ActorID:   actorID,
		Kind:      ChangeKindRole,
		FromRole:  target.Role,
		ToRole:    role,
		State:     ChangeStatePending,
		CreatedAt: now,
		ExpiresAt: now.Add(m.cfg.ChangeTTL),
	}
	state.tickets[ticket.ChangeID] = ticket
	state.ticketOrder = append(state.ticketOrder, ticket.ChangeID)
	state.refreshLocked()
	return *ticket, nil
}

// ApplyChange applies a pending role change ticket.
func (m *EventSubscriptionMembership) ApplyChange(subID, changeID string) (ChangeTicket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return ChangeTicket{}, err
	}
	ticket, ok := state.tickets[changeID]
	if !ok {
		return ChangeTicket{}, fmt.Errorf("%w: %s", ErrChangeNotFound, changeID)
	}

	if ticket.Kind == ChangeKindRole {
		member, exists := state.members[ticket.MemberID]
		if !exists || member.State == MemberStateRemoved {
			return ChangeTicket{}, ErrMemberNotFound
		}
	}
	if ticket.Kind != ChangeKindRole || ticket.State != ChangeStatePending {
		return ChangeTicket{}, ErrChangeNotPending
	}
	if !now.Before(ticket.ExpiresAt) {
		return ChangeTicket{}, ErrChangeExpired
	}
	if !validRole(ticket.ToRole) {
		return ChangeTicket{}, ErrInvalidRole
	}
	member := state.members[ticket.MemberID]
	if member.State != MemberStateActive {
		return ChangeTicket{}, ErrMemberNotFound
	}
	if member.Role == RoleManage && ticket.ToRole != RoleManage && countActiveAdmins(state.members) == 1 {
		return ChangeTicket{}, ErrLastAdmin
	}

	member.Role = ticket.ToRole
	member.UpdatedAt = now
	ticket.State = ChangeStateApplied
	state.refreshLocked()
	return *ticket, nil
}

// WithdrawChange withdraws a pending change ticket.
func (m *EventSubscriptionMembership) WithdrawChange(subID, changeID string) (ChangeTicket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return ChangeTicket{}, err
	}
	ticket, ok := state.tickets[changeID]
	if !ok {
		return ChangeTicket{}, fmt.Errorf("%w: %s", ErrChangeNotFound, changeID)
	}
	if ticket.State != ChangeStatePending {
		return ChangeTicket{}, ErrChangeNotPending
	}

	ticket.State = ChangeStateWithdrawn
	if ticket.Kind == ChangeKindInvite {
		if member := state.members[ticket.MemberID]; member != nil &&
			member.State == MemberStateInvited && member.ChangeID == ticket.ChangeID {
			member.State = MemberStateRemoved
			member.UpdatedAt = now
		}
	}
	state.refreshLocked()
	return *ticket, nil
}

// RemoveMember removes an active member immediately.
func (m *EventSubscriptionMembership) RemoveMember(subID, actorID, memberID string) (Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return Member{}, err
	}
	if _, err := requireActiveAdminLocked(state, actorID); err != nil {
		return Member{}, err
	}
	if blankID(memberID) {
		return Member{}, ErrInvalidMemberID
	}
	target, ok := state.members[memberID]
	if !ok || target.State != MemberStateActive {
		return Member{}, ErrMemberNotFound
	}
	if target.Role == RoleManage && countActiveAdmins(state.members) == 1 {
		return Member{}, ErrLastAdmin
	}

	target.State = MemberStateRemoved
	target.UpdatedAt = now
	for _, ticket := range state.tickets {
		if ticket.MemberID == memberID && ticket.State == ChangeStatePending {
			ticket.State = ChangeStateRejected
		}
	}
	state.refreshLocked()
	return *target, nil
}

// TransferOwnership hands subscription ownership to another member.
func (m *EventSubscriptionMembership) TransferOwnership(subID, actorID, newOwnerID string) (Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockNowLocked()
	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return Member{}, err
	}
	if _, err := requireActiveAdminLocked(state, actorID); err != nil {
		return Member{}, err
	}
	if blankID(newOwnerID) {
		return Member{}, ErrInvalidMemberID
	}
	target, ok := state.members[newOwnerID]
	if !ok || target.State != MemberStateActive {
		return Member{}, ErrMemberNotFound
	}

	oldOwnerID := state.subscription.OwnerID
	if newOwnerID == oldOwnerID {
		return *target, nil
	}

	target.Role = RoleManage
	target.UpdatedAt = now
	if oldOwner, exists := state.members[oldOwnerID]; exists && oldOwner.State == MemberStateActive {
		oldOwner.Role = RoleEdit
		oldOwner.UpdatedAt = now
	}
	state.subscription.OwnerID = newOwnerID
	state.refreshLocked()
	return *target, nil
}

// CanPerform reports whether a member may perform an action under its role.
func (m *EventSubscriptionMembership) CanPerform(subID, memberID, action string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, err := m.subscriptionLocked(subID)
	if err != nil {
		return false, err
	}
	member, ok := state.members[memberID]
	if !ok || member.State == MemberStateRemoved || member.State == MemberStateInvited {
		return false, ErrNotMember
	}
	if member.State != MemberStateActive || !validRole(member.Role) {
		return false, ErrNotMember
	}
	if roleLevel(member.Role) < actionLevel(action) {
		return false, fmt.Errorf("%w: member %q role %q cannot perform %q",
			ErrPermissionDenied, memberID, member.Role, action)
	}
	return true, nil
}

// MemberRole returns one member record.
func (m *EventSubscriptionMembership) MemberRole(subID, memberID string) (Member, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subscriptions[subID]
	if !ok {
		return Member{}, false
	}
	member, ok := state.members[memberID]
	if !ok {
		return Member{}, false
	}
	return *member, true
}

// Members lists the members of a subscription in insertion order.
func (m *EventSubscriptionMembership) Members(subID string) []Member {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subscriptions[subID]
	if !ok {
		return nil
	}
	members := make([]Member, 0, len(state.memberOrder))
	for _, memberID := range state.memberOrder {
		members = append(members, *state.members[memberID])
	}
	return members
}

// TicketState returns one membership change ticket.
func (m *EventSubscriptionMembership) TicketState(subID, changeID string) (ChangeTicket, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subscriptions[subID]
	if !ok {
		return ChangeTicket{}, false
	}
	ticket, ok := state.tickets[changeID]
	if !ok {
		return ChangeTicket{}, false
	}
	return *ticket, true
}

// ExpireChanges expires pending tickets at or beyond the configured deadline.
func (m *EventSubscriptionMembership) ExpireChanges(now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if now.IsZero() {
		now = time.Now().UTC()
	}
	expiredCount := 0
	for _, subID := range m.subscriptionOrder {
		state := m.subscriptions[subID]
		for _, changeID := range state.ticketOrder {
			ticket := state.tickets[changeID]
			if ticket.State != ChangeStatePending || now.Before(ticket.ExpiresAt) {
				continue
			}
			ticket.State = ChangeStateExpired
			expiredCount++
			if ticket.Kind == ChangeKindInvite {
				if member := state.members[ticket.MemberID]; member != nil &&
					member.State == MemberStateInvited && member.ChangeID == ticket.ChangeID {
					member.State = MemberStateRemoved
					member.UpdatedAt = now
				}
			}
		}
		state.refreshLocked()
	}
	return expiredCount, nil
}

// Snapshot serializes subscriptions, members and all change tickets.
func (m *EventSubscriptionMembership) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := membershipSnapshot{
		FormatVersion: snapshotFormatVersion,
		NextChangeID:  m.nextChangeID,
		Subscriptions: make([]subscriptionSnapshot, 0, len(m.subscriptionOrder)),
	}
	for _, subID := range m.subscriptionOrder {
		state := m.subscriptions[subID]
		item := subscriptionSnapshot{
			Subscription: state.subscription,
			Members:      make([]Member, 0, len(state.memberOrder)),
			Tickets:      make([]ChangeTicket, 0, len(state.ticketOrder)),
		}
		for _, memberID := range state.memberOrder {
			item.Members = append(item.Members, *state.members[memberID])
		}
		for _, changeID := range state.ticketOrder {
			item.Tickets = append(item.Tickets, *state.tickets[changeID])
		}
		snapshot.Subscriptions = append(snapshot.Subscriptions, item)
	}
	return json.Marshal(snapshot)
}

func decodeMembershipSnapshot(data []byte) (membershipSnapshot, error) {
	var snapshot membershipSnapshot
	if len(bytes.TrimSpace(data)) == 0 {
		return snapshot, ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return membershipSnapshot{}, ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return membershipSnapshot{}, ErrBadSnapshot
	}
	if snapshot.FormatVersion != snapshotFormatVersion {
		return membershipSnapshot{}, ErrBadSnapshot
	}
	return snapshot, nil
}

func changeSequence(changeID string) uint64 {
	number, ok := strings.CutPrefix(changeID, changeIDPrefix)
	if !ok {
		return 0
	}
	value, err := strconv.ParseUint(number, 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func buildMembershipState(snapshot membershipSnapshot) (map[string]*subscriptionState, []string, uint64, error) {
	states := make(map[string]*subscriptionState, len(snapshot.Subscriptions))
	subscriptionOrder := make([]string, 0, len(snapshot.Subscriptions))
	nextChangeID := snapshot.NextChangeID

	for _, item := range snapshot.Subscriptions {
		subscription := item.Subscription
		if blankID(subscription.SubID) || blankID(subscription.TenantID) || blankID(subscription.OwnerID) {
			return nil, nil, 0, ErrBadSnapshot
		}
		if _, exists := states[subscription.SubID]; exists {
			return nil, nil, 0, ErrBadSnapshot
		}
		if !validSubscriptionState(subscription.State) || subscription.MemberCount < 0 ||
			subscription.DeliveredCount < 0 || subscription.CreatedAt.IsZero() {
			return nil, nil, 0, ErrBadSnapshot
		}

		members := make(map[string]*Member, len(item.Members))
		memberOrder := make([]string, 0, len(item.Members))
		for _, member := range item.Members {
			if blankID(member.MemberID) || member.SubID != subscription.SubID ||
				!validRole(member.Role) || !validMemberState(member.State) {
				return nil, nil, 0, ErrBadSnapshot
			}
			if _, exists := members[member.MemberID]; exists {
				return nil, nil, 0, ErrBadSnapshot
			}
			memberCopy := member
			members[member.MemberID] = &memberCopy
			memberOrder = append(memberOrder, member.MemberID)
		}

		tickets := make(map[string]*ChangeTicket, len(item.Tickets))
		ticketOrder := make([]string, 0, len(item.Tickets))
		for _, ticket := range item.Tickets {
			if blankID(ticket.ChangeID) || blankID(ticket.MemberID) || blankID(ticket.ActorID) ||
				ticket.SubID != subscription.SubID || !validTicketKind(ticket.Kind) ||
				!validTicketState(ticket.State) || !validRole(ticket.ToRole) ||
				ticket.CreatedAt.IsZero() || ticket.ExpiresAt.IsZero() ||
				!ticket.ExpiresAt.After(ticket.CreatedAt) {
				return nil, nil, 0, ErrBadSnapshot
			}
			if ticket.Kind == ChangeKindRole && !validRole(ticket.FromRole) {
				return nil, nil, 0, ErrBadSnapshot
			}
			if ticket.Kind == ChangeKindInvite && ticket.FromRole != "" {
				return nil, nil, 0, ErrBadSnapshot
			}
			if _, exists := members[ticket.MemberID]; !exists {
				return nil, nil, 0, ErrBadSnapshot
			}
			if _, exists := tickets[ticket.ChangeID]; exists {
				return nil, nil, 0, ErrBadSnapshot
			}
			ticketCopy := ticket
			tickets[ticket.ChangeID] = &ticketCopy
			ticketOrder = append(ticketOrder, ticket.ChangeID)
			if sequence := changeSequence(ticket.ChangeID); sequence > nextChangeID {
				nextChangeID = sequence
			}
		}

		for _, member := range members {
			if member.ChangeID == "" {
				continue
			}
			ticket, exists := tickets[member.ChangeID]
			if !exists || ticket.MemberID != member.MemberID {
				return nil, nil, 0, ErrBadSnapshot
			}
		}
		for _, ticket := range tickets {
			if ticket.Kind == ChangeKindInvite && ticket.State == ChangeStatePending {
				member := members[ticket.MemberID]
				if member.State != MemberStateInvited || member.ChangeID != ticket.ChangeID ||
					member.Role != ticket.ToRole {
					return nil, nil, 0, ErrBadSnapshot
				}
			}
		}
		if subscription.MemberCount != countActiveMembers(members) || countActiveAdmins(members) == 0 {
			return nil, nil, 0, ErrBadSnapshot
		}

		states[subscription.SubID] = &subscriptionState{
			subscription: subscription,
			members:      members,
			memberOrder:  memberOrder,
			tickets:      tickets,
			ticketOrder:  ticketOrder,
		}
		subscriptionOrder = append(subscriptionOrder, subscription.SubID)
	}
	return states, subscriptionOrder, nextChangeID, nil
}

// Restore replaces the membership service with a validated snapshot.
func (m *EventSubscriptionMembership) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot, err := decodeMembershipSnapshot(data)
	if err != nil {
		return err
	}
	subscriptions, order, nextChangeID, err := buildMembershipState(snapshot)
	if err != nil {
		return err
	}
	m.subscriptions = subscriptions
	m.subscriptionOrder = order
	m.nextChangeID = nextChangeID
	return nil
}
