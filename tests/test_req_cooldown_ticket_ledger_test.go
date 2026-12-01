package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-07"
)

var ticketBase = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

func newTicketLedger() *impl.ReqCooldownTicketLedger {
	return impl.NewReqCooldownTicketLedger(impl.TicketConfig{
		Cooldown:    2 * time.Second,
		TicketTTL:   30 * time.Second,
		MaxCooldown: time.Minute,
		MaxTickets:  4,
	})
}

func issueTicket(t *testing.T, l *impl.ReqCooldownTicketLedger, id, tenant, route, reason string) impl.CooldownTicket {
	t.Helper()
	ticket, err := l.IssueTicket(impl.TicketSpec{TicketID: id, TenantID: tenant, RouteID: route, Reason: reason})
	if err != nil {
		t.Fatalf("IssueTicket(%q) failed: %v", id, err)
	}
	if ticket.TicketID != id {
		t.Fatalf("IssueTicket(%q).TicketID = %q", id, ticket.TicketID)
	}
	return ticket
}

func ticketAttempt(id, tenant, route, reason string) impl.RedemptionAttempt {
	return impl.RedemptionAttempt{AttemptID: id, TenantID: tenant, RouteID: route, Reason: reason}
}

func succeededRedemptions(records []impl.RedemptionRecord) int {
	count := 0
	for _, record := range records {
		if record.State == impl.RedemptionStateSucceeded {
			count++
		}
	}
	return count
}

func TestIssueTicketEntersCooling(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)

	ticket, err := l.IssueTicket(impl.TicketSpec{
		TicketID: "t-1",
		TenantID: "tenant-a",
		RouteID:  "route-x",
		Reason:   "rate_limited",
	})
	if err != nil {
		t.Fatalf("IssueTicket failed: %v", err)
	}
	if ticket.State != impl.TicketStateCooling {
		t.Fatalf("new ticket state = %q, want %q", ticket.State, impl.TicketStateCooling)
	}
	if ticket.Generation != 1 {
		t.Fatalf("new ticket generation = %d, want 1", ticket.Generation)
	}
	if !ticket.IssuedAt.Equal(ticketBase) {
		t.Fatalf("issued at = %v, want %v", ticket.IssuedAt, ticketBase)
	}
	wantCooldownEnd := ticketBase.Add(2 * time.Second)
	if !ticket.CooldownEndsAt.Equal(wantCooldownEnd) {
		t.Fatalf("cooldown end = %v, want %v", ticket.CooldownEndsAt, wantCooldownEnd)
	}
	wantExpiry := ticketBase.Add(30 * time.Second)
	if !ticket.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("ticket expiry = %v, want %v", ticket.ExpiresAt, wantExpiry)
	}
	if got := l.Count(); got != 1 {
		t.Fatalf("Count = %d, want 1", got)
	}
}

func TestIssueTicketValidation(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)

	cases := []struct {
		name string
		spec impl.TicketSpec
		want error
	}{
		{
			name: "blank ticket id",
			spec: impl.TicketSpec{TenantID: "tenant-a", RouteID: "route-x", Reason: "rate_limited"},
			want: impl.ErrInvalidTicketID,
		},
		{
			name: "blank tenant",
			spec: impl.TicketSpec{TicketID: "t-1", RouteID: "route-x", Reason: "rate_limited"},
			want: impl.ErrInvalidTicketScope,
		},
		{
			name: "blank route",
			spec: impl.TicketSpec{TicketID: "t-1", TenantID: "tenant-a", Reason: "rate_limited"},
			want: impl.ErrInvalidTicketScope,
		},
		{
			name: "blank reason",
			spec: impl.TicketSpec{TicketID: "t-1", TenantID: "tenant-a", RouteID: "route-x"},
			want: impl.ErrInvalidTicketScope,
		},
	}
	for _, tc := range cases {
		if _, err := l.IssueTicket(tc.spec); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}

	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	if _, err := l.IssueTicket(impl.TicketSpec{
		TicketID: "t-1",
		TenantID: "tenant-a",
		RouteID:  "route-x",
		Reason:   "rate_limited",
	}); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate issue error = %v, want ErrTicketExists", err)
	}
}

