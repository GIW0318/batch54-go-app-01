package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-10"
)

var boundaryBaseTime = time.Date(2026, 6, 9, 8, 30, 0, 0, time.UTC)

func boundaryLedger(maxAttempts, maxAddressVersions int) *impl.FulfillAttemptLedger {
	return impl.NewFulfillAttemptLedger(impl.DeliveryConfig{
		MaxAttempts:        maxAttempts,
		MaxAddressVersions: maxAddressVersions,
	})
}

func TestBoundaryConfigAndErrorBranches(t *testing.T) {
	cfg := impl.DeliveryConfig{MaxAttempts: 4, MaxAddressVersions: 7}
	ledger := impl.NewFulfillAttemptLedger(cfg)
	if got := ledger.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	ledger.SetNow(boundaryBaseTime)

	if _, err := ledger.ScheduleAttempt("wb-boundary", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.RecordOutcome("wb-missing", 1, impl.OutcomeFailed, ""); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("missing waybill outcome error = %v, want ErrWaybillNotFound", err)
	}
	if _, err := ledger.RecordOutcome("wb-boundary", 99, impl.OutcomeFailed, ""); !errors.Is(err, impl.ErrAttemptNotFound) {
		t.Fatalf("missing seq error = %v, want ErrAttemptNotFound", err)
	}
	if _, err := ledger.RecordOutcome("wb-boundary", 0, impl.OutcomeFailed, ""); !errors.Is(err, impl.ErrInvalidAttemptSeq) {
		t.Fatalf("zero seq error = %v, want ErrInvalidAttemptSeq", err)
	}

	if attempt, err := ledger.Depart("wb-boundary"); err != nil || attempt.AddressVersion != 1 {
		t.Fatalf("Depart = %+v, %v; want version 1", attempt, err)
	}
	if _, err := ledger.RecordOutcome("wb-boundary", 1, "unknown", ""); !errors.Is(err, impl.ErrInvalidOutcome) {
		t.Fatalf("invalid outcome error = %v, want ErrInvalidOutcome", err)
	}
	attempts, err := ledger.GetAttempts("wb-boundary")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 1 || attempts[0].State != impl.AttemptStateDeparted || attempts[0].Result != "" {
		t.Fatalf("attempt changed after invalid outcome: %+v", attempts)
	}

	if _, err := ledger.CorrectAddress("wb-missing", "addr-2"); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("CorrectAddress missing waybill error = %v, want ErrWaybillNotFound", err)
	}
	if _, err := ledger.CorrectAddress("wb-boundary", "  "); !errors.Is(err, impl.ErrInvalidAddress) {
		t.Fatalf("blank address correction error = %v, want ErrInvalidAddress", err)
	}
	if _, err := ledger.GetAttempts("wb-missing"); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("GetAttempts missing error = %v, want ErrWaybillNotFound", err)
	}
	if _, err := ledger.Reschedule("wb-missing"); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("Reschedule missing error = %v, want ErrWaybillNotFound", err)
	}
	if _, err := ledger.ReturnToSender("wb-missing", ""); !errors.Is(err, impl.ErrWaybillNotFound) {
		t.Fatalf("ReturnToSender missing error = %v, want ErrWaybillNotFound", err)
	}
}

