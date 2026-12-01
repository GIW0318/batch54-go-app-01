package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-notify-01"
)

// TestBlindSpotEvidenceDeliveredBlocksFailover covers behavior 10: a timeout
// whose evidence already proves primary delivery must not trigger takeover.
func TestBlindSpotEvidenceDeliveredBlocksFailover(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-ev", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-ev")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	_, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "primary timeout", PrimaryDelivered: true})
	if !errors.Is(err, impl.ErrPrimaryDelivered) {
		t.Fatalf("evidence-delivered failover error = %v, want ErrPrimaryDelivered", err)
	}
	after := planByID(t, p, plan.PlanID)
	if after.Failovers != 0 || len(after.Receipts) != 1 || after.State != impl.PlanStateDispatched {
		t.Fatalf("state after evidence rejection = %+v, want dispatched with one receipt", after)
	}
}

// TestBlindSpotLatePrimaryAfterTakeover covers behavior 11: a late primary
// success after backup takeover marks duplicate touch and keeps both receipts.
func TestBlindSpotLatePrimaryAfterTakeover(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms", "email")
	mustIntent(t, p, "intent-late", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-late")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	backup, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "primary timeout"})
	if err != nil {
		t.Fatalf("Failover failed: %v", err)
	}
	if backup.Channel != "sms" || backup.Kind != impl.ReceiptKindBackup || backup.Attempt != 2 {
		t.Fatalf("backup receipt = %+v, want sms backup attempt 2", backup)
	}

	updated, err := p.RecordDelivery(plan.PlanID, "push", "late-push-rcpt")
	if err != nil {
		t.Fatalf("late RecordDelivery failed: %v", err)
	}
	if !updated.Duplicate || updated.DuplicateTouches != 1 {
		t.Fatalf("late primary plan = %+v, want duplicate touch marker", updated)
	}
	if len(updated.Receipts) != 2 {
		t.Fatalf("receipts = %d, want two receipts kept", len(updated.Receipts))
	}
	if updated.State == impl.PlanStateDispatched {
		t.Fatalf("plan state reverted to dispatched: %+v", updated)
	}
	primary := updated.Receipts[0]
	if primary.Channel != "push" || !primary.Delivered || primary.ReceiptID != "late-push-rcpt" {
		t.Fatalf("primary receipt = %+v, want delivered late receipt id", primary)
	}
	if updated.Receipts[1].Channel != "sms" || updated.Receipts[1].Kind != impl.ReceiptKindBackup {
		t.Fatalf("backup receipt not preserved: %+v", updated.Receipts[1])
	}

	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "backup timeout"}); !errors.Is(err, impl.ErrFailoverExhausted) {
		t.Fatalf("second Failover error = %v, want ErrFailoverExhausted", err)
	}
	if got := planByID(t, p, plan.PlanID); len(got.Receipts) != 2 || got.Failovers != 1 {
		t.Fatalf("after exhausted failover plan = %+v, want two receipts one takeover", got)
	}
	if _, err := p.RecordDelivery(plan.PlanID, "push", "late-push-rcpt"); !errors.Is(err, impl.ErrReceiptConflict) {
		t.Fatalf("duplicate late receipt error = %v, want ErrReceiptConflict", err)
	}
}

// TestBlindSpotBackupDeliveryThenLatePrimary keeps duplicate marker on the
// later primary receipt and never rewinds the lifecycle.
func TestBlindSpotBackupDeliveryThenLatePrimary(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-order", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-order")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)
	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "timeout"}); err != nil {
		t.Fatalf("Failover failed: %v", err)
	}
	if _, err := p.RecordDelivery(plan.PlanID, "sms", "backup-rcpt"); err != nil {
		t.Fatalf("backup RecordDelivery failed: %v", err)
	}
	if settled := planByID(t, p, plan.PlanID); settled.State != impl.PlanStateDelivered {
		t.Fatalf("after backup delivery state = %q, want delivered", settled.State)
	}
	late, err := p.RecordDelivery(plan.PlanID, "push", "late-primary-rcpt")
	if err != nil {
		t.Fatalf("late primary RecordDelivery failed: %v", err)
	}
	if !late.Duplicate || late.DuplicateTouches != 1 || len(late.Receipts) != 2 {
		t.Fatalf("late primary after backup settlement = %+v, want duplicate with two receipts", late)
	}
	if late.State == impl.PlanStateDispatched {
		t.Fatalf("state rewound to dispatched: %+v", late)
	}
}

