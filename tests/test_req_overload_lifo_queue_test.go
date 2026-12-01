package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-08"
)

var overloadBase = time.Date(2026, 3, 2, 20, 0, 0, 0, time.UTC)

func newOverloadQueue() *impl.ReqOverloadLifoQueue {
	return impl.NewReqOverloadLifoQueue(impl.QueueConfig{
		MaxEntries: 5,
		MaxWait:    20 * time.Minute,
	})
}

func enqueueOverload(t *testing.T, q *impl.ReqOverloadLifoQueue, reqID string) impl.OverloadEntry {
	t.Helper()
	entry, err := q.Enqueue(reqID)
	if err != nil {
		t.Fatalf("Enqueue(%q) failed: %v", reqID, err)
	}
	if entry.RequestID != reqID {
		t.Fatalf("Enqueue(%q) returned id %q", reqID, entry.RequestID)
	}
	return entry
}

func TestEnqueueRequiresIdentifierAndRejectsDuplicate(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)

	if _, err := q.Enqueue("   "); !errors.Is(err, impl.ErrInvalidRequestID) {
		t.Fatalf("blank enqueue error = %v, want ErrInvalidRequestID", err)
	}
	entry := enqueueOverload(t, q, "r-1")
	if entry.State != impl.EntryStateQueued {
		t.Fatalf("new entry state = %q, want %q", entry.State, impl.EntryStateQueued)
	}
	if !entry.EnqueuedAt.Equal(overloadBase) {
		t.Fatalf("new entry enqueued at = %v, want %v", entry.EnqueuedAt, overloadBase)
	}
	if _, err := q.Enqueue("r-1"); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate enqueue error = %v, want ErrEntryExists", err)
	}
	if got := q.Len(); got != 1 {
		t.Fatalf("Len after duplicate = %d, want 1", got)
	}
}

func TestEnqueueRejectsAtCapacity(t *testing.T) {
	q := impl.NewReqOverloadLifoQueue(impl.QueueConfig{MaxEntries: 1, MaxWait: time.Minute})
	q.SetNow(overloadBase)

	enqueueOverload(t, q, "r-1")
	if _, err := q.Enqueue("r-2"); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("enqueue at capacity error = %v, want ErrQueueFull", err)
	}
	entries := q.Entries()
	if len(entries) != 1 || entries[0].RequestID != "r-1" {
		t.Fatalf("entries after full queue = %+v, want only r-1", entries)
	}
	if got := q.PeekOrder(); len(got) != 1 || got[0] != "r-1" {
		t.Fatalf("PeekOrder after full queue = %v, want [r-1]", got)
	}
}

func TestNormalDequeueFollowsEnqueueOrder(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")
	q.SetNow(overloadBase.Add(time.Second))
	enqueueOverload(t, q, "r-2")

	result, err := q.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue failed: %v", err)
	}
	if result.Entry.RequestID != "r-1" {
		t.Fatalf("first dequeued = %q, want r-1", result.Entry.RequestID)
	}
	if result.Mode != impl.DequeueModeFifo {
		t.Fatalf("dequeue mode = %q, want %q", result.Mode, impl.DequeueModeFifo)
	}
	if len(result.Pruned) != 0 {
		t.Fatalf("pruned before any expiry = %+v, want none", result.Pruned)
	}
	if order := q.PeekOrder(); len(order) != 1 || order[0] != "r-2" {
		t.Fatalf("order after dequeue = %v, want [r-2]", order)
	}
}

func TestOverloadDequeueTakesNewestFirst(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	enqueueOverload(t, q, "r-old")
	q.SetNow(overloadBase.Add(time.Second))
	enqueueOverload(t, q, "r-new")

	order := q.PeekOrder()
	if len(order) != 2 || order[0] != "r-new" || order[1] != "r-old" {
		t.Fatalf("overload peek order = %v, want [r-new r-old]", order)
	}
	result, err := q.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue in overload failed: %v", err)
	}
	if result.Entry.RequestID != "r-new" {
		t.Fatalf("overload dequeue = %q, want r-new", result.Entry.RequestID)
	}
	if result.Mode != impl.DequeueModeLifo {
		t.Fatalf("overload dequeue mode = %q, want %q", result.Mode, impl.DequeueModeLifo)
	}
	if got := q.Len(); got != 1 {
		t.Fatalf("Len after overload dequeue = %d, want 1", got)
	}
	if entries := q.Entries(); entries[0].RequestID != "r-old" {
		t.Fatalf("remaining entry = %+v, want r-old", entries)
	}
}

