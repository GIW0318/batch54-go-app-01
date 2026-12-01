package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-06"
)

var bookingBaseTime = time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)

func newBookingCoordinator() *impl.FulfillCarrierBooking {
	return impl.NewFulfillCarrierBooking(impl.BookingConfig{
		MaxQuotes:   4,
		MaxAttempts: 3,
	})
}

func bookingQuotes() []impl.Quote {
	return []impl.Quote{
		{QuoteID: "q1", Carrier: "swift", TransitHours: 18, PriceCents: 1200, ExpiresAt: bookingBaseTime.Add(24 * time.Hour)},
		{QuoteID: "q2", Carrier: "north", TransitHours: 30, PriceCents: 900, ExpiresAt: bookingBaseTime.Add(24 * time.Hour)},
	}
}

func collectBookingQuotes(t *testing.T, coordinator *impl.FulfillCarrierBooking, unitID string, quotes []impl.Quote) impl.QuoteSet {
	t.Helper()
	set, err := coordinator.CollectQuotes(unitID, quotes)
	if err != nil {
		t.Fatalf("CollectQuotes(%q) failed: %v", unitID, err)
	}
	return set
}

func selectBookingQuote(t *testing.T, coordinator *impl.FulfillCarrierBooking, unitID, quoteID string) impl.QuoteSet {
	t.Helper()
	set, err := coordinator.SelectQuote(unitID, quoteID)
	if err != nil {
		t.Fatalf("SelectQuote(%q,%q) failed: %v", unitID, quoteID, err)
	}
	return set
}

func submitCarrierBooking(t *testing.T, coordinator *impl.FulfillCarrierBooking, unitID string, reply impl.CarrierReply) impl.Booking {
	t.Helper()
	booking, err := coordinator.SubmitBooking(unitID, reply)
	if err != nil {
		t.Fatalf("SubmitBooking(%q) failed: %v", unitID, err)
	}
	return booking
}

func TestCollectQuotesValidates(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	if _, err := coordinator.CollectQuotes("   ", bookingQuotes()); !errors.Is(err, impl.ErrInvalidUnitID) {
		t.Fatalf("blank unit error = %v, want ErrInvalidUnitID", err)
	}
	if _, err := coordinator.CollectQuotes("unit-1", nil); !errors.Is(err, impl.ErrNoQuotes) {
		t.Fatalf("empty quotes error = %v, want ErrNoQuotes", err)
	}
	bad := []impl.Quote{{QuoteID: "q1", Carrier: "swift", TransitHours: 0, PriceCents: 1200, ExpiresAt: bookingBaseTime.Add(time.Hour)}}
	if _, err := coordinator.CollectQuotes("unit-1", bad); !errors.Is(err, impl.ErrInvalidQuote) {
		t.Fatalf("zero transit error = %v, want ErrInvalidQuote", err)
	}
	duplicated := append(bookingQuotes(), bookingQuotes()[0])
	if _, err := coordinator.CollectQuotes("unit-1", duplicated); !errors.Is(err, impl.ErrQuoteExists) {
		t.Fatalf("duplicate quote error = %v, want ErrQuoteExists", err)
	}
	quotes := bookingQuotes()
	set := collectBookingQuotes(t, coordinator, "unit-1", []impl.Quote{quotes[1], quotes[0]})
	if len(set.Quotes) != 2 {
		t.Fatalf("collected quotes = %d, want 2", len(set.Quotes))
	}
	if set.Quotes[0].QuoteID != "q1" || set.Quotes[1].QuoteID != "q2" {
		t.Fatalf("quote order = %s,%s, want q1,q2", set.Quotes[0].QuoteID, set.Quotes[1].QuoteID)
	}
}

func TestCollectQuotesExpiredRejected(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	expired := []impl.Quote{{QuoteID: "q1", Carrier: "swift", TransitHours: 18, PriceCents: 1200, ExpiresAt: bookingBaseTime}}
	if _, err := coordinator.CollectQuotes("unit-1", expired); !errors.Is(err, impl.ErrQuoteExpired) {
		t.Fatalf("expired quote error = %v, want ErrQuoteExpired", err)
	}
}

func TestQuoteLimitEnforced(t *testing.T) {
	coordinator := impl.NewFulfillCarrierBooking(impl.BookingConfig{MaxQuotes: 2, MaxAttempts: 3})
	coordinator.SetNow(bookingBaseTime)
	quotes := []impl.Quote{
		{QuoteID: "q1", Carrier: "swift", TransitHours: 18, PriceCents: 1200, ExpiresAt: bookingBaseTime.Add(time.Hour)},
		{QuoteID: "q2", Carrier: "north", TransitHours: 30, PriceCents: 900, ExpiresAt: bookingBaseTime.Add(time.Hour)},
		{QuoteID: "q3", Carrier: "east", TransitHours: 24, PriceCents: 1000, ExpiresAt: bookingBaseTime.Add(time.Hour)},
	}
	if _, err := coordinator.CollectQuotes("unit-1", quotes); !errors.Is(err, impl.ErrQuoteLimit) {
		t.Fatalf("quote limit error = %v, want ErrQuoteLimit", err)
	}
}

