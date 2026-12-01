package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-03"
)

var donationBaseTime = time.Date(2026, 4, 6, 2, 17, 0, 0, time.UTC)

func newDonationPool() *impl.ReqPriorityDonationPool {
	return impl.NewReqPriorityDonationPool(impl.DonationConfig{
		MaxTasks:     32,
		MaxWaitEdges: 32,
		MaxPriority:  10,
	})
}

func submitDonationTask(t *testing.T, p *impl.ReqPriorityDonationPool, id string, base int) {
	t.Helper()
	if _, err := p.Submit(id, base); err != nil {
		t.Fatalf("Submit(%q,%d) failed: %v", id, base, err)
	}
}

func acquireDonationSlot(t *testing.T, p *impl.ReqPriorityDonationPool, slotID, taskID string) impl.DonationSlot {
	t.Helper()
	slot, err := p.AcquireSlot(slotID, taskID)
	if err != nil {
		t.Fatalf("AcquireSlot(%q,%q) failed: %v", slotID, taskID, err)
	}
	return slot
}

func waitDonationEdge(t *testing.T, p *impl.ReqPriorityDonationPool, slotID, waiterID string) impl.WaitResult {
	t.Helper()
	result, err := p.Wait(slotID, waiterID)
	if err != nil {
		t.Fatalf("Wait(%q,%q) failed: %v", slotID, waiterID, err)
	}
	return result
}

func requireDonationPriority(t *testing.T, p *impl.ReqPriorityDonationPool, taskID string, want int) {
	t.Helper()
	got, err := p.EffectivePriority(taskID)
	if err != nil {
		t.Fatalf("EffectivePriority(%q) failed: %v", taskID, err)
	}
	if got != want {
		t.Fatalf("EffectivePriority(%q) = %d, want %d", taskID, got, want)
	}
}

func TestSubmitTaskStartsQueued(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)

	task, err := p.Submit("a", 3)
	if err != nil {
		t.Fatalf("Submit(a,3) failed: %v", err)
	}
	if task.State != impl.TaskStateQueued {
		t.Fatalf("new task state = %q, want %q", task.State, impl.TaskStateQueued)
	}
	if task.BasePriority != 3 || task.EffectivePriority != 3 {
		t.Fatalf("new task priorities = base %d effective %d, want 3 and 3", task.BasePriority, task.EffectivePriority)
	}
	if _, err := p.Submit("a", 5); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate Submit error = %v, want ErrTaskExists", err)
	}
	if _, err := p.Submit("   ", 2); !errors.Is(err, impl.ErrInvalidTaskID) {
		t.Fatalf("blank Submit error = %v, want ErrInvalidTaskID", err)
	}
	if _, err := p.Submit("b", 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("zero priority Submit error = %v, want ErrInvalidPriority", err)
	}
}

func TestAcquireSlotExclusive(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 4)

	slot := acquireDonationSlot(t, p, "slot-1", "a")
	if slot.Owner != "a" || slot.State != impl.SlotStateOccupied {
		t.Fatalf("acquired slot = %+v, want owner a and occupied", slot)
	}
	task, ok := p.TaskState("a")
	if !ok {
		t.Fatal("TaskState(a) missing after acquire")
	}
	if task.State != impl.TaskStateRunning || task.SlotID != "slot-1" {
		t.Fatalf("holder task = %+v, want running on slot-1", task)
	}
	if _, err := p.AcquireSlot("slot-1", "b"); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("second owner error = %v, want ErrSlotBusy", err)
	}
	if _, err := p.AcquireSlot("slot-2", "a"); !errors.Is(err, impl.ErrTaskBusy) {
		t.Fatalf("second slot for same task error = %v, want ErrTaskBusy", err)
	}
}