func TestExitOverloadRestoresEnqueueOrder(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	enqueueOverload(t, q, "r-1")
	q.SetNow(overloadBase.Add(time.Second))
	enqueueOverload(t, q, "r-2")

	window, err := q.ExitOverload()
	if err != nil {
		t.Fatalf("ExitOverload failed: %v", err)
	}
	if window.State != impl.WindowStateDraining {
		t.Fatalf("window after exit = %q, want %q", window.State, impl.WindowStateDraining)
	}
	order := q.PeekOrder()
	if len(order) != 2 || order[0] != "r-1" || order[1] != "r-2" {
		t.Fatalf("order after exit = %v, want [r-1 r-2]", order)
	}
	result, err := q.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue after exit failed: %v", err)
	}
	if result.Entry.RequestID != "r-1" || result.Mode != impl.DequeueModeFifo {
		t.Fatalf("dequeue after exit = %+v, want r-1 in fifo mode", result)
	}
	if got := q.Len(); got != 1 {
		t.Fatalf("Len after dequeue = %d, want 1", got)
	}
}

func TestWindowTransitionsGuardStatesAndDrain(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if got := q.Window().State; got != impl.WindowStateNormal {
		t.Fatalf("initial window state = %q, want %q", got, impl.WindowStateNormal)
	}
	if _, err := q.ExitOverload(); !errors.Is(err, impl.ErrWindowState) {
		t.Fatalf("exit without window error = %v, want ErrWindowState", err)
	}
	if _, err := q.FinishDrain(); !errors.Is(err, impl.ErrWindowState) {
		t.Fatalf("finish without draining error = %v, want ErrWindowState", err)
	}
	enqueueOverload(t, q, "r-1")
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	if _, err := q.EnterOverload("again"); !errors.Is(err, impl.ErrWindowState) {
		t.Fatalf("second EnterOverload error = %v, want ErrWindowState", err)
	}
	if _, err := q.ExitOverload(); err != nil {
		t.Fatalf("ExitOverload failed: %v", err)
	}
	if _, err := q.FinishDrain(); !errors.Is(err, impl.ErrQueueNotEmpty) {
		t.Fatalf("FinishDrain with queued entry error = %v, want ErrQueueNotEmpty", err)
	}
	if _, err := q.Dequeue(); err != nil {
		t.Fatalf("Dequeue failed: %v", err)
	}
	window, err := q.FinishDrain()
	if err != nil {
		t.Fatalf("FinishDrain on empty queue failed: %v", err)
	}
	if window.State != impl.WindowStateNormal {
		t.Fatalf("window after drain = %q, want %q", window.State, impl.WindowStateNormal)
	}
	if window.Sequence != 1 {
		t.Fatalf("window sequence = %d, want 1", window.Sequence)
	}
}

func TestEntryEnqueueTimeSurvivesWindowSwitch(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	debugAt := overloadBase.Add(5 * time.Minute)
	q.SetNow(debugAt)
	enqueueOverload(t, q, "r-1")
	if _, err := q.ExitOverload(); err != nil {
		t.Fatalf("ExitOverload failed: %v", err)
	}
	q.SetNow(overloadBase.Add(6 * time.Minute))
	enqueueOverload(t, q, "r-2")

	entries := q.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries after switch = %d, want 2", len(entries))
	}
	if !entries[0].EnqueuedAt.Equal(debugAt) {
		t.Fatalf("r-1 enqueued at = %v, want %v", entries[0].EnqueuedAt, debugAt)
	}
	if !entries[1].EnqueuedAt.Equal(overloadBase.Add(6 * time.Minute)) {
		t.Fatalf("r-2 enqueued at = %v, want %v", entries[1].EnqueuedAt, overloadBase.Add(6*time.Minute))
	}
	window := q.Window()
	if !window.EnteredAt.Equal(overloadBase) || !window.LeftAt.Equal(overloadBase) {
		t.Fatalf("window stamps = entered %v left %v, want both %v", window.EnteredAt, window.LeftAt, overloadBase)
	}
}