func TestBoundaryAddressVersionCapAndReturnedNewWaybill(t *testing.T) {
	ledger := boundaryLedger(1, 1)
	ledger.SetNow(boundaryBaseTime)

	if _, err := ledger.ScheduleAttempt("wb-cap", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.CorrectAddress("wb-cap", "addr-2"); !errors.Is(err, impl.ErrAddressVersionLimit) {
		t.Fatalf("address cap error = %v, want ErrAddressVersionLimit", err)
	}
	if _, err := ledger.Depart("wb-cap"); err != nil {
		t.Fatalf("Depart failed: %v", err)
	}
	if _, err := ledger.RecordOutcome("wb-cap", 1, impl.OutcomeFailed, "no-answer"); err != nil {
		t.Fatalf("RecordOutcome failed: %v", err)
	}
	returned, err := ledger.ReturnToSender("wb-cap", "exhausted")
	if err != nil {
		t.Fatalf("ReturnToSender failed: %v", err)
	}
	if returned.State != impl.WaybillStateReturned || returned.AddressVersion != 1 {
		t.Fatalf("returned waybill = %+v", returned)
	}

	if _, err := ledger.CorrectAddress("wb-cap", "addr-return"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("CorrectAddress after return error = %v, want ErrWaybillClosed", err)
	}
	if _, err := ledger.Reschedule("wb-cap"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("Reschedule after return error = %v, want ErrWaybillClosed", err)
	}
	if _, err := ledger.ScheduleAttempt("wb-cap", "addr-return"); !errors.Is(err, impl.ErrWaybillExists) {
		t.Fatalf("resurrect old waybill error = %v, want ErrWaybillExists", err)
	}

	newAttempt, err := ledger.ScheduleAttempt("wb-new", "addr-return")
	if err != nil {
		t.Fatalf("new waybill ScheduleAttempt failed: %v", err)
	}
	if newAttempt.Seq != 1 || newAttempt.AddressVersion != 0 {
		t.Fatalf("new waybill first attempt = %+v, want seq 1 unlocked", newAttempt)
	}
	newWaybill, ok := ledger.WaybillState("wb-new")
	if !ok || newWaybill.AddressID != "addr-return" || newWaybill.AddressVersion != 1 {
		t.Fatalf("new waybill address = %+v, want addr-return version 1", newWaybill)
	}
	oldAttempts, err := ledger.GetAttempts("wb-cap")
	if err != nil || len(oldAttempts) != 1 || oldAttempts[0].AddressVersion != 1 {
		t.Fatalf("old returned attempts = %+v, err=%v; want one locked version 1", oldAttempts, err)
	}
}

func TestBoundaryDeliveredAddressIsFrozenAndSnapshotKeepsTerminal(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-delivered", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.Depart("wb-delivered"); err != nil {
		t.Fatalf("Depart failed: %v", err)
	}
	if _, err := ledger.RecordOutcome("wb-delivered", 1, impl.OutcomeDelivered, "signed"); err != nil {
		t.Fatalf("RecordOutcome failed: %v", err)
	}
	if _, err := ledger.CorrectAddress("wb-delivered", "addr-after"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("CorrectAddress after delivery error = %v, want ErrWaybillClosed", err)
	}

	attempts, _ := ledger.GetAttempts("wb-delivered")
	if attempts[0].AddressVersion != 1 || attempts[0].Result != impl.OutcomeDelivered {
		t.Fatalf("delivered attempt rewritten: %+v", attempts[0])
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := boundaryLedger(3, 10)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	waybill, ok := restored.WaybillState("wb-delivered")
	if !ok || waybill.State != impl.WaybillStateDelivered || waybill.ClosedAt.IsZero() {
		t.Fatalf("restored delivered waybill = %+v, ok=%v", waybill, ok)
	}
	if _, err := restored.CorrectAddress("wb-delivered", "addr-after"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("restored CorrectAddress error = %v, want ErrWaybillClosed", err)
	}
}

func TestBoundaryRestoreInvalidSnapshotLeavesCurrentState(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-snapshot", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}

	invalidSnapshots := [][]byte{
		[]byte(`{"waybills":[`),
		[]byte(`{"version":2,"waybills":{},"attempts":{},"address_versions":{}}`),
		[]byte(`{"version":1,"waybills":{"wb-bad":{"WaybillID":"wb-bad","State":"bad","AttemptCount":1,"MaxAttempts":3,"AddressID":"addr","AddressVersion":1,"CreatedAt":"2026-06-09T08:30:00Z"}},"attempts":{},"address_versions":{}}`),
	}
	for index, payload := range invalidSnapshots {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("invalid snapshot %d error = %v, want ErrBadSnapshot", index, err)
		}
		attempts, err := ledger.GetAttempts("wb-snapshot")
		if err != nil || len(attempts) != 1 || attempts[0].Seq != 1 {
			t.Fatalf("state changed after invalid snapshot %d: %+v, %v", index, attempts, err)
		}
	}

	valid, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := boundaryLedger(3, 10)
	if err := restored.Restore(valid); err != nil {
		t.Fatalf("valid Restore failed: %v", err)
	}
	if err := restored.Restore(invalidSnapshots[1]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("second invalid Restore error = %v, want ErrBadSnapshot", err)
	}
	if waybill, ok := restored.WaybillState("wb-snapshot"); !ok || waybill.AttemptCount != 1 {
		t.Fatalf("restored state changed after invalid restore: %+v, ok=%v", waybill, ok)
	}
}

