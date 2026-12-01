package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-09"
)

var permitBaseTime = time.Date(2026, 4, 7, 10, 0, 0, 0, time.UTC)

func newPermitTestPool(capacity, maxWaiters int) *impl.ReqWeightedPermitPool {
	return impl.NewReqWeightedPermitPool(impl.PermitPoolConfig{
		Capacity:    capacity,
		MaxWaiters:  maxWaiters,
		WaitTimeout: 2 * time.Second,
	})
}

func mustPermitRequest(t *testing.T, pool *impl.ReqWeightedPermitPool, requestID string, cost int) impl.WeightedPermitRequest {
	t.Helper()
	req, err := pool.Request(requestID, cost)
	if err != nil {
		t.Fatalf("Request(%q,%d) failed: %v", requestID, cost, err)
	}
	return req
}

func mustPermitState(t *testing.T, pool *impl.ReqWeightedPermitPool, requestID string) impl.WeightedPermitRequest {
	t.Helper()
	req, ok := pool.RequestState(requestID)
	if !ok {
		t.Fatalf("RequestState(%q) not found", requestID)
	}
	return req
}

func TestRequestGrantsWholeCostAndValidatesInput(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)

	req := mustPermitRequest(t, pool, "r1", 4)
	if req.State != impl.PermitStateGranted {
		t.Fatalf("request state = %q, want %q", req.State, impl.PermitStateGranted)
	}
	if req.Cost != 4 {
		t.Fatalf("request cost = %d, want 4", req.Cost)
	}
	if !req.GrantedAt.Equal(permitBaseTime) {
		t.Fatalf("granted at = %v, want %v", req.GrantedAt, permitBaseTime)
	}
	status := pool.Status()
	if status.Capacity != 10 || status.Granted != 4 || status.Available != 6 {
		t.Fatalf("status after grant = %+v, want capacity 10 granted 4 available 6", status)
	}
	if status.Overcommitted {
		t.Fatalf("status overcommitted = true, want false")
	}
	if _, err := pool.Request("   ", 1); !errors.Is(err, impl.ErrInvalidRequestID) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequestID", err)
	}
	if _, err := pool.Request("r2", 0); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("zero cost error = %v, want ErrInvalidCost", err)
	}
	if _, err := pool.Request("r2", 9); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("cost above bound error = %v, want ErrInvalidCost", err)
	}
	if _, err := pool.SetCapacity(0); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("zero capacity error = %v, want ErrInvalidCapacity", err)
	}
}

func TestRequestQueuesWhenRemainderTooSmall(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 8)

	req := mustPermitRequest(t, pool, "r2", 3)
	if req.State != impl.PermitStateQueued {
		t.Fatalf("queued request state = %q, want %q", req.State, impl.PermitStateQueued)
	}
	if !req.GrantedAt.IsZero() {
		t.Fatalf("queued request granted at = %v, want zero", req.GrantedAt)
	}
	status := pool.Status()
	if status.Granted != 8 || status.Available != 2 || status.Waiting != 1 {
		t.Fatalf("status = %+v, want granted 8 available 2 waiting 1", status)
	}
	waiters := pool.Waiters()
	if len(waiters) != 1 || waiters[0].RequestID != "r2" {
		t.Fatalf("waiters = %v, want [r2]", waiters)
	}
}

