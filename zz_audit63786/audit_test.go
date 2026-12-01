package donationaudit

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-03"
)

var auditClock = time.Date(2026, 12, 2, 2, 17, 0, 0, time.FixedZone("CST", 8*3600))

func newAuditPool() *impl.ReqPriorityDonationPool {
	p := impl.NewReqPriorityDonationPool(impl.DonationConfig{
		MaxTasks:     64,
		MaxWaitEdges: 64,
		MaxPriority:  20,
	})
	p.SetNow(auditClock)
	return p
}

func mustSubmit(t *testing.T, p *impl.ReqPriorityDonationPool, id string, base int) {
	t.Helper()
	if _, err := p.Submit(id, base); err != nil {
		t.Fatalf("Submit(%q,%d): %v", id, base, err)
	}
}

func mustAcquire(t *testing.T, p *impl.ReqPriorityDonationPool, slotID, taskID string) impl.DonationSlot {
	t.Helper()
	slot, err := p.AcquireSlot(slotID, taskID)
	if err != nil {
		t.Fatalf("AcquireSlot(%q,%q): %v", slotID, taskID, err)
	}
	return slot
}

func mustWait(t *testing.T, p *impl.ReqPriorityDonationPool, slotID, waiterID string) impl.WaitResult {
	t.Helper()
	result, err := p.Wait(slotID, waiterID)
	if err != nil {
		t.Fatalf("Wait(%q,%q): %v", slotID, waiterID, err)
	}
	return result
}

func mustPriority(t *testing.T, p *impl.ReqPriorityDonationPool, taskID string, want int) {
	t.Helper()
	got, err := p.EffectivePriority(taskID)
	if err != nil {
		t.Fatalf("EffectivePriority(%q): %v", taskID, err)
	}
	if got != want {
		t.Fatalf("EffectivePriority(%q)=%d want %d", taskID, got, want)
	}
}

func mustChain(t *testing.T, p *impl.ReqPriorityDonationPool, taskID string, want []string) {
	t.Helper()
	got, err := p.WaitChain(taskID)
	if err != nil {
		t.Fatalf("WaitChain(%q): %v", taskID, err)
	}
	if len(got) != len(want) {
		t.Fatalf("WaitChain(%q)=%v want %v", taskID, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("WaitChain(%q)=%v want %v", taskID, got, want)
		}
	}
}