func TestBoundarySnapshotPreservesReturnedTerminal(t *testing.T) {
	ledger := boundaryLedger(1, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-return-snapshot", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.Depart("wb-return-snapshot"); err != nil {
		t.Fatalf("Depart failed: %v", err)
	}
	if _, err := ledger.RecordOutcome("wb-return-snapshot", 1, impl.OutcomeFailed, "no-answer"); err != nil {
		t.Fatalf("RecordOutcome failed: %v", err)
	}
	returned, err := ledger.ReturnToSender("wb-return-snapshot", "sender-return")
	if err != nil {
		t.Fatalf("ReturnToSender failed: %v", err)
	}

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := boundaryLedger(1, 10)
	restored.SetNow(boundaryBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	waybill, ok := restored.WaybillState("wb-return-snapshot")
	if !ok || waybill.State != impl.WaybillStateReturned || waybill.ReturnReason != "sender-return" ||
		!waybill.ClosedAt.Equal(returned.ClosedAt) {
		t.Fatalf("restored returned waybill = %+v, ok=%v", waybill, ok)
	}
	if _, err := restored.Reschedule("wb-return-snapshot"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("reschedule restored return error = %v, want ErrWaybillClosed", err)
	}
	if _, err := restored.CorrectAddress("wb-return-snapshot", "addr-new"); !errors.Is(err, impl.ErrWaybillClosed) {
		t.Fatalf("correct restored return error = %v, want ErrWaybillClosed", err)
	}
	attempts, err := restored.GetAttempts("wb-return-snapshot")
	if err != nil || len(attempts) != 1 || attempts[0].State != impl.AttemptStateFailed {
		t.Fatalf("restored attempts = %+v, err=%v", attempts, err)
	}
}

func TestBoundaryConcurrentOutcomeReportsPersistOnce(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-concurrent-outcome", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.Depart("wb-concurrent-outcome"); err != nil {
		t.Fatalf("Depart failed: %v", err)
	}

	const workers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	records := make([]impl.RecordResult, 0, workers)
	errs := make([]error, 0, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			record, err := ledger.RecordOutcome("wb-concurrent-outcome", 1, impl.OutcomeFailed, "offline-replay")
			mu.Lock()
			records = append(records, record)
			errs = append(errs, err)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	recordedCount := 0
	for _, record := range records {
		if record.Recorded {
			recordedCount++
		}
		if record.Result != impl.OutcomeFailed || record.AttemptCount != 1 {
			t.Fatalf("concurrent record = %+v, want first failed count 1", record)
		}
	}
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent RecordOutcome error = %v", err)
		}
	}
	if recordedCount != 1 {
		t.Fatalf("Recorded=true count = %d, want exactly 1", recordedCount)
	}
	attempts, err := ledger.GetAttempts("wb-concurrent-outcome")
	if err != nil || len(attempts) != 1 || attempts[0].Result != impl.OutcomeFailed {
		t.Fatalf("ledger after concurrent reports = %+v, err=%v", attempts, err)
	}
}

func TestBoundaryConcurrentConflictingOutcomeFirstWins(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-conflict-race", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.Depart("wb-conflict-race"); err != nil {
		t.Fatalf("Depart failed: %v", err)
	}

	const workers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var recordedCount atomic.Int64
	var mu sync.Mutex
	var unexpectedErrs []error
	conflictCount := int64(0)
	for worker := range workers {
		result := impl.OutcomeDelivered
		if worker%2 == 1 {
			result = impl.OutcomeFailed
		}
		wg.Add(1)
		go func(result string) {
			defer wg.Done()
			<-start
			record, err := ledger.RecordOutcome("wb-conflict-race", 1, result, "race")
			if record.Recorded {
				recordedCount.Add(1)
			}
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, impl.ErrOutcomeConflict) {
				conflictCount++
			} else if err != nil {
				unexpectedErrs = append(unexpectedErrs, err)
			}
		}(result)
	}
	close(start)
	wg.Wait()

	if recordedCount.Load() != 1 {
		t.Fatalf("first recorded count = %d, want 1", recordedCount.Load())
	}
	if conflictCount == 0 {
		t.Fatal("expected at least one conflicting outcome")
	}
	for _, err := range unexpectedErrs {
		t.Fatalf("unexpected concurrent outcome error: %v", err)
	}
	attempts, err := ledger.GetAttempts("wb-conflict-race")
	if err != nil || len(attempts) != 1 {
		t.Fatalf("attempts = %+v, err=%v; want exactly one", attempts, err)
	}
	if attempts[0].Result != impl.OutcomeDelivered && attempts[0].Result != impl.OutcomeFailed {
		t.Fatalf("final result = %q", attempts[0].Result)
	}
}

