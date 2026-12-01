package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-05"
)

var dunningBaseTime = time.Date(2026, 6, 1, 0, 20, 0, 0, time.UTC)

func newDunning() *impl.CommerceSubscriptionDunning {
	return impl.NewCommerceSubscriptionDunning(impl.DunningConfig{
		RetryLadder:         []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour},
		GracePeriod:         72 * time.Hour,
		MaxRetriesPerPeriod: 3,
	})
}

func registerDunningFailure(t *testing.T, d *impl.CommerceSubscriptionDunning, subID, period string) impl.PeriodState {
	t.Helper()
	state, err := d.RegisterChargeResult(subID, period, impl.ChargeResult{
		Success:   false,
		Channel:   "card",
		Amount:    9900,
		Failure:   "card_declined",
		PaymentID: "pay-" + subID + "-" + period,
	})
	if err != nil {
		t.Fatalf("RegisterChargeResult(%q,%q,failure) failed: %v", subID, period, err)
	}
	return state
}

func registerDunningSuccess(t *testing.T, d *impl.CommerceSubscriptionDunning, subID, period, paymentID string) impl.PeriodState {
	t.Helper()
	state, err := d.RegisterChargeResult(subID, period, impl.ChargeResult{
		Success:   true,
		Channel:   "card",
		PaymentID: paymentID,
		Amount:    9900,
	})
	if err != nil {
		t.Fatalf("RegisterChargeResult(%q,%q,success) failed: %v", subID, period, err)
	}
	return state
}

func reportDunningRetry(t *testing.T, d *impl.CommerceSubscriptionDunning, subID, period string, attempt int, success bool) impl.PeriodState {
	t.Helper()
	result := impl.ChargeResult{Success: success, Channel: "retry", Amount: 9900, Failure: "retry_declined"}
	if success {
		result.PaymentID = "retry-pay-" + period
	}
	state, err := d.ReportRetryResult(subID, period, attempt, result)
	if err != nil {
		t.Fatalf("ReportRetryResult(%q,%q,%d,%v) failed: %v", subID, period, attempt, success, err)
	}
	return state
}

func mustDunningSub(t *testing.T, d *impl.CommerceSubscriptionDunning, subID string) impl.Subscription {
	t.Helper()
	sub, ok := d.SubscriptionState(subID)
	if !ok {
		t.Fatalf("SubscriptionState(%q) not found", subID)
	}
	return sub
}

func TestRegisterFailureMovesToPastDue(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)

	state := registerDunningFailure(t, d, "sub-1", "2026-06")
	if state.State != impl.SubStatePastDue {
		t.Fatalf("period state = %q, want %q", state.State, impl.SubStatePastDue)
	}
	if state.RetriesUsed != 0 {
		t.Fatalf("retries used = %d, want 0", state.RetriesUsed)
	}
	if !state.NextRetryAt.Equal(dunningBaseTime.Add(time.Hour)) {
		t.Fatalf("next retry = %v, want %v", state.NextRetryAt, dunningBaseTime.Add(time.Hour))
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStatePastDue {
		t.Fatalf("subscription state = %q, want %q", sub.State, impl.SubStatePastDue)
	}
	if sub.Entitlement != impl.EntitlementFull {
		t.Fatalf("entitlement = %q, want full", sub.Entitlement)
	}
	if sub.CurrentPeriod != "2026-06" {
		t.Fatalf("current period = %q, want 2026-06", sub.CurrentPeriod)
	}
}

func TestRegisterSuccessRecordsPayment(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)

	state := registerDunningSuccess(t, d, "sub-1", "2026-06", "pay-1")
	if state.State != impl.SubStateActive {
		t.Fatalf("period state = %q, want active", state.State)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateActive || sub.Entitlement != impl.EntitlementFull {
		t.Fatalf("subscription = %+v, want active full", sub)
	}
	payments := d.Payments("sub-1")
	if len(payments) != 1 {
		t.Fatalf("payment count = %d, want 1", len(payments))
	}
	if payments[0].PaymentID != "pay-1" || payments[0].Amount != 9900 || payments[0].Channel != "card" {
		t.Fatalf("payment = %+v, want pay-1 card 9900", payments[0])
	}
	if !payments[0].RecordedAt.Equal(dunningBaseTime) {
		t.Fatalf("payment time = %v, want %v", payments[0].RecordedAt, dunningBaseTime)
	}
	if payments[0].Reversed {
		t.Fatal("new payment is marked reversed")
	}
}

