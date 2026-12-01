package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-10"
)

var bulkheadBaseTime = time.Date(2026, 4, 7, 9, 0, 0, 0, time.UTC)

func newBulkheadPool(maxBulkheads, maxQueueDepth int) *impl.ReqBulkheadPartitionPool {
	return impl.NewReqBulkheadPartitionPool(impl.BulkheadPoolConfig{
		MaxBulkheads:  maxBulkheads,
		MaxQueueDepth: maxQueueDepth,
	})
}

func createBulkhead(t *testing.T, p *impl.ReqBulkheadPartitionPool, category string, capacity int) impl.RequestBulkhead {
	t.Helper()
	bulkhead, err := p.CreateBulkhead(category, capacity)
	if err != nil {
		t.Fatalf("CreateBulkhead(%q,%d) failed: %v", category, capacity, err)
	}
	return bulkhead
}

func admitRequest(t *testing.T, p *impl.ReqBulkheadPartitionPool, category, requestID string) impl.BulkheadSlot {
	t.Helper()
	slot, err := p.Admit(category, requestID)
	if err != nil {
		t.Fatalf("Admit(%q,%q) failed: %v", category, requestID, err)
	}
	return slot
}

func enqueueRequest(t *testing.T, p *impl.ReqBulkheadPartitionPool, category, requestID string) impl.QueuedRequest {
	t.Helper()
	queued, err := p.Enqueue(category, requestID)
	if err != nil {
		t.Fatalf("Enqueue(%q,%q) failed: %v", category, requestID, err)
	}
	return queued
}

func TestCreateBulkheadStartsActiveWithGenerationOne(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)

	bulkhead := createBulkhead(t, pool, "realtime", 2)
	if bulkhead.Category != "realtime" {
		t.Fatalf("category = %q, want realtime", bulkhead.Category)
	}
	if bulkhead.Generation != 1 {
		t.Fatalf("generation = %d, want 1", bulkhead.Generation)
	}
	if bulkhead.Capacity != 2 || bulkhead.Occupied != 0 || bulkhead.Queued != 0 {
		t.Fatalf("new bulkhead counters = %+v, want capacity 2 with no occupancy", bulkhead)
	}
	if bulkhead.State != impl.BulkheadStateActive {
		t.Fatalf("state = %q, want %q", bulkhead.State, impl.BulkheadStateActive)
	}
	if !bulkhead.CreatedAt.Equal(bulkheadBaseTime) {
		t.Fatalf("created at = %v, want %v", bulkhead.CreatedAt, bulkheadBaseTime)
	}
	if _, err := pool.CreateBulkhead("realtime", 2); !errors.Is(err, impl.ErrBulkheadExists) {
		t.Fatalf("duplicate create error = %v, want ErrBulkheadExists", err)
	}
	if _, err := pool.CreateBulkhead("   ", 2); !errors.Is(err, impl.ErrInvalidCategory) {
		t.Fatalf("blank category error = %v, want ErrInvalidCategory", err)
	}
}

func TestNonPositiveCapacityRejected(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)

	if _, err := pool.CreateBulkhead("batch", 0); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("zero capacity error = %v, want ErrInvalidCapacity", err)
	}
	if _, err := pool.CreateBulkhead("batch", -2); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("negative capacity error = %v, want ErrInvalidCapacity", err)
	}
	createBulkhead(t, pool, "batch", 1)
}

func TestBulkheadLimitEnforced(t *testing.T) {
	pool := newBulkheadPool(1, 4)
	pool.SetNow(bulkheadBaseTime)

	createBulkhead(t, pool, "first", 1)
	if _, err := pool.CreateBulkhead("second", 1); !errors.Is(err, impl.ErrBulkheadLimit) {
		t.Fatalf("second bulkhead error = %v, want ErrBulkheadLimit", err)
	}
	if _, ok := pool.BulkheadState("second"); ok {
		t.Fatal("rejected bulkhead was created")
	}
}