func TestWaitRequiresOccupiedSlot(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 4)

	if _, err := p.Wait("slot-1", "b"); !errors.Is(err, impl.ErrSlotIdle) {
		t.Fatalf("Wait on idle slot error = %v, want ErrSlotIdle", err)
	}
	if _, err := p.Wait("slot-9", "b"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("Wait on unknown slot error = %v, want ErrSlotNotFound", err)
	}
	acquireDonationSlot(t, p, "slot-1", "a")
	if _, err := p.Wait("slot-1", "a"); !errors.Is(err, impl.ErrWaitSelf) {
		t.Fatalf("self wait error = %v, want ErrWaitSelf", err)
	}
	if _, err := p.Wait("slot-1", "ghost"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("unknown waiter error = %v, want ErrTaskNotFound", err)
	}
}

func TestWaitEdgeRecordedWithChain(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 7)
	acquireDonationSlot(t, p, "slot-1", "a")

	result := waitDonationEdge(t, p, "slot-1", "b")
	if result.Edge.Waiter != "b" || result.Edge.Holder != "a" || result.Edge.SlotID != "slot-1" {
		t.Fatalf("wait edge = %+v, want b waiting for a on slot-1", result.Edge)
	}
	if result.Edge.State != impl.EdgeStateActive {
		t.Fatalf("wait edge state = %q, want %q", result.Edge.State, impl.EdgeStateActive)
	}
	if len(result.Cycle) != 0 {
		t.Fatalf("cycle on simple wait = %v, want empty", result.Cycle)
	}
	chain, err := p.WaitChain("b")
	if err != nil {
		t.Fatalf("WaitChain(b) failed: %v", err)
	}
	if len(chain) != 2 || chain[0] != "b" || chain[1] != "a" {
		t.Fatalf("WaitChain(b) = %v, want [b a]", chain)
	}
	if _, err := p.Wait("slot-1", "b"); !errors.Is(err, impl.ErrEdgeExists) {
		t.Fatalf("duplicate wait error = %v, want ErrEdgeExists", err)
	}
}

func TestDonationRaisesHolderEffective(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 7)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")

	result, err := p.Donate("slot-1")
	if err != nil {
		t.Fatalf("Donate(slot-1) failed: %v", err)
	}
	if result.Boosted != 1 || result.Holder != "a" {
		t.Fatalf("donation result = %+v, want one boost to a", result)
	}
	if len(result.Sources) != 1 {
		t.Fatalf("donation sources = %v, want one edge", result.Sources)
	}
	source := result.Sources[0]
	if source.Waiter != "b" || source.WaiterBase != 7 || source.DonatedPriority != 7 {
		t.Fatalf("donation source = %+v, want waiter b with base 7 donated 7", source)
	}
	requireDonationPriority(t, p, "a", 7)
	requireDonationPriority(t, p, "b", 7)
	holder, ok := p.TaskState("a")
	if !ok {
		t.Fatal("TaskState(a) missing after donation")
	}
	if holder.State != impl.TaskStateBoosted || holder.BasePriority != 2 || holder.EffectivePriority != 7 {
		t.Fatalf("boosted holder = %+v, want boosted base 2 effective 7", holder)
	}
}

func TestReleaseRestoresBaseAndHandsOff(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 7)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")
	if _, err := p.Donate("slot-1"); err != nil {
		t.Fatalf("Donate(slot-1) failed: %v", err)
	}

	result, err := p.ReleaseSlot("slot-1")
	if err != nil {
		t.Fatalf("ReleaseSlot(slot-1) failed: %v", err)
	}
	if result.Restored != 1 || result.Handoff != "b" {
		t.Fatalf("release result = %+v, want one restore and handoff to b", result)
	}
	requireDonationPriority(t, p, "a", 2)
	released, ok := p.TaskState("a")
	if !ok || released.State != impl.TaskStateDone {
		t.Fatalf("released task = %+v, want done", released)
	}
	slot, ok := p.SlotState("slot-1")
	if !ok || slot.Owner != "b" || slot.State != impl.SlotStateOccupied {
		t.Fatalf("slot after handoff = %+v, want owner b and occupied", slot)
	}
	newHolder, ok := p.TaskState("b")
	if !ok || newHolder.State != impl.TaskStateRunning {
		t.Fatalf("handoff task = %+v, want running", newHolder)
	}

	if _, err := p.ReleaseSlot("slot-1"); err != nil {
		t.Fatalf("ReleaseSlot by new holder failed: %v", err)
	}
	slot, ok = p.SlotState("slot-1")
	if !ok || slot.State != impl.SlotStateIdle || slot.Owner != "" {
		t.Fatalf("slot after final release = %+v, want idle without owner", slot)
	}
	if _, err := p.ReleaseSlot("slot-1"); !errors.Is(err, impl.ErrSlotIdle) {
		t.Fatalf("release on idle slot error = %v, want ErrSlotIdle", err)
	}
}

