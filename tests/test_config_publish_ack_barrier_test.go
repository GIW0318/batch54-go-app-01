package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-06"
)

var barrierBaseTime = time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)

func newPublishBarrier() *impl.ConfigPublishAckBarrier {
	return impl.NewConfigPublishAckBarrier(impl.BarrierConfig{
		MaxSubscribers: 200,
		AckWindow:      10 * time.Minute,
	})
}

func registerPublishGate(t *testing.T, barrier *impl.ConfigPublishAckBarrier, publishID, version string, subscribers []string) impl.Gate {
	t.Helper()
	gate, err := barrier.RegisterPublish(publishID, version, subscribers)
	if err != nil {
		t.Fatalf("RegisterPublish(%q) failed: %v", publishID, err)
	}
	return gate
}

func freezePublishGate(t *testing.T, barrier *impl.ConfigPublishAckBarrier, publishID string) impl.Gate {
	t.Helper()
	gate, err := barrier.Freeze(publishID)
	if err != nil {
		t.Fatalf("Freeze(%q) failed: %v", publishID, err)
	}
	return gate
}

func distributePublishGate(t *testing.T, barrier *impl.ConfigPublishAckBarrier, publishID string) impl.Gate {
	t.Helper()
	gate, err := barrier.Distribute(publishID)
	if err != nil {
		t.Fatalf("Distribute(%q) failed: %v", publishID, err)
	}
	return gate
}

func ackPublishGate(t *testing.T, barrier *impl.ConfigPublishAckBarrier, publishID, subscriberID string) impl.Gate {
	t.Helper()
	gate, err := barrier.Ack(publishID, subscriberID)
	if err != nil {
		t.Fatalf("Ack(%q,%q) failed: %v", publishID, subscriberID, err)
	}
	return gate
}

func TestRegisterPublishValidates(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	if _, err := barrier.RegisterPublish("  ", "cfg-7", []string{"s1"}); !errors.Is(err, impl.ErrInvalidPublishID) {
		t.Fatalf("blank publish error = %v, want ErrInvalidPublishID", err)
	}
	if _, err := barrier.RegisterPublish("pub-1", "  ", []string{"s1"}); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := barrier.RegisterPublish("pub-1", "cfg-7", nil); !errors.Is(err, impl.ErrNoSubscribers) {
		t.Fatalf("empty subscribers error = %v, want ErrNoSubscribers", err)
	}
	gate := registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s2", "s1", "s2"})
	if gate.State != impl.GatePrepared {
		t.Fatalf("state = %q, want %q", gate.State, impl.GatePrepared)
	}
	if gate.Frozen {
		t.Fatal("new gate frozen = true, want false")
	}
	if len(gate.Subscribers) != 2 || !containsSubscriber(gate.Subscribers, "s1") || !containsSubscriber(gate.Subscribers, "s2") {
		t.Fatalf("subscribers = %v, want s1 and s2 once each", gate.Subscribers)
	}
}

func containsSubscriber(subscribers []string, want string) bool {
	for _, subscriber := range subscribers {
		if subscriber == want {
			return true
		}
	}
	return false
}

func TestFreezeLocksSubscriberList(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s2", "s1"})
	gate := freezePublishGate(t, barrier, "pub-1")
	if !gate.Frozen {
		t.Fatal("gate after freeze frozen = false, want true")
	}
	if gate.State != impl.GateDistributing {
		t.Fatalf("state after freeze = %q, want %q", gate.State, impl.GateDistributing)
	}
	if len(gate.Subscribers) != 2 || gate.Subscribers[0] != "s1" || gate.Subscribers[1] != "s2" {
		t.Fatalf("frozen subscribers = %v, want sorted [s1 s2]", gate.Subscribers)
	}
	if _, err := barrier.Freeze("pub-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Freeze error = %v, want ErrStateConflict", err)
	}
}

func TestDistributeSetsAckDeadline(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	if _, err := barrier.Distribute("pub-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Distribute before freeze error = %v, want ErrStateConflict", err)
	}
	freezePublishGate(t, barrier, "pub-1")
	gate := distributePublishGate(t, barrier, "pub-1")
	if gate.State != impl.GateWaitingAck {
		t.Fatalf("state = %q, want %q", gate.State, impl.GateWaitingAck)
	}
	wantDeadline := barrierBaseTime.Add(10 * time.Minute)
	if !gate.AckDeadline.Equal(wantDeadline) {
		t.Fatalf("ack deadline = %v, want %v", gate.AckDeadline, wantDeadline)
	}
}

func TestAckCountsAndAutoCommits(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")

	first := ackPublishGate(t, barrier, "pub-1", "s1")
	if first.State != impl.GateWaitingAck {
		t.Fatalf("state after one ack = %q, want %q", first.State, impl.GateWaitingAck)
	}
	if len(first.Acked) != 1 || first.Acked[0] != "s1" {
		t.Fatalf("acked = %v, want [s1]", first.Acked)
	}
	if len(first.Missing) != 1 || first.Missing[0] != "s2" {
		t.Fatalf("missing = %v, want [s2]", first.Missing)
	}
	final := ackPublishGate(t, barrier, "pub-1", "s2")
	if final.State != impl.GateCommitted {
		t.Fatalf("state after all acks = %q, want %q", final.State, impl.GateCommitted)
	}
	if len(final.Missing) != 0 {
		t.Fatalf("missing after commit = %v, want empty", final.Missing)
	}
	if final.CommittedAt.IsZero() {
		t.Fatal("committed gate has zero commit time")
	}
}

