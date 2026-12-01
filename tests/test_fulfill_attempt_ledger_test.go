package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-10"
)

var deliveryBaseTime = time.Date(2026, 6, 9, 7, 15, 0, 0, time.UTC)

func newDeliveryLedger(maxAttempts, maxAddressVersions int) *impl.FulfillAttemptLedger {
	return impl.NewFulfillAttemptLedger(impl.DeliveryConfig{
		MaxAttempts:        maxAttempts,
		MaxAddressVersions: maxAddressVersions,
	})
}

func scheduleDelivery(t *testing.T, l *impl.FulfillAttemptLedger, waybillID, addressID string) impl.DeliveryAttempt {
	t.Helper()
	attempt, err := l.ScheduleAttempt(waybillID, addressID)
	if err != nil {
		t.Fatalf("ScheduleAttempt(%q,%q) failed: %v", waybillID, addressID, err)
	}
	return attempt
}

func departDelivery(t *testing.T, l *impl.FulfillAttemptLedger, waybillID string) impl.DeliveryAttempt {
	t.Helper()
	attempt, err := l.Depart(waybillID)
	if err != nil {
		t.Fatalf("Depart(%q) failed: %v", waybillID, err)
	}
	return attempt
}

func recordDeliveryOutcome(t *testing.T, l *impl.FulfillAttemptLedger, waybillID string, seq int, result, reason string) impl.RecordResult {
	t.Helper()
	record, err := l.RecordOutcome(waybillID, seq, result, reason)
	if err != nil {
		t.Fatalf("RecordOutcome(%q,%d,%q) failed: %v", waybillID, seq, result, err)
	}
	return record
}

func rescheduleDelivery(t *testing.T, l *impl.FulfillAttemptLedger, waybillID string) impl.DeliveryAttempt {
	t.Helper()
	attempt, err := l.Reschedule(waybillID)
	if err != nil {
		t.Fatalf("Reschedule(%q) failed: %v", waybillID, err)
	}
	return attempt
}

func failLatestDelivery(t *testing.T, l *impl.FulfillAttemptLedger, waybillID, reason string) impl.RecordResult {
	t.Helper()
	attempts, err := l.GetAttempts(waybillID)
	if err != nil {
		t.Fatalf("GetAttempts(%q) failed: %v", waybillID, err)
	}
	if len(attempts) == 0 {
		t.Fatalf("waybill %q has no attempts", waybillID)
	}
	return recordDeliveryOutcome(t, l, waybillID, attempts[len(attempts)-1].Seq, impl.OutcomeFailed, reason)
}

func TestScheduleAttemptStartsAtSeqOne(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)

	attempt := scheduleDelivery(t, ledger, "wb-1", "addr-1")
	if attempt.WaybillID != "wb-1" || attempt.Seq != 1 {
		t.Fatalf("first attempt = %+v, want wb-1 seq 1", attempt)
	}
	if attempt.State != impl.AttemptStateScheduled || attempt.AddressVersion != 0 {
		t.Fatalf("first attempt state = %+v, want scheduled with unlocked address", attempt)
	}
	if !attempt.ScheduledAt.Equal(deliveryBaseTime) {
		t.Fatalf("scheduled at = %v, want %v", attempt.ScheduledAt, deliveryBaseTime)
	}
	waybill, ok := ledger.WaybillState("wb-1")
	if !ok {
		t.Fatal("waybill missing after schedule")
	}
	if waybill.State != impl.WaybillStateScheduled || waybill.AttemptCount != 1 || waybill.MaxAttempts != 3 {
		t.Fatalf("waybill = %+v, want scheduled with one attempt and max 3", waybill)
	}
	if waybill.AddressID != "addr-1" || waybill.AddressVersion != 1 {
		t.Fatalf("waybill address = %+v, want addr-1 version 1", waybill)
	}
	if _, err := ledger.ScheduleAttempt("wb-1", "addr-1"); !errors.Is(err, impl.ErrWaybillExists) {
		t.Fatalf("duplicate schedule error = %v, want ErrWaybillExists", err)
	}
}