func TestTryGrantGrantsQueuedWhenRoomReturns(t *testing.T) {
	pool := newPermitTestPool(6, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 6)
	mustPermitRequest(t, pool, "r2", 6)
	mustPermitRequest(t, pool, "r3", 6)
	if got := pool.Status().Waiting; got != 2 {
		t.Fatalf("waiting = %d, want 2", got)
	}

	if _, err := pool.Release("r1"); err != nil {
		t.Fatalf("Release(r1) failed: %v", err)
	}
	first := mustPermitState(t, pool, "r2")
	if first.State != impl.PermitStateGranted {
		t.Fatalf("r2 state after release = %q, want %q", first.State, impl.PermitStateGranted)
	}
	second := mustPermitState(t, pool, "r3")
	if second.State != impl.PermitStateQueued {
		t.Fatalf("r3 state after release = %q, want %q", second.State, impl.PermitStateQueued)
	}
	if got := pool.Status().Granted; got != 6 {
		t.Fatalf("granted cost = %d, want 6", got)
	}

	if _, err := pool.Release("r2"); err != nil {
		t.Fatalf("Release(r2) failed: %v", err)
	}
	if state := mustPermitState(t, pool, "r3").State; state != impl.PermitStateGranted {
		t.Fatalf("r3 state = %q, want %q", state, impl.PermitStateGranted)
	}
	if granted, err := pool.TryGrant(); err != nil || len(granted) != 0 {
		t.Fatalf("TryGrant with empty queue = %v,%v want empty", granted, err)
	}
}

func TestNoPartialGrantWhenBlockDoesNotFit(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 6)
	mustPermitRequest(t, pool, "r2", 6)
	mustPermitRequest(t, pool, "r3", 5)

	granted, err := pool.TryGrant()
	if err != nil {
		t.Fatalf("TryGrant failed: %v", err)
	}
	if len(granted) != 0 {
		t.Fatalf("TryGrant granted %v, want none", granted)
	}
	status := pool.Status()
	if status.Granted != 6 || status.Available != 4 || status.Waiting != 2 {
		t.Fatalf("status = %+v, want granted 6 available 4 waiting 2", status)
	}
	for _, id := range []string{"r2", "r3"} {
		if state := mustPermitState(t, pool, id).State; state != impl.PermitStateQueued {
			t.Fatalf("%s state = %q, want queued", id, state)
		}
	}
}

func TestReleaseReturnsCostAndIsIdempotent(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 4)

	released, err := pool.Release("r1")
	if err != nil {
		t.Fatalf("Release(r1) failed: %v", err)
	}
	if released.State != impl.PermitStateReleased {
		t.Fatalf("released state = %q, want %q", released.State, impl.PermitStateReleased)
	}
	if !released.ReleasedAt.Equal(permitBaseTime) {
		t.Fatalf("released at = %v, want %v", released.ReleasedAt, permitBaseTime)
	}
	status := pool.Status()
	if status.Granted != 0 || status.Available != 10 {
		t.Fatalf("status after release = %+v, want granted 0 available 10", status)
	}
	if _, err := pool.Release("r1"); !errors.Is(err, impl.ErrAlreadyReleased) {
		t.Fatalf("second release error = %v, want ErrAlreadyReleased", err)
	}
	if status := pool.Status(); status.Available != 10 {
		t.Fatalf("available after duplicate release = %d, want 10", status.Available)
	}
}

func TestReleaseRejectsQueuedAndUnknown(t *testing.T) {
	pool := newPermitTestPool(2, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 2)
	mustPermitRequest(t, pool, "r2", 2)

	if _, err := pool.Release("r2"); !errors.Is(err, impl.ErrNotGranted) {
		t.Fatalf("release queued error = %v, want ErrNotGranted", err)
	}
	if _, err := pool.Release("missing"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("release unknown error = %v, want ErrRequestNotFound", err)
	}
	if _, ok := pool.RequestState("missing"); ok {
		t.Fatal("RequestState(missing) found, want absent")
	}
	if got := pool.Status().Granted; got != 2 {
		t.Fatalf("granted cost = %d, want 2", got)
	}
}