func TestAdmitOccupiesLowestFreeSlot(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "realtime", 2)

	first := admitRequest(t, pool, "realtime", "req-1")
	if first.Index != 0 || first.State != impl.SlotStateOccupied {
		t.Fatalf("first slot = %+v, want index 0 occupied", first)
	}
	if first.Generation != 1 {
		t.Fatalf("slot generation = %d, want 1", first.Generation)
	}
	if !first.AdmittedAt.Equal(bulkheadBaseTime) {
		t.Fatalf("admitted at = %v, want %v", first.AdmittedAt, bulkheadBaseTime)
	}
	second := admitRequest(t, pool, "realtime", "req-2")
	if second.Index != 1 {
		t.Fatalf("second slot index = %d, want 1", second.Index)
	}

	bulkhead, ok := pool.BulkheadState("realtime")
	if !ok {
		t.Fatal("bulkhead missing after admits")
	}
	if bulkhead.Occupied != 2 || bulkhead.State != impl.BulkheadStateSaturated {
		t.Fatalf("bulkhead after admits = %+v, want saturated with 2 occupied", bulkhead)
	}
	slots := pool.Slots("realtime")
	if len(slots) != 2 || slots[0].RequestID != "req-1" || slots[1].RequestID != "req-2" {
		t.Fatalf("slots = %+v, want req-1 then req-2", slots)
	}
}

func TestAdmitRejectsWhenCategoryFull(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	createBulkhead(t, pool, "realtime", 2)

	admitRequest(t, pool, "batch", "req-1")
	if _, err := pool.Admit("batch", "req-2"); !errors.Is(err, impl.ErrBulkheadFull) {
		t.Fatalf("second admit error = %v, want ErrBulkheadFull", err)
	}
	bulkhead, ok := pool.BulkheadState("batch")
	if !ok || bulkhead.Occupied != 1 {
		t.Fatalf("bulkhead after rejected admit = %+v, want occupied 1", bulkhead)
	}
	if got := len(pool.Slots("batch")); got != 1 {
		t.Fatalf("batch slot count = %d, want 1", got)
	}
	other := admitRequest(t, pool, "realtime", "req-b")
	if other.Index != 0 {
		t.Fatalf("other category slot index = %d, want 0", other.Index)
	}
	realtime, ok := pool.BulkheadState("realtime")
	if !ok || realtime.Occupied != 1 || realtime.State != impl.BulkheadStateActive {
		t.Fatalf("other category after batch full = %+v, want one occupied active slot", realtime)
	}
}

func TestAdmitUnknownCategoryRejected(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)

	if _, err := pool.Admit("missing", "req-1"); !errors.Is(err, impl.ErrCategoryNotFound) {
		t.Fatalf("unknown category admit error = %v, want ErrCategoryNotFound", err)
	}
	if _, err := pool.Enqueue("missing", "req-2"); !errors.Is(err, impl.ErrCategoryNotFound) {
		t.Fatalf("unknown category enqueue error = %v, want ErrCategoryNotFound", err)
	}
}

func TestDuplicateRequestRejected(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 2)

	admitRequest(t, pool, "batch", "req-1")
	if _, err := pool.Admit("batch", "req-1"); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate admit error = %v, want ErrRequestExists", err)
	}
	if got := len(pool.Slots("batch")); got != 1 {
		t.Fatalf("slot count after duplicate = %d, want 1", got)
	}
}

func TestEnqueueOrdersWaitingRequests(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")

	first := enqueueRequest(t, pool, "batch", "req-2")
	if first.Position != 1 || first.State != impl.QueuedStateWaiting {
		t.Fatalf("first queued = %+v, want position 1 waiting", first)
	}
	second := enqueueRequest(t, pool, "batch", "req-3")
	if second.Position != 2 {
		t.Fatalf("second queue position = %d, want 2", second.Position)
	}

	pending := pool.Pending("batch")
	if len(pending) != 2 || pending[0].RequestID != "req-2" || pending[1].RequestID != "req-3" {
		t.Fatalf("pending = %+v, want req-2 then req-3", pending)
	}
	bulkhead, ok := pool.BulkheadState("batch")
	if !ok || bulkhead.Queued != 2 {
		t.Fatalf("bulkhead queued = %+v, want 2", bulkhead)
	}
}

