package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-tenant-03"
)

var (
	tenantAnchor   = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tenantBase     = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tenantBoundary = time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	tenantSecond   = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
)

func newTenantLedger(t *testing.T) *impl.TenantHandoverLiability {
	t.Helper()
	l := impl.NewTenantHandoverLiability(impl.HandoverConfig{
		CalendarAnchor: tenantAnchor,
		Period:         30 * 24 * time.Hour,
	})
	l.SetNow(tenantBase)
	state, err := l.CreateTenant("t-1", "alice", []string{"alice", "bob"})
	if err != nil {
		t.Fatalf("CreateTenant(t-1) failed: %v", err)
	}
	_ = state
	return l
}

func mustFileHandover(t *testing.T, l *impl.TenantHandoverLiability, id, tenantID, initiator, successor string) impl.Handover {
	t.Helper()
	h, err := l.FileHandover(id, tenantID, initiator, successor)
	if err != nil {
		t.Fatalf("FileHandover(%q, %q, %q, %q) failed: %v", id, tenantID, initiator, successor, err)
	}
	return h
}

func mustLiability(t *testing.T, l *impl.TenantHandoverLiability, tenantID string) impl.LiabilityState {
	t.Helper()
	state, err := l.Liability(tenantID)
	if err != nil {
		t.Fatalf("Liability(%q) failed: %v", tenantID, err)
	}
	return state
}

func TestCreateTenantAndFileSchedulesNextBoundary(t *testing.T) {
	l := newTenantLedger(t)
	if _, err := l.CreateTenant("t-1", "alice", []string{"alice"}); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate CreateTenant error = %v, want ErrTenantExists", err)
	}
	state := mustLiability(t, l, "t-1")
	if state.Owner != "alice" || state.Payer != "alice" {
		t.Fatalf("initial liability = %+v, want alice as owner and payer", state)
	}
	if !state.PeriodStart.Equal(tenantAnchor) || !state.PeriodEnd.Equal(tenantBoundary) {
		t.Fatalf("initial period = %v..%v, want %v..%v", state.PeriodStart, state.PeriodEnd, tenantAnchor, tenantBoundary)
	}
	if len(state.Arrears) != 0 {
		t.Fatalf("initial arrears = %v, want empty", state.Arrears)
	}

	h := mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if h.State != impl.HandoverStateScheduled {
		t.Fatalf("filed state = %q, want %q", h.State, impl.HandoverStateScheduled)
	}
	if !h.EffectiveAt.Equal(tenantBoundary) {
		t.Fatalf("effective at = %v, want %v", h.EffectiveAt, tenantBoundary)
	}
	if !h.FiledAt.Equal(tenantBase) || h.FromOwner != "alice" || h.ToOwner != "bob" {
		t.Fatalf("filed handover = %+v, want alice to bob filed at base", h)
	}
	if pending, ok := l.PendingHandover("t-1"); !ok || pending.ID != "h-1" {
		t.Fatalf("pending handover = %+v (ok=%v), want h-1", pending, ok)
	}
	if state := mustLiability(t, l, "t-1"); state.Owner != "alice" || state.Payer != "alice" {
		t.Fatalf("liability before boundary = %+v, want alice", state)
	}
}