func TestUnknownSubscriberAckRejected(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	if _, err := barrier.Ack("pub-1", "outsider"); !errors.Is(err, impl.ErrNotSubscriber) {
		t.Fatalf("unknown subscriber error = %v, want ErrNotSubscriber", err)
	}
	gate, ok := barrier.GateState("pub-1")
	if !ok || gate.State != impl.GateWaitingAck || len(gate.Acked) != 0 {
		t.Fatalf("gate after unknown ack = %+v, want waiting with no acks", gate)
	}
}

func TestDuplicateAckIsIdempotent(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	gate := ackPublishGate(t, barrier, "pub-1", "s1")
	if len(gate.Acked) != 1 {
		t.Fatalf("acked after duplicate = %v, want [s1]", gate.Acked)
	}
	if gate.State != impl.GateWaitingAck {
		t.Fatalf("state after duplicate = %q, want %q", gate.State, impl.GateWaitingAck)
	}
	if got := len(barrier.Audit("pub-1")); got != 1 {
		t.Fatalf("audit entries = %d, want 1", got)
	}
}

func TestExpireSuspendsIncompletePublish(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")

	moved, err := barrier.ExpireDue(barrierBaseTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("ExpireDue before deadline failed: %v", err)
	}
	if moved != 0 {
		t.Fatalf("suspended before deadline = %d, want 0", moved)
	}
	gate, ok := barrier.GateState("pub-1")
	if !ok || gate.State != impl.GateWaitingAck {
		t.Fatalf("gate before deadline = %+v, want waiting_ack", gate)
	}
	moved, err = barrier.ExpireDue(barrierBaseTime.Add(10*time.Minute + time.Second))
	if err != nil {
		t.Fatalf("ExpireDue after deadline failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("suspended after deadline = %d, want 1", moved)
	}
	gate, ok = barrier.GateState("pub-1")
	if !ok || gate.State != impl.GateSuspended {
		t.Fatalf("gate after deadline = %+v, want suspended", gate)
	}
	if len(gate.Missing) != 1 || gate.Missing[0] != "s2" {
		t.Fatalf("suspended missing = %v, want [s2]", gate.Missing)
	}
}

func TestLateAckAfterSuspendIsAuditOnly(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	if _, err := barrier.ExpireDue(barrierBaseTime.Add(11 * time.Minute)); err != nil {
		t.Fatalf("ExpireDue failed: %v", err)
	}
	before := len(barrier.Audit("pub-1"))

	gate := ackPublishGate(t, barrier, "pub-1", "s2")
	if gate.State != impl.GateSuspended {
		t.Fatalf("state after late ack = %q, want %q", gate.State, impl.GateSuspended)
	}
	if len(gate.Acked) != 1 || gate.Acked[0] != "s1" {
		t.Fatalf("acked after late ack = %v, want [s1] unchanged", gate.Acked)
	}
	entries := barrier.Audit("pub-1")
	if len(entries) != before+1 {
		t.Fatalf("audit length = %d, want %d", len(entries), before+1)
	}
	if entries[len(entries)-1].Kind != impl.AuditLateAck {
		t.Fatalf("last audit kind = %q, want %q", entries[len(entries)-1].Kind, impl.AuditLateAck)
	}
}

func TestManualCommitRequiresMatchingMissingList(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	if _, err := barrier.ExpireDue(barrierBaseTime.Add(11 * time.Minute)); err != nil {
		t.Fatalf("ExpireDue failed: %v", err)
	}

	if _, err := barrier.ManualCommit("pub-1", nil); !errors.Is(err, impl.ErrMissingListRequired) {
		t.Fatalf("empty missing list error = %v, want ErrMissingListRequired", err)
	}
	if _, err := barrier.ManualCommit("pub-1", []string{"outsider"}); !errors.Is(err, impl.ErrInvalidMissingList) {
		t.Fatalf("outsider missing list error = %v, want ErrInvalidMissingList", err)
	}
	if _, err := barrier.ManualCommit("pub-1", []string{"s1"}); !errors.Is(err, impl.ErrMissingListMismatch) {
		t.Fatalf("mismatched missing list error = %v, want ErrMissingListMismatch", err)
	}
	gate, err := barrier.ManualCommit("pub-1", []string{"s2"})
	if err != nil {
		t.Fatalf("ManualCommit failed: %v", err)
	}
	if gate.State != impl.GateCommitted {
		t.Fatalf("state after manual commit = %q, want %q", gate.State, impl.GateCommitted)
	}
	if len(gate.MissingList) != 1 || gate.MissingList[0] != "s2" {
		t.Fatalf("missing list = %v, want [s2]", gate.MissingList)
	}
	entries := barrier.Audit("pub-1")
	last := entries[len(entries)-1]
	if last.Kind != impl.AuditManualCommit {
		t.Fatalf("last audit kind = %q, want %q", last.Kind, impl.AuditManualCommit)
	}
	if len(last.Subscribers) != 1 || last.Subscribers[0] != "s2" {
		t.Fatalf("audited missing list = %v, want [s2]", last.Subscribers)
	}
}

func TestManualCommitOnlyFromSuspended(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	if _, err := barrier.ManualCommit("pub-1", []string{"s2"}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("manual commit while waiting error = %v, want ErrStateConflict", err)
	}
	if _, err := barrier.Abort("pub-1"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, err := barrier.ManualCommit("pub-1", []string{"s2"}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("manual commit after abort error = %v, want ErrStateConflict", err)
	}
}

func TestAbortIsTerminalForLateAcks(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	gate, err := barrier.Abort("pub-1")
	if err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if gate.State != impl.GateAborted {
		t.Fatalf("state after abort = %q, want %q", gate.State, impl.GateAborted)
	}
	if _, err := barrier.Abort("pub-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Abort error = %v, want ErrStateConflict", err)
	}
	before := len(barrier.Audit("pub-1"))
	after := ackPublishGate(t, barrier, "pub-1", "s2")
	if after.State != impl.GateAborted {
		t.Fatalf("state after late ack = %q, want %q", after.State, impl.GateAborted)
	}
	if got := len(barrier.Audit("pub-1")); got != before+1 {
		t.Fatalf("audit length after late ack = %d, want %d", got, before+1)
	}
}

func TestCommittedGateRejectsAbort(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	gate := ackPublishGate(t, barrier, "pub-1", "s1")
	if gate.State != impl.GateCommitted {
		t.Fatalf("state after ack = %q, want %q", gate.State, impl.GateCommitted)
	}
	if _, err := barrier.Abort("pub-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Abort after commit error = %v, want ErrStateConflict", err)
	}
	if _, err := barrier.ManualCommit("pub-1", []string{"s1"}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ManualCommit after commit error = %v, want ErrStateConflict", err)
	}
}