func TestScheduleValidation(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)

	if _, err := ledger.ScheduleAttempt("   ", "addr-1"); !errors.Is(err, impl.ErrInvalidWaybillID) {
		t.Fatalf("blank waybill error = %v, want ErrInvalidWaybillID", err)
	}
	if _, err := ledger.ScheduleAttempt("wb-1", "   "); !errors.Is(err, impl.ErrInvalidAddress) {
		t.Fatalf("blank address error = %v, want ErrInvalidAddress", err)
	}
	if _, ok := ledger.WaybillState("wb-1"); ok {
		t.Fatal("waybill created despite invalid input")
	}
}

func TestDepartLocksCurrentAddressVersion(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")

	version, err := ledger.CorrectAddress("wb-1", "addr-2")
	if err != nil {
		t.Fatalf("CorrectAddress failed: %v", err)
	}
	if version.Version != 2 || version.AddressID != "addr-2" {
		t.Fatalf("address version = %+v, want addr-2 version 2", version)
	}

	ledger.SetNow(deliveryBaseTime.Add(5 * time.Minute))
	attempt := departDelivery(t, ledger, "wb-1")
	if attempt.State != impl.AttemptStateDeparted || attempt.AddressVersion != 2 {
		t.Fatalf("departed attempt = %+v, want departed with address version 2", attempt)
	}
	if !attempt.DepartedAt.Equal(deliveryBaseTime.Add(5 * time.Minute)) {
		t.Fatalf("departed at = %v, want base+5m", attempt.DepartedAt)
	}
	waybill, ok := ledger.WaybillState("wb-1")
	if !ok || waybill.State != impl.WaybillStateDeparted || waybill.AddressVersion != 2 {
		t.Fatalf("waybill after depart = %+v, want departed version 2", waybill)
	}
}

func TestDepartRequiresScheduledAttempt(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")

	if _, err := ledger.Depart("wb-1"); !errors.Is(err, impl.ErrAttemptState) {
		t.Fatalf("second depart error = %v, want ErrAttemptState", err)
	}
	if _, err := ledger.Depart("wb-missing"); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("missing waybill depart error = %v, want ErrWaybillNotFound", err)
	}
}

func TestDeliveredOutcomeClosesWaybill(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")

	record := recordDeliveryOutcome(t, ledger, "wb-1", 1, impl.OutcomeDelivered, "signed")
	if !record.Recorded || record.Result != impl.OutcomeDelivered || record.AttemptCount != 1 {
		t.Fatalf("delivered record = %+v, want recorded delivered with count 1", record)
	}
	if record.WaybillState != impl.WaybillStateDelivered {
		t.Fatalf("waybill state = %q, want delivered", record.WaybillState)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].State != impl.AttemptStateDelivered || attempts[0].FinishedAt.IsZero() {
		t.Fatalf("attempts after delivery = %+v, want one delivered attempt", attempts)
	}
	waybill, ok := ledger.WaybillState("wb-1")
	if !ok || waybill.State != impl.WaybillStateDelivered || waybill.ClosedAt.IsZero() {
		t.Fatalf("waybill after delivery = %+v, want closed delivered", waybill)
	}
	if _, err := ledger.Depart("wb-1"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("depart after delivery error = %v, want ErrWaybillClosed", err)
	}
}

func TestRecordOutcomeIsIdempotent(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")
	recordDeliveryOutcome(t, ledger, "wb-1", 1, impl.OutcomeFailed, "no-answer")

	second := recordDeliveryOutcome(t, ledger, "wb-1", 1, impl.OutcomeFailed, "no-answer")
	if second.Recorded || second.Anomaly {
		t.Fatalf("duplicate outcome = %+v, want not recorded and no anomaly", second)
	}
	if second.Result != impl.OutcomeFailed || second.AttemptCount != 1 {
		t.Fatalf("duplicate outcome result = %+v, want first result and count 1", second)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].State != impl.AttemptStateFailed {
		t.Fatalf("attempts after duplicate = %+v, want one failed attempt", attempts)
	}
}

