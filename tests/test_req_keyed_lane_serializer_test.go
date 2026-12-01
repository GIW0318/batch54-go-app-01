package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-05"
)

var laneBaseTime = time.Date(2026, 4, 6, 9, 30, 0, 0, time.UTC)

func newLaneSerializer() *impl.ReqKeyedLaneSerializer {
	return impl.NewReqKeyedLaneSerializer(impl.LaneConfig{
		MaxTicketsPerLane:    4,
		MaxLanes:             2,
		DefaultFailurePolicy: impl.FailurePolicyBlock,
	})
}

func submitTicket(t *testing.T, s *impl.ReqKeyedLaneSerializer, key, ticketID string) impl.LaneTicket {
	t.Helper()
	ticket, err := s.Submit(key, ticketID)
	if err != nil {
		t.Fatalf("Submit(%q,%q) failed: %v", key, ticketID, err)
	}
	return ticket
}

func ticketByID(t *testing.T, tickets []impl.LaneTicket, ticketID string) impl.LaneTicket {
	t.Helper()
	for _, ticket := range tickets {
		if ticket.TicketID == ticketID {
			return ticket
		}
	}
	t.Fatalf("ticket %q not present in %v", ticketID, tickets)
	return impl.LaneTicket{}
}

func TestSubmitKeepsSameKeySerial(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)

	first := submitTicket(t, s, "order/7", "t-1")
	if first.State != impl.TicketStateRunning {
		t.Fatalf("first ticket state = %q, want %q", first.State, impl.TicketStateRunning)
	}
	if first.Position != 0 {
		t.Fatalf("first ticket position = %d, want 0", first.Position)
	}
	if first.Epoch != 1 {
		t.Fatalf("first ticket epoch = %d, want 1", first.Epoch)
	}
	if !first.StartedAt.Equal(laneBaseTime) {
		t.Fatalf("first ticket start = %v, want %v", first.StartedAt, laneBaseTime)
	}

	second := submitTicket(t, s, "order/7", "t-2")
	if second.State != impl.TicketStateQueued {
		t.Fatalf("second ticket state = %q, want %q", second.State, impl.TicketStateQueued)
	}
	if second.Position != 1 {
		t.Fatalf("second ticket position = %d, want 1", second.Position)
	}
	if !second.StartedAt.IsZero() {
		t.Fatalf("queued ticket start = %v, want zero", second.StartedAt)
	}

	lane, ok := s.LaneState("order/7")
	if !ok {
		t.Fatal("LaneState(order/7) not found")
	}
	if lane.State != impl.LaneStateBusy || lane.Epoch != 1 {
		t.Fatalf("lane = %+v, want busy epoch 1", lane)
	}
	if lane.HeadTicketID != "t-1" || lane.InFlight != 1 || lane.TicketCount != 2 {
		t.Fatalf("lane head/inflight/count = %q/%d/%d, want t-1/1/2", lane.HeadTicketID, lane.InFlight, lane.TicketCount)
	}
	if tickets := s.Tickets("order/7"); len(tickets) != 2 {
		t.Fatalf("ticket count = %d, want 2", len(tickets))
	}

	other := submitTicket(t, s, "order/8", "t-9")
	if other.State != impl.TicketStateRunning {
		t.Fatalf("other lane ticket state = %q, want running", other.State)
	}
}

func TestSubmitValidatesIdentifiers(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)

	if _, err := s.Submit("   ", "t-1"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := s.Submit("order/7", " "); !errors.Is(err, impl.ErrInvalidTicketID) {
		t.Fatalf("blank ticket error = %v, want ErrInvalidTicketID", err)
	}
	submitTicket(t, s, "order/7", "t-1")
	if _, err := s.Submit("order/7", "t-1"); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket error = %v, want ErrTicketExists", err)
	}
	if got := len(s.Tickets("order/7")); got != 1 {
		t.Fatalf("ticket count after rejected duplicate = %d, want 1", got)
	}
}