func TestSnapshotRestoreKeepsAckBitmap(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2", "s3"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	ackPublishGate(t, barrier, "pub-1", "s1")
	data, err := barrier.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newPublishBarrier()
	restored.SetNow(barrierBaseTime.Add(2 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gate, ok := restored.GateState("pub-1")
	if !ok || gate.State != impl.GateWaitingAck {
		t.Fatalf("restored gate = %+v, want waiting_ack", gate)
	}
	if len(gate.Acked) != 1 || gate.Acked[0] != "s1" {
		t.Fatalf("restored acked = %v, want [s1]", gate.Acked)
	}
	if len(gate.Missing) != 2 || gate.Missing[0] != "s2" || gate.Missing[1] != "s3" {
		t.Fatalf("restored missing = %v, want [s2 s3]", gate.Missing)
	}
	if !gate.AckDeadline.Equal(barrierBaseTime.Add(10 * time.Minute)) {
		t.Fatalf("restored deadline = %v, want %v", gate.AckDeadline, barrierBaseTime.Add(10*time.Minute))
	}
	ackPublishGate(t, restored, "pub-1", "s2")
	final := ackPublishGate(t, restored, "pub-1", "s3")
	if final.State != impl.GateCommitted {
		t.Fatalf("restored final state = %q, want %q", final.State, impl.GateCommitted)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	registerPublishGate(t, barrier, "pub-1", "cfg-7", []string{"s1", "s2"})
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")
	if err := barrier.Restore([]byte(`{"gates":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	gate, ok := barrier.GateState("pub-1")
	if !ok || gate.State != impl.GateWaitingAck || len(gate.Subscribers) != 2 {
		t.Fatalf("gate after malformed restore = %+v, want unchanged waiting_ack", gate)
	}
}

func TestConcurrentAcksCommitOnce(t *testing.T) {
	barrier := newPublishBarrier()
	barrier.SetNow(barrierBaseTime)
	subscribers := []string{"s1", "s2", "s3", "s4", "s5", "s6"}
	registerPublishGate(t, barrier, "pub-1", "cfg-7", subscribers)
	freezePublishGate(t, barrier, "pub-1")
	distributePublishGate(t, barrier, "pub-1")

	var mu sync.Mutex
	failures := 0
	var wg sync.WaitGroup
	for _, subscriber := range subscribers {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := barrier.Ack("pub-1", id); err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}(subscriber)
	}
	wg.Wait()
	if failures != 0 {
		t.Fatalf("concurrent ack failures = %d, want 0", failures)
	}
	gate, ok := barrier.GateState("pub-1")
	if !ok || gate.State != impl.GateCommitted {
		t.Fatalf("gate after concurrent acks = %+v, want committed", gate)
	}
	if len(gate.Acked) != len(subscribers) {
		t.Fatalf("acked count = %d, want %d", len(gate.Acked), len(subscribers))
	}
}
