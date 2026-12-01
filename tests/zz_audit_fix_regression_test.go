package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-04"
)

func auditFixSvc(t *testing.T, maxMembers int) *impl.EventSubscriptionMembership {
	t.Helper()
	svc := impl.NewEventSubscriptionMembership(impl.MembershipConfig{
		MaxMembers: maxMembers,
		ChangeTTL:  7 * 24 * time.Hour,
	})
	svc.SetNow(membershipBaseTime)
	return svc
}

func TestAuditFixCanPerformReturnsPermissionDeniedForRoleGap(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	addAcceptedMember(t, svc, "sub-1", "alice", "carol", impl.RoleEdit)

	cases := []struct {
		member string
		action string
		allow  bool
	}{
		{"alice", impl.ActionManageMembers, true},
		{"bob", impl.ActionReadSubscription, true},
		{"bob", impl.ActionEditFilter, false},
		{"bob", impl.ActionManageTarget, false},
		{"carol", impl.ActionEditFilter, true},
		{"carol", impl.ActionManageTarget, false},
	}
	for _, tc := range cases {
		allowed, err := svc.CanPerform("sub-1", tc.member, tc.action)
		if allowed != tc.allow {
			t.Fatalf("CanPerform(%s,%s) allowed=%v want %v", tc.member, tc.action, allowed, tc.allow)
		}
		if tc.allow {
			if err != nil {
				t.Fatalf("allowed CanPerform(%s,%s) error=%v", tc.member, tc.action, err)
			}
		} else if !errors.Is(err, impl.ErrPermissionDenied) {
			t.Fatalf("denied CanPerform(%s,%s) error=%v want ErrPermissionDenied", tc.member, tc.action, err)
		}
	}

	if _, err := svc.CanPerform("sub-1", "missing", impl.ActionReadSubscription); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("missing member error=%v want ErrNotMember", err)
	}
}

func TestAuditFixPendingInviteOccupiesMemberLimitAndDuplicate(t *testing.T) {
	svc := auditFixSvc(t, 2)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	mustInviteMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)

	if _, err := svc.InviteMember("sub-1", "alice", "carol", impl.RoleView); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("pending invite quota error=%v want ErrMemberLimit", err)
	}
	if _, err := svc.InviteMember("sub-1", "alice", "bob", impl.RoleEdit); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate pending invite error=%v want ErrMemberExists", err)
	}
	if members := svc.Members("sub-1"); len(members) != 2 {
		t.Fatalf("members=%d want 2 records", len(members))
	}
}

func TestAuditFixConcurrentDuplicateInviteCreatesOneTicket(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")

	const goroutines = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan error, goroutines)
	tickets := make(chan impl.ChangeTicket, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ticket, err := svc.InviteMember("sub-1", "alice", "dup", impl.RoleView)
			if err != nil {
				results <- err
				return
			}
			tickets <- ticket
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(tickets)

	successes := 0
	for err := range results {
		if !errors.Is(err, impl.ErrMemberExists) {
			t.Fatalf("concurrent duplicate invite error=%v want ErrMemberExists", err)
		}
	}
	firstID := ""
	for ticket := range tickets {
		successes++
		if firstID == "" {
			firstID = ticket.ChangeID
		} else if ticket.ChangeID != firstID {
			t.Fatalf("concurrent invites returned different tickets %q and %q", firstID, ticket.ChangeID)
		}
	}
	if successes != 1 {
		t.Fatalf("successful duplicate invites=%d want 1", successes)
	}
	stored, ok := svc.TicketState("sub-1", firstID)
	if !ok || stored.State != impl.ChangeStatePending {
		t.Fatalf("winning ticket=%+v ok=%v want pending", stored, ok)
	}
}

func TestAuditFixApplyAfterRemovalReturnsMemberNotFound(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)

	if _, err := svc.RemoveMember("sub-1", "alice", "bob"); err != nil {
		t.Fatalf("RemoveMember failed: %v", err)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("apply after removal error=%v want ErrMemberNotFound", err)
	}
	stored, _ := svc.TicketState("sub-1", ticket.ChangeID)
	if stored.State != impl.ChangeStateRejected {
		t.Fatalf("invalidated ticket state=%q want rejected", stored.State)
	}
	sub, _ := svc.SubscriptionState("sub-1")
	if sub.State != impl.SubStateOwned || sub.MemberCount != 1 {
		t.Fatalf("subscription=%+v want owned count 1", sub)
	}
}

func TestAuditFixLastAdminApplyBlockedUntilTransfer(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)
	addAcceptedMember(t, svc, "sub-1", "alice", "carol", impl.RoleManage)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "alice", impl.RoleView)

	if _, err := svc.RemoveMember("sub-1", "carol", "carol"); err != nil {
		t.Fatalf("remove second admin failed: %v", err)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrLastAdmin) {
		t.Fatalf("apply sole-admin demotion error=%v want ErrLastAdmin", err)
	}
	alice, _ := svc.MemberRole("sub-1", "alice")
	if alice.Role != impl.RoleManage {
		t.Fatalf("alice role=%q want manage after blocked apply", alice.Role)
	}

	if _, err := svc.TransferOwnership("sub-1", "alice", "bob"); err != nil {
		t.Fatalf("TransferOwnership failed: %v", err)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); err != nil {
		t.Fatalf("apply after transfer failed: %v", err)
	}
	alice, _ = svc.MemberRole("sub-1", "alice")
	bob, _ := svc.MemberRole("sub-1", "bob")
	if alice.Role != impl.RoleView || bob.Role != impl.RoleManage {
		t.Fatalf("roles after apply alice=%q bob=%q, want view/manage", alice.Role, bob.Role)
	}
}