func TestCompletePromotesQueuedHead(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")
	enqueueRequest(t, pool, "batch", "req-2")
	enqueueRequest(t, pool, "batch", "req-3")

	result, err := pool.Complete("batch", "req-1", true)
	if err != nil {
		t.Fatalf("Complete(req-1) failed: %v", err)
	}
	if !result.Succeeded || result.Reason != impl.CompleteReasonCompleted {
		t.Fatalf("completion = %+v, want successful completion", result)
	}
	if result.ReleasedIndex != 0 {
		t.Fatalf("released slot index = %d, want 0", result.ReleasedIndex)
	}
	if result.PromotedRequestID != "req-2" || result.PromotedSlotIndex != 0 {
		t.Fatalf("promotion = %q at %d, want req-2 at 0", result.PromotedRequestID, result.PromotedSlotIndex)
	}
	slots := pool.Slots("batch")
	if len(slots) != 1 || slots[0].RequestID != "req-2" {
		t.Fatalf("slots after promotion = %+v, want only req-2", slots)
	}
	pending := pool.Pending("batch")
	if len(pending) != 1 || pending[0].RequestID != "req-3" || pending[0].Position != 1 {
		t.Fatalf("pending after promotion = %+v, want req-3 at position 1", pending)
	}
}

func TestQueueDepthIsHardLimit(t *testing.T) {
	pool := newBulkheadPool(3, 1)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")
	enqueueRequest(t, pool, "batch", "req-2")

	if _, err := pool.Enqueue("batch", "req-3"); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("queue overflow error = %v, want ErrQueueFull", err)
	}
	if got := len(pool.Pending("batch")); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestBeginDrainRejectsNewRequestsAndClearsQueue(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")
	enqueueRequest(t, pool, "batch", "req-2")

	drained, err := pool.BeginDrain("batch")
	if err != nil {
		t.Fatalf("BeginDrain failed: %v", err)
	}
	if drained.State != impl.BulkheadStateDraining || drained.Occupied != 1 {
		t.Fatalf("draining bulkhead = %+v, want draining with one in flight", drained)
	}
	if _, err := pool.Admit("batch", "req-3"); !errors.Is(err, impl.ErrBulkheadDraining) {
		t.Fatalf("admit while draining error = %v, want ErrBulkheadDraining", err)
	}
	if _, err := pool.Enqueue("batch", "req-4"); !errors.Is(err, impl.ErrBulkheadDraining) {
		t.Fatalf("enqueue while draining error = %v, want ErrBulkheadDraining", err)
	}
	if got := len(pool.Pending("batch")); got != 0 {
		t.Fatalf("pending after drain = %d, want 0", got)
	}
	drainedQueue := pool.DrainedRequests("batch")
	if len(drainedQueue) != 1 || drainedQueue[0].RequestID != "req-2" || drainedQueue[0].State != impl.QueuedStateDrained {
		t.Fatalf("drained queue = %+v, want req-2 marked drained", drainedQueue)
	}
	if got := len(pool.Slots("batch")); got != 1 {
		t.Fatalf("in-flight slots after drain = %d, want 1", got)
	}
}

func TestShrinkWaitsForInFlightThenRemoves(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")

	first, err := pool.Shrink("batch")
	if err != nil {
		t.Fatalf("first Shrink failed: %v", err)
	}
	if first.Removed {
		t.Fatalf("shrink with in-flight removed bulkhead: %+v", first)
	}
	if first.InFlight != 1 {
		t.Fatalf("shrink in-flight = %d, want 1", first.InFlight)
	}
	bulkhead, ok := pool.BulkheadState("batch")
	if !ok || bulkhead.State != impl.BulkheadStateDraining {
		t.Fatalf("bulkhead after shrink = %+v, want draining", bulkhead)
	}

	if _, err := pool.Complete("batch", "req-1", true); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	second, err := pool.Shrink("batch")
	if err != nil {
		t.Fatalf("second Shrink failed: %v", err)
	}
	if !second.Removed || second.ReleasedSlots != 1 {
		t.Fatalf("second shrink = %+v, want removed with one released slot", second)
	}
	bulkhead, ok = pool.BulkheadState("batch")
	if !ok || bulkhead.State != impl.BulkheadStateRemoved || bulkhead.RemovedAt.IsZero() {
		t.Fatalf("bulkhead after removal = %+v, want removed with timestamp", bulkhead)
	}
}