// TestBlindSpotDeviceTokensCompaction covers behavior 12.
func TestBlindSpotDeviceTokensCompaction(t *testing.T) {
	p := standardChannels(t)
	if _, err := p.SetPreference(impl.Preference{
		Version:   1,
		Recipient: "user-dev",
		Channels:  []string{"push", "sms"},
		Devices: []impl.DeviceToken{
			{Token: "d1", Valid: true},
			{Token: "d2", Valid: false},
			{Token: "d3", Valid: true},
		},
	}); err != nil {
		t.Fatalf("SetPreference v1 failed: %v", err)
	}
	mustIntent(t, p, "intent-dev", "user-dev", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-dev")
	if len(plan.Devices) != 2 || plan.Devices[0].Token != "d1" || plan.Devices[1].Token != "d3" {
		t.Fatalf("plan devices = %+v, want only [d1 d3] in order", plan.Devices)
	}

	if _, err := p.SetPreference(impl.Preference{
		Version:   2,
		Recipient: "user-dev",
		Channels:  []string{"push"},
		Devices: []impl.DeviceToken{
			{Token: "bad1", Valid: false},
			{Token: "bad2", Valid: false},
		},
	}); err != nil {
		t.Fatalf("SetPreference v2 failed: %v", err)
	}
	mustIntent(t, p, "intent-dev-allbad", "user-dev", impl.PriorityNormal)
	allBad := mustPlan(t, p, "intent-dev-allbad")
	if len(allBad.Devices) != 0 {
		t.Fatalf("all-invalid devices = %+v, want empty device list", allBad.Devices)
	}
	mustConfirm(t, p, allBad.PlanID)
	receipt := mustDispatch(t, p, allBad.PlanID)
	if receipt.Channel != "push" || receipt.Kind != impl.ReceiptKindPrimary {
		t.Fatalf("dispatch with no valid devices = %+v, want push primary", receipt)
	}
}

// TestBlindSpotSnapshotPreservesTakeover verifies restore keeps chain, state
// and receipts of a taken-over plan.
func TestBlindSpotSnapshotPreservesTakeover(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms", "email")
	mustIntent(t, p, "intent-to", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-to")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)
	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "timeout"}); err != nil {
		t.Fatalf("Failover failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newNotifyPlanner(8, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got := planByID(t, restored, plan.PlanID)
	if got.State != impl.PlanStateTakenOver || got.Failovers != 1 ||
		got.Primary != "push" || len(got.Backups) != 2 || got.Backups[0] != "sms" ||
		len(got.Receipts) != 2 {
		t.Fatalf("restored takeover plan = %+v", got)
	}
	if _, err := restored.Failover(plan.PlanID, impl.FailoverEvidence{}); !errors.Is(err, impl.ErrFailoverExhausted) {
		t.Fatalf("Failover after restore error = %v, want ErrFailoverExhausted", err)
	}
	replay := mustPlan(t, restored, "intent-to")
	if !replay.Duplicate || replay.PlanID != plan.PlanID {
		t.Fatalf("replay Plan after restore = %+v, want duplicate of %q", replay, plan.PlanID)
	}
}

// TestBlindSpotConcurrentDispatchIsAtomic proves only one primary dispatch
// lands when many goroutines race the same confirmed plan.
func TestBlindSpotConcurrentDispatchIsAtomic(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-race", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-race")
	mustConfirm(t, p, plan.PlanID)

	const goroutines = 32
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	conflicts := 0
	otherErrors := 0
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.Dispatch(plan.PlanID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrAlreadyDispatched):
				conflicts++
			default:
				otherErrors++
				t.Errorf("unexpected Dispatch error: %v", err)
			}
		}()
	}
	wg.Wait()

	if successes != 1 || conflicts != goroutines-1 || otherErrors != 0 {
		t.Fatalf("dispatch race results successes=%d conflicts=%d other=%d", successes, conflicts, otherErrors)
	}
	got := planByID(t, p, plan.PlanID)
	if got.State != impl.PlanStateDispatched || len(got.Receipts) != 1 {
		t.Fatalf("plan after race = %+v, want dispatched with one receipt", got)
	}
}