func TestAuditFixTransferAndSelfRemoveRaceKeepsAdminFloor(t *testing.T) {
	for iteration := 0; iteration < 32; iteration++ {
		svc := auditFixSvc(t, 100)
		subID := fmt.Sprintf("sub-race-%d", iteration)
		mustCreateSubscription(t, svc, subID, "tenant", "alice")
		addAcceptedMember(t, svc, subID, "alice", "bob", impl.RoleEdit)

		start := make(chan struct{})
		var wg sync.WaitGroup
		transferErrs := make(chan error, 1)
		removeErrs := make(chan error, 1)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.TransferOwnership(subID, "alice", "bob")
			transferErrs <- err
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.RemoveMember(subID, "alice", "alice")
			removeErrs <- err
		}()
		close(start)
		wg.Wait()
		close(transferErrs)
		close(removeErrs)

		for err := range transferErrs {
			if err != nil {
				t.Fatalf("iteration %d transfer error=%v", iteration, err)
			}
		}
		removeErr := <-removeErrs
		if removeErr != nil && !errors.Is(removeErr, impl.ErrLastAdmin) && !errors.Is(removeErr, impl.ErrPermissionDenied) {
			t.Fatalf("iteration %d remove race error=%v want ErrLastAdmin or ErrPermissionDenied", iteration, removeErr)
		}

		members := svc.Members(subID)
		admins := 0
		active := 0
		for _, member := range members {
			if member.State == impl.MemberStateActive {
				active++
				if member.Role == impl.RoleManage {
					admins++
				}
			}
		}
		if active != 2 || admins != 1 {
			t.Fatalf("iteration %d final active=%d admins=%d want 2/1; members=%+v", iteration, active, admins, members)
		}
	}
}

func TestAuditFixSnapshotPreservesDeliveredCountAndAllTickets(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	roleTicket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)
	inviteTicket := mustInviteMember(t, svc, "sub-1", "alice", "carol", impl.RoleManage)

	payload, err := svc.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatalf("snapshot JSON invalid: %v", err)
	}
	subscriptions := document["subscriptions"].([]any)
	first := subscriptions[0].(map[string]any)
	subscription := first["subscription"].(map[string]any)
	subscription["DeliveredCount"] = float64(42)
	modified, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal modified snapshot: %v", err)
	}

	restored := auditFixSvc(t, 100)
	if err := restored.Restore(modified); err != nil {
		t.Fatalf("Restore modified snapshot failed: %v", err)
	}
	sub, ok := restored.SubscriptionState("sub-1")
	if !ok || sub.DeliveredCount != 42 {
		t.Fatalf("restored delivered=%+v ok=%v want DeliveredCount 42", sub, ok)
	}
	if stored, ok := restored.TicketState("sub-1", roleTicket.ChangeID); !ok || stored.State != impl.ChangeStatePending {
		t.Fatalf("role ticket not preserved pending: %+v/%v", stored, ok)
	}
	if stored, ok := restored.TicketState("sub-1", inviteTicket.ChangeID); !ok || stored.Kind != impl.ChangeKindInvite {
		t.Fatalf("invite ticket not preserved: %+v/%v", stored, ok)
	}
	if _, err := restored.ApplyChange("sub-1", roleTicket.ChangeID); err != nil {
		t.Fatalf("apply restored role ticket failed: %v", err)
	}
	if err := restored.Restore([]byte(`{"format_version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid snapshot error=%v want ErrBadSnapshot", err)
	}
	bob, _ := restored.MemberRole("sub-1", "bob")
	if bob.Role != impl.RoleEdit {
		t.Fatalf("bad restore changed bob role to %q want edit", bob.Role)
	}
}

func TestAuditFixHardMemberLimitAt100(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	for i := 1; i <= 99; i++ {
		invitee := fmt.Sprintf("user-%03d", i)
		mustInviteMember(t, svc, "sub-1", "alice", invitee, impl.RoleView)
	}
	if _, err := svc.InviteMember("sub-1", "alice", "user-over-limit", impl.RoleView); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("101st invite error=%v want ErrMemberLimit", err)
	}
	if members := svc.Members("sub-1"); len(members) != 100 {
		t.Fatalf("member records=%d want 100", len(members))
	}
}

func TestAuditFixExpiryBoundaryAndCleanupOnce(t *testing.T) {
	svc := auditFixSvc(t, 100)
	mustCreateSubscription(t, svc, "sub-1", "tenant-1", "alice")
	addAcceptedMember(t, svc, "sub-1", "alice", "bob", impl.RoleView)
	ticket := mustSubmitChange(t, svc, "sub-1", "alice", "bob", impl.RoleEdit)
	deadline := ticket.ExpiresAt
	svc.SetNow(deadline)

	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeExpired) {
		t.Fatalf("apply at deadline error=%v want ErrChangeExpired", err)
	}
	bob, _ := svc.MemberRole("sub-1", "bob")
	if bob.Role != impl.RoleView {
		t.Fatalf("role=%q want view after boundary expiry", bob.Role)
	}
	count, err := svc.ExpireChanges(deadline)
	if err != nil || count != 1 {
		t.Fatalf("ExpireChanges at deadline count=%d err=%v want 1/nil", count, err)
	}
	count, err = svc.ExpireChanges(deadline.Add(time.Hour))
	if err != nil || count != 0 {
		t.Fatalf("second ExpireChanges count=%d err=%v want 0/nil", count, err)
	}
	if _, err := svc.ApplyChange("sub-1", ticket.ChangeID); !errors.Is(err, impl.ErrChangeNotPending) {
		t.Fatalf("apply expired-cleaned ticket error=%v want ErrChangeNotPending", err)
	}
}
