package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-08"
)

var slotBase = time.Date(2026, 3, 5, 9, 0, 0, 0, time.UTC)

func newSlotBooker() *impl.FulfillSlotBooker {
	return impl.NewFulfillSlotBooker(impl.BookerConfig{
		HoldTTL:        15 * time.Minute,
		MaxReschedules: 2,
	})
}

func registerSlot(t *testing.T, b *impl.FulfillSlotBooker, spec impl.SlotSpec) impl.SlotView {
	t.Helper()
	view, err := b.RegisterSlot(spec)
	if err != nil {
		t.Fatalf("RegisterSlot(%q) failed: %v", spec.SlotID, err)
	}
	return view
}

func reserveShipmentSlot(t *testing.T, b *impl.FulfillSlotBooker, shipmentID, slotID string) impl.Hold {
	t.Helper()
	hold, err := b.ReserveSlot(shipmentID, slotID)
	if err != nil {
		t.Fatalf("ReserveSlot(%q,%q) failed: %v", shipmentID, slotID, err)
	}
	return hold
}

func confirmHold(t *testing.T, b *impl.FulfillSlotBooker, token string) impl.Appointment {
	t.Helper()
	appointment, err := b.Confirm(token)
	if err != nil {
		t.Fatalf("Confirm(%q) failed: %v", token, err)
	}
	return appointment
}

func simpleSlot(slotID, siteID string) impl.SlotSpec {
	return impl.SlotSpec{
		SlotID:           slotID,
		SiteID:           siteID,
		Day:              "2026-03-05",
		StartsAt:         "19:00",
		Cutoff:           "23:00",
		Capacity:         2,
		MaxHolds:         2,
		UtcOffsetMinutes: 480,
	}
}

func TestRegisterSlotAndListSlots(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)

	if _, err := b.RegisterSlot(impl.SlotSpec{}); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("empty RegisterSlot error = %v, want ErrInvalidSlot", err)
	}
	view := registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	if view.Capacity != 2 || view.Available != 2 || view.Held != 0 || view.Confirmed != 0 {
		t.Fatalf("new slot view = %+v, want capacity 2 available 2 empty counters", view)
	}
	if !view.Bookable || view.Closed {
		t.Fatalf("new slot bookable = %v closed = %v, want bookable and open", view.Bookable, view.Closed)
	}
	if _, err := b.RegisterSlot(simpleSlot("slot-1", "site-1")); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("duplicate RegisterSlot error = %v, want ErrSlotExists", err)
	}
	slots, err := b.ListSlots("site-1")
	if err != nil {
		t.Fatalf("ListSlots(site-1) failed: %v", err)
	}
	if len(slots) != 1 || slots[0].SlotID != "slot-1" {
		t.Fatalf("slots = %+v, want [slot-1]", slots)
	}
	if _, err := b.ListSlots("site-missing"); !errors.Is(err, impl.ErrSiteNotFound) {
		t.Fatalf("ListSlots(unknown site) error = %v, want ErrSiteNotFound", err)
	}
}

