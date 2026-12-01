package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-notify-01"
)

func newNotifyPlanner(maxChannels, maxBackups int) *impl.NotifyDispatchPlanner {
	return impl.NewNotifyDispatchPlanner(impl.NotifyConfig{
		MaxChannels:       maxChannels,
		MaxBackupChannels: maxBackups,
	})
}

func mustChannel(t *testing.T, p *impl.NotifyDispatchPlanner, name, class string, available bool) {
	t.Helper()
	if err := p.RegisterChannel(impl.NotifyChannel{Name: name, Class: class, Available: available}); err != nil {
		t.Fatalf("RegisterChannel(%q) failed: %v", name, err)
	}
}

func standardChannels(t *testing.T) *impl.NotifyDispatchPlanner {
	t.Helper()
	p := newNotifyPlanner(8, 3)
	mustChannel(t, p, "push", impl.ChannelClassStandard, true)
	mustChannel(t, p, "sms", impl.ChannelClassStandard, true)
	mustChannel(t, p, "email", impl.ChannelClassStandard, true)
	return p
}

func mustPreference(t *testing.T, p *impl.NotifyDispatchPlanner, recipient string, version int, channels ...string) impl.Preference {
	t.Helper()
	pref, err := p.SetPreference(impl.Preference{
		Version:   version,
		Recipient: recipient,
		Channels:  channels,
		Devices:   []impl.DeviceToken{{Token: "device-1", Valid: true}},
	})
	if err != nil {
		t.Fatalf("SetPreference(%q, %d) failed: %v", recipient, version, err)
	}
	return pref
}

func mustIntent(t *testing.T, p *impl.NotifyDispatchPlanner, intentID, recipient, priority string) impl.NotifyIntent {
	t.Helper()
	intent, err := p.CreateIntent(intentID, recipient, priority)
	if err != nil {
		t.Fatalf("CreateIntent(%q) failed: %v", intentID, err)
	}
	return intent
}

func mustPlan(t *testing.T, p *impl.NotifyDispatchPlanner, intentID string) impl.DispatchPlan {
	t.Helper()
	plan, err := p.Plan(intentID)
	if err != nil {
		t.Fatalf("Plan(%q) failed: %v", intentID, err)
	}
	return plan
}

func mustConfirm(t *testing.T, p *impl.NotifyDispatchPlanner, planID string) impl.DispatchPlan {
	t.Helper()
	plan, err := p.Confirm(planID)
	if err != nil {
		t.Fatalf("Confirm(%q) failed: %v", planID, err)
	}
	return plan
}

func mustDispatch(t *testing.T, p *impl.NotifyDispatchPlanner, planID string) impl.DispatchReceipt {
	t.Helper()
	receipt, err := p.Dispatch(planID)
	if err != nil {
		t.Fatalf("Dispatch(%q) failed: %v", planID, err)
	}
	return receipt
}

func planByID(t *testing.T, p *impl.NotifyDispatchPlanner, planID string) impl.DispatchPlan {
	t.Helper()
	plan, ok := p.GetPlan(planID)
	if !ok {
		t.Fatalf("plan %q not found", planID)
	}
	return plan
}

func TestRegisterChannelValidation(t *testing.T) {
	p := newNotifyPlanner(3, 2)

	if err := p.RegisterChannel(impl.NotifyChannel{Name: "  ", Class: impl.ChannelClassStandard}); !errors.Is(err, impl.ErrInvalidChannel) {
		t.Fatalf("blank channel error = %v, want ErrInvalidChannel", err)
	}
	if err := p.RegisterChannel(impl.NotifyChannel{Name: "fax", Class: "legacy"}); !errors.Is(err, impl.ErrInvalidChannel) {
		t.Fatalf("invalid class error = %v, want ErrInvalidChannel", err)
	}
	mustChannel(t, p, "push", impl.ChannelClassStandard, true)
	if err := p.RegisterChannel(impl.NotifyChannel{Name: "push", Class: impl.ChannelClassStandard}); !errors.Is(err, impl.ErrChannelExists) {
		t.Fatalf("duplicate channel error = %v, want ErrChannelExists", err)
	}
	mustChannel(t, p, "sms", impl.ChannelClassStandard, true)
	if err := p.RegisterChannel(impl.NotifyChannel{Name: "email", Class: impl.ChannelClassStandard}); !errors.Is(err, impl.ErrChannelLimit) {
		t.Fatalf("channel limit error = %v, want ErrChannelLimit", err)
	}
}