func TestLaneBudgets(t *testing.T) {
	s := impl.NewReqKeyedLaneSerializer(impl.LaneConfig{
		MaxTicketsPerLane:    1,
		MaxLanes:             1,
		DefaultFailurePolicy: impl.FailurePolicyBlock,
	})
	s.SetNow(laneBaseTime)

	submitTicket(t, s, "order/7", "t-1")
	if _, err := s.Submit("order/7", "t-2"); !errors.Is(err, impl.ErrLaneFull) {
		t.Fatalf("second ticket in full lane error = %v, want ErrLaneFull", err)
	}
	if _, err := s.Submit("order/8", "t-3"); !errors.Is(err, impl.ErrLaneLimit) {
		t.Fatalf("second lane error = %v, want ErrLaneLimit", err)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-1" || lane.TicketCount != 1 {
		t.Fatalf("existing lane changed after rejected submits: %+v", lane)
	}
}

func TestCompleteAdvancesHead(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	s.SetNow(laneBaseTime.Add(2 * time.Second))
	done, err := s.Complete("order/7", "t-1", 1)
	if err != nil {
		t.Fatalf("Complete(t-1) failed: %v", err)
	}
	if done.State != impl.TicketStateCompleted {
		t.Fatalf("completed ticket state = %q, want %q", done.State, impl.TicketStateCompleted)
	}
	if !done.FinishedAt.Equal(laneBaseTime.Add(2 * time.Second)) {
		t.Fatalf("completed ticket finish = %v", done.FinishedAt)
	}

	lane, ok := s.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-2" || lane.InFlight != 1 {
		t.Fatalf("lane after complete = %+v, want head t-2 and one in flight", lane)
	}
	next := ticketByID(t, s.Tickets("order/7"), "t-2")
	if next.State != impl.TicketStateRunning {
		t.Fatalf("next ticket state = %q, want running", next.State)
	}
	if next.Position != 0 {
		t.Fatalf("next ticket position = %d, want 0", next.Position)
	}
}

func TestCompleteRejectsWrongTicket(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	if _, err := s.Complete("order/7", "t-2", 1); !errors.Is(err, impl.ErrNotHead) {
		t.Fatalf("complete queued ticket error = %v, want ErrNotHead", err)
	}
	if _, err := s.Complete("order/7", "t-404", 1); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("complete unknown ticket error = %v, want ErrTicketNotFound", err)
	}
	if _, err := s.Complete("order/7", "t-1", 9); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("complete stale epoch error = %v, want ErrStaleEpoch", err)
	}
	if _, err := s.Complete("order/7", "t-1", 1); err != nil {
		t.Fatalf("complete head failed: %v", err)
	}
	if _, err := s.Complete("order/7", "t-1", 1); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("complete finished ticket error = %v, want ErrTicketState", err)
	}
}

func TestFailHeadBlockKeepsQueue(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")
	submitTicket(t, s, "order/7", "t-3")

	s.SetNow(laneBaseTime.Add(time.Second))
	advance, err := s.FailHead("order/7", "t-1", 1, "downstream rejected")
	if err != nil {
		t.Fatalf("FailHead failed: %v", err)
	}
	if advance.Policy != impl.FailurePolicyBlock {
		t.Fatalf("advance policy = %q, want block", advance.Policy)
	}
	if advance.FailedTicketID != "t-1" {
		t.Fatalf("failed ticket = %q, want t-1", advance.FailedTicketID)
	}
	if len(advance.Affected) != 2 || advance.Affected[0] != "t-2" || advance.Affected[1] != "t-3" {
		t.Fatalf("affected tickets = %v, want [t-2 t-3]", advance.Affected)
	}

	lane, ok := s.LaneState("order/7")
	if !ok || lane.State != impl.LaneStateBusy {
		t.Fatalf("lane after block = %+v, want busy", lane)
	}
	if lane.InFlight != 0 || lane.HeadTicketID != "t-2" {
		t.Fatalf("lane inflight/head = %d/%q, want 0/t-2", lane.InFlight, lane.HeadTicketID)
	}
	if lane.BlockedReason != "downstream rejected" {
		t.Fatalf("lane blocked reason = %q, want downstream rejected", lane.BlockedReason)
	}

	head, ok := s.Head("order/7")
	if !ok || head.TicketID != "t-2" || head.State != impl.TicketStateQueued {
		t.Fatalf("head after block = %+v, ok=%v, want queued t-2", head, ok)
	}
	blocked := ticketByID(t, s.Tickets("order/7"), "t-3")
	if blocked.State != impl.TicketStateQueued || blocked.Reason != "downstream rejected" {
		t.Fatalf("blocked ticket = %+v, want queued with reason", blocked)
	}
	if _, err := s.Submit("order/7", "t-4"); !errors.Is(err, impl.ErrLaneBlocked) {
		t.Fatalf("submit while blocked error = %v, want ErrLaneBlocked", err)
	}
	if _, err := s.FailHead("order/7", "t-1", 1, "again"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("fail already failed head error = %v, want ErrTicketState", err)
	}
}