func TestConflictingOutcomeKeepsFirstResult(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")
	recordDeliveryOutcome(t, ledger, "wb-1", 1, impl.OutcomeFailed, "no-answer")

	record, err := ledger.RecordOutcome("wb-1", 1, impl.OutcomeDelivered, "signed-later")
	if !errors.Is(err, impl.ErrOutcomeConflict) {
		t.Fatalf("conflicting outcome error = %v, want ErrOutcomeConflict", err)
	}
	if !record.Anomaly || record.Recorded || record.Result != impl.OutcomeFailed {
		t.Fatalf("conflicting record = %+v, want anomaly with first result failed", record)
	}
	if record.AttemptCount != 1 {
		t.Fatalf("attempt count after conflict = %d, want 1", record.AttemptCount)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].State != impl.AttemptStateFailed || attempts[0].Result != impl.OutcomeFailed {
		t.Fatalf("attempts after conflict = %+v, want first failure preserved", attempts)
	}
}

func TestRecordOutcomeRequiresDeparture(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")

	if _, err := ledger.RecordOutcome("wb-1", 1, impl.OutcomeDelivered, "early"); !errors.Is(err, impl.ErrAttemptState) {
		t.Fatalf("outcome before depart error = %v, want ErrAttemptState", err)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].State != impl.AttemptStateScheduled || attempts[0].Result != "" {
		t.Fatalf("attempt after rejected outcome = %+v, want still scheduled", attempts[0])
	}
}

func TestRescheduleAfterFailureIncrementsSeq(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")

	second := rescheduleDelivery(t, ledger, "wb-1")
	if second.Seq != 2 || second.State != impl.AttemptStateScheduled {
		t.Fatalf("rescheduled attempt = %+v, want seq 2 scheduled", second)
	}
	waybill, ok := ledger.WaybillState("wb-1")
	if !ok || waybill.State != impl.WaybillStateScheduled || waybill.AttemptCount != 2 {
		t.Fatalf("waybill after reschedule = %+v, want scheduled with 2 attempts", waybill)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 2 || attempts[0].State != impl.AttemptStateFailed || attempts[1].State != impl.AttemptStateScheduled {
		t.Fatalf("attempt ledger = %+v, want failed then scheduled", attempts)
	}
}

func TestRescheduleRequiresFailedAttempt(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")

	if _, err := ledger.Reschedule("wb-1"); !errors.Is(err, impl.ErrAttemptState) {
		t.Fatalf("reschedule scheduled attempt error = %v, want ErrAttemptState", err)
	}
	departDelivery(t, ledger, "wb-1")
	if _, err := ledger.Reschedule("wb-1"); !errors.Is(err, impl.ErrAttemptState) {
		t.Fatalf("reschedule departed attempt error = %v, want ErrAttemptState", err)
	}
}

func TestCorrectAddressOnlyAffectsNextDeparture(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	first := departDelivery(t, ledger, "wb-1")
	if first.AddressVersion != 1 {
		t.Fatalf("first departure address version = %d, want 1", first.AddressVersion)
	}

	version, err := ledger.CorrectAddress("wb-1", "addr-2")
	if err != nil {
		t.Fatalf("CorrectAddress failed: %v", err)
	}
	if version.Version != 2 {
		t.Fatalf("corrected version = %d, want 2", version.Version)
	}
	failLatestDelivery(t, ledger, "wb-1", "wrong-street")
	rescheduleDelivery(t, ledger, "wb-1")
	second := departDelivery(t, ledger, "wb-1")
	if second.AddressVersion != 2 {
		t.Fatalf("second departure address version = %d, want 2", second.AddressVersion)
	}

	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 2 || attempts[0].AddressVersion != 1 || attempts[1].AddressVersion != 2 {
		t.Fatalf("attempt address versions = %+v, want first 1 and second 2", attempts)
	}
}

func TestReturnOnlyAfterMaxAttempts(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")

	if _, err := ledger.ReturnToSender("wb-1", "customer-unreachable"); !errors.Is(err, impl.ErrReturnNotAllowed) {
		t.Fatalf("early return error = %v, want ErrReturnNotAllowed", err)
	}
	rescheduleDelivery(t, ledger, "wb-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")
	rescheduleDelivery(t, ledger, "wb-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")

	ledger.SetNow(deliveryBaseTime.Add(2 * time.Hour))
	returned, err := ledger.ReturnToSender("wb-1", "customer-unreachable")
	if err != nil {
		t.Fatalf("ReturnToSender failed: %v", err)
	}
	if returned.State != impl.WaybillStateReturned || returned.ReturnReason != "customer-unreachable" {
		t.Fatalf("returned waybill = %+v, want returned with reason", returned)
	}
	if !returned.ClosedAt.Equal(deliveryBaseTime.Add(2 * time.Hour)) {
		t.Fatalf("returned closed at = %v, want base+2h", returned.ClosedAt)
	}
	if returned.AttemptCount != 3 {
		t.Fatalf("returned attempt count = %d, want 3", returned.AttemptCount)
	}
}

func TestAttemptLimitBlocksReschedule(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")
	rescheduleDelivery(t, ledger, "wb-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")
	rescheduleDelivery(t, ledger, "wb-1")
	departDelivery(t, ledger, "wb-1")
	failLatestDelivery(t, ledger, "wb-1", "no-answer")

	if _, err := ledger.Reschedule("wb-1"); !errors.Is(err, impl.ErrAttemptLimitReached) {
		t.Fatalf("reschedule at limit error = %v, want ErrAttemptLimitReached", err)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempt count at limit = %d, want 3", len(attempts))
	}
	if _, err := ledger.ReturnToSender("wb-1", "attempts-exhausted"); err != nil {
		t.Fatalf("ReturnToSender at limit failed: %v", err)
	}
}

func TestReturnedWaybillRejectsFurtherAttempts(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	for attempt := 0; attempt < 3; attempt++ {
		departDelivery(t, ledger, "wb-1")
		failLatestDelivery(t, ledger, "wb-1", "no-answer")
		if attempt < 2 {
			rescheduleDelivery(t, ledger, "wb-1")
		}
	}
	if _, err := ledger.ReturnToSender("wb-1", "attempts-exhausted"); err != nil {
		t.Fatalf("ReturnToSender failed: %v", err)
	}

	if _, err := ledger.Reschedule("wb-1"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("reschedule after return error = %v, want ErrWaybillClosed", err)
	}
	if _, err := ledger.Depart("wb-1"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("depart after return error = %v, want ErrWaybillClosed", err)
	}
	attempts, err := ledger.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempt count after return = %d, want 3", len(attempts))
	}
}