func TestSelectQuoteUnknown(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	if _, err := coordinator.SelectQuote("unit-1", "q9"); !errors.Is(err, impl.ErrQuoteNotFound) {
		t.Fatalf("unknown quote error = %v, want ErrQuoteNotFound", err)
	}
	if _, err := coordinator.SelectQuote("unit-2", "q1"); !errors.Is(err, impl.ErrQuoteSetMissing) {
		t.Fatalf("missing quote set error = %v, want ErrQuoteSetMissing", err)
	}
}

func TestSelectExpiredQuoteRejected(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	quotes := []impl.Quote{{QuoteID: "q1", Carrier: "swift", TransitHours: 18, PriceCents: 1200, ExpiresAt: bookingBaseTime.Add(time.Hour)}}
	collectBookingQuotes(t, coordinator, "unit-1", quotes)
	coordinator.SetNow(bookingBaseTime.Add(2 * time.Hour))
	if _, err := coordinator.SelectQuote("unit-1", "q1"); !errors.Is(err, impl.ErrQuoteExpired) {
		t.Fatalf("expired selection error = %v, want ErrQuoteExpired", err)
	}
}

func TestSubmitRequiresSelection(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	if _, err := coordinator.SubmitBooking("unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-1"}); !errors.Is(err, impl.ErrQuoteNotSelected) {
		t.Fatalf("submit without selection error = %v, want ErrQuoteNotSelected", err)
	}
}

func TestSubmitConfirmedBooking(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")

	booking := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-1"})
	if booking.State != impl.StateConfirmed {
		t.Fatalf("state = %q, want %q", booking.State, impl.StateConfirmed)
	}
	if booking.ConfirmationID != "conf-1" {
		t.Fatalf("confirmation id = %q, want conf-1", booking.ConfirmationID)
	}
	if booking.RequestKey == "" {
		t.Fatal("booking request key is empty")
	}
	if booking.QuoteID != "q1" {
		t.Fatalf("booking quote = %q, want q1", booking.QuoteID)
	}
}

func TestSubmitWithoutReplyWaitsForReconcile(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")

	booking := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{})
	if booking.State != impl.StatePendingReconcile {
		t.Fatalf("state = %q, want %q", booking.State, impl.StatePendingReconcile)
	}
	if _, err := coordinator.IssueLabel("unit-1"); !errors.Is(err, impl.ErrBookingNotConfirmed) {
		t.Fatalf("label before confirmation error = %v, want ErrBookingNotConfirmed", err)
	}
}

func TestDuplicateSubmitKeepsRequestKey(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	first := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-1"})

	second := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{})
	if second.RequestKey != first.RequestKey {
		t.Fatalf("retry request key = %q, want %q", second.RequestKey, first.RequestKey)
	}
	if second.State != impl.StateConfirmed {
		t.Fatalf("retry state = %q, want %q", second.State, impl.StateConfirmed)
	}
	if second.ConfirmationID != "conf-1" {
		t.Fatalf("retry confirmation = %q, want conf-1", second.ConfirmationID)
	}
	if got := len(coordinator.Orphans("unit-1")); got != 0 {
		t.Fatalf("orphan confirmations = %d, want 0", got)
	}
}

func TestReconcileConvergesTimedOutBooking(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	pending := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{})

	resolved, err := coordinator.Reconcile("unit-1", pending.RequestKey, impl.CarrierReply{Received: true, ConfirmationID: "conf-9"})
	if err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	if resolved.State != impl.StateConfirmed {
		t.Fatalf("state after reconcile = %q, want %q", resolved.State, impl.StateConfirmed)
	}
	if resolved.ConfirmationID != "conf-9" {
		t.Fatalf("confirmation after reconcile = %q, want conf-9", resolved.ConfirmationID)
	}
	if resolved.RequestKey != pending.RequestKey {
		t.Fatalf("request key changed during reconcile: %q", resolved.RequestKey)
	}
}

func TestReconcileStaleKeyOnlyRecordsOrphan(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	pending := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{})

	if _, err := coordinator.Reconcile("unit-1", "bk-forged", impl.CarrierReply{Received: true, ConfirmationID: "conf-x"}); !errors.Is(err, impl.ErrStaleRequestKey) {
		t.Fatalf("stale reconcile error = %v, want ErrStaleRequestKey", err)
	}
	current, ok := coordinator.GetBooking("unit-1")
	if !ok || current.State != impl.StatePendingReconcile || current.RequestKey != pending.RequestKey {
		t.Fatalf("booking after stale reconcile = %+v", current)
	}
	orphans := coordinator.Orphans("unit-1")
	if len(orphans) != 1 || orphans[0].RequestKey != "bk-forged" || orphans[0].ConfirmationID != "conf-x" {
		t.Fatalf("orphans = %+v, want the stale confirmation", orphans)
	}
}

