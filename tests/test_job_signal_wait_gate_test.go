package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-06"
)

var gateBaseTime = time.Date(2026, 5, 12, 1, 15, 0, 0, time.UTC)

func newWaitGate() *impl.JobSignalWaitGate {
	return impl.NewJobSignalWaitGate(impl.GateConfig{
		MaxCachedSignals: 3,
		DefaultTimeout:   30 * time.Second,
		MaxTimeout:       2 * time.Minute,
		SignalTTL:        10 * time.Minute,
	})
}

func openGate(t *testing.T, g *impl.JobSignalWaitGate, gateID, jobID string, timeout time.Duration) impl.SignalGate {
	t.Helper()
	gate, err := g.OpenGate(gateID, jobID, timeout)
	if err != nil {
		t.Fatalf("OpenGate(%q) failed: %v", gateID, err)
	}
	return gate
}

func deliverSignal(t *testing.T, g *impl.JobSignalWaitGate, gateID, signalID string) impl.Signal {
	t.Helper()
	sig, err := g.DeliverSignal(gateID, signalID, "payload-"+signalID)
	if err != nil {
		t.Fatalf("DeliverSignal(%q, %q) failed: %v", gateID, signalID, err)
	}
	return sig
}

func TestOpenGateInitialState(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)

	gate := openGate(t, g, "gate-1", "job-1", time.Minute)
	if gate.State != impl.GateWaiting {
		t.Fatalf("new gate state = %q, want %q", gate.State, impl.GateWaiting)
	}
	if gate.Attempt != 1 {
		t.Fatalf("new gate attempt = %d, want 1", gate.Attempt)
	}
	wantDeadline := gateBaseTime.Add(time.Minute)
	if !gate.Deadline.Equal(wantDeadline) {
		t.Fatalf("deadline = %v, want %v", gate.Deadline, wantDeadline)
	}
	if gate.ReleasedBy != "" {
		t.Fatalf("released by = %q, want empty", gate.ReleasedBy)
	}
	stored, ok := g.GateState("gate-1")
	if !ok || stored.JobID != "job-1" || stored.State != impl.GateWaiting {
		t.Fatalf("GateState = %+v, %v; want waiting job-1", stored, ok)
	}
	if _, err := g.OpenGate("gate-1", "job-1", time.Minute); !errors.Is(err, impl.ErrGateExists) {
		t.Fatalf("duplicate OpenGate error = %v, want ErrGateExists", err)
	}
	if _, err := g.OpenGate("", "job-2", time.Minute); !errors.Is(err, impl.ErrInvalidGate) {
		t.Fatalf("blank gate error = %v, want ErrInvalidGate", err)
	}
}

func TestOpenGateValidation(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)

	if _, err := g.OpenGate("gate-1", "", time.Minute); !errors.Is(err, impl.ErrInvalidGate) {
		t.Fatalf("blank job error = %v, want ErrInvalidGate", err)
	}
	if _, err := g.OpenGate("gate-1", "job-1", -time.Second); !errors.Is(err, impl.ErrInvalidTimeout) {
		t.Fatalf("negative timeout error = %v, want ErrInvalidTimeout", err)
	}
	if _, err := g.OpenGate("gate-1", "job-1", 3*time.Minute); !errors.Is(err, impl.ErrInvalidTimeout) {
		t.Fatalf("oversized timeout error = %v, want ErrInvalidTimeout", err)
	}
	gate := openGate(t, g, "gate-2", "job-2", 0)
	wantDeadline := gateBaseTime.Add(30 * time.Second)
	if !gate.Deadline.Equal(wantDeadline) {
		t.Fatalf("default timeout deadline = %v, want %v", gate.Deadline, wantDeadline)
	}
}

