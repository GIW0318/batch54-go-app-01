package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-02"
)

var fillBase = time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)

func newFillCoordinator() *impl.CacheFillTicket {
	return impl.NewCacheFillTicket(impl.TicketConfig{
		TicketTTL:        3 * time.Second,
		WaitTimeout:      5 * time.Second,
		MaxWaitersPerKey: 64,
	})
}

func mustRequestTicket(t *testing.T, coordinator *impl.CacheFillTicket, key, holder string) impl.TicketGrant {
	t.Helper()
	grant, err := coordinator.RequestTicket(key, holder)
	if err != nil {
		t.Fatalf("RequestTicket(%q, %q) failed: %v", key, holder, err)
	}
	return grant
}

func TestRequestTicketIssuesSingleTicket(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	grant := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if !grant.Granted {
		t.Fatal("first request was queued, want a granted ticket")
	}
	if grant.Ticket.ID == "" {
		t.Fatal("granted ticket has empty id")
	}
	if grant.Ticket.Key != "sku:42" || grant.Ticket.Holder != "req-a" {
		t.Fatalf("ticket key/holder = %q/%q, want sku:42/req-a", grant.Ticket.Key, grant.Ticket.Holder)
	}
	if grant.Ticket.State != impl.TicketStateIssued {
		t.Fatalf("ticket state = %q, want %q", grant.Ticket.State, impl.TicketStateIssued)
	}
	if !grant.Ticket.IssuedAt.Equal(fillBase) {
		t.Fatalf("issued time = %v, want %v", grant.Ticket.IssuedAt, fillBase)
	}
	if !grant.Ticket.ExpiresAt.Equal(fillBase.Add(3 * time.Second)) {
		t.Fatalf("expiry = %v, want %v", grant.Ticket.ExpiresAt, fillBase.Add(3*time.Second))
	}
	state, ok := coordinator.KeyState("sku:42")
	if !ok || state != impl.KeyStateFilling {
		t.Fatalf("key state = %q/%v, want %q", state, ok, impl.KeyStateFilling)
	}
	stored, ok := coordinator.TicketState(grant.Ticket.ID)
	if !ok || stored.State != impl.TicketStateIssued {
		t.Fatalf("stored ticket = %+v/%v, want issued", stored, ok)
	}
}

func TestSecondRequestJoinsWaitQueue(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if !first.Granted {
		t.Fatal("first request was queued")
	}
	waiters := make([]string, 0, 4)
	for i := 2; i <= 5; i++ {
		grant := mustRequestTicket(t, coordinator, "sku:42", "req-"+string(rune('a'+i-1)))
		if grant.Granted {
			t.Fatalf("request %d got a second ticket for the same key", i)
		}
		if grant.WaiterID == "" {
			t.Fatalf("request %d has empty waiter id", i)
		}
		if grant.Position != i-1 {
			t.Fatalf("request %d position = %d, want %d", i, grant.Position, i-1)
		}
		if !grant.Deadline.Equal(fillBase.Add(5 * time.Second)) {
			t.Fatalf("request %d deadline = %v, want %v", i, grant.Deadline, fillBase.Add(5*time.Second))
		}
		waiters = append(waiters, grant.WaiterID)
	}
	queued := coordinator.Waiters("sku:42")
	if len(queued) != 4 {
		t.Fatalf("waiter count = %d, want 4", len(queued))
	}
	for i, waiterID := range waiters {
		if queued[i] != waiterID {
			t.Fatalf("waiter[%d] = %q, want %q", i, queued[i], waiterID)
		}
	}
}

func TestWaiterLimitPerKey(t *testing.T) {
	coordinator := impl.NewCacheFillTicket(impl.TicketConfig{
		TicketTTL:        3 * time.Second,
		WaitTimeout:      5 * time.Second,
		MaxWaitersPerKey: 2,
	})
	coordinator.SetNow(fillBase)

	mustRequestTicket(t, coordinator, "sku:42", "req-a")
	mustRequestTicket(t, coordinator, "sku:42", "req-b")
	mustRequestTicket(t, coordinator, "sku:42", "req-c")
	if _, err := coordinator.RequestTicket("sku:42", "req-d"); !errors.Is(err, impl.ErrWaiterLimit) {
		t.Fatalf("fourth request error = %v, want ErrWaiterLimit", err)
	}
	if got := len(coordinator.Waiters("sku:42")); got != 2 {
		t.Fatalf("waiter count = %d, want 2", got)
	}
}