func TestDuplicateChargeRejected(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningSuccess(t, d, "sub-1", "2026-06", "pay-1")

	if _, err := d.RegisterChargeResult("sub-1", "2026-06", impl.ChargeResult{Success: true, PaymentID: "pay-2", Amount: 9900}); !errors.Is(err, impl.ErrPeriodPaid) {
		t.Fatalf("duplicate charge error = %v, want ErrPeriodPaid", err)
	}
	if got := len(d.Payments("sub-1")); got != 1 {
		t.Fatalf("payment count after duplicate = %d, want 1", got)
	}
}

func TestScheduleRetryLadder(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")

	plan, err := d.ScheduleRetry("sub-1", "2026-06")
	if err != nil {
		t.Fatalf("ScheduleRetry failed: %v", err)
	}
	if plan.Attempt != 1 {
		t.Fatalf("first retry attempt = %d, want 1", plan.Attempt)
	}
	if !plan.ScheduledAt.Equal(dunningBaseTime.Add(time.Hour)) {
		t.Fatalf("first retry time = %v, want %v", plan.ScheduledAt, dunningBaseTime.Add(time.Hour))
	}
	if _, err := d.ReportRetryResult("sub-1", "2026-06", 2, impl.ChargeResult{Success: false, Amount: 9900}); !errors.Is(err, impl.ErrRetryMismatch) {
		t.Fatalf("out of order retry error = %v, want ErrRetryMismatch", err)
	}
	state, ok := d.PeriodStateFor("sub-1", "2026-06")
	if !ok || state.RetriesUsed != 0 {
		t.Fatalf("period after mismatch = %+v, want retries 0", state)
	}

	d.SetNow(dunningBaseTime.Add(time.Hour))
	state = reportDunningRetry(t, d, "sub-1", "2026-06", 1, false)
	if state.RetriesUsed != 1 {
		t.Fatalf("retries used = %d, want 1", state.RetriesUsed)
	}
	if !state.NextRetryAt.Equal(dunningBaseTime.Add(7 * time.Hour)) {
		t.Fatalf("second retry time = %v, want %v", state.NextRetryAt, dunningBaseTime.Add(7*time.Hour))
	}
	plan, err = d.ScheduleRetry("sub-1", "2026-06")
	if err != nil {
		t.Fatalf("second ScheduleRetry failed: %v", err)
	}
	if plan.Attempt != 2 {
		t.Fatalf("second retry attempt = %d, want 2", plan.Attempt)
	}
	if !plan.ScheduledAt.Equal(dunningBaseTime.Add(7 * time.Hour)) {
		t.Fatalf("second plan time = %v, want %v", plan.ScheduledAt, dunningBaseTime.Add(7*time.Hour))
	}
}

func TestRetryBudgetExhausted(t *testing.T) {
	d := impl.NewCommerceSubscriptionDunning(impl.DunningConfig{
		RetryLadder:         []time.Duration{time.Hour, 6 * time.Hour},
		GracePeriod:         72 * time.Hour,
		MaxRetriesPerPeriod: 2,
	})
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	reportDunningRetry(t, d, "sub-1", "2026-06", 1, false)
	state := reportDunningRetry(t, d, "sub-1", "2026-06", 2, false)
	if state.RetriesUsed != 2 {
		t.Fatalf("retries used = %d, want 2", state.RetriesUsed)
	}
	if !state.NextRetryAt.IsZero() {
		t.Fatalf("next retry after budget = %v, want zero", state.NextRetryAt)
	}
	if _, err := d.ScheduleRetry("sub-1", "2026-06"); !errors.Is(err, impl.ErrNoRetryScheduled) {
		t.Fatalf("ScheduleRetry at budget error = %v, want ErrNoRetryScheduled", err)
	}
	if _, err := d.ReportRetryResult("sub-1", "2026-06", 3, impl.ChargeResult{Success: false, Amount: 9900}); !errors.Is(err, impl.ErrRetryBudget) {
		t.Fatalf("retry beyond budget error = %v, want ErrRetryBudget", err)
	}
}