func TestFailHeadSkipDrainsLane(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")
	submitTicket(t, s, "order/7", "t-3")

	advance, err := s.FailHead("order/7", "t-1", 1, "schema rejected")
	if err != nil {
		t.Fatalf("FailHead failed: %v", err)
	}
	if advance.Policy != impl.FailurePolicySkip {
		t.Fatalf("advance policy = %q, want skip", advance.Policy)
	}
	if len(advance.Affected) != 2 || advance.Affected[0] != "t-2" || advance.Affected[1] != "t-3" {
		t.Fatalf("skipped tickets = %v, want [t-2 t-3]", advance.Affected)
	}

	lane, ok := s.LaneState("order/7")
	if !ok || lane.State != impl.LaneStateDraining {
		t.Fatalf("lane after skip = %+v, want draining", lane)
	}
	if lane.InFlight != 0 || lane.HeadTicketID != "" || lane.BlockedReason != "" {
		t.Fatalf("lane inflight/head/blocked = %d/%q/%q, want empty", lane.InFlight, lane.HeadTicketID, lane.BlockedReason)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-2"); got.State != impl.TicketStateSkipped || got.Reason != "schema rejected" {
		t.Fatalf("skipped ticket = %+v", got)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-1"); got.State != impl.TicketStateFailed {
		t.Fatalf("failed head state = %q, want failed", got.State)
	}
	epoch, err := s.ReclaimLane("order/7")
	if err != nil {
		t.Fatalf("ReclaimLane after skip failed: %v", err)
	}
	if epoch.Current != 2 {
		t.Fatalf("epoch after reclaim = %d, want 2", epoch.Current)
	}
}

func TestCancelHeadPromotesNext(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	s.SetNow(laneBaseTime.Add(3 * time.Second))
	canceled, err := s.CancelTicket("order/7", "t-1", 1, "client gave up")
	if err != nil {
		t.Fatalf("CancelTicket(head) failed: %v", err)
	}
	if canceled.State != impl.TicketStateCanceled || canceled.Reason != "client gave up" {
		t.Fatalf("canceled ticket = %+v", canceled)
	}
	next := ticketByID(t, s.Tickets("order/7"), "t-2")
	if next.State != impl.TicketStateRunning {
		t.Fatalf("ticket after canceled head = %q, want running", next.State)
	}
	if !next.StartedAt.Equal(laneBaseTime.Add(3 * time.Second)) {
		t.Fatalf("promoted start = %v", next.StartedAt)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-2" || lane.InFlight != 1 {
		t.Fatalf("lane after cancel head = %+v", lane)
	}
	if _, err := s.CancelTicket("order/7", "t-1", 1, "again"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("cancel finished ticket error = %v, want ErrTicketState", err)
	}
}