func TestSubmitFillsKeyAndResolvesWaiters(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")
	third := mustRequestTicket(t, coordinator, "sku:42", "req-c")

	ticket, err := coordinator.SubmitFill(first.Ticket.ID, "cached-v1")
	if err != nil {
		t.Fatalf("SubmitFill failed: %v", err)
	}
	if ticket.State != impl.TicketStateSubmitted || ticket.Value != "cached-v1" {
		t.Fatalf("submitted ticket = %+v, want submitted with cached-v1", ticket)
	}
	if !ticket.SubmittedAt.Equal(fillBase) {
		t.Fatalf("submitted time = %v, want %v", ticket.SubmittedAt, fillBase)
	}
	value, ok := coordinator.CachedValue("sku:42")
	if !ok || value != "cached-v1" {
		t.Fatalf("cached value = %q/%v, want cached-v1", value, ok)
	}
	state, ok := coordinator.KeyState("sku:42")
	if !ok || state != impl.KeyStateFilled {
		t.Fatalf("key state = %q/%v, want %q", state, ok, impl.KeyStateFilled)
	}
	for _, waiterID := range []string{second.WaiterID, third.WaiterID} {
		status, err := coordinator.CheckWaiter(waiterID)
		if err != nil {
			t.Fatalf("CheckWaiter(%q) failed: %v", waiterID, err)
		}
		if status.State != impl.WaitStateFilled {
			t.Fatalf("waiter %q state = %q, want %q", waiterID, status.State, impl.WaitStateFilled)
		}
	}
	if got := len(coordinator.Waiters("sku:42")); got != 0 {
		t.Fatalf("waiter count after fill = %d, want 0", got)
	}
}

func TestSubmitAfterExpiryRejected(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	coordinator.SetNow(fillBase.Add(4 * time.Second))
	if _, err := coordinator.SubmitFill(first.Ticket.ID, "stale-value"); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("expired submit error = %v, want ErrTicketExpired", err)
	}
	if _, ok := coordinator.CachedValue("sku:42"); ok {
		t.Fatal("expired ticket wrote a cached value")
	}
	stored, ok := coordinator.TicketState(first.Ticket.ID)
	if !ok || stored.State != impl.TicketStateExpired {
		t.Fatalf("ticket after expiry = %+v/%v, want expired", stored, ok)
	}
}

func TestPurgeExpiredWakesQueueHead(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")
	third := mustRequestTicket(t, coordinator, "sku:42", "req-c")

	coordinator.SetNow(fillBase.Add(4 * time.Second))
	purged, err := coordinator.PurgeExpired()
	if err != nil {
		t.Fatalf("PurgeExpired failed: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged count = %d, want 1", purged)
	}
	stored, ok := coordinator.TicketState(first.Ticket.ID)
	if !ok || stored.State != impl.TicketStateExpired {
		t.Fatalf("old ticket = %+v/%v, want expired", stored, ok)
	}
	head, err := coordinator.CheckWaiter(second.WaiterID)
	if err != nil {
		t.Fatalf("CheckWaiter(head) failed: %v", err)
	}
	if head.State != impl.WaitStateGranted {
		t.Fatalf("head state = %q, want %q", head.State, impl.WaitStateGranted)
	}
	if head.Ticket.ID == "" || head.Ticket.ID == first.Ticket.ID {
		t.Fatalf("head ticket id = %q, want a fresh id", head.Ticket.ID)
	}
	if !head.Ticket.ExpiresAt.Equal(fillBase.Add(4*time.Second + 3*time.Second)) {
		t.Fatalf("head expiry = %v, want %v", head.Ticket.ExpiresAt, fillBase.Add(7*time.Second))
	}
	tail, err := coordinator.CheckWaiter(third.WaiterID)
	if err != nil {
		t.Fatalf("CheckWaiter(tail) failed: %v", err)
	}
	if tail.State != impl.WaitStateQueued || tail.Position != 1 {
		t.Fatalf("tail status = %+v, want queued at position 1", tail)
	}
	if got := len(coordinator.Waiters("sku:42")); got != 1 {
		t.Fatalf("waiter count = %d, want 1", got)
	}
}