func TestBoundaryConcurrentScheduleCreatesOneWaybill(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	const workers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes, existsErrors, otherErrors := 0, 0, 0
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := ledger.ScheduleAttempt("wb-concurrent-schedule", "addr-1")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, impl.ErrWaybillExists):
				existsErrors++
			default:
				otherErrors++
			}
		}()
	}
	close(start)
	wg.Wait()

	if successes != 1 || existsErrors != workers-1 || otherErrors != 0 {
		t.Fatalf("schedule counts success=%d exists=%d other=%d", successes, existsErrors, otherErrors)
	}
	waybill, ok := ledger.WaybillState("wb-concurrent-schedule")
	if !ok || waybill.AttemptCount != 1 {
		t.Fatalf("waybill = %+v, ok=%v", waybill, ok)
	}
	attempts, err := ledger.GetAttempts("wb-concurrent-schedule")
	if err != nil || len(attempts) != 1 {
		t.Fatalf("attempts = %+v, err=%v", attempts, err)
	}
}

func TestBoundaryLateOfflineReportAttachesToOriginalSeq(t *testing.T) {
	ledger := boundaryLedger(3, 10)
	ledger.SetNow(boundaryBaseTime)
	if _, err := ledger.ScheduleAttempt("wb-late-offline", "addr-1"); err != nil {
		t.Fatalf("ScheduleAttempt failed: %v", err)
	}
	if _, err := ledger.Depart("wb-late-offline"); err != nil {
		t.Fatalf("first Depart failed: %v", err)
	}
	if _, err := ledger.RecordOutcome("wb-late-offline", 1, impl.OutcomeFailed, "first-failure"); err != nil {
		t.Fatalf("first outcome failed: %v", err)
	}
	if _, err := ledger.CorrectAddress("wb-late-offline", "addr-2"); err != nil {
		t.Fatalf("CorrectAddress failed: %v", err)
	}
	if _, err := ledger.Reschedule("wb-late-offline"); err != nil {
		t.Fatalf("Reschedule failed: %v", err)
	}
	if _, err := ledger.Depart("wb-late-offline"); err != nil {
		t.Fatalf("second Depart failed: %v", err)
	}

	duplicate, err := ledger.RecordOutcome("wb-late-offline", 1, impl.OutcomeFailed, "offline-second-copy")
	if err != nil || duplicate.Recorded || duplicate.Anomaly || duplicate.Result != impl.OutcomeFailed {
		t.Fatalf("late duplicate = %+v, err=%v", duplicate, err)
	}
	if _, err := ledger.RecordOutcome("wb-late-offline", 1, impl.OutcomeDelivered, "late-conflict"); !errors.Is(err, impl.ErrOutcomeConflict) {
		t.Fatalf("late conflict error = %v, want ErrOutcomeConflict", err)
	}

	attempts, err := ledger.GetAttempts("wb-late-offline")
	if err != nil {
		t.Fatalf("GetAttempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt count = %d, want 2: %+v", len(attempts), attempts)
	}
	if attempts[0].Seq != 1 || attempts[0].AddressVersion != 1 || attempts[0].Result != impl.OutcomeFailed {
		t.Fatalf("original seq 1 changed: %+v", attempts[0])
	}
	if attempts[1].Seq != 2 || attempts[1].AddressVersion != 2 || attempts[1].State != impl.AttemptStateDeparted {
		t.Fatalf("later seq 2 changed: %+v", attempts[1])
	}
}