func TestSetPreferenceVersioning(t *testing.T) {
	p := standardChannels(t)

	if _, err := p.SetPreference(impl.Preference{Version: 1, Recipient: " ", Channels: []string{"push"}}); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank recipient error = %v, want ErrInvalidPreference", err)
	}
	if _, err := p.SetPreference(impl.Preference{Version: 0, Recipient: "user-1", Channels: []string{"push"}}); !errors.Is(err, impl.ErrPreferenceVersion) {
		t.Fatalf("zero version error = %v, want ErrPreferenceVersion", err)
	}
	if _, err := p.SetPreference(impl.Preference{Version: 1, Recipient: "user-1", Channels: nil}); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("empty channels error = %v, want ErrInvalidPreference", err)
	}
	if _, err := p.SetPreference(impl.Preference{Version: 1, Recipient: "user-1", Channels: []string{"fax"}}); !errors.Is(err, impl.ErrUnknownChannel) {
		t.Fatalf("unknown channel error = %v, want ErrUnknownChannel", err)
	}
	pref := mustPreference(t, p, "user-1", 1, "push", "sms")
	if pref.Version != 1 || pref.Recipient != "user-1" {
		t.Fatalf("stored preference = %+v, want version 1 user-1", pref)
	}
	stored, ok := p.PreferenceFor("user-1")
	if !ok || stored.Version != 1 || len(stored.Channels) != 2 {
		t.Fatalf("PreferenceFor = %+v ok=%v, want version 1 with two channels", stored, ok)
	}
	mustPreference(t, p, "user-1", 2, "sms", "email")
	if _, err := p.SetPreference(impl.Preference{Version: 2, Recipient: "user-1", Channels: []string{"push"}}); !errors.Is(err, impl.ErrPreferenceVersion) {
		t.Fatalf("same version error = %v, want ErrPreferenceVersion", err)
	}
	if _, err := p.SetPreference(impl.Preference{Version: 1, Recipient: "user-1", Channels: []string{"push"}}); !errors.Is(err, impl.ErrPreferenceVersion) {
		t.Fatalf("old version error = %v, want ErrPreferenceVersion", err)
	}
}

func TestCreateIntentValidation(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push")

	if _, err := p.CreateIntent("  ", "user-1", impl.PriorityNormal); !errors.Is(err, impl.ErrInvalidIntent) {
		t.Fatalf("blank intent error = %v, want ErrInvalidIntent", err)
	}
	if _, err := p.CreateIntent("intent-1", "user-1", "urgent"); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("invalid priority error = %v, want ErrInvalidPriority", err)
	}
	if _, err := p.CreateIntent("intent-1", "user-missing", impl.PriorityNormal); !errors.Is(err, impl.ErrPreferenceNotFound) {
		t.Fatalf("missing preference error = %v, want ErrPreferenceNotFound", err)
	}
	intent := mustIntent(t, p, "intent-1", "user-1", impl.PriorityLow)
	if intent.Recipient != "user-1" || intent.Priority != impl.PriorityLow || intent.Duplicate {
		t.Fatalf("created intent = %+v, want user-1 low not duplicate", intent)
	}
	duplicate := mustIntent(t, p, "intent-1", "user-1", impl.PriorityHigh)
	if !duplicate.Duplicate || duplicate.Priority != impl.PriorityLow {
		t.Fatalf("duplicate intent = %+v, want duplicate with original priority", duplicate)
	}
}

