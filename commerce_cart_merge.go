package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidCartID        = errors.New("invalid cart id")
	ErrCartExists           = errors.New("cart already exists")
	ErrCartNotFound         = errors.New("cart not found")
	ErrInvalidOwner         = errors.New("invalid cart owner")
	ErrCartStateConflict    = errors.New("cart state conflict")
	ErrInvalidLine          = errors.New("invalid cart line")
	ErrInvalidQuantity      = errors.New("invalid line quantity")
	ErrInvalidPrice         = errors.New("invalid price snapshot")
	ErrLineCap              = errors.New("cart line limit reached")
	ErrLineNotFound         = errors.New("cart line not found")
	ErrPendingLimit         = errors.New("pending line limit reached")
	ErrMergeArgumentInvalid = errors.New("merge arguments invalid")
	ErrBadSnapshot          = errors.New("malformed cart snapshot")
)

// Cart owners.
const (
	CartOwnerAnonymous = "anonymous"
	CartOwnerAccount   = "account"
)

// Cart states.
const (
	CartStateAnonymous = "anonymous"
	CartStateAccount   = "account"
	CartStateMerging   = "merging"
	CartStateMerged    = "merged"
)

// Cart line states.
const (
	LineStateActive  = "active"
	LineStateInvalid = "invalid"
)

// Pending line reasons.
const (
	PendingReasonInvalidLine = "invalid_line"
	PendingReasonQuantityCap = "quantity_cap"
	PendingReasonRowCap      = "row_cap"
)

// CartConfig carries the hard limits of the merge service.
type CartConfig struct {
	MaxLinesPerCart    int
	MaxQuantityPerLine int
	MaxPendingLines    int
}

// PriceSnapshot is the immutable price of one cart line.
type PriceSnapshot struct {
	Version     string
	AmountCents int64
	Currency    string
}

// CartLine is one line of a cart.
type CartLine struct {
	SKU        string
	Quantity   int
	Price      PriceSnapshot
	State      string
	SourceCart string
}

// Cart is one anonymous or account cart.
type Cart struct {
	CartID string
	Owner  string
	State  string
	Lines  []CartLine
}

// PendingLine is one line that could not enter the account cart.
type PendingLine struct {
	SKU          string
	Quantity     int
	Price        PriceSnapshot
	Reason       string
	SourceCartID string
}

// MergeResult is the outcome of one anonymous-to-account merge.
type MergeResult struct {
	AnonymousCartID string
	AccountCartID   string
	Lines           []CartLine
	Pending         []PendingLine
	RowCount        int
	TotalCents      int64
	Duplicate       bool
}

// CartStats summarises one cart.
type CartStats struct {
	RowCount      int
	PendingCount  int
	TotalQuantity int
	TotalCents    int64
}

// CommerceCartMerge owns carts, their lines and merge results.
type CommerceCartMerge struct {
	cfg CartConfig
}

// NewCommerceCartMerge builds an empty merge service with the given limits.
func NewCommerceCartMerge(cfg CartConfig) *CommerceCartMerge {
	return &CommerceCartMerge{cfg: cfg}
}

// Config returns the limits the service was built with.
func (m *CommerceCartMerge) Config() CartConfig {
	return m.cfg
}

// CreateCart creates one anonymous or account cart.
func (m *CommerceCartMerge) CreateCart(cartID, owner string) (Cart, error) {
	return Cart{}, errNotImplemented
}

// PutLine adds or replaces one line identified by SKU and price version.
func (m *CommerceCartMerge) PutLine(cartID, sku string, quantity int, price PriceSnapshot) (Cart, error) {
	return Cart{}, errNotImplemented
}

// MarkLineInvalid flags one line as no longer purchasable.
func (m *CommerceCartMerge) MarkLineInvalid(cartID, sku, priceVersion string) (Cart, error) {
	return Cart{}, errNotImplemented
}

// RemoveLine removes one active line from a cart.
func (m *CommerceCartMerge) RemoveLine(cartID, sku, priceVersion string) (Cart, error) {
	return Cart{}, errNotImplemented
}

// Cart returns a snapshot copy of one cart.
func (m *CommerceCartMerge) Cart(cartID string) (Cart, bool) {
	return Cart{}, false
}

// MergeAnonymous merges one anonymous cart into one account cart.
func (m *CommerceCartMerge) MergeAnonymous(anonymousCartID, accountCartID string) (MergeResult, error) {
	return MergeResult{}, errNotImplemented
}

// MergeResultFor returns the stored result of a previous merge.
func (m *CommerceCartMerge) MergeResultFor(anonymousCartID, accountCartID string) (MergeResult, bool) {
	return MergeResult{}, false
}

// PendingLines returns the pending lines of one account cart.
func (m *CommerceCartMerge) PendingLines(accountCartID string) ([]PendingLine, error) {
	return nil, errNotImplemented
}

// ConfirmPending moves part of one pending line into the account cart.
func (m *CommerceCartMerge) ConfirmPending(accountCartID, sku, priceVersion string, quantity int) (Cart, error) {
	return Cart{}, errNotImplemented
}

// Stats summarises the lines and pending rows of one cart.
func (m *CommerceCartMerge) Stats(cartID string) (CartStats, error) {
	return CartStats{}, errNotImplemented
}

// Snapshot serialises carts, pending lines and merge results.
func (m *CommerceCartMerge) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the service content with a snapshot payload.
func (m *CommerceCartMerge) Restore(data []byte) error {
	return errNotImplemented
}
