package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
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

const snapshotVersion = 1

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
	mu               sync.Mutex
	cfg              BookerConfig
	now              time.Time
	slots            map[string]*slotRecord
	holds            map[string]*Hold
	appointments     map[string]*Appointment
	slotOrder        []string
	holdOrder        []string
	appointmentOrder []string
	tokenSeq         int
}

type slotRecord struct {
	spec      SlotSpec
	cutoffAt  time.Time
	closed    bool
	held      int
	confirmed int
}

type snapshotPayload struct {
	Version      int            `json:"version"`
	TokenSeq     int            `json:"token_seq"`
	Slots        []snapshotSlot `json:"slots"`
	Holds        []Hold         `json:"holds"`
	Appointments []Appointment  `json:"appointments"`
}

type snapshotSlot struct {
	Spec      SlotSpec `json:"spec"`
	Closed    bool     `json:"closed"`
	Held      int      `json:"held"`
	Confirmed int      `json:"confirmed"`
}

// NewFulfillSlotBooker builds an empty booker with the given budgets.
func NewFulfillSlotBooker(cfg BookerConfig) *FulfillSlotBooker {
	return &FulfillSlotBooker{
		cfg:          cfg,
		now:          time.Now(),
		slots:        make(map[string]*slotRecord),
		holds:        make(map[string]*Hold),
		appointments: make(map[string]*Appointment),
	}
}

// Config returns the budgets the booker was built with.
func (b *FulfillSlotBooker) Config() BookerConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the booker clock used for cutoffs and hold expiry.
func (b *FulfillSlotBooker) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