func TestCancelQueuedTicketShiftsOrder(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")
	submitTicket(t, s, "order/7", "t-3")

	if _, err := s.CancelTicket("order/7", "t-2", 1, "duplicate scan"); err != nil {
		t.Fatalf("CancelTicket(t-2) failed: %v", err)
	}
	canceled := ticketByID(t, s.Tickets("order/7"), "t-2")
	if canceled.State != impl.TicketStateCanceled {
		t.Fatalf("canceled ticket state = %q", canceled.State)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-3"); got.Position != 1 {
		t.Fatalf("t-3 position = %d, want 1", got.Position)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.TicketCount != 2 || lane.HeadTicketID != "t-1" {
		t.Fatalf("lane after cancel = %+v", lane)
	}
	if _, err := s.Complete("order/7", "t-1", 1); err != nil {
		t.Fatalf("Complete(t-1) failed: %v", err)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-3"); got.State != impl.TicketStateRunning || got.Position != 0 {
		t.Fatalf("t-3 after advance = %+v, want running at position 0", got)
	}
	if _, err := s.CancelTicket("order/7", "t-404", 1, "x"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("cancel unknown ticket error = %v, want ErrTicketNotFound", err)
	}
}

func TestReclaimRequiresEmptyLane(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	if _, err := s.ReclaimLane("order/7"); !errors.Is(err, impl.ErrLaneNotEmpty) {
		t.Fatalf("reclaim with running ticket error = %v, want ErrLaneNotEmpty", err)
	}
	if _, err := s.Complete("order/7", "t-1", 1); err != nil {
		t.Fatalf("Complete(t-1) failed: %v", err)
	}
	if _, err := s.ReclaimLane("order/7"); !errors.Is(err, impl.ErrLaneNotEmpty) {
		t.Fatalf("reclaim with queued ticket error = %v, want ErrLaneNotEmpty", err)
	}
	if _, err := s.Complete("order/7", "t-2", 1); err != nil {
		t.Fatalf("Complete(t-2) failed: %v", err)
	}
	lane, _ := s.LaneState("order/7")
	if lane.State != impl.LaneStateDraining {
		t.Fatalf("lane after drain = %q, want draining", lane.State)
	}

	s.SetNow(laneBaseTime.Add(10 * time.Second))
	epoch, err := s.ReclaimLane("order/7")
	if err != nil {
		t.Fatalf("ReclaimLane failed: %v", err)
	}
	if epoch.Previous != 1 || epoch.Current != 2 {
		t.Fatalf("epoch = %+v, want 1->2", epoch)
	}
	if !epoch.ReclaimedAt.Equal(laneBaseTime.Add(10 * time.Second)) {
		t.Fatalf("reclaimed at = %v", epoch.ReclaimedAt)
	}
	lane, _ = s.LaneState("order/7")
	if lane.State != impl.LaneStateReclaimed || lane.Epoch != 2 || lane.InFlight != 0 || lane.TicketCount != 0 {
		t.Fatalf("lane after reclaim = %+v", lane)
	}
	if _, err := s.ReclaimLane("order/7"); !errors.Is(err, impl.ErrLaneReclaimed) {
		t.Fatalf("second reclaim error = %v, want ErrLaneReclaimed", err)
	}
	reopened := submitTicket(t, s, "order/7", "t-3")
	if reopened.Epoch != 2 || reopened.State != impl.TicketStateRunning {
		t.Fatalf("ticket after reclaim = %+v, want epoch 2 running", reopened)
	}
}

func TestStaleEpochCallbackOnlyAudited(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	if _, err := s.Complete("order/7", "t-1", 1); err != nil {
		t.Fatalf("Complete(t-1) failed: %v", err)
	}
	if _, err := s.ReclaimLane("order/7"); err != nil {
		t.Fatalf("ReclaimLane failed: %v", err)
	}
	submitTicket(t, s, "order/7", "t-2")

	if _, err := s.Complete("order/7", "t-2", 1); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale complete error = %v, want ErrStaleEpoch", err)
	}
	if _, err := s.FailHead("order/7", "t-2", 1, "late failure"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale fail error = %v, want ErrStaleEpoch", err)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.Epoch != 2 || lane.HeadTicketID != "t-2" || lane.InFlight != 1 || lane.State != impl.LaneStateBusy {
		t.Fatalf("lane changed by stale callbacks: %+v", lane)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-2"); got.State != impl.TicketStateRunning || len(got.Reason) != 0 {
		t.Fatalf("current ticket changed by stale callbacks: %+v", got)
	}
	audit := s.AuditLog()
	if len(audit) < 3 {
		t.Fatalf("audit length = %d, want at least 3", len(audit))
	}
	last := audit[len(audit)-1]
	if last.Applied || last.Epoch != 1 || last.TicketID != "t-2" {
		t.Fatalf("last stale audit entry = %+v, want unapplied epoch 1", last)
	}
}