func TestIssueTicketEnforcesConfigAndCapacity(t *testing.T) {
	noCooldown := impl.NewReqCooldownTicketLedger(impl.TicketConfig{
		Cooldown:    0,
		TicketTTL:   30 * time.Second,
		MaxCooldown: time.Minute,
		MaxTickets:  4,
	})
	noCooldown.SetNow(ticketBase)
	if _, err := noCooldown.IssueTicket(impl.TicketSpec{
		TicketID: "t-1",
		TenantID: "tenant-a",
		RouteID:  "route-x",
		Reason:   "rate_limited",
	}); !errors.Is(err, impl.ErrInvalidCooldown) {
		t.Fatalf("zero cooldown issue error = %v, want ErrInvalidCooldown", err)
	}

	overCooldown := impl.NewReqCooldownTicketLedger(impl.TicketConfig{
		Cooldown:    2 * time.Minute,
		TicketTTL:   30 * time.Second,
		MaxCooldown: time.Minute,
		MaxTickets:  4,
	})
	overCooldown.SetNow(ticketBase)
	if _, err := overCooldown.IssueTicket(impl.TicketSpec{
		TicketID: "t-1",
		TenantID: "tenant-a",
		RouteID:  "route-x",
		Reason:   "rate_limited",
	}); !errors.Is(err, impl.ErrInvalidCooldown) {
		t.Fatalf("oversized cooldown issue error = %v, want ErrInvalidCooldown", err)
	}

	small := impl.NewReqCooldownTicketLedger(impl.TicketConfig{
		Cooldown:    2 * time.Second,
		TicketTTL:   30 * time.Second,
		MaxCooldown: time.Minute,
		MaxTickets:  1,
	})
	small.SetNow(ticketBase)
	issueTicket(t, small, "t-1", "tenant-a", "route-x", "rate_limited")
	if _, err := small.IssueTicket(impl.TicketSpec{
		TicketID: "t-2",
		TenantID: "tenant-a",
		RouteID:  "route-x",
		Reason:   "rate_limited",
	}); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("over capacity issue error = %v, want ErrTicketLimit", err)
	}
}

func TestInspectTicketBeforeCooldown(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")

	l.SetNow(ticketBase.Add(time.Second))
	ticket, err := l.InspectTicket("t-1")
	if err != nil {
		t.Fatalf("InspectTicket failed: %v", err)
	}
	if ticket.State != impl.TicketStateCooling {
		t.Fatalf("inspected state = %q, want %q", ticket.State, impl.TicketStateCooling)
	}
	if !ticket.CooldownEndsAt.Equal(ticketBase.Add(2 * time.Second)) {
		t.Fatalf("inspected cooldown end = %v", ticket.CooldownEndsAt)
	}
	if _, err := l.InspectTicket("t-missing"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("inspect unknown error = %v, want ErrTicketNotFound", err)
	}
}

func TestInspectTicketAfterCooldownReportsRedeemable(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")

	l.SetNow(ticketBase.Add(3 * time.Second))
	ticket, err := l.InspectTicket("t-1")
	if err != nil {
		t.Fatalf("InspectTicket failed: %v", err)
	}
	if ticket.State != impl.TicketStateRedeemable {
		t.Fatalf("inspected state = %q, want %q", ticket.State, impl.TicketStateRedeemable)
	}
	if !ticket.RedeemedAt.IsZero() {
		t.Fatalf("inspected redeemed at = %v, want zero", ticket.RedeemedAt)
	}
}

func TestRedeemBeforeCooldownRejected(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")

	l.SetNow(ticketBase.Add(time.Second))
	record, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited"))
	if !errors.Is(err, impl.ErrCoolingDown) {
		t.Fatalf("early redeem error = %v, want ErrCoolingDown", err)
	}
	if record.State == impl.RedemptionStateSucceeded {
		t.Fatalf("early redeem state = %q, want non-success", record.State)
	}
	ticket, ok := l.TicketState("t-1")
	if !ok {
		t.Fatal("TicketState(t-1) not found after rejected redeem")
	}
	if ticket.State == impl.TicketStateRedeemed {
		t.Fatalf("ticket state = %q after early redeem, want not redeemed", ticket.State)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 0 {
		t.Fatalf("succeeded redemptions = %d, want 0", got)
	}
}

func TestRedeemScopeMismatchReportsField(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))

	record, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-b", "route-x", "rate_limited"))
	if !errors.Is(err, impl.ErrScopeMismatch) {
		t.Fatalf("tenant mismatch error = %v, want ErrScopeMismatch", err)
	}
	if record.MismatchField != impl.MismatchTenant {
		t.Fatalf("tenant mismatch field = %q, want %q", record.MismatchField, impl.MismatchTenant)
	}

	record, err = l.Redeem("t-1", ticketAttempt("a-2", "tenant-a", "route-y", "rate_limited"))
	if !errors.Is(err, impl.ErrScopeMismatch) {
		t.Fatalf("route mismatch error = %v, want ErrScopeMismatch", err)
	}
	if record.MismatchField != impl.MismatchRoute {
		t.Fatalf("route mismatch field = %q, want %q", record.MismatchField, impl.MismatchRoute)
	}

	record, err = l.Redeem("t-1", ticketAttempt("a-3", "tenant-a", "route-x", "quota_exceeded"))
	if !errors.Is(err, impl.ErrScopeMismatch) {
		t.Fatalf("reason mismatch error = %v, want ErrScopeMismatch", err)
	}
	if record.MismatchField != impl.MismatchReason {
		t.Fatalf("reason mismatch field = %q, want %q", record.MismatchField, impl.MismatchReason)
	}

	ticket, ok := l.TicketState("t-1")
	if !ok || ticket.State == impl.TicketStateRedeemed {
		t.Fatalf("ticket after scope mismatches = %+v, want not redeemed", ticket)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 0 {
		t.Fatalf("succeeded redemptions after mismatches = %d, want 0", got)
	}
}

