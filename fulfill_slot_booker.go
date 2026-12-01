package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidShipmentID   = errors.New("invalid shipment id")
	ErrInvalidSlot         = errors.New("invalid slot specification")
	ErrSlotExists          = errors.New("slot already registered")
	ErrSlotNotFound        = errors.New("slot not found")
	ErrSiteNotFound        = errors.New("site not found")
	ErrSlotUnavailable     = errors.New("slot unavailable")
	ErrSlotFull            = errors.New("slot capacity reached")
	ErrHoldLimit           = errors.New("slot hold limit reached")
	ErrCutoffPassed        = errors.New("site cutoff passed")
	ErrAppointmentExists   = errors.New("shipment already has an active appointment")
	ErrAppointmentNotFound = errors.New("appointment not found")
	ErrAppointmentState    = errors.New("appointment state conflict")
	ErrHoldNotFound        = errors.New("hold token not found")
	ErrHoldExpired         = errors.New("hold expired")
	ErrRescheduleLimit     = errors.New("reschedule limit reached")
	ErrBadSnapshot         = errors.New("malformed booker snapshot")
)

// Appointment states.
const (
	AppointmentStateHeld            = "held"
	AppointmentStateConfirmed       = "confirmed"
	AppointmentStateNeedsReschedule = "needs_reschedule"
	AppointmentStateCanceled        = "canceled"
	AppointmentStateExpired         = "expired"
)

// Hold states.
const (
	HoldStateHeld      = "held"
	HoldStateConfirmed = "confirmed"
	HoldStateReleased  = "released"
	HoldStateExpired   = "expired"
)

// BookerConfig carries the booking budgets.
type BookerConfig struct {
	HoldTTL        time.Duration
	MaxReschedules int
}

// SlotSpec is the registered definition of one delivery window.
type SlotSpec struct {
	SlotID           string
	SiteID           string
	Day              string
	StartsAt         string
	Cutoff           string
	Capacity         int
	MaxHolds         int
	UtcOffsetMinutes int
}

// SlotView is the bookable state of one delivery window.
type SlotView struct {
	SlotID    string
	SiteID    string
	Day       string
	StartsAt  string
	Capacity  int
	MaxHolds  int
	Held      int
	Confirmed int
	Available int
	Closed    bool
	Bookable  bool
}

// Hold is the placeholder returned by a reservation.
type Hold struct {
	Token      string
	ShipmentID string
	SlotID     string
	State      string
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// Appointment is the single active appointment of a shipment.
type Appointment struct {
	ShipmentID  string
	SlotID      string
	State       string
	HoldToken   string
	Reschedules int
	UpdatedAt   time.Time
}

// SiteClosure is the outcome of closing one site.
type SiteClosure struct {
	SiteID            string
	ClosedSlots       int
	AffectedShipments []string
	ClosedAt          time.Time
}

// FulfillSlotBooker owns delivery slots, holds and appointments.
type FulfillSlotBooker struct {
	cfg             BookerConfig
	now             time.Time
	slots           map[string]*slotRecord
	holds           map[string]*Hold
	appointments    map[string]*Appointment
	holdsByShipment map[string]string
	tokenSeq        int
}

type slotRecord struct {
	spec      SlotSpec
	cutoffAt  time.Time
	closed    bool
	held      int
	confirmed int
}

// NewFulfillSlotBooker builds an empty booker with the given budgets.
func NewFulfillSlotBooker(cfg BookerConfig) *FulfillSlotBooker {
	return &FulfillSlotBooker{cfg: cfg}
}

// Config returns the budgets the booker was built with.
func (b *FulfillSlotBooker) Config() BookerConfig {
	return b.cfg
}

// SetNow moves the booker clock used for cutoffs and hold expiry.
func (b *FulfillSlotBooker) SetNow(now time.Time) {
}

// RegisterSlot adds one delivery window definition.
func (b *FulfillSlotBooker) RegisterSlot(spec SlotSpec) (SlotView, error) {
	return SlotView{}, errNotImplemented
}

// ListSlots lists the delivery windows of one site.
func (b *FulfillSlotBooker) ListSlots(siteID string) ([]SlotView, error) {
	return nil, errNotImplemented
}

// ReserveSlot places a hold on a slot and returns its token.
func (b *FulfillSlotBooker) ReserveSlot(shipmentID, slotID string) (Hold, error) {
	return Hold{}, errNotImplemented
}

// Confirm turns a hold token into a confirmed appointment.
func (b *FulfillSlotBooker) Confirm(token string) (Appointment, error) {
	return Appointment{}, errNotImplemented
}

// Reschedule moves a shipment to another slot, releasing the old hold last.
func (b *FulfillSlotBooker) Reschedule(shipmentID, newSlotID string) (Appointment, error) {
	return Appointment{}, errNotImplemented
}

// Cancel cancels the appointment of a shipment and releases its slot usage.
func (b *FulfillSlotBooker) Cancel(shipmentID string) (Appointment, error) {
	return Appointment{}, errNotImplemented
}

// ExpireHolds releases holds that passed their limit.
func (b *FulfillSlotBooker) ExpireHolds() []Hold {
	return nil
}

// GetAppointment returns the appointment of a shipment.
func (b *FulfillSlotBooker) GetAppointment(shipmentID string) (Appointment, error) {
	return Appointment{}, errNotImplemented
}

// CloseSite makes every slot of a site unavailable for new bookings.
func (b *FulfillSlotBooker) CloseSite(siteID string) (SiteClosure, error) {
	return SiteClosure{}, errNotImplemented
}

// SetSlotCapacity changes the confirmed capacity of one slot.
func (b *FulfillSlotBooker) SetSlotCapacity(slotID string, capacity int) (SlotView, error) {
	return SlotView{}, errNotImplemented
}

// Snapshot serialises the booker for recovery.
func (b *FulfillSlotBooker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the booker content with a snapshot payload.
func (b *FulfillSlotBooker) Restore(data []byte) error {
	return errNotImplemented
}