func TestIssueLabelGateAndIdempotence(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	pending := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{})
	if _, err := coordinator.IssueLabel("unit-1"); !errors.Is(err, impl.ErrBookingNotConfirmed) {
		t.Fatalf("label on pending error = %v, want ErrBookingNotConfirmed", err)
	}
	if _, err := coordinator.Reconcile("unit-1", pending.RequestKey, impl.CarrierReply{Received: true, ConfirmationID: "conf-5"}); err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	label, err := coordinator.IssueLabel("unit-1")
	if err != nil {
		t.Fatalf("IssueLabel failed: %v", err)
	}
	if label.RequestKey != pending.RequestKey || label.LabelID == "" {
		t.Fatalf("label = %+v, want label bound to request key", label)
	}
	again, err := coordinator.IssueLabel("unit-1")
	if err != nil {
		t.Fatalf("second IssueLabel failed: %v", err)
	}
	if again.LabelID != label.LabelID {
		t.Fatalf("second label id = %q, want %q", again.LabelID, label.LabelID)
	}
}

func TestCancelBookingIsTerminal(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-1"})

	cancelled, err := coordinator.CancelBooking("unit-1", "customer_changed_mind")
	if err != nil {
		t.Fatalf("CancelBooking failed: %v", err)
	}
	if cancelled.State != impl.StateCancelled || cancelled.Reason != "customer_changed_mind" {
		t.Fatalf("cancelled booking = %+v", cancelled)
	}
	if _, err := coordinator.CancelBooking("unit-1", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second cancel error = %v, want ErrStateConflict", err)
	}
	if _, err := coordinator.IssueLabel("unit-1"); !errors.Is(err, impl.ErrBookingNotConfirmed) {
		t.Fatalf("label after cancel error = %v, want ErrBookingNotConfirmed", err)
	}
}

func TestRebookIssuesNewRequestKey(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")
	old := submitCarrierBooking(t, coordinator, "unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-1"})

	rebooked, err := coordinator.Rebook("unit-1", "q2", impl.CarrierReply{Received: true, ConfirmationID: "conf-2"})
	if err != nil {
		t.Fatalf("Rebook failed: %v", err)
	}
	if rebooked.RequestKey == old.RequestKey {
		t.Fatalf("rebook request key = %q, want a new key", rebooked.RequestKey)
	}
	if rebooked.QuoteID != "q2" || rebooked.State != impl.StateConfirmed || rebooked.ConfirmationID != "conf-2" {
		t.Fatalf("rebooked booking = %+v", rebooked)
	}
	if _, err := coordinator.Reconcile("unit-1", old.RequestKey, impl.CarrierReply{Received: true, ConfirmationID: "conf-3"}); !errors.Is(err, impl.ErrStaleRequestKey) {
		t.Fatalf("late confirm on old key error = %v, want ErrStaleRequestKey", err)
	}
	current, ok := coordinator.GetBooking("unit-1")
	if !ok || current.RequestKey != rebooked.RequestKey || current.ConfirmationID != "conf-2" {
		t.Fatalf("booking after late confirm = %+v, want new booking untouched", current)
	}
	if got := len(coordinator.Orphans("unit-1")); got != 1 {
		t.Fatalf("orphan count = %d, want 1", got)
	}
}

func TestConcurrentSubmitKeepsSingleRequestKey(t *testing.T) {
	coordinator := newBookingCoordinator()
	coordinator.SetNow(bookingBaseTime)
	collectBookingQuotes(t, coordinator, "unit-1", bookingQuotes())
	selectBookingQuote(t, coordinator, "unit-1", "q1")

	var mu sync.Mutex
	keys := map[string]bool{}
	errorsSeen := 0
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			booking, err := coordinator.SubmitBooking("unit-1", impl.CarrierReply{Received: true, ConfirmationID: "conf-a"})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errorsSeen++
				return
			}
			keys[booking.RequestKey] = true
		}()
	}
	wg.Wait()
	if errorsSeen != 0 {
		t.Fatalf("concurrent submit errors = %d, want 0", errorsSeen)
	}
	if len(keys) != 1 {
		t.Fatalf("distinct request keys = %d, want 1", len(keys))
	}
	current, ok := coordinator.GetBooking("unit-1")
	if !ok || current.State != impl.StateConfirmed {
		t.Fatalf("booking after concurrent submits = %+v, want confirmed", current)
	}
}