func TestCreateIntentDuplicateReturnsSame(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "order-9", "user-1", impl.PriorityNormal)

	first := mustPlan(t, p, "order-9")
	again := mustIntent(t, p, "order-9", "user-1", impl.PriorityNormal)
	if !again.Duplicate {
		t.Fatalf("repeated intent = %+v, want duplicate", again)
	}
	second := mustPlan(t, p, "order-9")
	if !second.Duplicate {
		t.Fatalf("repeated plan = %+v, want duplicate", second)
	}
	if second.PlanID != first.PlanID || second.PreferenceVersion != first.PreferenceVersion {
		t.Fatalf("repeated plan = %+v, want plan %q version %d", second, first.PlanID, first.PreferenceVersion)
	}
}

func TestPlanSnapshotsPreferenceVersion(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)

	first := mustPlan(t, p, "intent-a")
	if first.PreferenceVersion != 1 || first.Primary != "push" {
		t.Fatalf("first plan = %+v, want version 1 primary push", first)
	}
	if len(first.Backups) != 1 || first.Backups[0] != "sms" {
		t.Fatalf("first plan backups = %v, want [sms]", first.Backups)
	}
	mustPreference(t, p, "user-1", 2, "sms", "email")
	stale := mustPlan(t, p, "intent-a")
	if !stale.Duplicate || stale.PreferenceVersion != 1 || stale.Primary != "push" {
		t.Fatalf("replanned plan = %+v, want duplicate version 1 primary push", stale)
	}
	mustIntent(t, p, "intent-b", "user-1", impl.PriorityNormal)
	fresh := mustPlan(t, p, "intent-b")
	if fresh.PreferenceVersion != 2 || fresh.Primary != "sms" {
		t.Fatalf("new plan = %+v, want version 2 primary sms", fresh)
	}
}

func TestPlanLowPrioritySkipsDedicatedChannel(t *testing.T) {
	p := newNotifyPlanner(8, 3)
	mustChannel(t, p, "push-dedicated", impl.ChannelClassDedicatedHigh, true)
	mustChannel(t, p, "sms", impl.ChannelClassStandard, true)
	mustPreference(t, p, "user-1", 1, "push-dedicated", "sms")

	mustIntent(t, p, "intent-low", "user-1", impl.PriorityLow)
	low := mustPlan(t, p, "intent-low")
	if low.Primary != "sms" || len(low.Backups) != 0 {
		t.Fatalf("low priority plan = %+v, want primary sms without backups", low)
	}
	if !low.Degraded {
		t.Fatal("low priority plan not marked degraded")
	}

	mustIntent(t, p, "intent-high", "user-1", impl.PriorityHigh)
	high := mustPlan(t, p, "intent-high")
	if high.Primary != "push-dedicated" || len(high.Backups) != 1 || high.Backups[0] != "sms" {
		t.Fatalf("high priority plan = %+v, want primary push-dedicated backup sms", high)
	}
	if high.Degraded {
		t.Fatal("high priority plan marked degraded")
	}

	mustPreference(t, p, "user-2", 1, "push-dedicated")
	mustIntent(t, p, "intent-low-2", "user-2", impl.PriorityLow)
	if _, err := p.Plan("intent-low-2"); !errors.Is(err, impl.ErrNoEligibleChannel) {
		t.Fatalf("no eligible channel error = %v, want ErrNoEligibleChannel", err)
	}
}

