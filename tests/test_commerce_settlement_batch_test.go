package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-09"
)

func newSettlementBook() *impl.CommerceSettlementBatch {
	return impl.NewCommerceSettlementBatch(impl.SettlementConfig{
		ReserveAge: time.Hour,
		MaxEntries: 100,
	})
}

func mustRegisterEntry(t *testing.T, s *impl.CommerceSettlementBatch, id, period string, amount, fee, reserve int64, captured bool) impl.SplitEntry {
	t.Helper()
	entry, err := s.RegisterEntry(impl.SplitEntry{
		EntryID:    id,
		MerchantID: "merchant-1",
		Currency:   "CNY",
		PeriodID:   period,
		Amount:     amount,
		Fee:        fee,
		Reserve:    reserve,
		Captured:   captured,
	})
	if err != nil {
		t.Fatalf("RegisterEntry(%q) failed: %v", id, err)
	}
	return entry
}

func mustClosePeriod(t *testing.T, s *impl.CommerceSettlementBatch, period string) {
	t.Helper()
	if err := s.ClosePeriod(period); err != nil {
		t.Fatalf("ClosePeriod(%q) failed: %v", period, err)
	}
}

func mustCloseBatch(t *testing.T, s *impl.CommerceSettlementBatch, merchant, currency string) impl.SettlementBatch {
	t.Helper()
	batch, err := s.CloseBatch(merchant, currency)
	if err != nil {
		t.Fatalf("CloseBatch(%q, %q) failed: %v", merchant, currency, err)
	}
	return batch
}

func mustRegisterReserve(t *testing.T, s *impl.CommerceSettlementBatch, id string, amount int64) impl.ReserveLot {
	t.Helper()
	lot, err := s.RegisterReserve(impl.ReserveLot{
		ReserveID:  id,
		MerchantID: "merchant-1",
		Currency:   "CNY",
		Amount:     amount,
	})
	if err != nil {
		t.Fatalf("RegisterReserve(%q) failed: %v", id, err)
	}
	return lot
}

func TestRegisterEntryValidations(t *testing.T) {
	s := newSettlementBook()
	base := impl.SplitEntry{
		EntryID:    "entry-1",
		MerchantID: "merchant-1",
		Currency:   "CNY",
		PeriodID:   "P1",
		Amount:     100,
		Fee:        10,
		Reserve:    5,
		Captured:   true,
	}

	blank := base
	blank.EntryID = " "
	if _, err := s.RegisterEntry(blank); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry error = %v, want ErrInvalidEntry", err)
	}
	zero := base
	zero.Amount = 0
	if _, err := s.RegisterEntry(zero); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	overSplit := base
	overSplit.Fee = 90
	overSplit.Reserve = 20
	if _, err := s.RegisterEntry(overSplit); !errors.Is(err, impl.ErrInvalidSplit) {
		t.Fatalf("negative merchant share error = %v, want ErrInvalidSplit", err)
	}
	entry := mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	if entry.MerchantShare != 85 {
		t.Fatalf("merchant share = %d, want 85", entry.MerchantShare)
	}
	if entry.State != impl.EntryStateOpen {
		t.Fatalf("new entry state = %q, want %q", entry.State, impl.EntryStateOpen)
	}
	if _, err := s.RegisterEntry(base); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEntryExists", err)
	}
}

func TestRegisterEntryLimitAndDuplicate(t *testing.T) {
	s := impl.NewCommerceSettlementBatch(impl.SettlementConfig{
		ReserveAge: time.Hour,
		MaxEntries: 2,
	})
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustRegisterEntry(t, s, "entry-2", "P1", 100, 10, 5, true)

	if _, err := s.RegisterEntry(impl.SplitEntry{
		EntryID:    "entry-3",
		MerchantID: "merchant-1",
		Currency:   "CNY",
		PeriodID:   "P1",
		Amount:     100,
		Fee:        10,
		Reserve:    5,
		Captured:   true,
	}); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry limit error = %v, want ErrEntryLimit", err)
	}
}