func TestDequeuePrunesExpiredBeforeReturning(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-old")
	late := overloadBase.Add(20*time.Minute + time.Second)
	q.SetNow(late)
	enqueueOverload(t, q, "r-new")

	result, err := q.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue failed: %v", err)
	}
	if result.Entry.RequestID != "r-new" {
		t.Fatalf("dequeued = %q, want r-new", result.Entry.RequestID)
	}
	if len(result.Pruned) != 1 {
		t.Fatalf("pruned = %+v, want one expired entry", result.Pruned)
	}
	pruned := result.Pruned[0]
	if pruned.RequestID != "r-old" || pruned.State != impl.EntryStateExpired {
		t.Fatalf("pruned entry = %+v, want r-old expired", pruned)
	}
	if pruned.Reason != impl.ExpireReasonMaxWait {
		t.Fatalf("prune reason = %q, want %q", pruned.Reason, impl.ExpireReasonMaxWait)
	}
	if !pruned.EnqueuedAt.Equal(overloadBase) {
		t.Fatalf("pruned enqueued at = %v, want %v", pruned.EnqueuedAt, overloadBase)
	}
	if got := q.Len(); got != 1 {
		t.Fatalf("Len after prune = %d, want 1", got)
	}
}

func TestExpiredEntryIsNeverDequeued(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")
	q.SetNow(overloadBase.Add(25 * time.Minute))

	result, err := q.Dequeue()
	if !errors.Is(err, impl.ErrQueueEmpty) {
		t.Fatalf("Dequeue with only expired entry error = %v, want ErrQueueEmpty", err)
	}
	if len(result.Pruned) != 1 || result.Pruned[0].RequestID != "r-1" {
		t.Fatalf("pruned = %+v, want r-1", result.Pruned)
	}
	if result.Entry.RequestID != "" {
		t.Fatalf("dequeued entry = %+v, want zero entry", result.Entry)
	}
	if got := q.Len(); got != 0 {
		t.Fatalf("Len after expiry = %d, want 0", got)
	}
}

func TestPruneExpiredReturnsEntriesInQueueOrder(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")
	q.SetNow(overloadBase.Add(time.Minute))
	enqueueOverload(t, q, "r-2")
	q.SetNow(overloadBase.Add(2 * time.Minute))
	enqueueOverload(t, q, "r-3")
	q.SetNow(overloadBase.Add(21*time.Minute + 30*time.Second))

	pruned := q.PruneExpired()
	if len(pruned) != 2 || pruned[0].RequestID != "r-1" || pruned[1].RequestID != "r-2" {
		t.Fatalf("pruned = %+v, want [r-1 r-2]", pruned)
	}
	for _, entry := range pruned {
		if entry.State != impl.EntryStateExpired || entry.Reason != impl.ExpireReasonMaxWait {
			t.Fatalf("pruned entry = %+v, want expired with reason", entry)
		}
	}
	entries := q.Entries()
	if len(entries) != 1 || entries[0].RequestID != "r-3" {
		t.Fatalf("entries after prune = %+v, want only r-3", entries)
	}
	if again := q.PruneExpired(); len(again) != 0 {
		t.Fatalf("second prune = %+v, want empty", again)
	}
}

func TestCancelRemovesQueuedEntry(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")
	enqueueOverload(t, q, "r-2")

	canceled, err := q.Cancel("r-1")
	if err != nil {
		t.Fatalf("Cancel(r-1) failed: %v", err)
	}
	if canceled.State != impl.EntryStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.EntryStateCanceled)
	}
	if got := q.Len(); got != 1 {
		t.Fatalf("Len after cancel = %d, want 1", got)
	}
	if order := q.PeekOrder(); len(order) != 1 || order[0] != "r-2" {
		t.Fatalf("order after cancel = %v, want [r-2]", order)
	}
	if _, err := q.Cancel("r-1"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("second cancel error = %v, want ErrEntryNotFound", err)
	}
	if _, err := q.Cancel("r-404"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrEntryNotFound", err)
	}
}

