package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPreorder   = errors.New("invalid preorder")
	ErrPreorderExists    = errors.New("preorder already exists")
	ErrPreorderNotFound  = errors.New("preorder not found")
	ErrUserPreorderLimit = errors.New("user preorder limit reached")
	ErrAmountMismatch    = errors.New("amount does not match")
	ErrBalanceNotDue     = errors.New("balance is not due")
	ErrWindowClosed      = errors.New("balance window closed")
	ErrWindowOpen        = errors.New("balance window still open")
	ErrBalanceRetryLimit = errors.New("balance retry limit reached")
	ErrStateConflict     = errors.New("preorder state conflict")
	ErrDispositionDone   = errors.New("deposit already disposed")
	ErrOrderNotReady     = errors.New("formal order not ready")
	ErrBadSnapshot       = errors.New("malformed preorder snapshot")
)

// Preorder lifecycle states.
const (
	PreorderStateAwaitingDeposit = "awaiting_deposit"
	PreorderStateBalanceDue      = "balance_due"
	PreorderStatePaid            = "paid"
	PreorderStateCanceled        = "canceled"
	PreorderStateForfeited       = "forfeited"
)

// Deposit dispositions.
const (
	DispositionNone      = "none"
	DispositionApplied   = "applied"
	DispositionRefunded  = "refunded"
	DispositionForfeited = "forfeited"
)

// PreorderConfig carries the hard limits of the preorder flow.
type PreorderConfig struct {
	MaxPerUser        int
	MaxBalanceRetries int
	BalanceWindow     time.Duration
}

// PreorderSpec is the creation payload of one preorder.
type PreorderSpec struct {
	ID            string
	UserID        string
	ProductID     string
	DepositAmount int64
	BalanceAmount int64
}

// Preorder is the persisted state of one preorder.
type Preorder struct {
	ID                string
	UserID            string
	ProductID         string
	State             string
	DepositAmount     int64
	BalanceAmount     int64
	DepositPaidAt     time.Time
	ExpiresAt         time.Time
	BalanceAttempts   int
	BalancePaidAt     time.Time
	OrderID           string
	Disposition       string
	DispositionAmount int64
	DispositionAt     time.Time
	CanceledAt        time.Time
	CancelReason      string
}

// FormalOrder is the order created when the balance is settled.
type FormalOrder struct {
	OrderID    string
	PreorderID string
	UserID     string
	ProductID  string
	Amount     int64
	CreatedAt  time.Time
}

// BalanceSettlement returns the preorder and the formal order together.
type BalanceSettlement struct {
	Preorder Preorder
	Order    FormalOrder
}

// CommercePreorderDeposit owns preorder deposits, balances and dispositions.
type CommercePreorderDeposit struct {
	cfg PreorderConfig
}

// NewCommercePreorderDeposit builds an empty preorder ledger.
func NewCommercePreorderDeposit(cfg PreorderConfig) *CommercePreorderDeposit {
	return &CommercePreorderDeposit{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (c *CommercePreorderDeposit) Config() PreorderConfig {
	return c.cfg
}

// SetNow moves the ledger clock.
func (c *CommercePreorderDeposit) SetNow(now time.Time) {
}

// CreatePreorder registers a preorder awaiting its deposit.
func (c *CommercePreorderDeposit) CreatePreorder(spec PreorderSpec) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// PayDeposit records the deposit and opens the balance window.
func (c *CommercePreorderDeposit) PayDeposit(preorderID string, amount int64) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// BalanceDue returns the balance still owed on one preorder.
func (c *CommercePreorderDeposit) BalanceDue(preorderID string) (int64, error) {
	return 0, errNotImplemented
}

// PayBalance settles the balance and creates the formal order.
func (c *CommercePreorderDeposit) PayBalance(preorderID string, amount int64) (BalanceSettlement, error) {
	return BalanceSettlement{}, errNotImplemented
}

// CancelPreorder cancels a preorder inside its balance window.
func (c *CommercePreorderDeposit) CancelPreorder(preorderID, reason string) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// SettleOverdue forfeits the deposit after the balance window closes.
func (c *CommercePreorderDeposit) SettleOverdue(preorderID string) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// DepositDisposition returns the deposit disposition of one preorder.
func (c *CommercePreorderDeposit) DepositDisposition(preorderID string) (string, error) {
	return "", errNotImplemented
}

// ForfeitDeposit forfeits the deposit exactly once.
func (c *CommercePreorderDeposit) ForfeitDeposit(preorderID string) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// RefundDeposit refunds the deposit of a canceled preorder exactly once.
func (c *CommercePreorderDeposit) RefundDeposit(preorderID string) (Preorder, error) {
	return Preorder{}, errNotImplemented
}

// ConvertToOrder returns the formal order of a paid preorder.
func (c *CommercePreorderDeposit) ConvertToOrder(preorderID string) (FormalOrder, error) {
	return FormalOrder{}, errNotImplemented
}

// PreorderState returns a copy of one preorder.
func (c *CommercePreorderDeposit) PreorderState(preorderID string) (Preorder, bool) {
	return Preorder{}, false
}

// Snapshot serialises preorders and formal orders.
func (c *CommercePreorderDeposit) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (c *CommercePreorderDeposit) Restore(data []byte) error {
	return errNotImplemented
}