func TestCaptureEntryLifecycle(t *testing.T) {
	s := newSettlementBook()
	entry := mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, false)
	if entry.Captured {
		t.Fatal("entry registered as uncaptured reported captured")
	}
	captured, err := s.CaptureEntry("entry-1")
	if err != nil {
		t.Fatalf("CaptureEntry failed: %v", err)
	}
	if !captured.Captured {
		t.Fatal("entry remains uncaptured after CaptureEntry")
	}
	if captured.State != impl.EntryStateOpen {
		t.Fatalf("captured entry state = %q, want %q", captured.State, impl.EntryStateOpen)
	}
	if _, err := s.CaptureEntry("entry-unknown"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("capture unknown error = %v, want ErrEntryNotFound", err)
	}
}

func TestReserveAndAdjustmentValidations(t *testing.T) {
	s := newSettlementBook()
	if _, err := s.RegisterReserve(impl.ReserveLot{ReserveID: " ", MerchantID: "merchant-1", Currency: "CNY", Amount: 5}); !errors.Is(err, impl.ErrInvalidReserve) {
		t.Fatalf("blank reserve error = %v, want ErrInvalidReserve", err)
	}
	if _, err := s.RegisterReserve(impl.ReserveLot{ReserveID: "reserve-1", MerchantID: "merchant-1", Currency: "CNY", Amount: 0}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero reserve error = %v, want ErrInvalidAmount", err)
	}
	reserve := mustRegisterReserve(t, s, "reserve-1", 5)
	if reserve.State != impl.ReserveStateHeld {
		t.Fatalf("new reserve state = %q, want %q", reserve.State, impl.ReserveStateHeld)
	}
	if _, err := s.RegisterReserve(impl.ReserveLot{ReserveID: "reserve-1", MerchantID: "merchant-1", Currency: "CNY", Amount: 5}); !errors.Is(err, impl.ErrReserveExists) {
		t.Fatalf("duplicate reserve error = %v, want ErrReserveExists", err)
	}
	if _, err := s.RegisterAdjustment(impl.NegativeAdjustment{AdjustmentID: "adj-1", MerchantID: "merchant-1", Currency: "CNY", Amount: 20}); !errors.Is(err, impl.ErrInvalidAdjustment) {
		t.Fatalf("positive adjustment error = %v, want ErrInvalidAdjustment", err)
	}
	adj, err := s.RegisterAdjustment(impl.NegativeAdjustment{AdjustmentID: "adj-1", MerchantID: "merchant-1", Currency: "CNY", Amount: -20})
	if err != nil {
		t.Fatalf("RegisterAdjustment failed: %v", err)
	}
	if adj.State != impl.AdjustmentStateOpen {
		t.Fatalf("new adjustment state = %q, want %q", adj.State, impl.AdjustmentStateOpen)
	}
	if _, err := s.RegisterAdjustment(impl.NegativeAdjustment{AdjustmentID: "adj-1", MerchantID: "merchant-1", Currency: "CNY", Amount: -20}); !errors.Is(err, impl.ErrAdjustmentExists) {
		t.Fatalf("duplicate adjustment error = %v, want ErrAdjustmentExists", err)
	}
}

func TestClosePeriodIdempotent(t *testing.T) {
	s := newSettlementBook()
	if err := s.ClosePeriod(" "); !errors.Is(err, impl.ErrInvalidPeriod) {
		t.Fatalf("blank period error = %v, want ErrInvalidPeriod", err)
	}
	mustClosePeriod(t, s, "P1")
	mustClosePeriod(t, s, "P1")
	if !s.PeriodClosed("P1") {
		t.Fatal("P1 not reported closed")
	}
}

func TestBatchRequiresClosedPeriod(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)

	if _, err := s.CloseBatch("merchant-1", "CNY"); !errors.Is(err, impl.ErrNoSettleableItems) {
		t.Fatalf("batch for open period error = %v, want ErrNoSettleableItems", err)
	}
	mustClosePeriod(t, s, "P1")
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")
	if batch.State != impl.BatchStateClosed {
		t.Fatalf("batch state = %q, want %q", batch.State, impl.BatchStateClosed)
	}
	entry, ok := s.EntryState("entry-1")
	if !ok || entry.State != impl.EntryStateBatched {
		t.Fatalf("entry after batch = %+v, want batched", entry)
	}
}