func (b *FulfillSlotBooker) currentTimeLocked() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func parseClock(value string) (time.Time, bool) {
	text := strings.TrimSpace(value)
	for _, layout := range []string{"15:04:05", "15:04"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func slotCutoffAt(spec SlotSpec) (time.Time, error) {
	day, err := time.Parse("2006-01-02", strings.TrimSpace(spec.Day))
	if err != nil {
		return time.Time{}, ErrInvalidSlot
	}
	clock, ok := parseClock(spec.Cutoff)
	if !ok {
		return time.Time{}, ErrInvalidSlot
	}
	location := time.FixedZone("site-local", spec.UtcOffsetMinutes*60)
	return time.Date(
		day.Year(), day.Month(), day.Day(),
		clock.Hour(), clock.Minute(), clock.Second(), 0,
		location,
	), nil
}

func validateSlotSpec(spec SlotSpec) error {
	if !nonBlank(spec.SlotID) || !nonBlank(spec.SiteID) ||
		!nonBlank(spec.Day) || !nonBlank(spec.StartsAt) || !nonBlank(spec.Cutoff) {
		return ErrInvalidSlot
	}
	if _, err := time.Parse("2006-01-02", strings.TrimSpace(spec.Day)); err != nil {
		return ErrInvalidSlot
	}
	if _, ok := parseClock(spec.StartsAt); !ok {
		return ErrInvalidSlot
	}
	if _, err := slotCutoffAt(spec); err != nil {
		return err
	}
	if spec.Capacity <= 0 || spec.MaxHolds <= 0 {
		return ErrInvalidSlot
	}
	return nil
}

func slotViewLocked(record *slotRecord, now time.Time) SlotView {
	available := record.spec.Capacity - record.confirmed
	if available < 0 {
		available = 0
	}
	return SlotView{
		SlotID:    record.spec.SlotID,
		SiteID:    record.spec.SiteID,
		Day:       record.spec.Day,
		StartsAt:  record.spec.StartsAt,
		Capacity:  record.spec.Capacity,
		MaxHolds:  record.spec.MaxHolds,
		Held:      record.held,
		Confirmed: record.confirmed,
		Available: available,
		Closed:    record.closed,
		Bookable:  !record.closed && now.Before(record.cutoffAt) && record.held < record.spec.MaxHolds,
	}
}

func activeAppointmentState(state string) bool {
	switch state {
	case AppointmentStateHeld, AppointmentStateConfirmed, AppointmentStateNeedsReschedule:
		return true
	default:
		return false
	}
}

func validHoldState(state string) bool {
	switch state {
	case HoldStateHeld, HoldStateConfirmed, HoldStateReleased, HoldStateExpired:
		return true
	default:
		return false
	}
}

func validAppointmentState(state string) bool {
	switch state {
	case AppointmentStateHeld, AppointmentStateConfirmed, AppointmentStateNeedsReschedule,
		AppointmentStateCanceled, AppointmentStateExpired:
		return true
	default:
		return false
	}
}

func (b *FulfillSlotBooker) rememberAppointmentOrderLocked(shipmentID string) {
	for _, existing := range b.appointmentOrder {
		if existing == shipmentID {
			return
		}
	}
	b.appointmentOrder = append(b.appointmentOrder, shipmentID)
}

func (b *FulfillSlotBooker) issueHoldLocked(shipmentID string, record *slotRecord, now time.Time) Hold {
	b.tokenSeq++
	token := fmt.Sprintf("hold-token-%d", b.tokenSeq)
	hold := &Hold{
		Token:      token,
		ShipmentID: shipmentID,
		SlotID:     record.spec.SlotID,
		State:      HoldStateHeld,
		CreatedAt:  now,
		ExpiresAt:  now.Add(b.cfg.HoldTTL),
	}
	b.holds[token] = hold
	b.holdOrder = append(b.holdOrder, token)
	record.held++
	return *hold
}

// releaseHoldTokenLocked transitions one active hold exactly once and removes
// its placeholder count. Repeated releases of the same consumed token are no-ops.
func (b *FulfillSlotBooker) releaseHoldTokenLocked(token string) bool {
	hold, ok := b.holds[token]
	if !ok || hold.State != HoldStateHeld {
		return false
	}
	if record := b.slots[hold.SlotID]; record != nil && record.held > 0 {
		record.held--
	}
	hold.State = HoldStateReleased
	return true
}

func (b *FulfillSlotBooker) releaseAppointmentUsageLocked(appointment *Appointment) {
	switch appointment.State {
	case AppointmentStateHeld:
		b.releaseHoldTokenLocked(appointment.HoldToken)
	case AppointmentStateConfirmed, AppointmentStateNeedsReschedule:
		if record := b.slots[appointment.SlotID]; record != nil && record.confirmed > 0 {
			record.confirmed--
		}
		if hold := b.holds[appointment.HoldToken]; hold != nil && hold.State == HoldStateConfirmed {
			hold.State = HoldStateReleased
		}
	}
}

// RegisterSlot adds one delivery window definition.
func (b *FulfillSlotBooker) RegisterSlot(spec SlotSpec) (SlotView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	spec.SlotID = strings.TrimSpace(spec.SlotID)
	spec.SiteID = strings.TrimSpace(spec.SiteID)
	spec.Day = strings.TrimSpace(spec.Day)
	spec.StartsAt = strings.TrimSpace(spec.StartsAt)
	spec.Cutoff = strings.TrimSpace(spec.Cutoff)
	if err := validateSlotSpec(spec); err != nil {
		return SlotView{}, err
	}
	if _, exists := b.slots[spec.SlotID]; exists {
		return SlotView{}, ErrSlotExists
	}

	cutoffAt, _ := slotCutoffAt(spec)
	record := &slotRecord{spec: spec, cutoffAt: cutoffAt}
	b.slots[spec.SlotID] = record
	b.slotOrder = append(b.slotOrder, spec.SlotID)
	return slotViewLocked(record, b.currentTimeLocked()), nil
}

// ListSlots lists the delivery windows of one site.
func (b *FulfillSlotBooker) ListSlots(siteID string) ([]SlotView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	siteID = strings.TrimSpace(siteID)
	now := b.currentTimeLocked()
	views := make([]SlotView, 0)
	for _, slotID := range b.slotOrder {
		record := b.slots[slotID]
		if record.spec.SiteID == siteID {
			views = append(views, slotViewLocked(record, now))
		}
	}
	if len(views) == 0 {
		return nil, ErrSiteNotFound
	}
	return views, nil
}

// ReserveSlot places a hold on a slot and returns its token.
func (b *FulfillSlotBooker) ReserveSlot(shipmentID, slotID string) (Hold, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	shipmentID = strings.TrimSpace(shipmentID)
	slotID = strings.TrimSpace(slotID)
	if shipmentID == "" {
		return Hold{}, ErrInvalidShipmentID
	}

	record, ok := b.slots[slotID]
	if !ok {
		return Hold{}, ErrSlotNotFound
	}
	if record.closed {
		return Hold{}, ErrSlotUnavailable
	}
	if !now.Before(record.cutoffAt) {
		return Hold{}, ErrCutoffPassed
	}
	if appointment, exists := b.appointments[shipmentID]; exists && activeAppointmentState(appointment.State) {
		return Hold{}, ErrAppointmentExists
	}
	if record.held >= record.spec.MaxHolds {
		return Hold{}, ErrHoldLimit
	}

	hold := b.issueHoldLocked(shipmentID, record, now)
	b.appointments[shipmentID] = &Appointment{
		ShipmentID:  shipmentID,
		SlotID:      record.spec.SlotID,
		State:       AppointmentStateHeld,
		HoldToken:   hold.Token,
		Reschedules: 0,
		UpdatedAt:   now,
	}
	b.rememberAppointmentOrderLocked(shipmentID)
	return hold, nil
}

// Confirm turns a hold token into a confirmed appointment.
func (b *FulfillSlotBooker) Confirm(token string) (Appointment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	hold, ok := b.holds[token]
	if !ok {
		return Appointment{}, ErrHoldNotFound
	}
	if hold.State == HoldStateExpired {
		return Appointment{}, ErrHoldExpired
	}
	if hold.State != HoldStateHeld {
		return Appointment{}, ErrHoldNotFound
	}
	if !now.Before(hold.ExpiresAt) {
		return Appointment{}, ErrHoldExpired
	}

	appointment := b.appointments[hold.ShipmentID]
	if appointment == nil || appointment.HoldToken != token || appointment.State != AppointmentStateHeld {
		return Appointment{}, ErrHoldNotFound
	}
	record := b.slots[hold.SlotID]
	if record == nil {
		return Appointment{}, ErrSlotNotFound
	}
	if record.confirmed >= record.spec.Capacity {
		return Appointment{}, ErrSlotFull
	}

	record.held--
	record.confirmed++
	hold.State = HoldStateConfirmed
	appointment.State = AppointmentStateConfirmed
	appointment.UpdatedAt = now
	return *appointment, nil
}

// Reschedule moves a shipment to another slot, acquiring the new hold before
// releasing the current usage.
func (b *FulfillSlotBooker) Reschedule(shipmentID, newSlotID string) (Appointment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	shipmentID = strings.TrimSpace(shipmentID)
	newSlotID = strings.TrimSpace(newSlotID)
	if shipmentID == "" {
		return Appointment{}, ErrInvalidShipmentID
	}

	appointment, ok := b.appointments[shipmentID]
	if !ok {
		return Appointment{}, ErrAppointmentNotFound
	}
	if appointment.State != AppointmentStateHeld &&
		appointment.State != AppointmentStateConfirmed &&
		appointment.State != AppointmentStateNeedsReschedule {
		return Appointment{}, ErrAppointmentState
	}
	if appointment.Reschedules >= b.cfg.MaxReschedules {
		return Appointment{}, ErrRescheduleLimit
	}

	newRecord, ok := b.slots[newSlotID]
	if !ok {
		return Appointment{}, ErrSlotNotFound
	}
	if newRecord.closed {
		return Appointment{}, ErrSlotUnavailable
	}
	if !now.Before(newRecord.cutoffAt) {
		return Appointment{}, ErrCutoffPassed
	}
	if newRecord.held >= newRecord.spec.MaxHolds {
		return Appointment{}, ErrHoldLimit
	}

	newHold := b.issueHoldLocked(shipmentID, newRecord, now)
	b.releaseAppointmentUsageLocked(appointment)

	appointment.SlotID = newHold.SlotID
	appointment.State = AppointmentStateHeld
	appointment.HoldToken = newHold.Token
	appointment.Reschedules++
	appointment.UpdatedAt = now
	return *appointment, nil
}

// Cancel cancels the appointment of a shipment and releases its slot usage.
func (b *FulfillSlotBooker) Cancel(shipmentID string) (Appointment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	shipmentID = strings.TrimSpace(shipmentID)
	if shipmentID == "" {
		return Appointment{}, ErrInvalidShipmentID
	}

	appointment, ok := b.appointments[shipmentID]
	if !ok {
		return Appointment{}, ErrAppointmentNotFound
	}
	if appointment.State == AppointmentStateCanceled || appointment.State == AppointmentStateExpired {
		return Appointment{}, ErrAppointmentState
	}
	if appointment.State != AppointmentStateHeld &&
		appointment.State != AppointmentStateConfirmed &&
		appointment.State != AppointmentStateNeedsReschedule {
		return Appointment{}, ErrAppointmentState
	}

	b.releaseAppointmentUsageLocked(appointment)
	appointment.State = AppointmentStateCanceled
	appointment.UpdatedAt = now
	return *appointment, nil
}

// ExpireHolds releases holds that passed their retention time.
func (b *FulfillSlotBooker) ExpireHolds() []Hold {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	expired := make([]Hold, 0)
	for _, token := range b.holdOrder {
		hold := b.holds[token]
		if hold == nil || hold.State != HoldStateHeld {
			continue
		}
		if now.Before(hold.ExpiresAt) {
			continue
		}

		hold.State = HoldStateExpired
		if record := b.slots[hold.SlotID]; record != nil && record.held > 0 {
			record.held--
		}
		if appointment := b.appointments[hold.ShipmentID]; appointment != nil &&
			appointment.HoldToken == token && appointment.State == AppointmentStateHeld {
			appointment.State = AppointmentStateExpired
			appointment.UpdatedAt = now
		}
		expired = append(expired, *hold)
	}
	return expired
}

// GetAppointment returns the appointment of a shipment.
func (b *FulfillSlotBooker) GetAppointment(shipmentID string) (Appointment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	shipmentID = strings.TrimSpace(shipmentID)
	appointment, ok := b.appointments[shipmentID]
	if !ok {
		return Appointment{}, ErrAppointmentNotFound
	}
	return *appointment, nil
}

// CloseSite makes every slot of a site unavailable for new bookings.
func (b *FulfillSlotBooker) CloseSite(siteID string) (SiteClosure, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.currentTimeLocked()
	siteID = strings.TrimSpace(siteID)
	siteSlots := make([]*slotRecord, 0)
	for _, slotID := range b.slotOrder {
		record := b.slots[slotID]
		if record.spec.SiteID == siteID {
			siteSlots = append(siteSlots, record)
		}
	}
	if len(siteSlots) == 0 {
		return SiteClosure{}, ErrSiteNotFound
	}

	for _, record := range siteSlots {
		record.closed = true
	}

	closure := SiteClosure{
		SiteID:            siteID,
		ClosedSlots:       len(siteSlots),
		AffectedShipments: make([]string, 0),
		ClosedAt:          now,
	}
	for _, shipmentID := range b.appointmentOrder {
		appointment := b.appointments[shipmentID]
		if appointment == nil {
			continue
		}
		record := b.slots[appointment.SlotID]
		if record == nil || record.spec.SiteID != siteID {
			continue
		}
		if appointment.State == AppointmentStateConfirmed {
			appointment.State = AppointmentStateNeedsReschedule
			appointment.UpdatedAt = now
			closure.AffectedShipments = append(closure.AffectedShipments, shipmentID)
		}
	}
	return closure, nil
}

// SetSlotCapacity changes the confirmed capacity of one slot.
func (b *FulfillSlotBooker) SetSlotCapacity(slotID string, capacity int) (SlotView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	slotID = strings.TrimSpace(slotID)
	if capacity <= 0 {
		return SlotView{}, ErrInvalidSlot
	}
	record, ok := b.slots[slotID]
	if !ok {
		return SlotView{}, ErrSlotNotFound
	}
	record.spec.Capacity = capacity
	return slotViewLocked(record, b.currentTimeLocked()), nil
}

// Snapshot serialises the booker for recovery.
func (b *FulfillSlotBooker) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := snapshotPayload{
		Version:      snapshotVersion,
		TokenSeq:     b.tokenSeq,
		Slots:        make([]snapshotSlot, 0, len(b.slotOrder)),
		Holds:        make([]Hold, 0, len(b.holdOrder)),
		Appointments: make([]Appointment, 0, len(b.appointmentOrder)),
	}
	for _, slotID := range b.slotOrder {
		record := b.slots[slotID]
		payload.Slots = append(payload.Slots, snapshotSlot{
			Spec:      record.spec,
			Closed:    record.closed,
			Held:      record.held,
			Confirmed: record.confirmed,
		})
	}
	for _, token := range b.holdOrder {
		payload.Holds = append(payload.Holds, *b.holds[token])
	}
	for _, shipmentID := range b.appointmentOrder {
		payload.Appointments = append(payload.Appointments, *b.appointments[shipmentID])
	}
	return json.MarshalIndent(payload, "", "  ")
}

// Restore replaces the booker content with a snapshot payload.
func (b *FulfillSlotBooker) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	slots := make(map[string]*slotRecord, len(payload.Slots))
	slotOrder := make([]string, 0, len(payload.Slots))
	for _, item := range payload.Slots {
		spec := item.Spec
		if !nonBlank(spec.SlotID) || !nonBlank(spec.SiteID) || item.Held < 0 || item.Confirmed < 0 {
			return ErrBadSnapshot
		}
		if _, exists := slots[spec.SlotID]; exists {
			return ErrBadSnapshot
		}
		cutoffAt, err := slotCutoffAt(spec)
		if err != nil {
			return ErrBadSnapshot
		}
		slots[spec.SlotID] = &slotRecord{
			spec:      spec,
			cutoffAt:  cutoffAt,
			closed:    item.Closed,
			held:      item.Held,
			confirmed: item.Confirmed,
		}
		slotOrder = append(slotOrder, spec.SlotID)
	}

	holds := make(map[string]*Hold, len(payload.Holds))
	holdOrder := make([]string, 0, len(payload.Holds))
	for index := range payload.Holds {
		hold := payload.Holds[index]
		if hold.Token == "" || hold.ShipmentID == "" || hold.SlotID == "" || !validHoldState(hold.State) {
			return ErrBadSnapshot
		}
		if _, exists := slots[hold.SlotID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := holds[hold.Token]; exists {
			return ErrBadSnapshot
		}
		holdCopy := hold
		holds[hold.Token] = &holdCopy
		holdOrder = append(holdOrder, hold.Token)
	}

	appointments := make(map[string]*Appointment, len(payload.Appointments))
	appointmentOrder := make([]string, 0, len(payload.Appointments))
	for index := range payload.Appointments {
		appointment := payload.Appointments[index]
		if appointment.ShipmentID == "" || appointment.HoldToken == "" || !validAppointmentState(appointment.State) {
			return ErrBadSnapshot
		}
		if _, exists := appointments[appointment.ShipmentID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := slots[appointment.SlotID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := holds[appointment.HoldToken]; !exists {
			return ErrBadSnapshot
		}
		appointmentCopy := appointment
		appointments[appointment.ShipmentID] = &appointmentCopy
		appointmentOrder = append(appointmentOrder, appointment.ShipmentID)
	}

	b.slots = slots
	b.holds = holds
	b.appointments = appointments
	b.slotOrder = slotOrder
	b.holdOrder = holdOrder
	b.appointmentOrder = appointmentOrder
	b.tokenSeq = payload.TokenSeq
	return nil
}