func TestConfirmFreezesChannelChain(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")

	confirmed := mustConfirm(t, p, plan.PlanID)
	if confirmed.State != impl.PlanStateConfirmed {
		t.Fatalf("confirmed state = %q, want confirmed", confirmed.State)
	}
	mustPreference(t, p, "user-1", 2, "sms", "email")
	frozen := planByID(t, p, plan.PlanID)
	if frozen.PreferenceVersion != 1 || frozen.Primary != "push" || len(frozen.Backups) != 1 || frozen.Backups[0] != "sms" {
		t.Fatalf("confirmed plan after preference change = %+v, want version 1 chain push/sms", frozen)
	}
	if _, err := p.Confirm(plan.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second confirm error = %v, want ErrStateConflict", err)
	}
	mustIntent(t, p, "intent-b", "user-1", impl.PriorityNormal)
	fresh := mustPlan(t, p, "intent-b")
	if fresh.PreferenceVersion != 2 || fresh.Primary != "sms" {
		t.Fatalf("new plan after preference change = %+v, want version 2 primary sms", fresh)
	}
}

func TestDispatchRequiresConfirmed(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")

	if _, err := p.Dispatch(plan.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("dispatch before confirm error = %v, want ErrStateConflict", err)
	}
	mustConfirm(t, p, plan.PlanID)
	receipt := mustDispatch(t, p, plan.PlanID)
	if receipt.Channel != "push" || receipt.Kind != impl.ReceiptKindPrimary || receipt.Attempt != 1 {
		t.Fatalf("primary receipt = %+v, want push primary attempt 1", receipt)
	}
	if receipt.ReceiptID == "" {
		t.Fatal("primary receipt has empty receipt id")
	}
	dispatched := planByID(t, p, plan.PlanID)
	if dispatched.State != impl.PlanStateDispatched {
		t.Fatalf("dispatched state = %q, want dispatched", dispatched.State)
	}
	if len(dispatched.Receipts) != 1 || dispatched.Receipts[0].Channel != "push" {
		t.Fatalf("plan receipts = %+v, want one push receipt", dispatched.Receipts)
	}
}

func TestDispatchTwiceRejected(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	if _, err := p.Dispatch(plan.PlanID); !errors.Is(err, impl.ErrAlreadyDispatched) {
		t.Fatalf("second dispatch error = %v, want ErrAlreadyDispatched", err)
	}
	if receipts := planByID(t, p, plan.PlanID).Receipts; len(receipts) != 1 {
		t.Fatalf("receipts after second dispatch = %+v, want one receipt", receipts)
	}
}

func TestPrimaryDeliveryBlocksFailover(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	delivered, err := p.RecordDelivery(plan.PlanID, "push", "rcpt-1")
	if err != nil {
		t.Fatalf("RecordDelivery failed: %v", err)
	}
	if delivered.State != impl.PlanStateDelivered {
		t.Fatalf("state after primary delivery = %q, want delivered", delivered.State)
	}
	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "timeout"}); !errors.Is(err, impl.ErrPrimaryDelivered) {
		t.Fatalf("failover after delivery error = %v, want ErrPrimaryDelivered", err)
	}
	after := planByID(t, p, plan.PlanID)
	if after.Failovers != 0 {
		t.Fatalf("failovers after rejected takeover = %d, want 0", after.Failovers)
	}
	if len(after.Receipts) != 1 {
		t.Fatalf("receipts after rejected takeover = %+v, want one primary receipt", after.Receipts)
	}
}

func TestFailoverTakesBackupOnce(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms", "email")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	receipt, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "primary timeout"})
	if err != nil {
		t.Fatalf("Failover failed: %v", err)
	}
	if receipt.Channel != "sms" || receipt.Kind != impl.ReceiptKindBackup || receipt.Attempt != 2 {
		t.Fatalf("backup receipt = %+v, want sms backup attempt 2", receipt)
	}
	after := planByID(t, p, plan.PlanID)
	if after.State != impl.PlanStateTakenOver || after.Failovers != 1 {
		t.Fatalf("plan after failover = %+v, want taken_over with 1 failover", after)
	}
	if len(after.Receipts) != 2 {
		t.Fatalf("receipts after failover = %+v, want two receipts", after.Receipts)
	}
	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "backup timeout"}); !errors.Is(err, impl.ErrFailoverExhausted) {
		t.Fatalf("second failover error = %v, want ErrFailoverExhausted", err)
	}
}