func TestFileHandoverValidations(t *testing.T) {
	l := newTenantLedger(t)
	cases := []struct {
		name                          string
		id, tenantID, initiator, succ string
	}{
		{"blank id", "", "t-1", "alice", "bob"},
		{"blank tenant", "h-1", "", "alice", "bob"},
		{"blank initiator", "h-1", "t-1", "", "bob"},
		{"blank successor", "h-1", "t-1", "alice", ""},
	}
	for _, tc := range cases {
		if _, err := l.FileHandover(tc.id, tc.tenantID, tc.initiator, tc.succ); !errors.Is(err, impl.ErrInvalidHandover) {
			t.Fatalf("%s error = %v, want ErrInvalidHandover", tc.name, err)
		}
	}
	if _, err := l.FileHandover("h-1", "t-missing", "alice", "bob"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant error = %v, want ErrTenantNotFound", err)
	}
	if _, err := l.FileHandover("h-1", "t-1", "bob", "bob"); !errors.Is(err, impl.ErrNotCurrentOwner) {
		t.Fatalf("non-owner initiator error = %v, want ErrNotCurrentOwner", err)
	}
	if _, err := l.FileHandover("h-1", "t-1", "alice", "alice"); !errors.Is(err, impl.ErrInvalidHandover) {
		t.Fatalf("self handover error = %v, want ErrInvalidHandover", err)
	}
	if _, err := l.FileHandover("h-1", "t-1", "alice", "carol"); !errors.Is(err, impl.ErrNotAdmin) {
		t.Fatalf("non-admin successor error = %v, want ErrNotAdmin", err)
	}
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")

	l.SetNow(tenantBase)
	if _, err := l.CreateTenant("t-2", "carol", []string{"carol", "dave"}); err != nil {
		t.Fatalf("CreateTenant(t-2) failed: %v", err)
	}
	if _, err := l.FileHandover("h-1", "t-2", "carol", "dave"); !errors.Is(err, impl.ErrHandoverExists) {
		t.Fatalf("duplicate handover id error = %v, want ErrHandoverExists", err)
	}
}

func TestSinglePendingHandoverPerTenant(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if _, err := l.FileHandover("h-2", "t-1", "alice", "bob"); !errors.Is(err, impl.ErrHandoverPending) {
		t.Fatalf("second FileHandover error = %v, want ErrHandoverPending", err)
	}
	if pending, ok := l.PendingHandover("t-1"); !ok || pending.ID != "h-1" {
		t.Fatalf("pending handover = %+v (ok=%v), want h-1", pending, ok)
	}
	if got := len(l.History("t-1")); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
}