// TestZZThreeTaskCycleReplay reproduces the requested rerun record: three tasks
// each hold one slot and wait on the next; the third closing edge is rejected
// with the cycle members sorted by id and no priority mutation.
func TestZZThreeTaskCycleReplay(t *testing.T) {
	p := newAuditPool()
	lines := []string{}
	logf := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		lines = append(lines, line)
		t.Log(line)
	}

	logf("clock SetNow = %s", auditClock.Format("2006-01-02 15:04:05 MST"))
	mustSubmit(t, p, "cyc-a", 2)
	mustSubmit(t, p, "cyc-b", 6)
	mustSubmit(t, p, "cyc-c", 5)
	logf("submit cyc-a base=2 / cyc-b base=6 / cyc-c base=5 -> all queued, effective=base")

	mustAcquire(t, p, "slot-a", "cyc-a")
	mustAcquire(t, p, "slot-b", "cyc-b")
	mustAcquire(t, p, "slot-c", "cyc-c")
	logf("acquire: cyc-a owns slot-a, cyc-b owns slot-b, cyc-c owns slot-c (single holder each)")

	mustWait(t, p, "slot-a", "cyc-b")
	logf("Wait(slot-a, cyc-b) accepted: edge cyc-b -> cyc-a (direct, active)")
	mustWait(t, p, "slot-b", "cyc-c")
	logf("Wait(slot-b, cyc-c) accepted: edge cyc-c -> cyc-b (direct, active)")

	mustPriority(t, p, "cyc-a", 2)
	mustPriority(t, p, "cyc-b", 6)
	mustPriority(t, p, "cyc-c", 5)
	logf("priorities before closing edge: cyc-a=2 cyc-b=6 cyc-c=5 (donation not invoked)")

	result, err := p.Wait("slot-c", "cyc-a")
	if !errors.Is(err, impl.ErrWaitCycle) {
		t.Fatalf("closing Wait error=%v want ErrWaitCycle", err)
	}
	wantCycle := []string{"cyc-a", "cyc-b", "cyc-c"}
	if len(result.Cycle) != 3 {
		t.Fatalf("cycle=%v want %v", result.Cycle, wantCycle)
	}
	for i := range wantCycle {
		if result.Cycle[i] != wantCycle[i] {
			t.Fatalf("cycle=%v want sorted %v", result.Cycle, wantCycle)
		}
	}
	logf("Wait(slot-c, cyc-a) REJECTED: %v", err)
	logf("result.Cycle (sorted by id) = %v", result.Cycle)
	logf("cycle path would be cyc-a -> cyc-c -> cyc-b -> cyc-a")

	mustPriority(t, p, "cyc-a", 2)
	mustPriority(t, p, "cyc-b", 6)
	mustPriority(t, p, "cyc-c", 5)
	logf("priorities after rejection unchanged: cyc-a=2 cyc-b=6 cyc-c=5")

	mustChain(t, p, "cyc-a", []string{"cyc-a"})
	mustChain(t, p, "cyc-b", []string{"cyc-b", "cyc-a"})
	mustChain(t, p, "cyc-c", []string{"cyc-c", "cyc-b", "cyc-a"})
	logf("chains after rejection: cyc-a=[cyc-a] cyc-b=[cyc-b cyc-a] cyc-c=[cyc-c cyc-b cyc-a]")

	for slotID, owner := range map[string]string{"slot-a": "cyc-a", "slot-b": "cyc-b", "slot-c": "cyc-c"} {
		slot, ok := p.SlotState(slotID)
		if !ok || slot.Owner != owner || slot.State != impl.SlotStateOccupied {
			t.Fatalf("slot %s = %+v ok=%v want owner %s occupied", slotID, slot, ok, owner)
		}
	}
	logf("all three slots still occupied by their original holders; no edge added for cyc-a")

	if len(lines) == 0 {
		t.Fatal("replay produced no log lines")
	}
}

// TestZZStoryDonationHandoff drains the waiters in base-priority order and
// verifies donation never crosses edges and the medium latecomer stays behind.
func TestZZStoryDonationHandoff(t *testing.T) {
	p := newAuditPool()
	mustSubmit(t, p, "report-low", 1)
	mustSubmit(t, p, "settle-high", 9)
	mustSubmit(t, p, "export-mid-1", 5)
	mustSubmit(t, p, "export-mid-2", 6)
	mustAcquire(t, p, "exec-slot", "report-low")
	mustWait(t, p, "exec-slot", "settle-high")
	mustWait(t, p, "exec-slot", "export-mid-1")
	mustWait(t, p, "exec-slot", "export-mid-2")

	mustPriority(t, p, "report-low", 1)
	don, err := p.Donate("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if don.Boosted != 3 || don.Holder != "report-low" || len(don.Sources) != 3 {
		t.Fatalf("donation result=%+v want Boosted=3 holder report-low 3 sources", don)
	}
	mustPriority(t, p, "report-low", 9)
	mustPriority(t, p, "settle-high", 9)
	mustPriority(t, p, "export-mid-1", 5)
	mustPriority(t, p, "export-mid-2", 6)
	if holder, _ := p.TaskState("report-low"); holder.State != impl.TaskStateBoosted {
		t.Fatalf("report state=%q want boosted", holder.State)
	}

	mustSubmit(t, p, "export-late", 5)
	mustPriority(t, p, "export-late", 5)
	if _, err := p.AcquireSlot("exec-slot", "export-late"); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("late medium acquire err=%v want ErrSlotBusy", err)
	}
	mustPriority(t, p, "export-late", 5)
	mustPriority(t, p, "report-low", 9)

	rel, err := p.ReleaseSlot("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Restored != 1 || rel.Handoff != "settle-high" {
		t.Fatalf("first release=%+v want Restored=1 Handoff=settle-high", rel)
	}
	mustPriority(t, p, "report-low", 1)
	if old, _ := p.TaskState("report-low"); old.State != impl.TaskStateDone || old.SlotID != "" {
		t.Fatalf("old holder=%+v want done and no slot affiliation", old)
	}
	slot, _ := p.SlotState("exec-slot")
	if slot.Owner != "settle-high" || slot.State != impl.SlotStateOccupied {
		t.Fatalf("slot after handoff=%+v", slot)
	}
	if nh, _ := p.TaskState("settle-high"); nh.State != impl.TaskStateRunning || nh.SlotID != "exec-slot" {
		t.Fatalf("new holder=%+v want running on exec-slot", nh)
	}
	mustChain(t, p, "settle-high", []string{"settle-high"})
	mustChain(t, p, "export-mid-2", []string{"export-mid-2", "settle-high"})
	mustChain(t, p, "export-mid-1", []string{"export-mid-1", "settle-high"})

	don2, err := p.Donate("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if don2.Boosted != 2 {
		t.Fatalf("second donation Boosted=%d want 2 surviving edges", don2.Boosted)
	}
	mustPriority(t, p, "settle-high", 9)

	rel2, err := p.ReleaseSlot("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if rel2.Handoff != "export-mid-2" || rel2.Restored != 1 {
		t.Fatalf("second release=%+v want handoff export-mid-2", rel2)
	}
	mustChain(t, p, "export-mid-1", []string{"export-mid-1", "export-mid-2"})

	rel3, err := p.ReleaseSlot("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if rel3.Handoff != "export-mid-1" {
		t.Fatalf("third release handoff=%q want export-mid-1", rel3.Handoff)
	}

	rel4, err := p.ReleaseSlot("exec-slot")
	if err != nil {
		t.Fatal(err)
	}
	if rel4.Handoff != "" || rel4.Restored != 1 {
		t.Fatalf("fourth release=%+v want idle handoff", rel4)
	}
	if _, err := p.ReleaseSlot("exec-slot"); !errors.Is(err, impl.ErrSlotIdle) {
		t.Fatalf("fifth release err=%v want ErrSlotIdle", err)
	}
	slot, _ = p.SlotState("exec-slot")
	if slot.State != impl.SlotStateIdle || slot.Owner != "" {
		t.Fatalf("final slot=%+v want idle empty owner", slot)
	}
}