func TestSnapshotRestorePreservesAttemptLedger(t *testing.T) {
	ledger := newDeliveryLedger(3, 10)
	ledger.SetNow(deliveryBaseTime)
	scheduleDelivery(t, ledger, "wb-1", "addr-1")
	if _, err := ledger.CorrectAddress("wb-1", "addr-2"); err != nil {
		t.Fatalf("CorrectAddress failed: %v", err)
	}
	departDelivery(t, ledger, "wb-1")
	recordDeliveryOutcome(t, ledger, "wb-1", 1, impl.OutcomeFailed, "no-answer")
	rescheduleDelivery(t, ledger, "wb-1")
	departDelivery(t, ledger, "wb-1")

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDeliveryLedger(3, 10)
	restored.SetNow(deliveryBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	waybill, ok := restored.WaybillState("wb-1")
	if !ok || waybill.State != impl.WaybillStateDeparted || waybill.AttemptCount != 2 || waybill.AddressVersion != 2 {
		t.Fatalf("restored waybill = %+v, want departed with 2 attempts and address version 2", waybill)
	}
	attempts, err := restored.GetAttempts("wb-1")
	if err != nil {
		t.Fatalf("restored GetAttempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("restored attempt count = %d, want 2", len(attempts))
	}
	if attempts[0].State != impl.AttemptStateFailed || attempts[0].AddressVersion != 2 || attempts[0].Result != impl.OutcomeFailed {
		t.Fatalf("restored first attempt = %+v, want failed at address version 2", attempts[0])
	}
	if attempts[1].State != impl.AttemptStateDeparted || attempts[1].AddressVersion != 2 {
		t.Fatalf("restored second attempt = %+v, want departed at address version 2", attempts[1])
	}

	if err := restored.Restore([]byte("{\"waybills\":[")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got, err := restored.GetAttempts("wb-1"); err != nil || len(got) != 2 {
		t.Fatalf("attempts after malformed restore = %v, %v; want 2", got, err)
	}
}
