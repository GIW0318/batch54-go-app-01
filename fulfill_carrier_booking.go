package task

import (
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

// unitState keeps every artifact belonging to one fulfillment unit.
type unitState struct {
	quoteSet *QuoteSet
	booking  *Booking
	label    *Label
	orphans  []OrphanConfirmation
}

// FulfillCarrierBooking selects a quote, books the carrier and issues labels.
type FulfillCarrierBooking struct {
	cfg      BookingConfig
	mu       sync.Mutex
	now      time.Time
	units    map[string]*unitState
	keySeq   uint64
	labelSeq uint64
}

// NewFulfillCarrierBooking builds an empty booking coordinator.
func NewFulfillCarrierBooking(cfg BookingConfig) *FulfillCarrierBooking {
	return &FulfillCarrierBooking{
		cfg:   cfg,
		units: make(map[string]*unitState),
	}
}

// Config returns the booking budgets.
func (b *FulfillCarrierBooking) Config() BookingConfig {
	return b.cfg
}

// SetNow moves the coordinator clock used for quote expiry checks.
func (b *FulfillCarrierBooking) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// CollectQuotes stores the carrier quotations of one unit.
func (b *FulfillCarrierBooking) CollectQuotes(unitID string, quotes []Quote) (QuoteSet, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(unitID) == "" {
		return QuoteSet{}, ErrInvalidUnitID
	}
	if len(quotes) == 0 {
		return QuoteSet{}, ErrNoQuotes
	}

	seen := make(map[string]bool, len(quotes))
	collected := make([]Quote, 0, len(quotes))
	for _, quote := range quotes {
		if strings.TrimSpace(quote.QuoteID) == "" ||
			strings.TrimSpace(quote.Carrier) == "" ||
			quote.TransitHours <= 0 ||
			quote.PriceCents <= 0 ||
			quote.ExpiresAt.IsZero() {
			return QuoteSet{}, ErrInvalidQuote
		}
		if !quote.ExpiresAt.After(b.now) {
			return QuoteSet{}, ErrQuoteExpired
		}
		if seen[quote.QuoteID] {
			return QuoteSet{}, ErrQuoteExists
		}
		seen[quote.QuoteID] = true
		collected = append(collected, quote)
	}

	if b.cfg.MaxQuotes > 0 && len(collected) > b.cfg.MaxQuotes {
		return QuoteSet{}, ErrQuoteLimit
	}

	sort.Slice(collected, func(i, j int) bool {
		return collected[i].QuoteID < collected[j].QuoteID
	})

	set := QuoteSet{
		UnitID:      unitID,
		Quotes:      collected,
		CollectedAt: b.now,
	}
	b.stateFor(unitID).quoteSet = &set
	return set, nil
}

// SelectQuote chooses one collected quote for the unit.
func (b *FulfillCarrierBooking) SelectQuote(unitID, quoteID string) (QuoteSet, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || st.quoteSet == nil {
		return QuoteSet{}, ErrQuoteSetMissing
	}
	quote, ok := findQuote(st.quoteSet.Quotes, quoteID)
	if !ok {
		return QuoteSet{}, ErrQuoteNotFound
	}
	if !quote.ExpiresAt.After(b.now) {
		return QuoteSet{}, ErrQuoteExpired
	}

	st.quoteSet.SelectedQuoteID = quoteID
	return *st.quoteSet, nil
}

// SubmitBooking books the carrier, reusing the request key on retries.
func (b *FulfillCarrierBooking) SubmitBooking(unitID string, reply CarrierReply) (Booking, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st != nil && st.booking != nil {
		return *st.booking, nil
	}
	if st == nil || st.quoteSet == nil || st.quoteSet.SelectedQuoteID == "" {
		return Booking{}, ErrQuoteNotSelected
	}

	booking := b.openBooking(unitID, st.quoteSet.SelectedQuoteID, reply)
	st.booking = booking
	return *booking, nil
}

// Reconcile converges a timed-out booking with the carrier answer.
func (b *FulfillCarrierBooking) Reconcile(unitID, requestKey string, reply CarrierReply) (Booking, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || st.booking == nil {
		return Booking{}, ErrBookingNotFound
	}
	booking := st.booking

	if requestKey != booking.RequestKey {
		st.orphans = append(st.orphans, OrphanConfirmation{
			UnitID:         unitID,
			RequestKey:     requestKey,
			ConfirmationID: reply.ConfirmationID,
			At:             b.now,
		})
		return Booking{}, ErrStaleRequestKey
	}

	if booking.State == StatePendingReconcile {
		switch {
		case reply.Rejected:
			booking.State = StateRejected
			booking.Reason = reply.Reason
			booking.UpdatedAt = b.now
		case reply.Received && reply.ConfirmationID != "":
			booking.State = StateConfirmed
			booking.ConfirmationID = reply.ConfirmationID
			booking.UpdatedAt = b.now
		default:
			// A local timeout is not a carrier answer: keep waiting.
		}
	}
	return *booking, nil
}

// IssueLabel issues the label of a confirmed booking.
func (b *FulfillCarrierBooking) IssueLabel(unitID string) (Label, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || st.booking == nil {
		return Label{}, ErrBookingNotFound
	}
	if st.booking.State != StateConfirmed {
		return Label{}, ErrBookingNotConfirmed
	}
	if st.label != nil {
		return *st.label, nil
	}

	b.labelSeq++
	label := Label{
		LabelID:    fmt.Sprintf("lbl-%08d-%s", b.labelSeq, randomHex(4)),
		UnitID:     unitID,
		RequestKey: st.booking.RequestKey,
		IssuedAt:   b.now,
	}
	st.label = &label
	return label, nil
}

// CancelBooking voids the current booking of a unit.
func (b *FulfillCarrierBooking) CancelBooking(unitID, reason string) (Booking, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(reason) == "" {
		return Booking{}, ErrInvalidReason
	}
	st := b.units[unitID]
	if st == nil || st.booking == nil {
		return Booking{}, ErrBookingNotFound
	}
	booking := st.booking
	if booking.State == StateCancelled {
		return Booking{}, ErrStateConflict
	}

	booking.State = StateCancelled
	booking.Reason = reason
	booking.UpdatedAt = b.now
	return *booking, nil
}

// Rebook voids the old booking and books a new request key.
func (b *FulfillCarrierBooking) Rebook(unitID, quoteID string, reply CarrierReply) (Booking, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || st.quoteSet == nil {
		return Booking{}, ErrQuoteSetMissing
	}
	if st.booking == nil {
		return Booking{}, ErrBookingNotFound
	}
	quote, ok := findQuote(st.quoteSet.Quotes, quoteID)
	if !ok {
		return Booking{}, ErrQuoteNotFound
	}
	if !quote.ExpiresAt.After(b.now) {
		return Booking{}, ErrQuoteExpired
	}

	// Void the obsolete request key: it is replaced before the new one opens,
	// so late answers on it can only land in the orphan ledger.
	newBooking := b.openBooking(unitID, quoteID, reply)
	st.booking = newBooking
	st.label = nil
	st.quoteSet.SelectedQuoteID = quoteID
	return *newBooking, nil
}

// GetBooking returns the current booking of a unit.
func (b *FulfillCarrierBooking) GetBooking(unitID string) (Booking, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || st.booking == nil {
		return Booking{}, false
	}
	return *st.booking, true
}

// Orphans returns the late confirmations recorded for obsolete keys.
func (b *FulfillCarrierBooking) Orphans(unitID string) []OrphanConfirmation {
	b.mu.Lock()
	defer b.mu.Unlock()

	st := b.units[unitID]
	if st == nil || len(st.orphans) == 0 {
		return nil
	}
	orphans := make([]OrphanConfirmation, len(st.orphans))
	copy(orphans, st.orphans)
	return orphans
}

// stateFor returns the per-unit state, creating it on first use.
func (b *FulfillCarrierBooking) stateFor(unitID string) *unitState {
	st := b.units[unitID]
	if st == nil {
		st = &unitState{}
		b.units[unitID] = st
	}
	return st
}

// openBooking builds a booking with a fresh unique request key. Callers hold mu.
func (b *FulfillCarrierBooking) openBooking(unitID, quoteID string, reply CarrierReply) *Booking {
	b.keySeq++
	state := StatePendingReconcile
	confirmationID := ""
	reason := ""
	switch {
	case reply.Rejected:
		state = StateRejected
		reason = reply.Reason
	case reply.Received && reply.ConfirmationID != "":
		state = StateConfirmed
		confirmationID = reply.ConfirmationID
	}
	return &Booking{
		UnitID:         unitID,
		RequestKey:     fmt.Sprintf("bk-%08d-%s", b.keySeq, randomHex(6)),
		State:          state,
		QuoteID:        quoteID,
		ConfirmationID: confirmationID,
		Reason:         reason,
		Attempts:       1,
		CreatedAt:      b.now,
		UpdatedAt:      b.now,
	}
}

// findQuote locates a quote by its id. Callers hold mu.
func findQuote(quotes []Quote, quoteID string) (Quote, bool) {
	for _, quote := range quotes {
		if quote.QuoteID == quoteID {
			return quote, true
		}
	}
	return Quote{}, false
}

// randomHex returns n random bytes encoded as a hex string.
func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := crand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}
