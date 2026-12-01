package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-04"
)

var membershipBaseTime = time.Date(2026, 5, 11, 9, 30, 0, 0, time.UTC)

func newMembership() *impl.EventSubscriptionMembership {
	return impl.NewEventSubscriptionMembership(impl.MembershipConfig{
		MaxMembers: 100,
		ChangeTTL:  7 * 24 * time.Hour,
	})
}

func newSmallMembership(max int) *impl.EventSubscriptionMembership {
	return impl.NewEventSubscriptionMembership(impl.MembershipConfig{
		MaxMembers: max,
		ChangeTTL:  7 * 24 * time.Hour,
	})
}

func mustCreateSubscription(t *testing.T, svc *impl.EventSubscriptionMembership, subID, tenantID, ownerID string) impl.Subscription {
	t.Helper()
	sub, err := svc.CreateSubscription(subID, tenantID, ownerID)
	if err != nil {
		t.Fatalf("CreateSubscription(%q,%q,%q) failed: %v", subID, tenantID, ownerID, err)
	}
	return sub
}

func mustInviteMember(t *testing.T, svc *impl.EventSubscriptionMembership, subID, actorID, inviteeID, role string) impl.ChangeTicket {
	t.Helper()
	ticket, err := svc.InviteMember(subID, actorID, inviteeID, role)
	if err != nil {
		t.Fatalf("InviteMember(%q,%q,%q,%q) failed: %v", subID, actorID, inviteeID, role, err)
	}
	return ticket
}

func mustAcceptInvite(t *testing.T, svc *impl.EventSubscriptionMembership, subID, changeID string) impl.Member {
	t.Helper()
	member, err := svc.AcceptInvite(subID, changeID)
	if err != nil {
		t.Fatalf("AcceptInvite(%q,%q) failed: %v", subID, changeID, err)
	}
	return member
}

func mustSubmitChange(t *testing.T, svc *impl.EventSubscriptionMembership, subID, actorID, memberID, role string) impl.ChangeTicket {
	t.Helper()
	ticket, err := svc.SubmitChange(subID, actorID, memberID, role)
	if err != nil {
		t.Fatalf("SubmitChange(%q,%q,%q,%q) failed: %v", subID, actorID, memberID, role, err)
	}
	return ticket
}

func addAcceptedMember(t *testing.T, svc *impl.EventSubscriptionMembership, subID, actorID, memberID, role string) impl.ChangeTicket {
	t.Helper()
	ticket := mustInviteMember(t, svc, subID, actorID, memberID, role)
	mustAcceptInvite(t, svc, subID, ticket.ChangeID)
	return ticket
}

func TestCreateSubscriptionOwnerIsAdministrator(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)

	sub := mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	if sub.State != impl.SubStateOwned || sub.OwnerID != "alice" || sub.MemberCount != 1 {
		t.Fatalf("subscription = %+v, want owned alice count 1", sub)
	}
	if !sub.CreatedAt.Equal(membershipBaseTime) {
		t.Fatalf("created at = %v, want %v", sub.CreatedAt, membershipBaseTime)
	}
	member, ok := svc.MemberRole("sub-1", "alice")
	if !ok || member.Role != impl.RoleManage || member.State != impl.MemberStateActive {
		t.Fatalf("owner member = %+v/%v, want active manage", member, ok)
	}
	if _, err := svc.CreateSubscription("sub-1", "tenant-2", "bob"); !errors.Is(err, impl.ErrSubscriptionExists) {
		t.Fatalf("duplicate subscription error = %v, want ErrSubscriptionExists", err)
	}
	if _, err := svc.CreateSubscription(" ", "tenant-2", "bob"); !errors.Is(err, impl.ErrInvalidSubscription) {
		t.Fatalf("blank subscription error = %v, want ErrInvalidSubscription", err)
	}
	if _, err := svc.CreateSubscription("sub-2", "tenant-2", "  "); !errors.Is(err, impl.ErrInvalidSubscription) {
		t.Fatalf("blank owner error = %v, want ErrInvalidSubscription", err)
	}
}

