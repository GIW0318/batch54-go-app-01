package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-03"
)

var stockNow = time.Date(2026, 5, 18, 14, 0, 0, 0, time.UTC)

func newStockLedger(cfg impl.ReservationConfig) *impl.CommerceStockReservation {
	c := impl.NewCommerceStockReservation(cfg)
	c.SetNow(stockNow)
	return c
}

func defaultStockConfig() impl.ReservationConfig {
	return impl.ReservationConfig{
		MaxPendingPerSKU:          10,
		MaxQuantityPerReservation: 10,
		DefaultTTL:                30 * time.Minute,
		MaxTTL:                    2 * time.Hour,
	}
}

func mustSetStock(t *testing.T, c *impl.CommerceStockReservation, sku string, onHand int) impl.StockLevel {
	t.Helper()
	level, err := c.SetStock(sku, onHand)
	if err != nil {
		t.Fatalf("SetStock(%q, %d) failed: %v", sku, onHand, err)
	}
	return level
}

func mustReserve(t *testing.T, c *impl.CommerceStockReservation, id, sku, order string, quantity int, ttl time.Duration) impl.Reservation {
	t.Helper()
	reservation, err := c.Reserve(impl.ReserveRequest{
		ID:       id,
		SKU:      sku,
		OrderID:  order,
		Quantity: quantity,
		TTL:      ttl,
	})
	if err != nil {
		t.Fatalf("Reserve(%q) failed: %v", id, err)
	}
	return reservation
}

func TestReserveHoldsQuantity(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)

	reservation := mustReserve(t, c, "resv-1", "sku-1", "order-1", 3, 15*time.Minute)
	if reservation.State != impl.ReservationStateActive {
		t.Fatalf("reservation state = %q, want active", reservation.State)
	}
	if reservation.Reserved != 3 || reservation.Confirmed != 0 {
		t.Fatalf("reservation quantities = %+v, want reserved 3 confirmed 0", reservation)
	}
	if !reservation.CreatedAt.Equal(stockNow) {
		t.Fatalf("reservation created at %v, want %v", reservation.CreatedAt, stockNow)
	}
	if !reservation.ExpiresAt.Equal(stockNow.Add(15 * time.Minute)) {
		t.Fatalf("reservation expires at %v, want %v", reservation.ExpiresAt, stockNow.Add(15*time.Minute))
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.OnHand != 10 || level.Reserved != 3 || level.Sold != 0 || level.Available != 7 {
		t.Fatalf("stock level = %+v, want on hand 10 reserved 3 sold 0 available 7", level)
	}
	available, err := c.Available("sku-1")
	if err != nil {
		t.Fatalf("Available failed: %v", err)
	}
	if available != 7 {
		t.Fatalf("available = %d, want 7", available)
	}
}

func TestReserveRejectsInsufficientStock(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 2)

	if _, err := c.Reserve(impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: "order-1", Quantity: 3}); !errors.Is(err, impl.ErrInsufficientStock) {
		t.Fatalf("oversized reserve error = %v, want ErrInsufficientStock", err)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.OnHand != 2 || level.Reserved != 0 || level.Sold != 0 || level.Available != 2 {
		t.Fatalf("stock after rejected reserve = %+v", level)
	}
}

func TestReserveValidations(t *testing.T) {
	c := newStockLedger(impl.ReservationConfig{
		MaxPendingPerSKU:          10,
		MaxQuantityPerReservation: 5,
		DefaultTTL:                30 * time.Minute,
		MaxTTL:                    2 * time.Hour,
	})
	mustSetStock(t, c, "sku-1", 10)

	cases := []struct {
		name string
		req  impl.ReserveRequest
		want error
	}{
		{"blank id", impl.ReserveRequest{ID: " ", SKU: "sku-1", OrderID: "order-1", Quantity: 1}, impl.ErrInvalidReservation},
		{"blank sku", impl.ReserveRequest{ID: "resv-1", SKU: " ", OrderID: "order-1", Quantity: 1}, impl.ErrInvalidReservation},
		{"blank order", impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: " ", Quantity: 1}, impl.ErrInvalidReservation},
		{"zero quantity", impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: "order-1", Quantity: 0}, impl.ErrInvalidQuantity},
		{"over quantity", impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: "order-1", Quantity: 6}, impl.ErrQuantityLimit},
		{"over ttl", impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: "order-1", Quantity: 1, TTL: 3 * time.Hour}, impl.ErrInvalidTTL},
	}
	for _, tc := range cases {
		if _, err := c.Reserve(tc.req); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 1, 0)
	if _, err := c.Reserve(impl.ReserveRequest{ID: "resv-1", SKU: "sku-1", OrderID: "order-2", Quantity: 1}); !errors.Is(err, impl.ErrReservationExists) {
		t.Fatalf("duplicate id error = %v, want ErrReservationExists", err)
	}
	if _, err := c.SetStock("sku-1", -1); !errors.Is(err, impl.ErrInvalidStock) {
		t.Fatalf("negative stock error = %v, want ErrInvalidStock", err)
	}
}