func TestFailoverWithoutBackupChannel(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	if len(plan.Backups) != 0 {
		t.Fatalf("plan backups = %v, want empty", plan.Backups)
	}
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	if _, err := p.Failover(plan.PlanID, impl.FailoverEvidence{Reason: "timeout"}); !errors.Is(err, impl.ErrNoBackupChannel) {
		t.Fatalf("failover without backup error = %v, want ErrNoBackupChannel", err)
	}
	after := planByID(t, p, plan.PlanID)
	if after.State != impl.PlanStateDispatched || after.Failovers != 0 {
		t.Fatalf("plan after rejected failover = %+v, want dispatched with 0 failovers", after)
	}
}

func TestMarkSuppressedBlocksDispatch(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, plan.PlanID)

	suppressed, err := p.MarkSuppressed(plan.PlanID, "quiet hours")
	if err != nil {
		t.Fatalf("MarkSuppressed failed: %v", err)
	}
	if suppressed.State != impl.PlanStateSuppressed || suppressed.SuppressReason != "quiet hours" {
		t.Fatalf("suppressed plan = %+v, want suppressed with quiet hours", suppressed)
	}
	if _, err := p.Dispatch(plan.PlanID); !errors.Is(err, impl.ErrPlanSuppressed) {
		t.Fatalf("dispatch suppressed error = %v, want ErrPlanSuppressed", err)
	}
}

func TestRecordDeliveryDuplicateReceipt(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	plan := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, plan.PlanID)
	mustDispatch(t, p, plan.PlanID)

	if _, err := p.RecordDelivery(plan.PlanID, "push", "rcpt-1"); err != nil {
		t.Fatalf("first RecordDelivery failed: %v", err)
	}
	if _, err := p.RecordDelivery(plan.PlanID, "push", "rcpt-1"); !errors.Is(err, impl.ErrReceiptConflict) {
		t.Fatalf("duplicate receipt error = %v, want ErrReceiptConflict", err)
	}
	if receipts := planByID(t, p, plan.PlanID).Receipts; len(receipts) != 1 {
		t.Fatalf("receipts after duplicate = %+v, want one receipt", receipts)
	}
}

func TestSnapshotRestorePlans(t *testing.T) {
	p := standardChannels(t)
	mustPreference(t, p, "user-1", 1, "push", "sms")
	mustIntent(t, p, "intent-a", "user-1", impl.PriorityNormal)
	planA := mustPlan(t, p, "intent-a")
	mustConfirm(t, p, planA.PlanID)
	mustDispatch(t, p, planA.PlanID)
	if _, err := p.RecordDelivery(planA.PlanID, "push", "rcpt-1"); err != nil {
		t.Fatalf("RecordDelivery failed: %v", err)
	}
	mustPreference(t, p, "user-2", 1, "sms", "email")
	mustIntent(t, p, "intent-b", "user-2", impl.PriorityHigh)
	planB := mustPlan(t, p, "intent-b")

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNotifyPlanner(8, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gotA := planByID(t, restored, planA.PlanID)
	if gotA.State != impl.PlanStateDelivered || gotA.PreferenceVersion != 1 || len(gotA.Receipts) != 1 {
		t.Fatalf("restored plan A = %+v, want delivered version 1 one receipt", gotA)
	}
	gotB := planByID(t, restored, planB.PlanID)
	if gotB.State != impl.PlanStatePlanned || gotB.Primary != "sms" {
		t.Fatalf("restored plan B = %+v, want planned primary sms", gotB)
	}
	again := mustPlan(t, restored, "intent-a")
	if !again.Duplicate || again.PlanID != planA.PlanID {
		t.Fatalf("plan after restore = %+v, want duplicate of %q", again, planA.PlanID)
	}
	if err := restored.Restore([]byte(`{"plans":[{"plan_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := planByID(t, restored, planA.PlanID); got.State != impl.PlanStateDelivered {
		t.Fatalf("plan A after malformed restore = %+v, want delivered", got)
	}
}