func TestRemoveRequiresDrainingAndNoInFlight(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")

	if _, err := pool.Remove("batch"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("remove active bulkhead error = %v, want ErrStateConflict", err)
	}
	if _, err := pool.BeginDrain("batch"); err != nil {
		t.Fatalf("BeginDrain failed: %v", err)
	}
	if _, err := pool.Remove("batch"); !errors.Is(err, impl.ErrInFlightRemaining) {
		t.Fatalf("remove with in-flight error = %v, want ErrInFlightRemaining", err)
	}
	if _, err := pool.Complete("batch", "req-1", true); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	receipt, err := pool.Remove("batch")
	if err != nil {
		t.Fatalf("Remove after drain failed: %v", err)
	}
	if !receipt.Removed || receipt.Generation != 1 || receipt.ReleasedSlots != 1 {
		t.Fatalf("removal receipt = %+v, want generation 1 with one slot released", receipt)
	}
	if got := len(pool.Slots("batch")); got != 0 {
		t.Fatalf("slots after removal = %d, want 0", got)
	}
}

func TestRebuildUsesNewGenerationAndFreshSlots(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")
	if _, err := pool.BeginDrain("batch"); err != nil {
		t.Fatalf("BeginDrain failed: %v", err)
	}
	if _, err := pool.Complete("batch", "req-1", true); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := pool.Remove("batch"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}

	rebuilt := createBulkhead(t, pool, "batch", 2)
	if rebuilt.Generation != 2 {
		t.Fatalf("rebuilt generation = %d, want 2", rebuilt.Generation)
	}
	if rebuilt.State != impl.BulkheadStateActive || rebuilt.Occupied != 0 {
		t.Fatalf("rebuilt bulkhead = %+v, want fresh active bulkhead", rebuilt)
	}
	if got := len(pool.Slots("batch")); got != 0 {
		t.Fatalf("rebuilt slots = %d, want 0", got)
	}
	receipts := pool.RemovedReceipts()
	if len(receipts) != 1 || receipts[0].Generation != 1 {
		t.Fatalf("removal receipts = %+v, want one receipt for generation 1", receipts)
	}
}

func TestSnapshotRestorePreservesSlotsQueueAndStats(t *testing.T) {
	pool := newBulkheadPool(3, 4)
	pool.SetNow(bulkheadBaseTime)
	createBulkhead(t, pool, "batch", 1)
	admitRequest(t, pool, "batch", "req-1")
	enqueueRequest(t, pool, "batch", "req-2")

	data, err := pool.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBulkheadPool(3, 4)
	restored.SetNow(bulkheadBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	bulkhead, ok := restored.BulkheadState("batch")
	if !ok || bulkhead.Occupied != 1 || bulkhead.Queued != 1 {
		t.Fatalf("restored bulkhead = %+v, want one occupied and one queued", bulkhead)
	}
	slots := restored.Slots("batch")
	if len(slots) != 1 || slots[0].RequestID != "req-1" {
		t.Fatalf("restored slots = %+v, want req-1", slots)
	}
	pending := restored.Pending("batch")
	if len(pending) != 1 || pending[0].RequestID != "req-2" || pending[0].Position != 1 {
		t.Fatalf("restored pending = %+v, want req-2 at position 1", pending)
	}
	stats := restored.PoolStats()
	if stats.Bulkheads != 1 || stats.Occupied != 1 || stats.Queued != 1 {
		t.Fatalf("restored stats = %+v, want one bulkhead with one occupied and one queued", stats)
	}

	if err := restored.Restore([]byte("{\"bulkheads\":[")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Slots("batch")); got != 1 {
		t.Fatalf("slots after malformed restore = %d, want 1", got)
	}
}