func TestSetFailurePolicyAppliesToFutureFailures(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	if err := s.SetFailurePolicy("order/7", "drop"); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("invalid policy error = %v, want ErrInvalidPolicy", err)
	}
	if err := s.SetFailurePolicy("order/404", impl.FailurePolicySkip); !errors.Is(err, impl.ErrLaneNotFound) {
		t.Fatalf("unknown lane policy error = %v, want ErrLaneNotFound", err)
	}
	if err := s.SetFailurePolicy("order/7", impl.FailurePolicySkip); err != nil {
		t.Fatalf("SetFailurePolicy(skip) failed: %v", err)
	}
	advance, err := s.FailHead("order/7", "t-1", 1, "policy switched")
	if err != nil {
		t.Fatalf("FailHead failed: %v", err)
	}
	if advance.Policy != impl.FailurePolicySkip {
		t.Fatalf("advance policy = %q, want skip", advance.Policy)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-2"); got.State != impl.TicketStateSkipped {
		t.Fatalf("ticket after skip policy = %q, want skipped", got.State)
	}
}

func TestFailHeadRejectsNonHead(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")

	if _, err := s.FailHead("order/7", "t-2", 1, "not yet"); !errors.Is(err, impl.ErrNotHead) {
		t.Fatalf("fail queued ticket error = %v, want ErrNotHead", err)
	}
	if _, err := s.FailHead("order/7", "t-404", 1, "missing"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("fail unknown ticket error = %v, want ErrTicketNotFound", err)
	}
	if _, err := s.FailHead("order/7", "t-1", 1, "   "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank failure reason error = %v, want ErrInvalidReason", err)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-1" || lane.InFlight != 1 || lane.BlockedReason != "" {
		t.Fatalf("lane changed by rejected failures: %+v", lane)
	}
}

func TestSnapshotRestoreKeepsLaneOrder(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")
	submitTicket(t, s, "order/7", "t-2")
	if _, err := s.Complete("order/7", "t-1", 1); err != nil {
		t.Fatalf("Complete(t-1) failed: %v", err)
	}
	s.SetNow(laneBaseTime.Add(30 * time.Second))

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newLaneSerializer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	lane, ok := restored.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-2" || lane.InFlight != 1 || lane.Epoch != 1 {
		t.Fatalf("restored lane = %+v", lane)
	}
	head, ok := restored.Head("order/7")
	if !ok || head.TicketID != "t-2" || head.State != impl.TicketStateRunning {
		t.Fatalf("restored head = %+v, ok=%v", head, ok)
	}
	if audit := restored.AuditLog(); len(audit) != 1 || !audit[0].Applied {
		t.Fatalf("restored audit = %+v", audit)
	}
	if _, err := restored.Complete("order/7", "t-2", 1); err != nil {
		t.Fatalf("Complete after restore failed: %v", err)
	}
	lane, _ = restored.LaneState("order/7")
	if lane.State != impl.LaneStateDraining {
		t.Fatalf("restored lane after complete = %q, want draining", lane.State)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	s := newLaneSerializer()
	s.SetNow(laneBaseTime)
	submitTicket(t, s, "order/7", "t-1")

	if err := s.Restore([]byte(`{"lanes":[{"key":"order/7"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	lane, ok := s.LaneState("order/7")
	if !ok || lane.HeadTicketID != "t-1" {
		t.Fatalf("lane lost after malformed restore: %+v", lane)
	}
	if got := ticketByID(t, s.Tickets("order/7"), "t-1"); got.State != impl.TicketStateRunning {
		t.Fatalf("ticket changed after malformed restore: %q", got.State)
	}
}