func TestDownscaleKeepsGrantedPermits(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 4)
	mustPermitRequest(t, pool, "r2", 4)

	status, err := pool.SetCapacity(6)
	if err != nil {
		t.Fatalf("SetCapacity(6) failed: %v", err)
	}
	if !status.Overcommitted {
		t.Fatalf("status after downscale = %+v, want overcommitted", status)
	}
	if status.Capacity != 6 || status.Granted != 8 {
		t.Fatalf("status after downscale = %+v, want capacity 6 granted 8", status)
	}
	for _, id := range []string{"r1", "r2"} {
		if state := mustPermitState(t, pool, id).State; state != impl.PermitStateGranted {
			t.Fatalf("%s state after downscale = %q, want granted", id, state)
		}
	}
	if _, err := pool.Request("r3", 1); !errors.Is(err, impl.ErrPoolOvercommitted) {
		t.Fatalf("request while overcommitted error = %v, want ErrPoolOvercommitted", err)
	}
}

func TestOvercommitClearsWhenGrantedDrops(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 4)
	mustPermitRequest(t, pool, "r2", 4)
	if _, err := pool.SetCapacity(6); err != nil {
		t.Fatalf("SetCapacity(6) failed: %v", err)
	}
	for _, id := range []string{"r1", "r2"} {
		if _, err := pool.Release(id); err != nil {
			t.Fatalf("Release(%s) failed: %v", id, err)
		}
	}
	status := pool.Status()
	if status.Overcommitted {
		t.Fatalf("status after releasing all = %+v, want overcommit cleared", status)
	}
	if status.Granted != 0 {
		t.Fatalf("granted cost after releasing all = %d, want 0", status.Granted)
	}
	req := mustPermitRequest(t, pool, "r3", 6)
	if req.State != impl.PermitStateGranted {
		t.Fatalf("request at new capacity state = %q, want granted", req.State)
	}
	if got := pool.Status().Available; got != 0 {
		t.Fatalf("available after new grant = %d, want 0", got)
	}
}

func TestTryGrantSkippedWhileOvercommitted(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 8)
	mustPermitRequest(t, pool, "r2", 3)
	if _, err := pool.SetCapacity(6); err != nil {
		t.Fatalf("SetCapacity(6) failed: %v", err)
	}

	granted, err := pool.TryGrant()
	if err != nil {
		t.Fatalf("TryGrant failed: %v", err)
	}
	if len(granted) != 0 {
		t.Fatalf("TryGrant in overcommit granted %v, want none", granted)
	}
	if state := mustPermitState(t, pool, "r2").State; state != impl.PermitStateQueued {
		t.Fatalf("r2 state = %q, want queued", state)
	}
	if got := pool.Status().Waiting; got != 1 {
		t.Fatalf("waiting = %d, want 1", got)
	}
}

func TestCancelQueuedRequest(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 8)
	mustPermitRequest(t, pool, "r2", 3)

	canceled, err := pool.Cancel("r2")
	if err != nil {
		t.Fatalf("Cancel(r2) failed: %v", err)
	}
	if canceled.State != impl.PermitStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.PermitStateCanceled)
	}
	if got := pool.Status().Waiting; got != 0 {
		t.Fatalf("waiting after cancel = %d, want 0", got)
	}
	if _, err := pool.Cancel("r2"); !errors.Is(err, impl.ErrAlreadyCanceled) {
		t.Fatalf("second cancel error = %v, want ErrAlreadyCanceled", err)
	}
	if _, err := pool.Cancel("r1"); !errors.Is(err, impl.ErrNotCancelable) {
		t.Fatalf("cancel granted error = %v, want ErrNotCancelable", err)
	}
}

func TestExpireWaiters(t *testing.T) {
	pool := newPermitTestPool(1, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 1)
	mustPermitRequest(t, pool, "r2", 1)

	if got, err := pool.ExpireWaiters(permitBaseTime.Add(time.Second)); err != nil || got != 0 {
		t.Fatalf("ExpireWaiters before timeout = %d,%v want 0", got, err)
	}
	if got, err := pool.ExpireWaiters(permitBaseTime.Add(2 * time.Second)); err != nil || got != 1 {
		t.Fatalf("ExpireWaiters at timeout = %d,%v want 1", got, err)
	}
	if state := mustPermitState(t, pool, "r2").State; state != impl.PermitStateExpired {
		t.Fatalf("r2 state = %q, want %q", state, impl.PermitStateExpired)
	}
	if got := pool.Status().Waiting; got != 0 {
		t.Fatalf("waiting after expiry = %d, want 0", got)
	}
	if granted, err := pool.TryGrant(); err != nil || len(granted) != 0 {
		t.Fatalf("TryGrant after expiry = %v,%v want none", granted, err)
	}
}