func TestBatchPayoutSplit(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustRegisterReserve(t, s, "reserve-1", 5)
	mustClosePeriod(t, s, "P1")

	batch := mustCloseBatch(t, s, "merchant-1", "CNY")
	if batch.EntryTotal != 85 {
		t.Fatalf("entry total = %d, want 85", batch.EntryTotal)
	}
	if batch.ReserveTotal != 0 {
		t.Fatalf("reserve total = %d, want 0 before aging", batch.ReserveTotal)
	}
	if batch.Payout != 85 {
		t.Fatalf("payout = %d, want 85", batch.Payout)
	}
	reserve, ok := s.ReserveState("reserve-1")
	if !ok || reserve.State != impl.ReserveStateHeld {
		t.Fatalf("reserve after first batch = %+v, want held", reserve)
	}
	entries := s.BatchEntries(batch.BatchID)
	if len(entries) != 1 || entries[0].EntryID != "entry-1" {
		t.Fatalf("batch entries = %+v, want [entry-1]", entries)
	}
}

func TestReserveHeldUntilAged(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustRegisterReserve(t, s, "reserve-1", 5)
	mustClosePeriod(t, s, "P1")
	first := mustCloseBatch(t, s, "merchant-1", "CNY")
	if first.Payout != 85 {
		t.Fatalf("first payout = %d, want 85", first.Payout)
	}

	if err := s.Advance(90 * time.Minute); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	mustRegisterEntry(t, s, "entry-2", "P2", 100, 10, 5, true)
	mustClosePeriod(t, s, "P2")
	second := mustCloseBatch(t, s, "merchant-1", "CNY")
	if second.BatchID == first.BatchID {
		t.Fatalf("second batch reused identifier %q", second.BatchID)
	}
	if second.EntryTotal != 85 {
		t.Fatalf("second entry total = %d, want 85", second.EntryTotal)
	}
	if second.ReserveTotal != 5 {
		t.Fatalf("second reserve total = %d, want 5", second.ReserveTotal)
	}
	if second.Payout != 90 {
		t.Fatalf("second payout = %d, want 90", second.Payout)
	}
	if _, err := s.Payout(second.BatchID); err != nil {
		t.Fatalf("Payout(second) failed: %v", err)
	}
	reserve, ok := s.ReserveState("reserve-1")
	if !ok || reserve.State != impl.ReserveStateReleased {
		t.Fatalf("reserve after second payout = %+v, want released", reserve)
	}
}

func TestDuplicateCloseIdempotent(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustClosePeriod(t, s, "P1")
	first := mustCloseBatch(t, s, "merchant-1", "CNY")
	second := mustCloseBatch(t, s, "merchant-1", "CNY")

	if second.BatchID != first.BatchID {
		t.Fatalf("duplicate close batch = %q, want %q", second.BatchID, first.BatchID)
	}
	if second.Payout != first.Payout {
		t.Fatalf("duplicate close payout = %d, want %d", second.Payout, first.Payout)
	}
	if got := len(s.BatchEntries(second.BatchID)); got != 1 {
		t.Fatalf("batch entry count = %d, want 1", got)
	}
}

func TestPayoutIdempotent(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustClosePeriod(t, s, "P1")
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")

	paid, err := s.Payout(batch.BatchID)
	if err != nil {
		t.Fatalf("Payout failed: %v", err)
	}
	if paid.State != impl.BatchStatePaid || paid.Payout != 85 {
		t.Fatalf("paid batch = %+v, want paid with payout 85", paid)
	}
	entry, ok := s.EntryState("entry-1")
	if !ok || entry.State != impl.EntryStatePaid {
		t.Fatalf("entry after payout = %+v, want paid", entry)
	}
	again, err := s.Payout(batch.BatchID)
	if err != nil {
		t.Fatalf("second Payout failed: %v", err)
	}
	if again.State != impl.BatchStatePaid || again.Payout != 85 {
		t.Fatalf("second payout batch = %+v, want unchanged paid batch", again)
	}
}

func TestFailThenRetryPayout(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustClosePeriod(t, s, "P1")
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")

	failed, err := s.FailPayout(batch.BatchID, "bank timeout")
	if err != nil {
		t.Fatalf("FailPayout failed: %v", err)
	}
	if failed.State != impl.BatchStateFailed || failed.FailReason != "bank timeout" {
		t.Fatalf("failed batch = %+v, want failed with reason", failed)
	}
	retried, err := s.Payout(batch.BatchID)
	if err != nil {
		t.Fatalf("retry Payout failed: %v", err)
	}
	if retried.State != impl.BatchStatePaid || retried.Payout != 85 {
		t.Fatalf("retried batch = %+v, want paid with payout 85", retried)
	}
	entry, ok := s.EntryState("entry-1")
	if !ok || entry.State != impl.EntryStatePaid {
		t.Fatalf("entry after retry = %+v, want paid once", entry)
	}
}