func TestPartialAndFullConfirm(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 4, time.Hour)

	partial, err := c.Confirm("resv-1", 1)
	if err != nil {
		t.Fatalf("Confirm(1) failed: %v", err)
	}
	if partial.Reserved != 3 || partial.Confirmed != 1 || partial.State != impl.ReservationStateActive {
		t.Fatalf("partial reservation = %+v, want reserved 3 confirmed 1 active", partial)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.Reserved != 3 || level.Sold != 1 || level.Available != 6 {
		t.Fatalf("stock after partial confirm = %+v, want reserved 3 sold 1 available 6", level)
	}
	full, err := c.ConfirmAll("resv-1")
	if err != nil {
		t.Fatalf("ConfirmAll failed: %v", err)
	}
	if full.Reserved != 0 || full.Confirmed != 4 || full.State != impl.ReservationStateConfirmed {
		t.Fatalf("full reservation = %+v, want confirmed 4", full)
	}
	level, err = c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("second StockOf failed: %v", err)
	}
	if level.Reserved != 0 || level.Sold != 4 || level.Available != 6 {
		t.Fatalf("stock after full confirm = %+v, want sold 4 available 6", level)
	}
}

func TestPartialConfirmKeepsExpiry(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	created := mustReserve(t, c, "resv-1", "sku-1", "order-1", 4, 45*time.Minute)

	updated, err := c.Confirm("resv-1", 2)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if !updated.ExpiresAt.Equal(created.ExpiresAt) {
		t.Fatalf("expiry after partial confirm = %v, want %v", updated.ExpiresAt, created.ExpiresAt)
	}
	if updated.Reserved != 2 || updated.Confirmed != 2 {
		t.Fatalf("partial reservation = %+v, want reserved 2 confirmed 2", updated)
	}
}

func TestReleaseReturnsQuantityOnce(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 3, time.Hour)

	released, err := c.Release("resv-1")
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if released.State != impl.ReservationStateReleased || released.Reserved != 0 {
		t.Fatalf("released reservation = %+v, want released with zero hold", released)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.Available != 10 || level.Reserved != 0 || level.Sold != 0 {
		t.Fatalf("stock after release = %+v, want available 10", level)
	}
	if _, err := c.Release("resv-1"); !errors.Is(err, impl.ErrReservationState) {
		t.Fatalf("second Release error = %v, want ErrReservationState", err)
	}
	level, err = c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("second StockOf failed: %v", err)
	}
	if level.Available != 10 {
		t.Fatalf("available after double release = %d, want 10", level.Available)
	}
}

func TestOverConfirmRejected(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 2, time.Hour)

	if _, err := c.Confirm("resv-1", 3); !errors.Is(err, impl.ErrOverConfirm) {
		t.Fatalf("over confirm error = %v, want ErrOverConfirm", err)
	}
	if _, err := c.Confirm("resv-1", 0); !errors.Is(err, impl.ErrInvalidQuantity) {
		t.Fatalf("zero confirm error = %v, want ErrInvalidQuantity", err)
	}
	reservation, ok := c.ReservationByID("resv-1")
	if !ok || reservation.Reserved != 2 || reservation.Confirmed != 0 {
		t.Fatalf("reservation after rejected confirms = %+v, %v", reservation, ok)
	}
}