func TestRevokeWakesQueueHead(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")
	third := mustRequestTicket(t, coordinator, "sku:42", "req-c")

	revoked, err := coordinator.RevokeTicket(first.Ticket.ID, "holder left")
	if err != nil {
		t.Fatalf("RevokeTicket failed: %v", err)
	}
	if revoked.State != impl.TicketStateRevoked {
		t.Fatalf("revoked ticket state = %q, want %q", revoked.State, impl.TicketStateRevoked)
	}
	head, err := coordinator.CheckWaiter(second.WaiterID)
	if err != nil {
		t.Fatalf("CheckWaiter(head) failed: %v", err)
	}
	if head.State != impl.WaitStateGranted || head.Ticket.ID == first.Ticket.ID {
		t.Fatalf("head status = %+v, want a fresh granted ticket", head)
	}
	tail, err := coordinator.CheckWaiter(third.WaiterID)
	if err != nil {
		t.Fatalf("CheckWaiter(tail) failed: %v", err)
	}
	if tail.State != impl.WaitStateQueued || tail.Position != 1 {
		t.Fatalf("tail status = %+v, want queued at position 1", tail)
	}
	if got := len(coordinator.Waiters("sku:42")); got != 1 {
		t.Fatalf("waiter count = %d, want 1", got)
	}
}

func TestSubmitRevokedTicketRejected(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if _, err := coordinator.RevokeTicket(first.Ticket.ID, "abandoned"); err != nil {
		t.Fatalf("RevokeTicket failed: %v", err)
	}
	if _, err := coordinator.SubmitFill(first.Ticket.ID, "late-value"); !errors.Is(err, impl.ErrTicketRevoked) {
		t.Fatalf("revoked submit error = %v, want ErrTicketRevoked", err)
	}
	if _, ok := coordinator.CachedValue("sku:42"); ok {
		t.Fatal("revoked ticket wrote a cached value")
	}
	state, ok := coordinator.KeyState("sku:42")
	if !ok || state != impl.KeyStateMiss {
		t.Fatalf("key state = %q/%v, want %q", state, ok, impl.KeyStateMiss)
	}
}

func TestDoubleSubmitRejected(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if _, err := coordinator.SubmitFill(first.Ticket.ID, "cached-v1"); err != nil {
		t.Fatalf("first SubmitFill failed: %v", err)
	}
	if _, err := coordinator.SubmitFill(first.Ticket.ID, "cached-v2"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("second submit error = %v, want ErrTicketState", err)
	}
	value, ok := coordinator.CachedValue("sku:42")
	if !ok || value != "cached-v1" {
		t.Fatalf("cached value = %q/%v, want cached-v1", value, ok)
	}
	stored, ok := coordinator.TicketState(first.Ticket.ID)
	if !ok || stored.Value != "cached-v1" {
		t.Fatalf("stored ticket = %+v/%v, want cached-v1", stored, ok)
	}
}

func TestWaitTimeoutReported(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")

	coordinator.SetNow(fillBase.Add(6 * time.Second))
	status, err := coordinator.CheckWaiter(second.WaiterID)
	if err != nil {
		t.Fatalf("CheckWaiter failed: %v", err)
	}
	if status.State != impl.WaitStateTimeout {
		t.Fatalf("waiter state = %q, want %q", status.State, impl.WaitStateTimeout)
	}
	if got := len(coordinator.Waiters("sku:42")); got != 0 {
		t.Fatalf("waiter count after timeout = %d, want 0", got)
	}
	if _, err := coordinator.CheckWaiter("missing-waiter"); !errors.Is(err, impl.ErrWaiterNotFound) {
		t.Fatalf("unknown waiter error = %v, want ErrWaiterNotFound", err)
	}
}