func TestNegativeAdjustmentCarryForward(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustClosePeriod(t, s, "P1")
	first := mustCloseBatch(t, s, "merchant-1", "CNY")
	if first.Payout != 85 {
		t.Fatalf("first payout = %d, want 85", first.Payout)
	}

	adj, err := s.RegisterAdjustment(impl.NegativeAdjustment{
		AdjustmentID: "adj-1",
		MerchantID:   "merchant-1",
		Currency:     "CNY",
		Amount:       -20,
	})
	if err != nil {
		t.Fatalf("RegisterAdjustment failed: %v", err)
	}
	if adj.State != impl.AdjustmentStateOpen {
		t.Fatalf("adjustment state = %q, want %q", adj.State, impl.AdjustmentStateOpen)
	}

	mustRegisterEntry(t, s, "entry-2", "P2", 100, 10, 5, true)
	mustClosePeriod(t, s, "P2")
	second := mustCloseBatch(t, s, "merchant-1", "CNY")
	if second.AdjustmentTotal != -20 {
		t.Fatalf("second adjustment total = %d, want -20", second.AdjustmentTotal)
	}
	if second.Payout != 65 {
		t.Fatalf("second payout = %d, want 85 minus 20", second.Payout)
	}
}

func TestUncapturedEntryExcluded(t *testing.T) {
	s := newSettlementBook()
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, false)
	mustClosePeriod(t, s, "P1")

	if _, err := s.CloseBatch("merchant-1", "CNY"); !errors.Is(err, impl.ErrNoSettleableItems) {
		t.Fatalf("uncaptured batch error = %v, want ErrNoSettleableItems", err)
	}
	if _, err := s.CaptureEntry("entry-1"); err != nil {
		t.Fatalf("CaptureEntry failed: %v", err)
	}
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")
	if batch.Payout != 85 {
		t.Fatalf("payout after capture = %d, want 85", batch.Payout)
	}
}

func TestPayoutUnknownAndPaidStates(t *testing.T) {
	s := newSettlementBook()
	if _, err := s.Payout("batch-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown payout error = %v, want ErrBatchNotFound", err)
	}
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustClosePeriod(t, s, "P1")
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")
	if _, err := s.Payout(batch.BatchID); err != nil {
		t.Fatalf("Payout failed: %v", err)
	}
	if _, err := s.FailPayout(batch.BatchID, "late failure"); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("fail paid batch error = %v, want ErrBatchState", err)
	}
}

func TestSnapshotRestoreAndBadData(t *testing.T) {
	cfg := impl.SettlementConfig{ReserveAge: time.Hour, MaxEntries: 10}
	s := impl.NewCommerceSettlementBatch(cfg)
	mustRegisterEntry(t, s, "entry-1", "P1", 100, 10, 5, true)
	mustRegisterReserve(t, s, "reserve-1", 5)
	mustClosePeriod(t, s, "P1")
	batch := mustCloseBatch(t, s, "merchant-1", "CNY")

	payload, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("snapshot payload is empty")
	}
	restored := impl.NewCommerceSettlementBatch(cfg)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredBatch, ok := restored.Batch(batch.BatchID)
	if !ok || restoredBatch.Payout != 85 || restoredBatch.State != impl.BatchStateClosed {
		t.Fatalf("restored batch = %+v, want closed batch with payout 85", restoredBatch)
	}
	again := mustCloseBatch(t, restored, "merchant-1", "CNY")
	if again.BatchID != batch.BatchID {
		t.Fatalf("close after Restore created %q, want %q", again.BatchID, batch.BatchID)
	}
	if _, err := restored.Payout(batch.BatchID); err != nil {
		t.Fatalf("Payout after Restore failed: %v", err)
	}

	if err := restored.Restore([]byte("broken-settlement-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Batch(batch.BatchID); !ok {
		t.Fatal("batch lost after rejected Restore")
	}
}