func TestDeliverBeforeOpenThenConsume(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)

	sig := deliverSignal(t, g, "gate-1", "sig-1")
	if sig.State != impl.SignalCached {
		t.Fatalf("early signal state = %q, want cached", sig.State)
	}
	wantExpiry := gateBaseTime.Add(10 * time.Minute)
	if !sig.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("signal expiry = %v, want %v", sig.ExpiresAt, wantExpiry)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 1 || got[0].ID != "sig-1" {
		t.Fatalf("cached signals = %+v, want one sig-1", got)
	}
	if _, ok := g.GateState("gate-1"); ok {
		t.Fatal("gate exists before OpenGate")
	}

	openGate(t, g, "gate-1", "job-1", time.Minute)
	consumed, err := g.ConsumeSignal("gate-1")
	if err != nil {
		t.Fatalf("ConsumeSignal failed: %v", err)
	}
	if consumed.ID != "sig-1" || consumed.State != impl.SignalConsumed {
		t.Fatalf("consumed signal = %+v, want consumed sig-1", consumed)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateReleased || gate.ReleasedBy != "sig-1" {
		t.Fatalf("gate after consume = %+v, want released by sig-1", gate)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 0 {
		t.Fatalf("cached signals after consume = %+v, want empty", got)
	}
}

func TestDuplicateSignalConsumedOnce(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)

	deliverSignal(t, g, "gate-1", "sig-1")
	again := deliverSignal(t, g, "gate-1", "sig-1")
	if again.State != impl.SignalCached {
		t.Fatalf("duplicate delivery state = %q, want cached", again.State)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 1 {
		t.Fatalf("cache size after duplicate = %d, want 1", len(got))
	}

	openGate(t, g, "gate-1", "job-1", time.Minute)
	if _, err := g.ConsumeSignal("gate-1"); err != nil {
		t.Fatalf("ConsumeSignal failed: %v", err)
	}
	late := deliverSignal(t, g, "gate-1", "sig-1")
	if late.State != impl.SignalConsumed {
		t.Fatalf("redelivered signal state = %q, want consumed", late.State)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateReleased {
		t.Fatalf("gate after redelivery = %+v, want released", gate)
	}
	if _, err := g.ConsumeSignal("gate-1"); !errors.Is(err, impl.ErrGateReleased) {
		t.Fatalf("second ConsumeSignal error = %v, want ErrGateReleased", err)
	}
}

func TestConsumeTakesArrivalOrder(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)

	deliverSignal(t, g, "gate-1", "sig-a")
	g.SetNow(gateBaseTime.Add(time.Second))
	deliverSignal(t, g, "gate-1", "sig-b")
	openGate(t, g, "gate-1", "job-1", time.Minute)

	first, err := g.ConsumeSignal("gate-1")
	if err != nil {
		t.Fatalf("ConsumeSignal failed: %v", err)
	}
	if first.ID != "sig-a" {
		t.Fatalf("first consumed = %q, want sig-a", first.ID)
	}
	remaining := g.CachedSignals("gate-1")
	if len(remaining) != 1 || remaining[0].ID != "sig-b" {
		t.Fatalf("remaining signals = %+v, want one sig-b", remaining)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.ReleasedBy != "sig-a" {
		t.Fatalf("gate released by = %+v, want sig-a", gate)
	}
}

func TestConsumeWithoutPendingSignal(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	openGate(t, g, "gate-1", "job-1", time.Minute)

	if _, err := g.ConsumeSignal("gate-1"); !errors.Is(err, impl.ErrNoSignalPending) {
		t.Fatalf("ConsumeSignal(empty) error = %v, want ErrNoSignalPending", err)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateWaiting {
		t.Fatalf("gate after empty consume = %+v, want waiting", gate)
	}
	deliverSignal(t, g, "gate-1", "sig-1")
	if _, err := g.ConsumeSignal("gate-1"); err != nil {
		t.Fatalf("ConsumeSignal after delivery failed: %v", err)
	}

	if _, err := g.ConsumeSignal("missing"); !errors.Is(err, impl.ErrGateNotFound) {
		t.Fatalf("ConsumeSignal(unknown) error = %v, want ErrGateNotFound", err)
	}
	if got := g.CachedSignals("missing"); len(got) != 0 {
		t.Fatalf("cached signals for unknown gate = %+v, want empty", got)
	}
	if _, ok := g.GateState("missing"); ok {
		t.Fatal("GateState(unknown) found a gate")
	}
}

func TestSignalCacheLimit(t *testing.T) {
	g := impl.NewJobSignalWaitGate(impl.GateConfig{
		MaxCachedSignals: 2,
		DefaultTimeout:   30 * time.Second,
		MaxTimeout:       time.Minute,
		SignalTTL:        10 * time.Minute,
	})
	g.SetNow(gateBaseTime)

	deliverSignal(t, g, "gate-1", "sig-1")
	deliverSignal(t, g, "gate-1", "sig-2")
	if _, err := g.DeliverSignal("gate-1", "sig-3", "extra"); !errors.Is(err, impl.ErrSignalCacheFull) {
		t.Fatalf("third signal error = %v, want ErrSignalCacheFull", err)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 2 {
		t.Fatalf("cache size = %d, want 2", len(got))
	}
	duplicate := deliverSignal(t, g, "gate-1", "sig-1")
	if duplicate.State != impl.SignalCached {
		t.Fatalf("duplicate at full cache state = %q, want cached", duplicate.State)
	}
	openGate(t, g, "gate-1", "job-1", time.Minute)
	if _, err := g.ConsumeSignal("gate-1"); err != nil {
		t.Fatalf("ConsumeSignal failed: %v", err)
	}
}

func TestExpireGateAtDeadline(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", 30*time.Second)

	g.SetNow(gateBaseTime.Add(29 * time.Second))
	if _, err := g.ExpireGate("gate-1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("early ExpireGate error = %v, want ErrNotDue", err)
	}
	if gate, ok := g.GateState("gate-1"); !ok || gate.State != impl.GateWaiting {
		t.Fatalf("gate before deadline = %+v, want waiting", gate)
	}

	g.SetNow(gateBaseTime.Add(30 * time.Second))
	gate, err := g.ExpireGate("gate-1")
	if err != nil {
		t.Fatalf("ExpireGate failed: %v", err)
	}
	if gate.State != impl.GateTimedOut {
		t.Fatalf("expired gate state = %q, want timed_out", gate.State)
	}
	if gate.CloseReason != impl.GateCloseDeadline {
		t.Fatalf("expired gate reason = %q, want %q", gate.CloseReason, impl.GateCloseDeadline)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 0 {
		t.Fatalf("cached signals after timeout = %+v, want empty", got)
	}
	discarded := g.DiscardedSignals("gate-1")
	if len(discarded) != 1 || discarded[0].ID != "sig-1" || discarded[0].DiscardReason != impl.DiscardReasonTimeout {
		t.Fatalf("discarded signals = %+v, want sig-1 with %q", discarded, impl.DiscardReasonTimeout)
	}
	if _, err := g.ExpireGate("gate-1"); !errors.Is(err, impl.ErrGateExpired) {
		t.Fatalf("second ExpireGate error = %v, want ErrGateExpired", err)
	}
}

func TestExpireAfterReleaseRejected(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", time.Minute)
	if _, err := g.ConsumeSignal("gate-1"); err != nil {
		t.Fatalf("ConsumeSignal failed: %v", err)
	}

	g.SetNow(gateBaseTime.Add(2 * time.Minute))
	if _, err := g.ExpireGate("gate-1"); !errors.Is(err, impl.ErrGateReleased) {
		t.Fatalf("ExpireGate after release error = %v, want ErrGateReleased", err)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateReleased || gate.ReleasedBy != "sig-1" {
		t.Fatalf("gate after rejected expiry = %+v, want released by sig-1", gate)
	}
}

func TestCancelGateDiscardsCache(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	g.SetNow(gateBaseTime.Add(time.Second))
	deliverSignal(t, g, "gate-1", "sig-2")
	openGate(t, g, "gate-1", "job-1", time.Minute)

	gate, err := g.CancelGate("gate-1", "operator stopped")
	if err != nil {
		t.Fatalf("CancelGate failed: %v", err)
	}
	if gate.State != impl.GateCancelled || gate.CloseReason != "operator stopped" {
		t.Fatalf("cancelled gate = %+v, want cancelled with reason", gate)
	}
	if got := g.CachedSignals("gate-1"); len(got) != 0 {
		t.Fatalf("cached signals after cancel = %+v, want empty", got)
	}
	discarded := g.DiscardedSignals("gate-1")
	if len(discarded) != 2 {
		t.Fatalf("discarded count after cancel = %d, want 2", len(discarded))
	}
	for _, sig := range discarded {
		if sig.DiscardReason != impl.DiscardReasonCancelled {
			t.Fatalf("discarded reason = %q, want %q", sig.DiscardReason, impl.DiscardReasonCancelled)
		}
	}
	if _, err := g.CancelGate("gate-1", "again"); !errors.Is(err, impl.ErrGateCancelled) {
		t.Fatalf("second CancelGate error = %v, want ErrGateCancelled", err)
	}
}

func TestConsumeAfterTimeoutRejected(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", time.Minute)
	g.SetNow(gateBaseTime.Add(time.Minute))
	if _, err := g.ExpireGate("gate-1"); err != nil {
		t.Fatalf("ExpireGate failed: %v", err)
	}

	if _, err := g.ConsumeSignal("gate-1"); !errors.Is(err, impl.ErrGateExpired) {
		t.Fatalf("ConsumeSignal after timeout error = %v, want ErrGateExpired", err)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateTimedOut || gate.ReleasedBy != "" {
		t.Fatalf("gate after late consume = %+v, want timed_out without release", gate)
	}
}

func TestSnapshotRestoreWaitingGate(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", time.Minute)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWaitGate()
	restored.SetNow(gateBaseTime.Add(5 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gate, ok := restored.GateState("gate-1")
	if !ok || gate.State != impl.GateWaiting || gate.Attempt != 1 {
		t.Fatalf("restored gate = %+v, want waiting attempt 1", gate)
	}
	wantDeadline := gateBaseTime.Add(time.Minute)
	if !gate.Deadline.Equal(wantDeadline) {
		t.Fatalf("restored deadline = %v, want %v", gate.Deadline, wantDeadline)
	}
	cached := restored.CachedSignals("gate-1")
	if len(cached) != 1 || cached[0].ID != "sig-1" {
		t.Fatalf("restored cache = %+v, want one sig-1", cached)
	}
	wantExpiry := gateBaseTime.Add(10 * time.Minute)
	if !cached[0].ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("restored signal expiry = %v, want %v", cached[0].ExpiresAt, wantExpiry)
	}
	if _, err := restored.ConsumeSignal("gate-1"); err != nil {
		t.Fatalf("ConsumeSignal after restore failed: %v", err)
	}
}

func TestSnapshotRestoreTimedOutGate(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", time.Minute)
	g.SetNow(gateBaseTime.Add(time.Minute))
	if _, err := g.ExpireGate("gate-1"); err != nil {
		t.Fatalf("ExpireGate failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWaitGate()
	restored.SetNow(gateBaseTime.Add(2 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gate, ok := restored.GateState("gate-1")
	if !ok || gate.State != impl.GateTimedOut {
		t.Fatalf("restored timed out gate = %+v, want timed_out", gate)
	}
	discarded := restored.DiscardedSignals("gate-1")
	if len(discarded) != 1 || discarded[0].ID != "sig-1" {
		t.Fatalf("restored discarded = %+v, want one sig-1", discarded)
	}
	if _, err := restored.ConsumeSignal("gate-1"); !errors.Is(err, impl.ErrGateExpired) {
		t.Fatalf("ConsumeSignal on restored timeout error = %v, want ErrGateExpired", err)
	}
}

func TestMalformedSnapshotKeepsState(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	openGate(t, g, "gate-1", "job-1", time.Minute)

	if err := g.Restore([]byte(`{"gates":[{"id":"gate-1","state":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	gate, ok := g.GateState("gate-1")
	if !ok || gate.State != impl.GateWaiting || gate.JobID != "job-1" {
		t.Fatalf("gate after malformed restore = %+v, want waiting job-1", gate)
	}
}

func TestConcurrentConsumeAndExpire(t *testing.T) {
	g := newWaitGate()
	g.SetNow(gateBaseTime)
	deliverSignal(t, g, "gate-1", "sig-1")
	openGate(t, g, "gate-1", "job-1", time.Minute)
	g.SetNow(gateBaseTime.Add(time.Minute))

	start := make(chan struct{})
	var wg sync.WaitGroup
	var consumeErr, expireErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, consumeErr = g.ConsumeSignal("gate-1")
	}()
	go func() {
		defer wg.Done()
		<-start
		_, expireErr = g.ExpireGate("gate-1")
	}()
	close(start)
	wg.Wait()

	if (consumeErr == nil) == (expireErr == nil) {
		t.Fatalf("concurrent consume/expire outcomes = %v / %v, want exactly one success", consumeErr, expireErr)
	}
	gate, ok := g.GateState("gate-1")
	if !ok {
		t.Fatal("gate lost after concurrent consume/expire")
	}
	if consumeErr == nil {
		if gate.State != impl.GateReleased || gate.ReleasedBy != "sig-1" {
			t.Fatalf("gate state = %+v, want released by sig-1", gate)
		}
	} else {
		if gate.State != impl.GateTimedOut || gate.ReleasedBy != "" {
			t.Fatalf("gate state = %+v, want timed_out without release", gate)
		}
	}
}
