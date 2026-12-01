package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidOrderID        = errors.New("invalid order id")
	ErrOrderExists           = errors.New("order already registered")
	ErrOrderNotFound         = errors.New("order not found")
	ErrInvalidLineID         = errors.New("invalid order line id")
	ErrLineExists            = errors.New("order line already registered")
	ErrLineNotFound          = errors.New("order line not found")
	ErrInvalidCarrierID      = errors.New("invalid carrier id")
	ErrInvalidHandoverStatus = errors.New("invalid handover status")
	ErrInvalidWatermark      = errors.New("invalid handover watermark")
	ErrWatermarkBackwards    = errors.New("handover watermark did not advance")
	ErrLineLimit             = errors.New("order line limit reached")
	ErrNoLines               = errors.New("order has no lines")
	ErrNoVerdict             = errors.New("order has no cancel verdict")
	ErrBadSnapshot           = errors.New("malformed eligibility snapshot")
)

// Handover statuses reported by the warehouse and carrier feeds.
const (
	LineNotHanded       = "not_handed"
	LineHandedNotPicked = "handed_not_picked"
	LinePicked          = "picked"
	LineDelivered       = "delivered"
)

// Cancel eligibility results.
const (
	VerdictCancellable = "cancellable"
	VerdictIntercept   = "intercept"
	VerdictReturn      = "return"
)

// Verdict states.
const (
	VerdictStateActive  = "active"
	VerdictStateInvalid = "invalidated"
	VerdictStateExpired = "expired"
)

// EligibilityConfig bounds one eligibility ledger.
type EligibilityConfig struct {
	InterceptWindow   time.Duration
	MaxLinesPerOrder  int
	MaxVerdictHistory int
}

// OrderRecord is the fulfillment-facing view of one paid order.
type OrderRecord struct {
	OrderID    string
	Watermark  int
	LineCount  int
	PaidAt     time.Time
	HasVerdict bool
}

// OrderLine is one fulfillment unit of an order.
type OrderLine struct {
	OrderID    string
	LineID     string
	CarrierID  string
	Status     string
	HandoverAt time.Time
	Watermark  int
}

// Watermark is the handover watermark of one order.
type Watermark struct {
	OrderID     string
	Seq         int
	Previous    int
	AdvancedAt  time.Time
	Invalidated bool
}

// LineVerdict is the eligibility of a single order line.
type LineVerdict struct {
	OrderID        string
	LineID         string
	CarrierID      string
	Result         string
	Watermark      int
	VerdictVersion int
	Valid          bool
}

// OrderVerdict is the single current cancel verdict of an order.
type OrderVerdict struct {
	OrderID          string
	Watermark        int
	VerdictVersion   int
	State            string
	Cancellable      int
	Intercept        int
	Return           int
	WholeCancellable bool
	Lines            []LineVerdict
	CreatedAt        time.Time
	InvalidatedAt    time.Time
}

// FulfillCancelEligibility answers whether paid order lines may be cancelled.
type FulfillCancelEligibility struct {
	cfg EligibilityConfig
}

// NewFulfillCancelEligibility builds an empty eligibility ledger.
func NewFulfillCancelEligibility(cfg EligibilityConfig) *FulfillCancelEligibility {
	return &FulfillCancelEligibility{cfg: cfg}
}

// Config returns the windows and caps the ledger was built with.
func (f *FulfillCancelEligibility) Config() EligibilityConfig {
	return f.cfg
}

// SetNow moves the clock used for the intercept window.
func (f *FulfillCancelEligibility) SetNow(now time.Time) {
}

// RegisterOrder opens a paid order with watermark zero.
func (f *FulfillCancelEligibility) RegisterOrder(orderID string) (OrderRecord, error) {
	return OrderRecord{}, errNotImplemented
}

// RegisterLine adds one fulfillment line to an order.
func (f *FulfillCancelEligibility) RegisterLine(orderID, lineID, carrierID string) (OrderLine, error) {
	return OrderLine{}, errNotImplemented
}

// GetOrder returns one order by id.
func (f *FulfillCancelEligibility) GetOrder(orderID string) (OrderRecord, bool) {
	return OrderRecord{}, false
}

// UpdateHandover records the handover status carried by the fulfillment feed.
func (f *FulfillCancelEligibility) UpdateHandover(orderID, lineID, status string, at time.Time) (OrderLine, error) {
	return OrderLine{}, errNotImplemented
}

// AdvanceWatermark moves the order handover watermark and retires old verdicts.
func (f *FulfillCancelEligibility) AdvanceWatermark(orderID string, seq int) (Watermark, error) {
	return Watermark{}, errNotImplemented
}

// EvaluateLine computes the eligibility of one line at the current watermark.
func (f *FulfillCancelEligibility) EvaluateLine(orderID, lineID string) (LineVerdict, error) {
	return LineVerdict{}, errNotImplemented
}

// EvaluateOrder computes or returns the single verdict of the current watermark.
func (f *FulfillCancelEligibility) EvaluateOrder(orderID string) (OrderVerdict, error) {
	return OrderVerdict{}, errNotImplemented
}

// GetVerdict returns the latest verdict, including invalidated history.
func (f *FulfillCancelEligibility) GetVerdict(orderID string) (OrderVerdict, bool) {
	return OrderVerdict{}, false
}

// ExpireVerdict retires the current verdict without touching fulfillment state.
func (f *FulfillCancelEligibility) ExpireVerdict(orderID string) (OrderVerdict, error) {
	return OrderVerdict{}, errNotImplemented
}

// ListLines lists the order lines in registration order.
func (f *FulfillCancelEligibility) ListLines(orderID string) []OrderLine {
	return nil
}

// VerdictHistory lists verdict versions from oldest to newest.
func (f *FulfillCancelEligibility) VerdictHistory(orderID string) []OrderVerdict {
	return nil
}

// Snapshot serializes orders, lines, watermarks and verdict history.
func (f *FulfillCancelEligibility) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger with a snapshot.
func (f *FulfillCancelEligibility) Restore(data []byte) error {
	return errNotImplemented
}