func TestDeleteKeyRevokesAll(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")
	third := mustRequestTicket(t, coordinator, "sku:42", "req-c")

	revokedCount, err := coordinator.DeleteKey("sku:42")
	if err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	if revokedCount != 1 {
		t.Fatalf("revoked ticket count = %d, want 1", revokedCount)
	}
	if _, ok := coordinator.KeyState("sku:42"); ok {
		t.Fatal("deleted key still reports a state")
	}
	stored, ok := coordinator.TicketState(first.Ticket.ID)
	if !ok || stored.State != impl.TicketStateRevoked {
		t.Fatalf("ticket after delete = %+v/%v, want revoked", stored, ok)
	}
	for _, waiterID := range []string{second.WaiterID, third.WaiterID} {
		status, err := coordinator.CheckWaiter(waiterID)
		if err != nil {
			t.Fatalf("CheckWaiter(%q) failed: %v", waiterID, err)
		}
		if status.State != impl.WaitStateRevoked {
			t.Fatalf("waiter %q state = %q, want %q", waiterID, status.State, impl.WaitStateRevoked)
		}
	}
	if _, err := coordinator.SubmitFill(first.Ticket.ID, "after-delete"); !errors.Is(err, impl.ErrTicketRevoked) {
		t.Fatalf("submit after delete error = %v, want ErrTicketRevoked", err)
	}
}

func TestDeleteThenRequestIssuesNewTicket(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if _, err := coordinator.DeleteKey("sku:42"); err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	second := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if !second.Granted {
		t.Fatal("request after delete was queued")
	}
	if second.Ticket.ID == first.Ticket.ID {
		t.Fatalf("ticket id %q reused after delete", second.Ticket.ID)
	}
	state, ok := coordinator.KeyState("sku:42")
	if !ok || state != impl.KeyStateFilling {
		t.Fatalf("key state = %q/%v, want %q", state, ok, impl.KeyStateFilling)
	}
}

func TestRequestValidation(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	if _, err := coordinator.RequestTicket("", "req-a"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := coordinator.RequestTicket("sku:42", " "); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("blank holder error = %v, want ErrInvalidHolder", err)
	}
	if _, err := coordinator.SubmitFill("missing-ticket", "v"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketNotFound", err)
	}
	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if _, err := coordinator.SubmitFill(first.Ticket.ID, ""); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank value error = %v, want ErrInvalidValue", err)
	}
	if _, ok := coordinator.CachedValue("sku:42"); ok {
		t.Fatal("blank value filled the key")
	}
}

func TestSnapshotRestoreKeepsTicketAndQueue(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	second := mustRequestTicket(t, coordinator, "sku:42", "req-b")
	third := mustRequestTicket(t, coordinator, "sku:42", "req-c")
	data, err := coordinator.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newFillCoordinator()
	restored.SetNow(fillBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.KeyState("sku:42")
	if !ok || state != impl.KeyStateFilling {
		t.Fatalf("restored key state = %q/%v, want %q", state, ok, impl.KeyStateFilling)
	}
	ticket, ok := restored.TicketState(first.Ticket.ID)
	if !ok || ticket.State != impl.TicketStateIssued {
		t.Fatalf("restored ticket = %+v/%v, want issued", ticket, ok)
	}
	if !ticket.ExpiresAt.Equal(first.Ticket.ExpiresAt) {
		t.Fatalf("restored expiry = %v, want %v", ticket.ExpiresAt, first.Ticket.ExpiresAt)
	}
	waiters := restored.Waiters("sku:42")
	if len(waiters) != 2 || waiters[0] != second.WaiterID || waiters[1] != third.WaiterID {
		t.Fatalf("restored waiters = %v, want [%s %s]", waiters, second.WaiterID, third.WaiterID)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	coordinator := newFillCoordinator()
	coordinator.SetNow(fillBase)

	first := mustRequestTicket(t, coordinator, "sku:42", "req-a")
	if err := coordinator.Restore([]byte("not-a-fill-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := coordinator.TicketState(first.Ticket.ID); !ok {
		t.Fatal("ticket lost after corrupt restore")
	}
	if _, ok := coordinator.CachedValue("sku:42"); ok {
		t.Fatal("corrupt restore produced a cached value")
	}
}