func TestDuplicateRequestAndWaiterLimit(t *testing.T) {
	pool := newPermitTestPool(4, 1)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 3)
	mustPermitRequest(t, pool, "r2", 2)

	if _, err := pool.Request("r3", 1); !errors.Is(err, impl.ErrWaiterLimit) {
		t.Fatalf("request beyond waiter limit error = %v, want ErrWaiterLimit", err)
	}
	if _, err := pool.Request("r1", 1); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate granted request error = %v, want ErrRequestExists", err)
	}
	if _, err := pool.Request("r2", 2); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate queued request error = %v, want ErrRequestExists", err)
	}
	if got := pool.Status().Waiting; got != 1 {
		t.Fatalf("waiting = %d, want 1", got)
	}
}

func TestPoolStageTransitions(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)

	if stage := pool.Status().Stage; stage != impl.PoolStageOpen {
		t.Fatalf("empty pool stage = %q, want %q", stage, impl.PoolStageOpen)
	}
	mustPermitRequest(t, pool, "r1", 2)
	if stage := pool.Status().Stage; stage != impl.PoolStageOpen {
		t.Fatalf("stage at 2/10 = %q, want %q", stage, impl.PoolStageOpen)
	}
	mustPermitRequest(t, pool, "r2", 6)
	if stage := pool.Status().Stage; stage != impl.PoolStageHighWater {
		t.Fatalf("stage at 8/10 = %q, want %q", stage, impl.PoolStageHighWater)
	}
	mustPermitRequest(t, pool, "r3", 2)
	if stage := pool.Status().Stage; stage != impl.PoolStageExhausted {
		t.Fatalf("stage at 10/10 = %q, want %q", stage, impl.PoolStageExhausted)
	}
}

func TestSnapshotRestoreKeepsGrantedAndQueue(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 4)
	mustPermitRequest(t, pool, "r2", 7)

	data, err := pool.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPermitTestPool(10, 8)
	restored.SetNow(permitBaseTime.Add(time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if state := mustPermitState(t, restored, "r1").State; state != impl.PermitStateGranted {
		t.Fatalf("restored r1 state = %q, want granted", state)
	}
	if state := mustPermitState(t, restored, "r2").State; state != impl.PermitStateQueued {
		t.Fatalf("restored r2 state = %q, want queued", state)
	}
	status := restored.Status()
	if status.Granted != 4 || status.Available != 6 || status.Waiting != 1 {
		t.Fatalf("restored status = %+v, want granted 4 available 6 waiting 1", status)
	}
	if _, err := restored.Release("r1"); err != nil {
		t.Fatalf("restored Release failed: %v", err)
	}
	if state := mustPermitState(t, restored, "r2").State; state != impl.PermitStateGranted {
		t.Fatalf("restored r2 after release = %q, want granted", state)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	pool := newPermitTestPool(10, 8)
	pool.SetNow(permitBaseTime)
	mustPermitRequest(t, pool, "r1", 4)

	if err := pool.Restore([]byte(`{"capacity":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore malformed error = %v, want ErrBadSnapshot", err)
	}
	if state := mustPermitState(t, pool, "r1").State; state != impl.PermitStateGranted {
		t.Fatalf("state after malformed restore = %q, want granted", state)
	}
	if got := pool.Status().Granted; got != 4 {
		t.Fatalf("granted after malformed restore = %d, want 4", got)
	}
}