func TestCanceledEntryIsSkippedByDequeue(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")
	enqueueOverload(t, q, "r-2")
	enqueueOverload(t, q, "r-3")
	if _, err := q.Cancel("r-2"); err != nil {
		t.Fatalf("Cancel(r-2) failed: %v", err)
	}

	first, err := q.Dequeue()
	if err != nil {
		t.Fatalf("first Dequeue failed: %v", err)
	}
	if first.Entry.RequestID != "r-1" {
		t.Fatalf("first dequeued = %q, want r-1", first.Entry.RequestID)
	}
	second, err := q.Dequeue()
	if err != nil {
		t.Fatalf("second Dequeue failed: %v", err)
	}
	if second.Entry.RequestID != "r-3" {
		t.Fatalf("second dequeued = %q, want r-3", second.Entry.RequestID)
	}
	if _, err := q.Dequeue(); !errors.Is(err, impl.ErrQueueEmpty) {
		t.Fatalf("dequeue after draining queue error = %v, want ErrQueueEmpty", err)
	}
}

func TestExpiredEntryIsNotRequeuedAfterWindowSwitch(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	enqueueOverload(t, q, "r-old")
	q.SetNow(overloadBase.Add(21 * time.Minute))
	enqueueOverload(t, q, "r-new")
	if _, err := q.ExitOverload(); err != nil {
		t.Fatalf("ExitOverload failed: %v", err)
	}

	result, err := q.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue after window switch failed: %v", err)
	}
	if result.Entry.RequestID != "r-new" {
		t.Fatalf("dequeued = %q, want r-new", result.Entry.RequestID)
	}
	if len(result.Pruned) != 1 || result.Pruned[0].RequestID != "r-old" {
		t.Fatalf("pruned = %+v, want r-old", result.Pruned)
	}
	if got := q.Len(); got != 0 {
		t.Fatalf("Len after switch dequeue = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsWindowOrderAndTimes(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	if _, err := q.EnterOverload("queue-depth-600"); err != nil {
		t.Fatalf("EnterOverload failed: %v", err)
	}
	enqueueOverload(t, q, "r-1")
	q.SetNow(overloadBase.Add(time.Minute))
	enqueueOverload(t, q, "r-2")

	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOverloadQueue()
	restored.SetNow(overloadBase.Add(2 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	window := restored.Window()
	if window.State != impl.WindowStateOverload || window.Sequence != 1 {
		t.Fatalf("restored window = %+v, want overload sequence 1", window)
	}
	if order := restored.PeekOrder(); len(order) != 2 || order[0] != "r-2" || order[1] != "r-1" {
		t.Fatalf("restored order = %v, want [r-2 r-1]", order)
	}
	entries := restored.Entries()
	if !entries[0].EnqueuedAt.Equal(overloadBase) {
		t.Fatalf("restored r-1 enqueued at = %v, want %v", entries[0].EnqueuedAt, overloadBase)
	}
	if _, err := restored.Enqueue("r-1"); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate enqueue after restore error = %v, want ErrEntryExists", err)
	}
	result, err := restored.Dequeue()
	if err != nil {
		t.Fatalf("Dequeue after restore failed: %v", err)
	}
	if result.Entry.RequestID != "r-2" || result.Mode != impl.DequeueModeLifo {
		t.Fatalf("dequeue after restore = %+v, want r-2 in lifo mode", result)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	q := newOverloadQueue()
	q.SetNow(overloadBase)
	enqueueOverload(t, q, "r-1")

	if err := q.Restore([]byte(`{"entries":[{"request_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	entries := q.Entries()
	if len(entries) != 1 || entries[0].RequestID != "r-1" {
		t.Fatalf("entries after malformed restore = %+v, want r-1 intact", entries)
	}
	if got := q.Window().State; got != impl.WindowStateNormal {
		t.Fatalf("window after malformed restore = %q, want %q", got, impl.WindowStateNormal)
	}
}