func TestInviteMemberRequiresManage(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")

	ticket := mustInviteMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	if ticket.State != impl.ChangeStatePending || ticket.Kind != impl.ChangeKindInvite {
		t.Fatalf("invite ticket = %+v, want pending invite", ticket)
	}
	if ticket.ToRole != impl.RoleView || ticket.ActorID != "alice" {
		t.Fatalf("invite ticket role/actor = %q/%q, want view/alice", ticket.ToRole, ticket.ActorID)
	}
	if !ticket.ExpiresAt.Equal(membershipBaseTime.Add(7 * 24 * time.Hour)) {
		t.Fatalf("invite expiry = %v, want %v", ticket.ExpiresAt, membershipBaseTime.Add(7*24*time.Hour))
	}
	sub, _ := svc.CreateSubscription("sub-1", "tenant-1", "alice")
	_ = sub
	if _, err := svc.InviteMember("sub-1", "alice", "bob", "owner"); !errors.Is(err, impl.ErrInvalidRole) {
		t.Fatalf("invalid role error = %v, want ErrInvalidRole", err)
	}
	if _, err := svc.InviteMember("sub-1", "alice", "  ", impl.RoleView); !errors.Is(err, impl.ErrInvalidMemberID) {
		t.Fatalf("blank invitee error = %v, want ErrInvalidMemberID", err)
	}
	addAcceptedMember(t, svc, "sub-1", "alice", "carol", impl.RoleView)
	if _, err := svc.InviteMember("sub-1", "carol", "dave", impl.RoleView); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("view member invite error = %v, want ErrPermissionDenied", err)
	}
}

func TestAcceptInviteActivatesMember(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	ticket := mustInviteMember(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	sub, ok := svc.SubscriptionState("sub-1")
	if !ok || sub.State != impl.SubStateChangePending {
		t.Fatalf("subscription before accept = %+v/%v, want change_pending", sub, ok)
	}
	member := mustAcceptInvite(t, svc, "sub-1", ticket.ChangeID)
	if member.State != impl.MemberStateActive || member.Role != impl.RoleEdit {
		t.Fatalf("accepted member = %+v, want active edit", member)
	}
	if !member.JoinedAt.Equal(membershipBaseTime) {
		t.Fatalf("joined at = %v, want %v", member.JoinedAt, membershipBaseTime)
	}
	stored, ok := svc.MemberRole("sub-1", "bob")
	if !ok || stored.State != impl.MemberStateActive || stored.ChangeID != ticket.ChangeID {
		t.Fatalf("stored member = %+v/%v, want active with ticket %q", stored, ok, ticket.ChangeID)
	}
	sub, _ = svc.SubscriptionState("sub-1")
	if sub.MemberCount != 2 || sub.State != impl.SubStateOwned {
		t.Fatalf("subscription after accept = %+v, want owned count 2", sub)
	}
	if _, err := svc.AcceptInvite("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeNotPending) {
		t.Fatalf("duplicate accept error = %v, want ErrChangeNotPending", err)
	}
}

func TestMemberLimitEnforced(t *testing.T) {
	svc := newSmallMembership(2)
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)

	if _, err := svc.InviteMember("sub-1", "alice", "carol", impl.RoleView); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("over-limit invite error = %v, want ErrMemberLimit", err)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.MemberCount != 2 {
		t.Fatalf("member count after rejected invite = %d, want 2", sub.MemberCount)
	}
}

func TestSubmitChangeAppliesRole(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)

	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)
	if ticket.State != impl.ChangeStatePending || ticket.Kind != impl.ChangeKindRole {
		t.Fatalf("change ticket = %+v, want pending role change", ticket)
	}
	if ticket.FromRole != impl.RoleView || ticket.ToRole != impl.RoleEdit {
		t.Fatalf("role transition = %q->%q, want view->edit", ticket.FromRole, ticket.ToRole)
	}
	member, _ := svc.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleView {
		t.Fatalf("role before apply = %q, want view", member.Role)
	}
	applied, err := svc.ApplyChange("sub-1", ticket.ChangeID)
	if err != nil {
		t.Fatalf("ApplyChange failed: %v", err)
	}
	if applied.State != impl.ChangeStateApplied {
		t.Fatalf("applied ticket state = %q, want applied", applied.State)
	}
	member, _ = svc.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleEdit {
		t.Fatalf("role after apply = %q, want edit", member.Role)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.State != impl.SubStateOwned {
		t.Fatalf("subscription state after apply = %q, want owned", sub.State)
	}
	if _, err := svc.SubmitChange("sub-1", "bob", "alice", impl.RoleView); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("edit member change error = %v, want ErrPermissionDenied", err)
	}
}