func TestRetrySuccessStopsRetries(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")

	d.SetNow(dunningBaseTime.Add(time.Hour))
	state := reportDunningRetry(t, d, "sub-1", "2026-06", 1, true)
	if state.State != impl.SubStateActive {
		t.Fatalf("period state after retry success = %q, want active", state.State)
	}
	if state.RetriesUsed != 1 {
		t.Fatalf("retries used after success = %d, want 1", state.RetriesUsed)
	}
	if !state.NextRetryAt.IsZero() {
		t.Fatalf("next retry after success = %v, want zero", state.NextRetryAt)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateActive {
		t.Fatalf("subscription state after retry success = %q, want active", sub.State)
	}
	if _, err := d.ScheduleRetry("sub-1", "2026-06"); !errors.Is(err, impl.ErrNoRetryScheduled) {
		t.Fatalf("ScheduleRetry after success error = %v, want ErrNoRetryScheduled", err)
	}
	if got := len(d.Payments("sub-1")); got != 1 {
		t.Fatalf("payment count after retry success = %d, want 1", got)
	}
}

func TestEnterGraceAndRetrySuccess(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningSuccess(t, d, "sub-active", "2026-06", "pay-active")
	if _, err := d.EnterGrace("sub-active", "2026-06"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("EnterGrace on active period error = %v, want ErrStateConflict", err)
	}

	registerDunningFailure(t, d, "sub-1", "2026-06")
	d.SetNow(dunningBaseTime.Add(time.Hour))
	state, err := d.EnterGrace("sub-1", "2026-06")
	if err != nil {
		t.Fatalf("EnterGrace failed: %v", err)
	}
	if state.State != impl.SubStateGrace {
		t.Fatalf("period state in grace = %q, want grace", state.State)
	}
	if !state.GraceEndsAt.Equal(dunningBaseTime.Add(time.Hour + 72*time.Hour)) {
		t.Fatalf("grace end = %v, want %v", state.GraceEndsAt, dunningBaseTime.Add(time.Hour+72*time.Hour))
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateGrace {
		t.Fatalf("subscription state in grace = %q, want grace", sub.State)
	}

	state = reportDunningRetry(t, d, "sub-1", "2026-06", 1, true)
	if state.State != impl.SubStateActive {
		t.Fatalf("period state after grace success = %q, want active", state.State)
	}
	if !state.GraceEndsAt.IsZero() {
		t.Fatalf("grace end after success = %v, want zero", state.GraceEndsAt)
	}
}

func TestDowngradeBeforeGraceEndRejected(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	d.SetNow(dunningBaseTime.Add(time.Hour))
	if _, err := d.EnterGrace("sub-1", "2026-06"); err != nil {
		t.Fatalf("EnterGrace failed: %v", err)
	}

	d.SetNow(dunningBaseTime.Add(time.Hour + 71*time.Hour))
	if _, err := d.DowngradeEntitlements("sub-1", "2026-06"); !errors.Is(err, impl.ErrGraceNotEnded) {
		t.Fatalf("early downgrade error = %v, want ErrGraceNotEnded", err)
	}
	state, ok := d.PeriodStateFor("sub-1", "2026-06")
	if !ok || state.State != impl.SubStateGrace || state.Entitlement == impl.EntitlementBasic {
		t.Fatalf("period after rejected downgrade = %+v, want grace with full entitlement", state)
	}
}

func TestDowngradeAfterGraceEndSuspends(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	d.SetNow(dunningBaseTime.Add(time.Hour))
	if _, err := d.EnterGrace("sub-1", "2026-06"); err != nil {
		t.Fatalf("EnterGrace failed: %v", err)
	}

	d.SetNow(dunningBaseTime.Add(time.Hour + 72*time.Hour))
	state, err := d.DowngradeEntitlements("sub-1", "2026-06")
	if err != nil {
		t.Fatalf("DowngradeEntitlements failed: %v", err)
	}
	if state.State != impl.SubStateSuspended {
		t.Fatalf("period state after downgrade = %q, want suspended", state.State)
	}
	if state.Entitlement != impl.EntitlementBasic {
		t.Fatalf("entitlement after downgrade = %q, want basic", state.Entitlement)
	}
	if !state.NextRetryAt.IsZero() {
		t.Fatalf("next retry after downgrade = %v, want zero", state.NextRetryAt)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateSuspended || sub.Entitlement != impl.EntitlementBasic {
		t.Fatalf("subscription after downgrade = %+v, want suspended basic", sub)
	}
}

func TestLateSuccessWhileSuspendedOnlyRecords(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	d.SetNow(dunningBaseTime.Add(time.Hour))
	if _, err := d.EnterGrace("sub-1", "2026-06"); err != nil {
		t.Fatalf("EnterGrace failed: %v", err)
	}
	d.SetNow(dunningBaseTime.Add(time.Hour + 72*time.Hour))
	if _, err := d.DowngradeEntitlements("sub-1", "2026-06"); err != nil {
		t.Fatalf("DowngradeEntitlements failed: %v", err)
	}

	state := reportDunningRetry(t, d, "sub-1", "2026-06", 1, true)
	if state.State != impl.SubStateSuspended {
		t.Fatalf("late success period state = %q, want suspended", state.State)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateSuspended || sub.Entitlement != impl.EntitlementBasic {
		t.Fatalf("late success subscription = %+v, want suspended basic", sub)
	}
	payments := d.Payments("sub-1")
	if len(payments) != 1 {
		t.Fatalf("late success payment count = %d, want 1", len(payments))
	}
	if _, err := d.ReportRetryResult("sub-1", "2026-06", 2, impl.ChargeResult{Success: true, PaymentID: "late-2", Amount: 9900}); !errors.Is(err, impl.ErrPeriodPaid) {
		t.Fatalf("second late success error = %v, want ErrPeriodPaid", err)
	}
	if got := len(d.Payments("sub-1")); got != 1 {
		t.Fatalf("payment count after second late success = %d, want 1", got)
	}
}

func TestScheduleRetryWhileSuspendedRejected(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	if _, err := d.Suspend("sub-1", "risk_hold"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if _, err := d.ScheduleRetry("sub-1", "2026-06"); !errors.Is(err, impl.ErrSuspended) {
		t.Fatalf("ScheduleRetry while suspended error = %v, want ErrSuspended", err)
	}
	if _, err := d.ReportRetryResult("sub-1", "2026-06", 1, impl.ChargeResult{Success: false, Amount: 9900}); !errors.Is(err, impl.ErrSuspended) {
		t.Fatalf("failed retry while suspended error = %v, want ErrSuspended", err)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStateSuspended || sub.Reason != "risk_hold" {
		t.Fatalf("suspended subscription = %+v, want reason risk_hold", sub)
	}
}

func TestResumeRequiresSuspendedState(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningSuccess(t, d, "sub-active", "2026-06", "pay-active")
	if _, err := d.Resume("sub-active"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Resume on active subscription error = %v, want ErrStateConflict", err)
	}

	registerDunningFailure(t, d, "sub-1", "2026-06")
	if _, err := d.Suspend("sub-1", "risk_hold"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	sub, err := d.Resume("sub-1")
	if err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if sub.State != impl.SubStateActive {
		t.Fatalf("resumed state = %q, want active", sub.State)
	}
	if sub.Entitlement != impl.EntitlementFull {
		t.Fatalf("resumed entitlement = %q, want full", sub.Entitlement)
	}
	if _, err := d.Resume("sub-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Resume error = %v, want ErrStateConflict", err)
	}
	if got := len(d.Payments("sub-1")); got != 0 {
		t.Fatalf("resume created %d payments, want 0", got)
	}
}

func TestReversePaymentReopensPeriod(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningSuccess(t, d, "sub-1", "2026-06", "pay-1")

	d.SetNow(dunningBaseTime.Add(time.Hour))
	payment, err := d.ReversePayment("sub-1", "pay-1")
	if err != nil {
		t.Fatalf("ReversePayment failed: %v", err)
	}
	if !payment.Reversed {
		t.Fatal("reversed payment flag is false")
	}
	state, ok := d.PeriodStateFor("sub-1", "2026-06")
	if !ok || state.State != impl.SubStatePastDue {
		t.Fatalf("period after reversal = %+v, want past_due", state)
	}
	sub := mustDunningSub(t, d, "sub-1")
	if sub.State != impl.SubStatePastDue {
		t.Fatalf("subscription after reversal = %q, want past_due", sub.State)
	}
	if _, err := d.ReversePayment("sub-1", "pay-1"); !errors.Is(err, impl.ErrPaymentReversed) {
		t.Fatalf("second reversal error = %v, want ErrPaymentReversed", err)
	}
	if _, err := d.ReversePayment("sub-1", "pay-missing"); !errors.Is(err, impl.ErrPaymentNotFound) {
		t.Fatalf("unknown payment reversal error = %v, want ErrPaymentNotFound", err)
	}
}

func TestInputValidation(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)

	if _, err := d.RegisterChargeResult(" ", "2026-06", impl.ChargeResult{Success: true, Amount: 100}); !errors.Is(err, impl.ErrInvalidSubscriptionID) {
		t.Fatalf("blank subscription error = %v, want ErrInvalidSubscriptionID", err)
	}
	if _, err := d.RegisterChargeResult("sub-1", " ", impl.ChargeResult{Success: true, Amount: 100}); !errors.Is(err, impl.ErrInvalidPeriod) {
		t.Fatalf("blank period error = %v, want ErrInvalidPeriod", err)
	}
	if _, err := d.RegisterChargeResult("sub-1", "2026-06", impl.ChargeResult{Success: true, Amount: 0}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := d.ScheduleRetry("sub-missing", "2026-06"); !errors.Is(err, impl.ErrSubscriptionNotFound) {
		t.Fatalf("unknown subscription retry error = %v, want ErrSubscriptionNotFound", err)
	}
	registerDunningFailure(t, d, "sub-2", "2026-06")
	if _, err := d.ScheduleRetry("sub-2", "2026-07"); !errors.Is(err, impl.ErrPeriodNotFound) {
		t.Fatalf("unknown period retry error = %v, want ErrPeriodNotFound", err)
	}
	if got := d.Payments("sub-missing"); len(got) != 0 {
		t.Fatalf("unknown subscription payments = %v, want empty", got)
	}
}

func TestSnapshotRestoreKeepsRetryCounters(t *testing.T) {
	d := newDunning()
	d.SetNow(dunningBaseTime)
	registerDunningFailure(t, d, "sub-1", "2026-06")
	d.SetNow(dunningBaseTime.Add(time.Hour))
	reportDunningRetry(t, d, "sub-1", "2026-06", 1, false)

	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newDunning()
	restored.SetNow(dunningBaseTime.Add(2 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.PeriodStateFor("sub-1", "2026-06")
	if !ok {
		t.Fatal("period missing after restore")
	}
	if state.RetriesUsed != 1 {
		t.Fatalf("restored retries used = %d, want 1", state.RetriesUsed)
	}
	if !state.NextRetryAt.Equal(dunningBaseTime.Add(7 * time.Hour)) {
		t.Fatalf("restored next retry = %v, want %v", state.NextRetryAt, dunningBaseTime.Add(7*time.Hour))
	}
	plan, ok := restored.RetryPlanFor("sub-1", "2026-06")
	if !ok || plan.Attempt != 2 {
		t.Fatalf("restored retry plan = %+v ok=%v, want attempt 2", plan, ok)
	}
	state = reportDunningRetry(t, restored, "sub-1", "2026-06", 2, true)
	if state.State != impl.SubStateActive {
		t.Fatalf("restored retry success state = %q, want active", state.State)
	}
	if got := len(restored.Payments("sub-1")); got != 1 {
		t.Fatalf("restored payment count = %d, want 1", got)
	}

	if err := restored.Restore([]byte(`{"subscriptions":[{"sub_id":"sub-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if sub, ok := restored.SubscriptionState("sub-1"); !ok || sub.State != impl.SubStateActive {
		t.Fatalf("subscription after malformed restore = %+v, want active", sub)
	}
}