func TestConfirmAfterExpiryRejected(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 3, 10*time.Minute)
	c.SetNow(stockNow.Add(11 * time.Minute))

	if _, err := c.Confirm("resv-1", 2); !errors.Is(err, impl.ErrReservationExpired) {
		t.Fatalf("confirm expired error = %v, want ErrReservationExpired", err)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.Available != 10 || level.Reserved != 0 || level.Sold != 0 {
		t.Fatalf("stock after expired confirm = %+v, want all quantity back", level)
	}
	reservation, ok := c.ReservationByID("resv-1")
	if !ok || reservation.State != impl.ReservationStateExpired {
		t.Fatalf("expired reservation = %+v, %v", reservation, ok)
	}
}

func TestAvailableReclaimsExpiredHolds(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 3, 10*time.Minute)
	c.SetNow(stockNow.Add(11 * time.Minute))

	available, err := c.Available("sku-1")
	if err != nil {
		t.Fatalf("Available failed: %v", err)
	}
	if available != 10 {
		t.Fatalf("available after expiry = %d, want 10", available)
	}
	reservation, ok := c.ReservationByID("resv-1")
	if !ok || reservation.State != impl.ReservationStateExpired {
		t.Fatalf("reservation after lazy expiry = %+v, %v", reservation, ok)
	}
}

func TestSetStockBelowCommittedRejected(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 5)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 3, time.Hour)

	if _, err := c.SetStock("sku-1", 2); !errors.Is(err, impl.ErrStockBelowCommitted) {
		t.Fatalf("stock reduction error = %v, want ErrStockBelowCommitted", err)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.OnHand != 5 || level.Reserved != 3 || level.Available != 2 {
		t.Fatalf("stock after rejected reduction = %+v, want unchanged", level)
	}
	level, err = c.SetStock("sku-1", 3)
	if err != nil {
		t.Fatalf("SetStock(3) failed: %v", err)
	}
	if level.OnHand != 3 || level.Available != 0 {
		t.Fatalf("stock at committed floor = %+v, want on hand 3 available 0", level)
	}
}

func TestPendingReservationLimit(t *testing.T) {
	c := newStockLedger(impl.ReservationConfig{
		MaxPendingPerSKU:          2,
		MaxQuantityPerReservation: 10,
		DefaultTTL:                30 * time.Minute,
		MaxTTL:                    time.Hour,
	})
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 1, time.Hour)
	mustReserve(t, c, "resv-2", "sku-1", "order-2", 1, time.Hour)

	if _, err := c.Reserve(impl.ReserveRequest{ID: "resv-3", SKU: "sku-1", OrderID: "order-3", Quantity: 1}); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("third pending error = %v, want ErrReservationLimit", err)
	}
	if _, err := c.Release("resv-1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	mustReserve(t, c, "resv-3", "sku-1", "order-3", 1, time.Hour)
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.Reserved != 2 || level.Available != 8 {
		t.Fatalf("stock after replacing a pending hold = %+v", level)
	}
}

func TestReservationsByOrder(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 20)
	mustReserve(t, c, "resv-b", "sku-1", "order-a", 2, time.Hour)
	mustReserve(t, c, "resv-a", "sku-1", "order-a", 3, time.Hour)
	mustReserve(t, c, "resv-c", "sku-1", "order-b", 1, time.Hour)

	orderA := c.ReservationsByOrder("order-a")
	if len(orderA) != 2 || orderA[0].ID != "resv-a" || orderA[1].ID != "resv-b" {
		t.Fatalf("order-a reservations = %+v, want resv-a then resv-b", orderA)
	}
	orderB := c.ReservationsByOrder("order-b")
	if len(orderB) != 1 || orderB[0].ID != "resv-c" {
		t.Fatalf("order-b reservations = %+v, want resv-c", orderB)
	}
	if _, err := c.Release("resv-a"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	orderA = c.ReservationsByOrder("order-a")
	if len(orderA) != 2 || orderA[0].State != impl.ReservationStateReleased {
		t.Fatalf("order-a after release = %+v, want released entry retained", orderA)
	}
	if got := c.ReservationsByOrder("order-missing"); len(got) != 0 {
		t.Fatalf("missing order reservations = %+v, want empty", got)
	}
}