func TestRedeemSucceedsOnlyOnce(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))

	record, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited"))
	if err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if record.State != impl.RedemptionStateSucceeded {
		t.Fatalf("redemption state = %q, want %q", record.State, impl.RedemptionStateSucceeded)
	}
	if !record.At.Equal(ticketBase.Add(3 * time.Second)) {
		t.Fatalf("redemption at = %v, want %v", record.At, ticketBase.Add(3*time.Second))
	}
	ticket, ok := l.TicketState("t-1")
	if !ok {
		t.Fatal("TicketState(t-1) not found")
	}
	if ticket.State != impl.TicketStateRedeemed {
		t.Fatalf("ticket state = %q, want %q", ticket.State, impl.TicketStateRedeemed)
	}
	if !ticket.RedeemedAt.Equal(ticketBase.Add(3 * time.Second)) {
		t.Fatalf("ticket redeemed at = %v", ticket.RedeemedAt)
	}

	second, err := l.Redeem("t-1", ticketAttempt("a-2", "tenant-a", "route-x", "rate_limited"))
	if !errors.Is(err, impl.ErrTicketRedeemed) {
		t.Fatalf("second redeem error = %v, want ErrTicketRedeemed", err)
	}
	if second.State == impl.RedemptionStateSucceeded {
		t.Fatalf("second redemption state = %q, want non-success", second.State)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 1 {
		t.Fatalf("succeeded redemptions = %d, want 1", got)
	}
}

func TestConcurrentRedeemSingleWinner(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, attemptID := range []string{"a-1", "a-2"} {
		wg.Add(1)
		go func(attemptID string) {
			defer wg.Done()
			_, err := l.Redeem("t-1", ticketAttempt(attemptID, "tenant-a", "route-x", "rate_limited"))
			results <- err
		}(attemptID)
	}
	wg.Wait()
	close(results)

	successes := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrTicketRedeemed):
			rejected++
		default:
			t.Fatalf("unexpected concurrent redeem error: %v", err)
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("concurrent redeem successes=%d rejected=%d, want 1 and 1", successes, rejected)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 1 {
		t.Fatalf("succeeded redemptions = %d, want 1", got)
	}
}

func TestRevokeGenerationInvalidatesUnredeemed(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	issueTicket(t, l, "t-2", "tenant-a", "route-y", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))
	if _, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited")); err != nil {
		t.Fatalf("redeem t-1 failed: %v", err)
	}

	revoked, err := l.RevokeGeneration(1)
	if err != nil {
		t.Fatalf("RevokeGeneration failed: %v", err)
	}
	if revoked != 1 {
		t.Fatalf("revoked count = %d, want 1", revoked)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("generation after revoke = %d, want 2", got)
	}
	ticket, ok := l.TicketState("t-2")
	if !ok || ticket.State != impl.TicketStateRevoked {
		t.Fatalf("t-2 = %+v, want revoked", ticket)
	}
	if _, err := l.Redeem("t-2", ticketAttempt("a-2", "tenant-a", "route-y", "rate_limited")); !errors.Is(err, impl.ErrTicketRevoked) {
		t.Fatalf("redeem revoked ticket error = %v, want ErrTicketRevoked", err)
	}
	used, ok := l.TicketState("t-1")
	if !ok || used.State != impl.TicketStateRedeemed {
		t.Fatalf("t-1 = %+v, want redeemed", used)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 1 {
		t.Fatalf("t-1 succeeded redemptions = %d, want 1", got)
	}

	fresh := issueTicket(t, l, "t-3", "tenant-a", "route-z", "rate_limited")
	if fresh.Generation != 2 {
		t.Fatalf("ticket after revoke generation = %d, want 2", fresh.Generation)
	}
}