// TestZZCancelHolderUnwind verifies holder cancellation runs release first,
// restores the base value once and never leaves the boost on the next holder.
func TestZZCancelHolderUnwind(t *testing.T) {
	p := newAuditPool()
	mustSubmit(t, p, "holder-a", 1)
	mustSubmit(t, p, "wait-b", 9)
	mustSubmit(t, p, "wait-c", 5)
	mustAcquire(t, p, "slot-z", "holder-a")
	mustWait(t, p, "slot-z", "wait-b")
	mustWait(t, p, "slot-z", "wait-c")
	if _, err := p.Donate("slot-z"); err != nil {
		t.Fatal(err)
	}
	mustPriority(t, p, "holder-a", 9)

	result, err := p.CancelTask("holder-a")
	if err != nil {
		t.Fatal(err)
	}
	if result.Restored != 1 || result.Handoff != "wait-b" {
		t.Fatalf("cancel holder result=%+v want Restored=1 Handoff=wait-b", result)
	}
	if cancelled, _ := p.TaskState("holder-a"); cancelled.State != impl.TaskStateCanceled {
		t.Fatalf("holder-a state=%q want canceled", cancelled.State)
	}
	mustPriority(t, p, "holder-a", 1)

	slot, _ := p.SlotState("slot-z")
	if slot.Owner != "wait-b" || slot.State != impl.SlotStateOccupied {
		t.Fatalf("slot after holder cancel=%+v", slot)
	}
	if next, _ := p.TaskState("wait-b"); next.State != impl.TaskStateRunning || next.EffectivePriority != 9 {
		t.Fatalf("next holder=%+v want running effective 9 (its own base)", next)
	}
	mustPriority(t, p, "wait-c", 5)
	mustChain(t, p, "wait-c", []string{"wait-c", "wait-b"})
	mustChain(t, p, "wait-b", []string{"wait-b"})

	data, err := p.ExportGraph()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"state": "undone"`)) {
		t.Fatalf("export must retain the revoked winner edge as undone:\n%s", data)
	}
	restored := newAuditPool()
	if err := restored.RestoreGraph(data); err != nil {
		t.Fatalf("restore after holder cancel: %v", err)
	}
	mustPriority(t, restored, "holder-a", 1)
	mustPriority(t, restored, "wait-b", 9)
	mustPriority(t, restored, "wait-c", 5)
	mustChain(t, restored, "wait-c", []string{"wait-c", "wait-b"})
	mustChain(t, restored, "wait-b", []string{"wait-b"})

	if _, err := p.CancelTask("holder-a"); err != nil {
		t.Fatalf("double cancel should be a no-op, got %v", err)
	}
}

// TestZZWaiterCancelOnlyRemovesOwnEdge checks queued/waiter cancellation scope.
func TestZZWaiterCancelOnlyRemovesOwnEdge(t *testing.T) {
	p := newAuditPool()
	mustSubmit(t, p, "owner-a", 2)
	mustSubmit(t, p, "wait-b", 7)
	mustSubmit(t, p, "wait-c", 5)
	mustSubmit(t, p, "wait-d", 6)
	mustAcquire(t, p, "slot-q", "owner-a")
	mustWait(t, p, "slot-q", "wait-b")
	mustWait(t, p, "slot-q", "wait-c")
	mustWait(t, p, "slot-q", "wait-d")

	result, err := p.CancelTask("wait-c")
	if err != nil {
		t.Fatal(err)
	}
	if result.Restored != 0 || result.Handoff != "" {
		t.Fatalf("waiter cancel result=%+v want no restore/handoff", result)
	}
	if cancelled, _ := p.TaskState("wait-c"); cancelled.State != impl.TaskStateCanceled {
		t.Fatalf("wait-c state=%q want canceled", cancelled.State)
	}
	mustChain(t, p, "wait-c", []string{"wait-c"})
	mustChain(t, p, "wait-b", []string{"wait-b", "owner-a"})
	mustChain(t, p, "wait-d", []string{"wait-d", "owner-a"})

	rel, err := p.ReleaseSlot("slot-q")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Handoff != "wait-b" {
		t.Fatalf("release handoff=%q want wait-b (base 7 highest remaining)", rel.Handoff)
	}
}

// TestZZSnapshotRoundTripAndCorruption covers export/restore fidelity and the
// all-or-nothing bad-payload contract.
func TestZZSnapshotRoundTripAndCorruption(t *testing.T) {
	good := newAuditPool()
	mustSubmit(t, good, "a", 2)
	mustSubmit(t, good, "b", 7)
	mustSubmit(t, good, "c", 5)
	mustAcquire(t, good, "slot-1", "a")
	mustWait(t, good, "slot-1", "b")
	mustWait(t, good, "slot-1", "c")
	if _, err := good.Donate("slot-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := good.CancelTask("c"); err != nil {
		t.Fatal(err)
	}
	data, err := good.ExportGraph()
	if err != nil {
		t.Fatal(err)
	}
	clone := newAuditPool()
	if err := clone.RestoreGraph(data); err != nil {
		t.Fatalf("valid restore: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		want, _ := good.EffectivePriority(id)
		mustPriority(t, clone, id, want)
		gt, _ := good.TaskState(id)
		ct, ok := clone.TaskState(id)
		if !ok || ct.State != gt.State || ct.SlotID != gt.SlotID || ct.BasePriority != gt.BasePriority {
			t.Fatalf("task %s mismatch after restore: good=%+v clone=%+v", id, gt, ct)
		}
		gc, _ := good.WaitChain(id)
		mustChain(t, clone, id, gc)
	}
	gs, _ := good.SlotState("slot-1")
	cs, ok := clone.SlotState("slot-1")
	if !ok || cs != gs {
		t.Fatalf("slot mismatch good=%+v clone=%+v", gs, cs)
	}
	mustChain(t, clone, "b", []string{"b", "a"})
	mustChain(t, clone, "c", []string{"c"})

	seed := newAuditPool()
	mustSubmit(t, seed, "keep", 2)
	before, err := seed.ExportGraph()
	if err != nil {
		t.Fatal(err)
	}
	corrupt := [][]byte{
		[]byte(`{"tasks":[{"id":"a"`),
		[]byte(`not json at all`),
		[]byte(`{"schema":2,"tasks":[],"slots":[],"edges":[]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"x","base_priority":0,"effective_priority":0,"state":"queued","slot_id":""}],"slots":[],"edges":[]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"a","base_priority":2,"effective_priority":2,"state":"running","slot_id":"s1"}],"slots":[{"id":"s1","owner":"ghost","state":"occupied"}],"edges":[]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"a","base_priority":2,"effective_priority":2,"state":"running","slot_id":"s1"},{"id":"b","base_priority":3,"effective_priority":3,"state":"blocked","slot_id":""}],"slots":[{"id":"s1","owner":"a","state":"occupied"}],"edges":[{"seq":1,"waiter":"ghost","holder":"a","slot_id":"s1","waiter_base":3,"donated_priority":0,"state":"active"}]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"a","base_priority":2,"effective_priority":2,"state":"running","slot_id":"s1"},{"id":"b","base_priority":3,"effective_priority":3,"state":"running","slot_id":"s2"}],"slots":[{"id":"s1","owner":"a","state":"occupied"},{"id":"s2","owner":"b","state":"occupied"}],"edges":[{"seq":1,"waiter":"b","holder":"x","slot_id":"s1","waiter_base":3,"donated_priority":0,"state":"active"}]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"a","base_priority":2,"effective_priority":2,"state":"running","slot_id":"s1"},{"id":"b","base_priority":3,"effective_priority":3,"state":"running","slot_id":"s2"}],"slots":[{"id":"s1","owner":"a","state":"occupied"},{"id":"s2","owner":"b","state":"occupied"}],"edges":[{"seq":1,"waiter":"b","holder":"a","slot_id":"s1","waiter_base":3,"donated_priority":0,"state":"active"},{"seq":2,"waiter":"a","holder":"b","slot_id":"s2","waiter_base":2,"donated_priority":0,"state":"active"}]}`),
		[]byte(`{"schema":1,"tasks":[{"id":"a","base_priority":2,"effective_priority":2,"state":"running","slot_id":"s1"},{"id":"b","base_priority":3,"effective_priority":3,"state":"running","slot_id":"s2"},{"id":"c","base_priority":4,"effective_priority":4,"state":"blocked","slot_id":""}],"slots":[{"id":"s1","owner":"a","state":"occupied"},{"id":"s2","owner":"c","state":"occupied"}],"edges":[{"seq":1,"waiter":"b","holder":"a","slot_id":"s1","waiter_base":3,"donated_priority":0,"state":"active"},{"seq":2,"waiter":"b","holder":"c","slot_id":"s2","waiter_base":3,"donated_priority":0,"state":"active"}]}`),
	}
	for i, payload := range corrupt {
		if err := seed.RestoreGraph(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("corrupt payload #%d restore err=%v want ErrBadSnapshot", i, err)
		}
		keep, ok := seed.TaskState("keep")
		if !ok || keep.State != impl.TaskStateQueued || keep.EffectivePriority != 2 {
			t.Fatalf("seed graph damaged after corrupt #%d: %+v ok=%v", i, keep, ok)
		}
		after, err := seed.ExportGraph()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("seed export changed after corrupt payload #%d", i)
		}
	}
}

// TestZZCapsAreHardAndOrdered checks task/edge/priority caps and that rejected
// registrations leave existing content untouched.
func TestZZCapsAreHardAndOrdered(t *testing.T) {
	p := impl.NewReqPriorityDonationPool(impl.DonationConfig{MaxTasks: 2, MaxWaitEdges: 2, MaxPriority: 3})
	p.SetNow(auditClock)
	if _, err := p.Submit("t1", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Submit("t2", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Submit("t3", 2); !errors.Is(err, impl.ErrTaskLimit) {
		t.Fatalf("task over cap err=%v want ErrTaskLimit", err)
	}
	if _, err := p.Submit("t1", 2); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate at cap err=%v want ErrTaskExists", err)
	}
	if _, err := p.Submit("t3", 4); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("priority over MaxPriority err=%v want ErrInvalidPriority", err)
	}
	if _, err := p.Submit("  ", 1); !errors.Is(err, impl.ErrInvalidTaskID) {
		t.Fatalf("blank id err=%v want ErrInvalidTaskID", err)
	}

	cp := impl.NewReqPriorityDonationPool(impl.DonationConfig{MaxTasks: 16, MaxWaitEdges: 2, MaxPriority: 10})
	cp.SetNow(auditClock)
	mustSubmit(t, cp, "h", 2)
	mustSubmit(t, cp, "w1", 4)
	mustSubmit(t, cp, "w2", 5)
	mustSubmit(t, cp, "w3", 6)
	mustAcquire(t, cp, "s", "h")
	mustWait(t, cp, "s", "w1")
	mustWait(t, cp, "s", "w2")
	if _, err := cp.Wait("s", "w3"); !errors.Is(err, impl.ErrEdgeLimit) {
		t.Fatalf("edge over cap err=%v want ErrEdgeLimit", err)
	}
	mustChain(t, cp, "w3", []string{"w3"})
	if _, err := cp.CancelTask("w1"); err != nil {
		t.Fatal(err)
	}
	mustWait(t, cp, "s", "w3")
	mustChain(t, cp, "w3", []string{"w3", "h"})
}

// TestZZConcurrentAcquireSingleWinner hammers one slot from many tasks.
func TestZZConcurrentAcquireSingleWinner(t *testing.T) {
	p := newAuditPool()
	const n = 64
	for i := 0; i < n; i++ {
		mustSubmit(t, p, fmt.Sprintf("racer-%02d", i), 1+(i%10))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, busy := 0, 0
	winner := ""
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("racer-%02d", i)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			slot, err := p.AcquireSlot("race-slot", id)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
				winner = slot.Owner
			case errors.Is(err, impl.ErrSlotBusy):
				busy++
			default:
				t.Errorf("AcquireSlot(%s) unexpected error: %v", id, err)
			}
		}(id)
	}
	close(start)
	wg.Wait()
	if wins != 1 || busy != n-1 {
		t.Fatalf("concurrent acquire wins=%d busy=%d want 1 and %d", wins, busy, n-1)
	}
	slot, ok := p.SlotState("race-slot")
	if !ok || slot.Owner != winner || slot.State != impl.SlotStateOccupied {
		t.Fatalf("winning slot=%+v ok=%v winner=%s", slot, ok, winner)
	}
	if _, err := p.ReleaseSlot("race-slot"); err != nil {
		t.Fatalf("release winner slot: %v", err)
	}
}

// TestZZConcurrentMixedStress exercises every entry point under contention; it
// is mainly meaningful under `go test -race`.
func TestZZConcurrentMixedStress(t *testing.T) {
	p := newAuditPool()
	for i := 0; i < 12; i++ {
		mustSubmit(t, p, fmt.Sprintf("stress-%d", i), 1+i%10)
	}
	mustAcquire(t, p, "slot-a", "stress-0")
	mustAcquire(t, p, "slot-b", "stress-1")

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(goroutine int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch (goroutine + i) % 8 {
				case 0:
					_, _ = p.Wait("slot-a", fmt.Sprintf("stress-%d", 2+(goroutine+i)%10))
				case 1:
					_, _ = p.Wait("slot-b", fmt.Sprintf("stress-%d", 2+(goroutine+i)%10))
				case 2:
					_, _ = p.Donate("slot-a")
				case 3:
					_, _ = p.Donate("slot-b")
				case 4:
					_, _ = p.EffectivePriority(fmt.Sprintf("stress-%d", i%12))
				case 5:
					_, _ = p.WaitChain(fmt.Sprintf("stress-%d", 2+i%10))
				case 6:
					_, _ = p.ExportGraph()
				case 7:
					_, _ = p.SlotState("slot-a")
				}
			}
		}(g)
	}
	wg.Wait()

	for _, slotID := range []string{"slot-a", "slot-b"} {
		slot, ok := p.SlotState(slotID)
		if !ok {
			t.Fatalf("slot %s missing after stress", slotID)
		}
		if slot.State == impl.SlotStateOccupied {
			owner, ok := p.TaskState(slot.Owner)
			if !ok || owner.SlotID != slotID {
				t.Fatalf("ownership mismatch slot=%+v owner=%+v ok=%v", slot, owner, ok)
			}
		}
	}
	data, err := p.ExportGraph()
	if err != nil {
		t.Fatal(err)
	}
	clone := newAuditPool()
	if err := clone.RestoreGraph(data); err != nil {
		t.Fatalf("restore after concurrent stress: %v", err)
	}
}