func TestCycleRejectedWithoutPriorityChange(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 6)
	acquireDonationSlot(t, p, "slot-1", "a")
	acquireDonationSlot(t, p, "slot-2", "b")
	waitDonationEdge(t, p, "slot-1", "b")

	result, err := p.Wait("slot-2", "a")
	if !errors.Is(err, impl.ErrWaitCycle) {
		t.Fatalf("cycle wait error = %v, want ErrWaitCycle", err)
	}
	if len(result.Cycle) != 2 || result.Cycle[0] != "a" || result.Cycle[1] != "b" {
		t.Fatalf("cycle = %v, want [a b]", result.Cycle)
	}
	requireDonationPriority(t, p, "a", 2)
	requireDonationPriority(t, p, "b", 6)
	slot, ok := p.SlotState("slot-2")
	if !ok || slot.Owner != "b" {
		t.Fatalf("slot-2 after cycle rejection = %+v, want owner b", slot)
	}
}

func TestMediumTaskStaysBehindDonatedHolder(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 1)
	submitDonationTask(t, p, "b", 9)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")
	if _, err := p.Donate("slot-1"); err != nil {
		t.Fatalf("Donate(slot-1) failed: %v", err)
	}

	submitDonationTask(t, p, "c", 5)
	requireDonationPriority(t, p, "c", 5)
	requireDonationPriority(t, p, "a", 9)
	if _, err := p.AcquireSlot("slot-1", "c"); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("medium task acquire error = %v, want ErrSlotBusy", err)
	}
}

func TestCancelWaitingTaskRemovesEdge(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 7)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")

	result, err := p.CancelTask("b")
	if err != nil {
		t.Fatalf("CancelTask(b) failed: %v", err)
	}
	if result.Restored != 0 {
		t.Fatalf("cancel waiting task restored = %d, want 0", result.Restored)
	}
	task, ok := p.TaskState("b")
	if !ok || task.State != impl.TaskStateCanceled {
		t.Fatalf("cancelled waiter = %+v, want canceled", task)
	}
	chain, err := p.WaitChain("b")
	if err != nil {
		t.Fatalf("WaitChain(b) after cancel failed: %v", err)
	}
	if len(chain) != 1 || chain[0] != "b" {
		t.Fatalf("WaitChain(b) after cancel = %v, want [b]", chain)
	}
	if _, err := p.ReleaseSlot("slot-1"); err != nil {
		t.Fatalf("ReleaseSlot after waiter cancel failed: %v", err)
	}
	slot, ok := p.SlotState("slot-1")
	if !ok || slot.State != impl.SlotStateIdle {
		t.Fatalf("slot after release without waiters = %+v, want idle", slot)
	}
}

func TestCancelQueuedTask(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "c", 4)

	result, err := p.CancelTask("c")
	if err != nil {
		t.Fatalf("CancelTask(c) failed: %v", err)
	}
	if result.Handoff != "" || result.Restored != 0 {
		t.Fatalf("queued cancel result = %+v, want no handoff and no restore", result)
	}
	task, ok := p.TaskState("c")
	if !ok || task.State != impl.TaskStateCanceled {
		t.Fatalf("cancelled queued task = %+v, want canceled", task)
	}
	if _, err := p.CancelTask("ghost"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("cancel unknown task error = %v, want ErrTaskNotFound", err)
	}
}

