package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidUnitID       = errors.New("invalid fulfillment unit id")
	ErrInvalidQuote        = errors.New("invalid carrier quote")
	ErrNoQuotes            = errors.New("no carrier quotes supplied")
	ErrQuoteLimit          = errors.New("carrier quote limit reached")
	ErrQuoteExists         = errors.New("carrier quote already collected")
	ErrQuoteExpired        = errors.New("carrier quote expired")
	ErrQuoteNotFound       = errors.New("carrier quote not found")
	ErrQuoteSetMissing     = errors.New("carrier quotes not collected")
	ErrQuoteNotSelected    = errors.New("carrier quote not selected")
	ErrInvalidReply        = errors.New("invalid carrier reply")
	ErrBookingNotFound     = errors.New("carrier booking not found")
	ErrBookingActive       = errors.New("carrier booking already active")
	ErrBookingNotConfirmed = errors.New("carrier booking is not confirmed")
	ErrStaleRequestKey     = errors.New("stale booking request key")
	ErrInvalidReason       = errors.New("invalid booking reason")
	ErrStateConflict       = errors.New("booking state conflict")
)

// Booking states of one fulfillment unit.
const (
	StateQuoting          = "quoting"
	StateSelected         = "selected"
	StateBookingRequested = "booking_requested"
	StateConfirmed        = "confirmed"
	StateRejected         = "rejected"
	StatePendingReconcile = "pending_reconcile"
	StateLabeled          = "labeled"
	StateCancelled        = "cancelled"
)

// BookingConfig carries the quote and retry budgets.
type BookingConfig struct {
	MaxQuotes   int
	MaxAttempts int
}

// Quote is one carrier quotation for a fulfillment unit.
type Quote struct {
	QuoteID      string
	Carrier      string
	TransitHours int
	PriceCents   int64
	ExpiresAt    time.Time
}

// QuoteSet is the quotation group collected for one unit.
type QuoteSet struct {
	UnitID          string
	Quotes          []Quote
	SelectedQuoteID string
	CollectedAt     time.Time
}

// CarrierReply is the asynchronous answer of the carrier.
type CarrierReply struct {
	Received       bool
	ConfirmationID string
	Rejected       bool
	Reason         string
}

// Booking is one carrier booking request and its reconciliation state.
type Booking struct {
	UnitID         string
	RequestKey     string
	State          string
	QuoteID        string
	ConfirmationID string
	Reason         string
	Attempts       int
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Label is the shipping label issued after booking confirmation.
type Label struct {
	LabelID    string
	UnitID     string
	RequestKey string
	IssuedAt   time.Time
}

// OrphanConfirmation is a late carrier answer for an obsolete request key.
type OrphanConfirmation struct {
	UnitID         string
	RequestKey     string
	ConfirmationID string
	At             time.Time
}

// FulfillCarrierBooking selects a quote, books the carrier and issues labels.
type FulfillCarrierBooking struct {
	cfg BookingConfig
}

// NewFulfillCarrierBooking builds an empty booking coordinator.
func NewFulfillCarrierBooking(cfg BookingConfig) *FulfillCarrierBooking {
	return &FulfillCarrierBooking{cfg: cfg}
}

// Config returns the booking budgets.
func (b *FulfillCarrierBooking) Config() BookingConfig {
	return b.cfg
}

// SetNow moves the coordinator clock used for quote expiry checks.
func (b *FulfillCarrierBooking) SetNow(now time.Time) {
}

// CollectQuotes stores the carrier quotations of one unit.
func (b *FulfillCarrierBooking) CollectQuotes(unitID string, quotes []Quote) (QuoteSet, error) {
	return QuoteSet{}, errNotImplemented
}

// SelectQuote chooses one collected quote for the unit.
func (b *FulfillCarrierBooking) SelectQuote(unitID, quoteID string) (QuoteSet, error) {
	return QuoteSet{}, errNotImplemented
}

// SubmitBooking books the carrier, reusing the request key on retries.
func (b *FulfillCarrierBooking) SubmitBooking(unitID string, reply CarrierReply) (Booking, error) {
	return Booking{}, errNotImplemented
}

// Reconcile converges a timed-out booking with the carrier answer.
func (b *FulfillCarrierBooking) Reconcile(unitID, requestKey string, reply CarrierReply) (Booking, error) {
	return Booking{}, errNotImplemented
}

// IssueLabel issues the label of a confirmed booking.
func (b *FulfillCarrierBooking) IssueLabel(unitID string) (Label, error) {
	return Label{}, errNotImplemented
}

// CancelBooking voids the current booking of a unit.
func (b *FulfillCarrierBooking) CancelBooking(unitID, reason string) (Booking, error) {
	return Booking{}, errNotImplemented
}

// Rebook voids the old booking and books a new request key.
func (b *FulfillCarrierBooking) Rebook(unitID, quoteID string, reply CarrierReply) (Booking, error) {
	return Booking{}, errNotImplemented
}

// GetBooking returns the current booking of a unit.
func (b *FulfillCarrierBooking) GetBooking(unitID string) (Booking, bool) {
	return Booking{}, false
}

// Orphans returns the late confirmations recorded for obsolete keys.
func (b *FulfillCarrierBooking) Orphans(unitID string) []OrphanConfirmation {
	return nil
}