func TestLastAdminDemotionRejected(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")

	if _, err := svc.SubmitChange("sub-1", "alice", "alice", impl.RoleEdit); !errors.Is(err, impl.ErrLastAdmin) {
		t.Fatalf("self demotion error = %v, want ErrLastAdmin", err)
	}
	member, _ := svc.MemberRole("sub-1", "alice")
	if member.Role != impl.RoleManage {
		t.Fatalf("owner role after rejected demotion = %q, want manage", member.Role)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.MemberCount != 1 || sub.State != impl.SubStateOwned {
		t.Fatalf("subscription after rejected demotion = %+v, want owned count 1", sub)
	}
}

func TestApplyChangeRejectsExpired(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	svc.SetNow(membershipBaseTime.Add(8 * 24 * time.Hour))
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeExpired) {
		t.Fatalf("expired apply error = %v, want ErrChangeExpired", err)
	}
	member, _ := svc.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleView {
		t.Fatalf("role after expired apply = %q, want view", member.Role)
	}
}

func TestExpireChangesWithdrawsPending(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	svc.SetNow(membershipBaseTime.Add(8 * 24 * time.Hour))
	expired, err := svc.ExpireChanges(membershipBaseTime.Add(8 * 24 * time.Hour))
	if err != nil {
		t.Fatalf("ExpireChanges failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired count = %d, want 1", expired)
	}
	stored, ok := svc.TicketState("sub-1", ticket.ChangeID)
	if !ok || stored.State != impl.ChangeStateExpired {
		t.Fatalf("stored ticket = %+v/%v, want expired", stored, ok)
	}
	member, _ := svc.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleView {
		t.Fatalf("role after expiry = %q, want view", member.Role)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeNotPending) {
		t.Fatalf("apply expired ticket error = %v, want ErrChangeNotPending", err)
	}
}

func TestWithdrawChangeKeepsRole(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	withdrawn, err := svc.WithdrawChange("sub-1", ticket.ChangeID)
	if err != nil {
		t.Fatalf("WithdrawChange failed: %v", err)
	}
	if withdrawn.State != impl.ChangeStateWithdrawn {
		t.Fatalf("withdrawn state = %q, want withdrawn", withdrawn.State)
	}
	member, _ := svc.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleView {
		t.Fatalf("role after withdraw = %q, want view", member.Role)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeNotPending) {
		t.Fatalf("apply withdrawn ticket error = %v, want ErrChangeNotPending", err)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.State != impl.SubStateOwned {
		t.Fatalf("subscription state after withdraw = %q, want owned", sub.State)
	}
}

func TestRemoveMemberRevokesAccess(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	removed, err := svc.RemoveMember("sub-1", "alice", "bob")
	if err != nil {
		t.Fatalf("RemoveMember failed: %v", err)
	}
	if removed.State != impl.MemberStateRemoved {
		t.Fatalf("removed member state = %q, want removed", removed.State)
	}
	if allowed, err := svc.CanPerform("sub-1", "bob", impl.ActionEditFilter); allowed || !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("removed member edit = %v/%v, want false ErrNotMember", allowed, err)
	}
	if _, err := svc.SubmitChange("sub-1", "bob", "alice", impl.RoleView); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("removed member change error = %v, want ErrNotMember", err)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.MemberCount != 1 {
		t.Fatalf("member count after removal = %d, want 1", sub.MemberCount)
	}
}

func TestRemoveLastAdministratorRejected(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")

	if _, err := svc.RemoveMember("sub-1", "alice", "alice"); !errors.Is(err, impl.ErrLastAdmin) {
		t.Fatalf("last admin removal error = %v, want ErrLastAdmin", err)
	}
	member, _ := svc.MemberRole("sub-1", "alice")
	if member.State != impl.MemberStateActive || member.Role != impl.RoleManage {
		t.Fatalf("owner after rejected removal = %+v, want active manage", member)
	}
	if allowed, err := svc.CanPerform("sub-1", "alice", impl.ActionManageMembers); err != nil || !allowed {
		t.Fatalf("owner manage_members = %v/%v, want true nil", allowed, err)
	}
}