func TestWithdrawBeforeBoundary(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	withdrawn, err := l.Withdraw("h-1", "alice")
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if withdrawn.State != impl.HandoverStateWithdrawn {
		t.Fatalf("withdrawn state = %q, want %q", withdrawn.State, impl.HandoverStateWithdrawn)
	}
	if _, err := l.Withdraw("h-1", "alice"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Withdraw error = %v, want ErrStateConflict", err)
	}
	applied, err := l.ExecuteDue(tenantBoundary)
	if err != nil {
		t.Fatalf("ExecuteDue failed: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("applied after withdrawal = %+v, want none", applied)
	}
	if state := mustLiability(t, l, "t-1"); state.Owner != "alice" || state.Payer != "alice" {
		t.Fatalf("liability after withdrawal = %+v, want alice", state)
	}
	if _, ok := l.PendingHandover("t-1"); ok {
		t.Fatal("withdrawn handover still reported as pending")
	}
}

func TestWithdrawRequiresCurrentOwner(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if _, err := l.Withdraw("h-1", "bob"); !errors.Is(err, impl.ErrNotCurrentOwner) {
		t.Fatalf("Withdraw by successor error = %v, want ErrNotCurrentOwner", err)
	}
	if h, ok := l.HandoverState("h-1"); !ok || h.State != impl.HandoverStateScheduled {
		t.Fatalf("handover after failed withdraw = %+v (ok=%v), want scheduled", h, ok)
	}
	if _, err := l.Withdraw("h-missing", "alice"); !errors.Is(err, impl.ErrHandoverNotFound) {
		t.Fatalf("Withdraw unknown error = %v, want ErrHandoverNotFound", err)
	}
}

func TestExecuteAtBoundarySwitchesOwnerAndPayer(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")

	if applied, err := l.ExecuteDue(tenantBase); err != nil || len(applied) != 0 {
		t.Fatalf("ExecuteDue before boundary = %v, %v, want none", applied, err)
	}
	if applied, err := l.ExecuteDue(tenantBoundary.Add(-time.Second)); err != nil || len(applied) != 0 {
		t.Fatalf("ExecuteDue just before boundary = %v, %v, want none", applied, err)
	}
	if state := mustLiability(t, l, "t-1"); state.Owner != "alice" {
		t.Fatalf("owner before boundary = %q, want alice", state.Owner)
	}

	applied, err := l.ExecuteDue(tenantBoundary)
	if err != nil {
		t.Fatalf("ExecuteDue at boundary failed: %v", err)
	}
	if len(applied) != 1 || applied[0].ID != "h-1" || applied[0].State != impl.HandoverStateEffective {
		t.Fatalf("applied at boundary = %+v, want h-1 effective", applied)
	}
	state := mustLiability(t, l, "t-1")
	if state.Owner != "bob" || state.Payer != "bob" {
		t.Fatalf("liability at boundary = %+v, want bob as owner and payer", state)
	}
	if h, ok := l.HandoverState("h-1"); !ok || h.State != impl.HandoverStateEffective {
		t.Fatalf("handover state = %+v (ok=%v), want effective", h, ok)
	}
	if _, ok := l.PendingHandover("t-1"); ok {
		t.Fatal("effective handover still reported as pending")
	}
}

func TestExecuteDueIsIdempotent(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if applied, err := l.ExecuteDue(tenantBoundary); err != nil || len(applied) != 1 {
		t.Fatalf("first ExecuteDue = %v, %v, want one", applied, err)
	}
	applied, err := l.ExecuteDue(tenantBoundary.Add(time.Hour))
	if err != nil {
		t.Fatalf("second ExecuteDue failed: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("second ExecuteDue = %+v, want none", applied)
	}
	if state := mustLiability(t, l, "t-1"); state.Owner != "bob" {
		t.Fatalf("owner after repeated execution = %q, want bob", state.Owner)
	}
}

func TestEffectiveHandoverCannotWithdraw(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if _, err := l.ExecuteDue(tenantBoundary); err != nil {
		t.Fatalf("ExecuteDue failed: %v", err)
	}
	if _, err := l.Withdraw("h-1", "bob"); !errors.Is(err, impl.ErrHandoverEffective) {
		t.Fatalf("Withdraw effective error = %v, want ErrHandoverEffective", err)
	}
	if _, err := l.Withdraw("h-1", "alice"); !errors.Is(err, impl.ErrNotCurrentOwner) {
		t.Fatalf("Withdraw by former owner error = %v, want ErrNotCurrentOwner", err)
	}
	if h, _ := l.HandoverState("h-1"); h.State != impl.HandoverStateEffective {
		t.Fatalf("handover state = %q, want effective", h.State)
	}
}

func TestSplitUsageAcrossBoundary(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	for _, rec := range []struct {
		at    time.Time
		units int64
	}{
		{time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC), 40},
		{time.Date(2026, 1, 20, 9, 0, 0, 0, time.UTC), 10},
		{tenantBoundary, 7},
		{time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC), 25},
	} {
		if _, err := l.RecordUsage("t-1", rec.at, rec.units); err != nil {
			t.Fatalf("RecordUsage at %v failed: %v", rec.at, err)
		}
	}
	if _, err := l.RecordUsage("t-1", tenantBase, 0); !errors.Is(err, impl.ErrInvalidUnits) {
		t.Fatalf("zero usage error = %v, want ErrInvalidUnits", err)
	}
	if _, err := l.ExecuteDue(tenantBoundary); err != nil {
		t.Fatalf("ExecuteDue failed: %v", err)
	}
	split, err := l.SplitUsage("h-1")
	if err != nil {
		t.Fatalf("SplitUsage failed: %v", err)
	}
	if !split.Boundary.Equal(tenantBoundary) {
		t.Fatalf("split boundary = %v, want %v", split.Boundary, tenantBoundary)
	}
	if split.PriorOwner != "alice" || split.PriorUnits != 50 {
		t.Fatalf("prior side = %s/%d, want alice/50", split.PriorOwner, split.PriorUnits)
	}
	if split.CurrentOwner != "bob" || split.CurrentUnits != 32 {
		t.Fatalf("current side = %s/%d, want bob/32", split.CurrentOwner, split.CurrentUnits)
	}
	if _, err := l.SplitUsage("h-missing"); !errors.Is(err, impl.ErrHandoverNotFound) {
		t.Fatalf("SplitUsage unknown error = %v, want ErrHandoverNotFound", err)
	}
}