func TestOccupancyStatistics(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 2, time.Hour)
	mustReserve(t, c, "resv-2", "sku-1", "order-2", 3, time.Hour)

	occupancy, err := c.OccupancyOf("sku-1")
	if err != nil {
		t.Fatalf("OccupancyOf failed: %v", err)
	}
	if occupancy.PendingCount != 2 || occupancy.ReservedQuantity != 5 || occupancy.SoldQuantity != 0 || occupancy.Available != 5 {
		t.Fatalf("occupancy = %+v, want 2 pending 5 reserved 5 available", occupancy)
	}
	if _, err := c.Confirm("resv-1", 2); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	occupancy, err = c.OccupancyOf("sku-1")
	if err != nil {
		t.Fatalf("second OccupancyOf failed: %v", err)
	}
	if occupancy.PendingCount != 1 || occupancy.ReservedQuantity != 3 || occupancy.SoldQuantity != 2 || occupancy.Available != 5 {
		t.Fatalf("occupancy after confirm = %+v, want 1 pending 3 reserved 2 sold 5 available", occupancy)
	}
}

func TestSnapshotRestoreKeepsLedger(t *testing.T) {
	cfg := defaultStockConfig()
	c := newStockLedger(cfg)
	mustSetStock(t, c, "sku-1", 10)
	mustReserve(t, c, "resv-1", "sku-1", "order-1", 4, time.Hour)
	if _, err := c.Confirm("resv-1", 1); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newStockLedger(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	level, err := restored.StockOf("sku-1")
	if err != nil {
		t.Fatalf("restored StockOf failed: %v", err)
	}
	if level.OnHand != 10 || level.Reserved != 3 || level.Sold != 1 || level.Available != 6 {
		t.Fatalf("restored stock = %+v, want on hand 10 reserved 3 sold 1 available 6", level)
	}
	reservation, ok := restored.ReservationByID("resv-1")
	if !ok || reservation.Reserved != 3 || reservation.Confirmed != 1 || reservation.State != impl.ReservationStateActive {
		t.Fatalf("restored reservation = %+v, %v", reservation, ok)
	}
	if err := restored.Restore([]byte(`{"stocks":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	level, err = restored.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf after malformed restore failed: %v", err)
	}
	if level.Reserved != 3 || level.Sold != 1 {
		t.Fatalf("stock after malformed restore = %+v, want intact", level)
	}
}

func TestConcurrentReserveOneWinner(t *testing.T) {
	c := newStockLedger(defaultStockConfig())
	mustSetStock(t, c, "sku-1", 5)

	type outcome struct {
		reservation impl.Reservation
		err         error
	}
	outcomes := make([]outcome, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			reservation, err := c.Reserve(impl.ReserveRequest{
				ID:       []string{"resv-1", "resv-2"}[index],
				SKU:      "sku-1",
				OrderID:  "order-1",
				Quantity: 3,
			})
			outcomes[index] = outcome{reservation: reservation, err: err}
		}(i)
	}
	wg.Wait()

	successes := 0
	failures := 0
	for _, item := range outcomes {
		if item.err == nil {
			successes++
			if item.reservation.Reserved != 3 || item.reservation.State != impl.ReservationStateActive {
				t.Fatalf("successful reservation = %+v", item.reservation)
			}
			continue
		}
		failures++
		if !errors.Is(item.err, impl.ErrInsufficientStock) {
			t.Fatalf("losing reserve error = %v, want ErrInsufficientStock", item.err)
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("concurrent outcomes successes=%d failures=%d, want 1 and 1", successes, failures)
	}
	level, err := c.StockOf("sku-1")
	if err != nil {
		t.Fatalf("StockOf failed: %v", err)
	}
	if level.Reserved != 3 || level.Available != 2 {
		t.Fatalf("stock after concurrent reserve = %+v, want reserved 3 available 2", level)
	}
	occupancy, err := c.OccupancyOf("sku-1")
	if err != nil {
		t.Fatalf("OccupancyOf failed: %v", err)
	}
	if occupancy.PendingCount != 1 {
		t.Fatalf("pending count = %d, want 1", occupancy.PendingCount)
	}
}