func TestRevokeGenerationUnknownAndRepeat(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)

	revoked, err := l.RevokeGeneration(1)
	if err != nil {
		t.Fatalf("revoke current generation failed: %v", err)
	}
	if revoked != 0 {
		t.Fatalf("empty generation revoked count = %d, want 0", revoked)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("generation after revoke = %d, want 2", got)
	}

	again, err := l.RevokeGeneration(1)
	if err != nil {
		t.Fatalf("repeat revoke of old generation failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat revoke count = %d, want 0", again)
	}
	if _, err := l.RevokeGeneration(3); !errors.Is(err, impl.ErrUnknownGeneration) {
		t.Fatalf("future generation revoke error = %v, want ErrUnknownGeneration", err)
	}
}

func TestExpireDueMarksOnlyPastLifetime(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(20 * time.Second))
	issueTicket(t, l, "t-2", "tenant-a", "route-y", "rate_limited")

	l.SetNow(ticketBase.Add(31 * time.Second))
	expired, err := l.ExpireDue(ticketBase.Add(31 * time.Second))
	if err != nil {
		t.Fatalf("ExpireDue failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired count = %d, want 1", expired)
	}
	first, ok := l.TicketState("t-1")
	if !ok || first.State != impl.TicketStateExpired {
		t.Fatalf("t-1 = %+v, want expired", first)
	}
	second, ok := l.TicketState("t-2")
	if !ok {
		t.Fatal("TicketState(t-2) not found")
	}
	if second.State == impl.TicketStateExpired {
		t.Fatalf("t-2 state = %q, want not expired", second.State)
	}
	if _, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited")); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("redeem expired ticket error = %v, want ErrTicketExpired", err)
	}
	again, err := l.ExpireDue(ticketBase.Add(31 * time.Second))
	if err != nil {
		t.Fatalf("repeat ExpireDue failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat expired count = %d, want 0", again)
	}
}

func TestRedeemedTicketSurvivesExpiry(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))
	if _, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited")); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}

	l.SetNow(ticketBase.Add(40 * time.Second))
	expired, err := l.ExpireDue(ticketBase.Add(40 * time.Second))
	if err != nil {
		t.Fatalf("ExpireDue failed: %v", err)
	}
	if expired != 0 {
		t.Fatalf("expired count = %d, want 0", expired)
	}
	ticket, ok := l.TicketState("t-1")
	if !ok || ticket.State != impl.TicketStateRedeemed {
		t.Fatalf("ticket = %+v, want redeemed", ticket)
	}
	if got := succeededRedemptions(l.Redemptions("t-1")); got != 1 {
		t.Fatalf("succeeded redemptions = %d, want 1", got)
	}
}

func TestExportRestorePreservesLedger(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")
	l.SetNow(ticketBase.Add(3 * time.Second))
	if _, err := l.Redeem("t-1", ticketAttempt("a-1", "tenant-a", "route-x", "rate_limited")); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}

	data, err := l.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newTicketLedger()
	restored.SetNow(ticketBase.Add(3 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	ticket, ok := restored.TicketState("t-1")
	if !ok || ticket.State != impl.TicketStateRedeemed {
		t.Fatalf("restored ticket = %+v, want redeemed", ticket)
	}
	if got := succeededRedemptions(restored.Redemptions("t-1")); got != 1 {
		t.Fatalf("restored succeeded redemptions = %d, want 1", got)
	}
	if got := restored.Generation(); got != 1 {
		t.Fatalf("restored generation = %d, want 1", got)
	}
	fresh := issueTicket(t, restored, "t-2", "tenant-b", "route-y", "quota_exceeded")
	if fresh.Generation != 1 {
		t.Fatalf("ticket issued after restore generation = %d, want 1", fresh.Generation)
	}
}

func TestRestoreMalformedKeepsContent(t *testing.T) {
	l := newTicketLedger()
	l.SetNow(ticketBase)
	issueTicket(t, l, "t-1", "tenant-a", "route-x", "rate_limited")

	if err := l.Restore([]byte(`{"tickets":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	ticket, ok := l.TicketState("t-1")
	if !ok || ticket.State != impl.TicketStateCooling {
		t.Fatalf("ticket after malformed restore = %+v, want cooling", ticket)
	}
	if got := l.Count(); got != 1 {
		t.Fatalf("Count after malformed restore = %d, want 1", got)
	}
}