func TestTransferOwnershipDemotesOldOwner(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	transferred, err := svc.TransferOwnership("sub-1", "alice", "bob")
	if err != nil {
		t.Fatalf("TransferOwnership failed: %v", err)
	}
	if transferred.MemberID != "bob" || transferred.Role != impl.RoleManage {
		t.Fatalf("new owner = %+v, want bob manage", transferred)
	}
	oldOwner, _ := svc.MemberRole("sub-1", "alice")
	if oldOwner.Role != impl.RoleEdit {
		t.Fatalf("old owner role = %q, want edit", oldOwner.Role)
	}
	if allowed, err := svc.CanPerform("sub-1", "bob", impl.ActionManageTarget); err != nil || !allowed {
		t.Fatalf("new owner manage_target = %v/%v, want true nil", allowed, err)
	}
	if allowed, err := svc.CanPerform("sub-1", "alice", impl.ActionManageTarget); allowed || !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("old owner manage_target = %v/%v, want false ErrPermissionDenied", allowed, err)
	}
	if allowed, err := svc.CanPerform("sub-1", "alice", impl.ActionEditFilter); err != nil || !allowed {
		t.Fatalf("old owner edit_filter = %v/%v, want true nil", allowed, err)
	}
}

func TestCanPerformRoleMatrix(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	addAcceptedMember(t, svc, "sub-1", "alice", "carol", impl.RoleEdit)
	addAcceptedMember(t, svc, "sub-1", "alice", "dave", impl.RoleManage)

	cases := []struct {
		member  string
		action  string
		allowed bool
	}{
		{"bob", impl.ActionReadSubscription, true},
		{"bob", impl.ActionEditFilter, false},
		{"bob", impl.ActionManageTarget, false},
		{"bob", impl.ActionManageMembers, false},
		{"carol", impl.ActionReadSubscription, true},
		{"carol", impl.ActionEditFilter, true},
		{"carol", impl.ActionManageTarget, false},
		{"carol", impl.ActionManageMembers, false},
		{"dave", impl.ActionEditFilter, true},
		{"dave", impl.ActionManageTarget, true},
		{"dave", impl.ActionManageMembers, true},
	}
	for _, tc := range cases {
		allowed, err := svc.CanPerform("sub-1", tc.member, tc.action)
		if allowed != tc.allowed {
			t.Fatalf("CanPerform(%s,%s) = %v, want %v", tc.member, tc.action, allowed, tc.allowed)
		}
		if tc.allowed {
			if err != nil {
				t.Fatalf("CanPerform(%s,%s) allowed but returned error: %v", tc.member, tc.action, err)
			}
		} else if !errors.Is(err, impl.ErrPermissionDenied) {
			t.Fatalf("CanPerform(%s,%s) error = %v, want ErrPermissionDenied", tc.member, tc.action, err)
		}
	}
	if allowed, err := svc.CanPerform("sub-1", "nobody", impl.ActionReadSubscription); allowed || !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("unknown member = %v/%v, want false ErrNotMember", allowed, err)
	}
}

func TestRoleDemotionLimitsFutureChanges(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "dave", impl.RoleManage)

	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "dave", impl.RoleView)
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); err != nil {
		t.Fatalf("ApplyChange failed: %v", err)
	}
	member, _ := svc.MemberRole("sub-1", "dave")
	if member.Role != impl.RoleView {
		t.Fatalf("demoted role = %q, want view", member.Role)
	}
	if allowed, err := svc.CanPerform("sub-1", "dave", impl.ActionManageTarget); allowed || !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("demoted manage_target = %v/%v, want false ErrPermissionDenied", allowed, err)
	}
	if allowed, err := svc.CanPerform("sub-1", "dave", impl.ActionReadSubscription); err != nil || !allowed {
		t.Fatalf("demoted read = %v/%v, want true nil", allowed, err)
	}
}

func TestSnapshotRestoreKeepsPendingChange(t *testing.T) {
	svc := newMembership()
	svc.SetNow(membershipBaseTime)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	payload, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMembership()
	restored.SetNow(membershipBaseTime)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.TicketState("sub-1", ticket.ChangeID)
	if !ok || stored.State != impl.ChangeStatePending {
		t.Fatalf("restored ticket = %+v/%v, want pending", stored, ok)
	}
	member, _ := restored.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleView {
		t.Fatalf("restored role = %q, want view", member.Role)
	}
	if _, err := restored.ApplyChange("sub-1", ticket.ChangeID); err != nil {
		t.Fatalf("ApplyChange after restore failed: %v", err)
	}
	member, _ = restored.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleEdit {
		t.Fatalf("role after restored apply = %q, want edit", member.Role)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	member, _ = restored.MemberRole("sub-1", "bob")
	if member.Role != impl.RoleEdit {
		t.Fatalf("role after bad restore = %q, want edit", member.Role)
	}
}