func TestArrearsStayWithFormerOwner(t *testing.T) {
	l := newTenantLedger(t)
	if err := l.RecordArrears("t-1", 300); err != nil {
		t.Fatalf("RecordArrears before handover failed: %v", err)
	}
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if _, err := l.ExecuteDue(tenantBoundary); err != nil {
		t.Fatalf("ExecuteDue failed: %v", err)
	}
	if err := l.RecordArrears("t-1", 120); err != nil {
		t.Fatalf("RecordArrears after handover failed: %v", err)
	}
	if err := l.RecordArrears("t-1", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero arrears error = %v, want ErrInvalidAmount", err)
	}
	state := mustLiability(t, l, "t-1")
	if state.Owner != "bob" || state.Payer != "bob" {
		t.Fatalf("liability owner = %+v, want bob", state)
	}
	if state.Arrears["alice"] != 300 {
		t.Fatalf("alice arrears = %d, want 300", state.Arrears["alice"])
	}
	if state.Arrears["bob"] != 120 {
		t.Fatalf("bob arrears = %d, want 120", state.Arrears["bob"])
	}
	if err := l.RecordArrears("t-missing", 10); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("unknown tenant arrears error = %v, want ErrTenantNotFound", err)
	}
}

func TestHistoryKeepsFilingOrder(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	l.SetNow(tenantBase.Add(time.Hour))
	if _, err := l.Withdraw("h-1", "alice"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	l.SetNow(tenantBase.Add(2 * time.Hour))
	mustFileHandover(t, l, "h-2", "t-1", "alice", "bob")

	history := l.History("t-1")
	if len(history) != 2 {
		t.Fatalf("history = %+v, want two entries", history)
	}
	if history[0].ID != "h-1" || history[0].State != impl.HandoverStateWithdrawn {
		t.Fatalf("history[0] = %+v, want withdrawn h-1", history[0])
	}
	if history[1].ID != "h-2" || history[1].State != impl.HandoverStateScheduled {
		t.Fatalf("history[1] = %+v, want scheduled h-2", history[1])
	}
	if pending, ok := l.PendingHandover("t-1"); !ok || pending.ID != "h-2" {
		t.Fatalf("pending = %+v (ok=%v), want h-2", pending, ok)
	}
}

func TestReverseHandoverAfterEffective(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if _, err := l.ExecuteDue(tenantBoundary); err != nil {
		t.Fatalf("first ExecuteDue failed: %v", err)
	}
	l.SetNow(tenantBoundary.Add(time.Hour))
	reverse := mustFileHandover(t, l, "h-2", "t-1", "bob", "alice")
	if !reverse.EffectiveAt.Equal(tenantSecond) {
		t.Fatalf("reverse effective at = %v, want %v", reverse.EffectiveAt, tenantSecond)
	}
	if _, err := l.RecordUsage("t-1", tenantBoundary.Add(10*24*time.Hour), 15); err != nil {
		t.Fatalf("RecordUsage in second period failed: %v", err)
	}
	if _, err := l.RecordUsage("t-1", tenantSecond.Add(3*24*time.Hour), 5); err != nil {
		t.Fatalf("RecordUsage after second boundary failed: %v", err)
	}
	if _, err := l.ExecuteDue(tenantSecond); err != nil {
		t.Fatalf("second ExecuteDue failed: %v", err)
	}
	state := mustLiability(t, l, "t-1")
	if state.Owner != "alice" || state.Payer != "alice" {
		t.Fatalf("liability after reverse = %+v, want alice", state)
	}
	split, err := l.SplitUsage("h-2")
	if err != nil {
		t.Fatalf("SplitUsage(h-2) failed: %v", err)
	}
	if split.PriorOwner != "bob" || split.PriorUnits != 15 {
		t.Fatalf("reverse prior side = %s/%d, want bob/15", split.PriorOwner, split.PriorUnits)
	}
	if split.CurrentOwner != "alice" || split.CurrentUnits != 5 {
		t.Fatalf("reverse current side = %s/%d, want alice/5", split.CurrentOwner, split.CurrentUnits)
	}
}

func TestSnapshotRestoreTenantState(t *testing.T) {
	l := newTenantLedger(t)
	mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if err := l.RecordArrears("t-1", 300); err != nil {
		t.Fatalf("RecordArrears before handover failed: %v", err)
	}
	if _, err := l.RecordUsage("t-1", time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC), 30); err != nil {
		t.Fatalf("RecordUsage before handover failed: %v", err)
	}
	if _, err := l.ExecuteDue(tenantBoundary); err != nil {
		t.Fatalf("ExecuteDue failed: %v", err)
	}
	if _, err := l.RecordUsage("t-1", time.Date(2026, 2, 5, 9, 0, 0, 0, time.UTC), 12); err != nil {
		t.Fatalf("RecordUsage after handover failed: %v", err)
	}
	if err := l.RecordArrears("t-1", 120); err != nil {
		t.Fatalf("RecordArrears after handover failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewTenantHandoverLiability(impl.HandoverConfig{
		CalendarAnchor: tenantAnchor,
		Period:         30 * 24 * time.Hour,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(tenantBoundary.Add(24 * time.Hour))
	state := mustLiability(t, restored, "t-1")
	if state.Owner != "bob" || state.Payer != "bob" {
		t.Fatalf("restored liability = %+v, want bob", state)
	}
	if state.Arrears["alice"] != 300 || state.Arrears["bob"] != 120 {
		t.Fatalf("restored arrears = %v, want alice 300 and bob 120", state.Arrears)
	}
	if h, ok := restored.HandoverState("h-1"); !ok || h.State != impl.HandoverStateEffective {
		t.Fatalf("restored handover = %+v (ok=%v), want effective", h, ok)
	}
	split, err := restored.SplitUsage("h-1")
	if err != nil {
		t.Fatalf("restored SplitUsage failed: %v", err)
	}
	if split.PriorUnits != 30 || split.CurrentUnits != 12 {
		t.Fatalf("restored split = %d/%d, want 30/12", split.PriorUnits, split.CurrentUnits)
	}
	if err := restored.Restore([]byte(`{"tenants":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if after := mustLiability(t, restored, "t-1"); after.Owner != "bob" || after.Arrears["alice"] != 300 {
		t.Fatalf("state after malformed restore = %+v, want intact", after)
	}
}

func TestConcurrentFileHandoverSingleWinner(t *testing.T) {
	l := newTenantLedger(t)
	const filers = 12
	var wg sync.WaitGroup
	results := make(chan error, filers)
	for i := 0; i < filers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := l.FileHandover("h-"+string(rune('a'+i)), "t-1", "alice", "bob")
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)

	success := 0
	pending := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrHandoverPending):
			pending++
		default:
			t.Fatalf("unexpected FileHandover error: %v", err)
		}
	}
	if success != 1 || pending != filers-1 {
		t.Fatalf("filing outcome success=%d pending=%d, want 1 and %d", success, pending, filers-1)
	}
	history := l.History("t-1")
	if len(history) != 1 {
		t.Fatalf("history after contention = %+v, want one filing", history)
	}
}

func TestFileAtBoundarySchedulesFollowingBoundary(t *testing.T) {
	l := newTenantLedger(t)
	l.SetNow(tenantBoundary)
	h := mustFileHandover(t, l, "h-1", "t-1", "alice", "bob")
	if !h.EffectiveAt.Equal(tenantSecond) {
		t.Fatalf("effective at from exact boundary = %v, want %v", h.EffectiveAt, tenantSecond)
	}
	if h.State != impl.HandoverStateScheduled {
		t.Fatalf("state = %q, want scheduled", h.State)
	}
}