func TestReserveSlotCreatesHold(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))

	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	if hold.Token == "" {
		t.Fatal("reserve returned empty token")
	}
	if hold.State != impl.HoldStateHeld || hold.ShipmentID != "ship-1" || hold.SlotID != "slot-1" {
		t.Fatalf("hold = %+v, want held for ship-1 on slot-1", hold)
	}
	if !hold.ExpiresAt.Equal(slotBase.Add(15 * time.Minute)) {
		t.Fatalf("hold expiry = %v, want %v", hold.ExpiresAt, slotBase.Add(15*time.Minute))
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateHeld || appointment.HoldToken != hold.Token {
		t.Fatalf("appointment = %+v, want held with hold token", appointment)
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if view.Held != 1 {
		t.Fatalf("slot held = %d, want 1", view.Held)
	}
	if _, err := b.ReserveSlot("ship-1", "slot-1"); !errors.Is(err, impl.ErrAppointmentExists) {
		t.Fatalf("second ReserveSlot error = %v, want ErrAppointmentExists", err)
	}
	if _, err := b.ReserveSlot("ship-2", "slot-404"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("unknown slot error = %v, want ErrSlotNotFound", err)
	}
	if _, err := b.ReserveSlot("  ", "slot-1"); !errors.Is(err, impl.ErrInvalidShipmentID) {
		t.Fatalf("blank shipment error = %v, want ErrInvalidShipmentID", err)
	}
}

func mustSlot(t *testing.T, b *impl.FulfillSlotBooker, siteID, slotID string) impl.SlotView {
	t.Helper()
	slots, err := b.ListSlots(siteID)
	if err != nil {
		t.Fatalf("ListSlots(%s) failed: %v", siteID, err)
	}
	for _, slot := range slots {
		if slot.SlotID == slotID {
			return slot
		}
	}
	t.Fatalf("slot %q not present in %v", slotID, slots)
	return impl.SlotView{}
}

func TestReserveRejectsAtHoldLimit(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	spec := simpleSlot("slot-1", "site-1")
	spec.MaxHolds = 1
	registerSlot(t, b, spec)

	reserveShipmentSlot(t, b, "ship-1", "slot-1")
	if _, err := b.ReserveSlot("ship-2", "slot-1"); !errors.Is(err, impl.ErrHoldLimit) {
		t.Fatalf("second hold error = %v, want ErrHoldLimit", err)
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if view.Held != 1 {
		t.Fatalf("slot held = %d, want 1", view.Held)
	}
}

func TestReserveRejectsAfterSiteCutoff(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)

	today := simpleSlot("slot-1", "site-1")
	today.Day = "2026-03-05"
	today.Cutoff = "18:00"
	registerSlot(t, b, today)
	tomorrow := simpleSlot("slot-2", "site-1")
	tomorrow.Day = "2026-03-06"
	tomorrow.Cutoff = "00:30"
	registerSlot(t, b, tomorrow)

	reserveShipmentSlot(t, b, "ship-1", "slot-1")
	reserveShipmentSlot(t, b, "ship-2", "slot-2")

	b.SetNow(time.Date(2026, 3, 5, 10, 1, 0, 0, time.UTC))
	if _, err := b.ReserveSlot("ship-3", "slot-1"); !errors.Is(err, impl.ErrCutoffPassed) {
		t.Fatalf("reserve after same-day cutoff error = %v, want ErrCutoffPassed", err)
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if view.Bookable {
		t.Fatal("slot after cutoff bookable = true, want false")
	}

	b.SetNow(time.Date(2026, 3, 5, 16, 31, 0, 0, time.UTC))
	if _, err := b.ReserveSlot("ship-4", "slot-2"); !errors.Is(err, impl.ErrCutoffPassed) {
		t.Fatalf("reserve after local midnight cutoff error = %v, want ErrCutoffPassed", err)
	}
}

func TestConfirmConvertsHold(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")

	appointment := confirmHold(t, b, hold.Token)
	if appointment.State != impl.AppointmentStateConfirmed || appointment.SlotID != "slot-1" {
		t.Fatalf("confirmed appointment = %+v, want confirmed on slot-1", appointment)
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if view.Held != 0 || view.Confirmed != 1 || view.Available != 1 {
		t.Fatalf("slot after confirm = %+v, want held 0 confirmed 1 available 1", view)
	}
	if _, err := b.Confirm(hold.Token); !errors.Is(err, impl.ErrHoldNotFound) {
		t.Fatalf("second Confirm error = %v, want ErrHoldNotFound", err)
	}
	if _, err := b.Confirm("token-404"); !errors.Is(err, impl.ErrHoldNotFound) {
		t.Fatalf("unknown Confirm error = %v, want ErrHoldNotFound", err)
	}
}

func TestConfirmRejectsWhenCapacityFull(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	spec := simpleSlot("slot-1", "site-1")
	spec.Capacity = 1
	spec.MaxHolds = 2
	registerSlot(t, b, spec)
	first := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	second := reserveShipmentSlot(t, b, "ship-2", "slot-1")
	confirmHold(t, b, first.Token)

	if _, err := b.Confirm(second.Token); !errors.Is(err, impl.ErrSlotFull) {
		t.Fatalf("confirm beyond capacity error = %v, want ErrSlotFull", err)
	}
	appointment, err := b.GetAppointment("ship-2")
	if err != nil {
		t.Fatalf("GetAppointment(ship-2) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateHeld {
		t.Fatalf("appointment after rejected confirm = %+v, want held", appointment)
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if view.Confirmed != 1 || view.Held != 1 {
		t.Fatalf("slot after rejected confirm = %+v, want confirmed 1 held 1", view)
	}
}

func TestConfirmRejectsExpiredHold(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	b.SetNow(slotBase.Add(15 * time.Minute))

	if _, err := b.Confirm(hold.Token); !errors.Is(err, impl.ErrHoldExpired) {
		t.Fatalf("confirm expired hold error = %v, want ErrHoldExpired", err)
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateHeld {
		t.Fatalf("appointment after expired confirm = %+v, want held", appointment)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Held != 1 {
		t.Fatalf("slot held before expiry sweep = %d, want 1", view.Held)
	}
}

func TestExpireHoldsReleasesHolds(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	first := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	second := reserveShipmentSlot(t, b, "ship-2", "slot-1")
	b.SetNow(slotBase.Add(16 * time.Minute))

	expired := b.ExpireHolds()
	if len(expired) != 2 || expired[0].Token != first.Token || expired[1].Token != second.Token {
		t.Fatalf("expired holds = %+v, want both in creation order", expired)
	}
	if expired[0].State != impl.HoldStateExpired {
		t.Fatalf("expired hold state = %q, want %q", expired[0].State, impl.HoldStateExpired)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Held != 0 {
		t.Fatalf("slot held after expiry = %d, want 0", view.Held)
	}
	if _, err := b.Confirm(first.Token); !errors.Is(err, impl.ErrHoldExpired) {
		t.Fatalf("confirm after expiry error = %v, want ErrHoldExpired", err)
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateExpired {
		t.Fatalf("appointment after expiry = %+v, want expired", appointment)
	}
	reserveShipmentSlot(t, b, "ship-1", "slot-1")
}

func TestRescheduleMovesAppointment(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	registerSlot(t, b, simpleSlot("slot-2", "site-1"))
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	confirmHold(t, b, hold.Token)

	moved, err := b.Reschedule("ship-1", "slot-2")
	if err != nil {
		t.Fatalf("Reschedule failed: %v", err)
	}
	if moved.SlotID != "slot-2" || moved.HoldToken == hold.Token {
		t.Fatalf("rescheduled appointment = %+v, want slot-2 with a new token", moved)
	}
	if moved.State != impl.AppointmentStateHeld {
		t.Fatalf("rescheduled state = %q, want %q", moved.State, impl.AppointmentStateHeld)
	}
	if moved.Reschedules != 1 {
		t.Fatalf("reschedule count = %d, want 1", moved.Reschedules)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Confirmed != 0 || view.Held != 0 {
		t.Fatalf("old slot after reschedule = %+v, want no usage", view)
	}
	if view := mustSlot(t, b, "site-1", "slot-2"); view.Held != 1 || view.Confirmed != 0 {
		t.Fatalf("new slot after reschedule = %+v, want held 1", view)
	}
	confirmHold(t, b, moved.HoldToken)
}

func TestRescheduleKeepsOldWhenNewHoldFails(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	blocked := simpleSlot("slot-2", "site-1")
	blocked.MaxHolds = 1
	registerSlot(t, b, blocked)
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	confirmHold(t, b, hold.Token)
	reserveShipmentSlot(t, b, "ship-2", "slot-2")

	if _, err := b.Reschedule("ship-1", "slot-2"); !errors.Is(err, impl.ErrHoldLimit) {
		t.Fatalf("Reschedule into full slot error = %v, want ErrHoldLimit", err)
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateConfirmed || appointment.SlotID != "slot-1" {
		t.Fatalf("appointment after failed reschedule = %+v, want confirmed on slot-1", appointment)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Confirmed != 1 {
		t.Fatalf("old slot after failed reschedule = %+v, want confirmed 1", view)
	}
	if view := mustSlot(t, b, "site-1", "slot-2"); view.Held != 1 || view.Confirmed != 0 {
		t.Fatalf("new slot after failed reschedule = %+v, want only ship-2 hold", view)
	}
}

func TestRescheduleLimit(t *testing.T) {
	b := impl.NewFulfillSlotBooker(impl.BookerConfig{
		HoldTTL:        15 * time.Minute,
		MaxReschedules: 1,
	})
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	registerSlot(t, b, simpleSlot("slot-2", "site-1"))
	registerSlot(t, b, simpleSlot("slot-3", "site-1"))
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	confirmHold(t, b, hold.Token)

	if _, err := b.Reschedule("ship-1", "slot-2"); err != nil {
		t.Fatalf("first Reschedule failed: %v", err)
	}
	if _, err := b.Reschedule("ship-1", "slot-3"); !errors.Is(err, impl.ErrRescheduleLimit) {
		t.Fatalf("second Reschedule error = %v, want ErrRescheduleLimit", err)
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.SlotID != "slot-2" || appointment.Reschedules != 1 {
		t.Fatalf("appointment after limit = %+v, want slot-2 with one reschedule", appointment)
	}
}

func TestCancelReleasesSlot(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	hold := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	confirmHold(t, b, hold.Token)

	canceled, err := b.Cancel("ship-1")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if canceled.State != impl.AppointmentStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.AppointmentStateCanceled)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Confirmed != 0 || view.Available != 2 {
		t.Fatalf("slot after cancel = %+v, want confirmed 0 available 2", view)
	}
	if _, err := b.Cancel("ship-1"); !errors.Is(err, impl.ErrAppointmentState) {
		t.Fatalf("second Cancel error = %v, want ErrAppointmentState", err)
	}
	if _, err := b.Cancel("ship-404"); !errors.Is(err, impl.ErrAppointmentNotFound) {
		t.Fatalf("unknown Cancel error = %v, want ErrAppointmentNotFound", err)
	}
}

func TestCloseSiteMarksConfirmedNeedsReschedule(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	registerSlot(t, b, simpleSlot("slot-2", "site-1"))
	first := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	second := reserveShipmentSlot(t, b, "ship-2", "slot-2")
	confirmHold(t, b, first.Token)
	confirmHold(t, b, second.Token)

	closure, err := b.CloseSite("site-1")
	if err != nil {
		t.Fatalf("CloseSite failed: %v", err)
	}
	if closure.ClosedSlots != 2 {
		t.Fatalf("closed slots = %d, want 2", closure.ClosedSlots)
	}
	if len(closure.AffectedShipments) != 2 || closure.AffectedShipments[0] != "ship-1" || closure.AffectedShipments[1] != "ship-2" {
		t.Fatalf("affected shipments = %v, want [ship-1 ship-2]", closure.AffectedShipments)
	}
	for _, shipmentID := range []string{"ship-1", "ship-2"} {
		appointment, err := b.GetAppointment(shipmentID)
		if err != nil {
			t.Fatalf("GetAppointment(%s) failed: %v", shipmentID, err)
		}
		if appointment.State != impl.AppointmentStateNeedsReschedule {
			t.Fatalf("appointment %s = %+v, want needs_reschedule", shipmentID, appointment)
		}
	}
	view := mustSlot(t, b, "site-1", "slot-1")
	if !view.Closed || view.Bookable {
		t.Fatalf("slot after close = %+v, want closed and not bookable", view)
	}
	if _, err := b.ReserveSlot("ship-3", "slot-1"); !errors.Is(err, impl.ErrSlotUnavailable) {
		t.Fatalf("reserve on closed site error = %v, want ErrSlotUnavailable", err)
	}
	if _, err := b.Cancel("ship-1"); err != nil {
		t.Fatalf("Cancel after site close failed: %v", err)
	}
	if _, err := b.CloseSite("site-404"); !errors.Is(err, impl.ErrSiteNotFound) {
		t.Fatalf("CloseSite unknown error = %v, want ErrSiteNotFound", err)
	}
}

func TestSnapshotRestoreKeepsCounters(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	first := reserveShipmentSlot(t, b, "ship-1", "slot-1")
	confirmHold(t, b, first.Token)
	second := reserveShipmentSlot(t, b, "ship-2", "slot-1")

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSlotBooker()
	restored.SetNow(slotBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view := mustSlot(t, restored, "site-1", "slot-1")
	if view.Confirmed != 1 || view.Held != 1 || view.Available != 1 {
		t.Fatalf("restored slot = %+v, want confirmed 1 held 1 available 1", view)
	}
	appointment, err := restored.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("restored GetAppointment(ship-1) failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateConfirmed {
		t.Fatalf("restored appointment = %+v, want confirmed", appointment)
	}
	if _, err := restored.ReserveSlot("ship-2", "slot-1"); !errors.Is(err, impl.ErrAppointmentExists) {
		t.Fatalf("duplicate reserve after restore error = %v, want ErrAppointmentExists", err)
	}
	if _, err := restored.Confirm(second.Token); err != nil {
		t.Fatalf("Confirm after restore failed: %v", err)
	}
	if view := mustSlot(t, restored, "site-1", "slot-1"); view.Confirmed != 2 || view.Held != 0 {
		t.Fatalf("slot after restored confirm = %+v, want confirmed 2 held 0", view)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newSlotBooker()
	b.SetNow(slotBase)
	registerSlot(t, b, simpleSlot("slot-1", "site-1"))
	reserveShipmentSlot(t, b, "ship-1", "slot-1")

	if err := b.Restore([]byte(`{"slots":[{"slot_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	appointment, err := b.GetAppointment("ship-1")
	if err != nil {
		t.Fatalf("GetAppointment after malformed restore failed: %v", err)
	}
	if appointment.State != impl.AppointmentStateHeld {
		t.Fatalf("appointment after malformed restore = %+v, want held intact", appointment)
	}
	if view := mustSlot(t, b, "site-1", "slot-1"); view.Held != 1 {
		t.Fatalf("slot after malformed restore = %+v, want held 1", view)
	}
}