func TestExportRestoreKeepsGraph(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 7)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")
	if _, err := p.Donate("slot-1"); err != nil {
		t.Fatalf("Donate(slot-1) failed: %v", err)
	}

	data, err := p.ExportGraph()
	if err != nil {
		t.Fatalf("ExportGraph failed: %v", err)
	}
	restored := newDonationPool()
	restored.SetNow(donationBaseTime.Add(time.Minute))
	if err := restored.RestoreGraph(data); err != nil {
		t.Fatalf("RestoreGraph failed: %v", err)
	}
	requireDonationPriority(t, restored, "a", 7)
	requireDonationPriority(t, restored, "b", 7)
	chain, err := restored.WaitChain("b")
	if err != nil {
		t.Fatalf("restored WaitChain(b) failed: %v", err)
	}
	if len(chain) != 2 || chain[0] != "b" || chain[1] != "a" {
		t.Fatalf("restored chain = %v, want [b a]", chain)
	}
	slot, ok := restored.SlotState("slot-1")
	if !ok || slot.Owner != "a" {
		t.Fatalf("restored slot = %+v, want owner a", slot)
	}
	if holder, ok := restored.TaskState("a"); !ok || holder.State != impl.TaskStateBoosted {
		t.Fatalf("restored holder = %+v, want boosted", holder)
	}
}

func TestRestoreRejectsMalformedGraph(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)

	if err := p.RestoreGraph([]byte(`{"tasks":[{"id":"a"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	task, ok := p.TaskState("a")
	if !ok {
		t.Fatal("existing task lost after malformed restore")
	}
	if task.State != impl.TaskStateQueued {
		t.Fatalf("existing task state = %q, want queued", task.State)
	}
	requireDonationPriority(t, p, "a", 2)
}

func TestEdgeLimitEnforced(t *testing.T) {
	p := impl.NewReqPriorityDonationPool(impl.DonationConfig{
		MaxTasks:     8,
		MaxWaitEdges: 1,
		MaxPriority:  10,
	})
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	submitDonationTask(t, p, "b", 4)
	submitDonationTask(t, p, "c", 6)
	acquireDonationSlot(t, p, "slot-1", "a")
	waitDonationEdge(t, p, "slot-1", "b")
	if _, err := p.Wait("slot-1", "c"); !errors.Is(err, impl.ErrEdgeLimit) {
		t.Fatalf("wait over edge cap error = %v, want ErrEdgeLimit", err)
	}
	chain, err := p.WaitChain("c")
	if err != nil {
		t.Fatalf("WaitChain(c) failed: %v", err)
	}
	if len(chain) != 1 || chain[0] != "c" {
		t.Fatalf("chain of rejected waiter = %v, want [c]", chain)
	}
}

func TestInvalidReferences(t *testing.T) {
	p := newDonationPool()
	p.SetNow(donationBaseTime)

	if _, err := p.EffectivePriority("ghost"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("priority of unknown task error = %v, want ErrTaskNotFound", err)
	}
	if _, err := p.WaitChain("ghost"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("chain of unknown task error = %v, want ErrTaskNotFound", err)
	}
	if _, err := p.Donate("slot-x"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("donation on unknown slot error = %v, want ErrSlotNotFound", err)
	}
	if _, err := p.ReleaseSlot("slot-x"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("release of unknown slot error = %v, want ErrSlotNotFound", err)
	}
	submitDonationTask(t, p, "a", 2)
	acquireDonationSlot(t, p, "slot-1", "a")
	if _, err := p.ReleaseSlot("slot-1"); err != nil {
		t.Fatalf("ReleaseSlot(slot-1) failed: %v", err)
	}
	if _, err := p.Donate("slot-1"); !errors.Is(err, impl.ErrSlotIdle) {
		t.Fatalf("donation on idle slot error = %v, want ErrSlotIdle", err)
	}
}

func TestTaskLimitEnforced(t *testing.T) {
	p := impl.NewReqPriorityDonationPool(impl.DonationConfig{
		MaxTasks:     1,
		MaxWaitEdges: 8,
		MaxPriority:  10,
	})
	p.SetNow(donationBaseTime)
	submitDonationTask(t, p, "a", 2)
	if _, err := p.Submit("b", 3); !errors.Is(err, impl.ErrTaskLimit) {
		t.Fatalf("second task error = %v, want ErrTaskLimit", err)
	}
	if _, err := p.Submit("a", 4); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate under full pool error = %v, want ErrTaskExists", err)
	}
}
