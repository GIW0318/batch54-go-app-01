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

const snapshotVersion = 1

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

// snapshotEnvelope is the atomic export/import shape of the whole ledger.
type snapshotEnvelope struct {
	Version   int           `json:"version"`
	Preorders []Preorder    `json:"preorders"`
	Orders    []FormalOrder `json:"orders"`
}

// CommercePreorderDeposit owns preorder deposits, balances and dispositions.
//
// Every lifecycle transition (deposit, balance payment plus order creation,
// cancellation, overdue settlement and deposit disposition) runs inside the
// same mutex critical section. In particular the balance debit, the paid
// state, the applied deposit disposition and the formal order are published as
// one commit point, so an observer can never see a deducted balance without
// a formal order.
type CommercePreorderDeposit struct {
	mu        sync.Mutex
	cfg       PreorderConfig
	now       time.Time
	preorders map[string]*Preorder
	orders    map[string]FormalOrder
}

// NewCommercePreorderDeposit builds an empty preorder ledger.
func NewCommercePreorderDeposit(cfg PreorderConfig) *CommercePreorderDeposit {
	return &CommercePreorderDeposit{
		cfg:       cfg,
		now:       time.Now(),
		preorders: make(map[string]*Preorder),
		orders:    make(map[string]FormalOrder),
	}
}

// Config returns the limits the ledger was built with.
func (c *CommercePreorderDeposit) Config() PreorderConfig {
	return c.cfg
}

// SetNow moves the ledger clock.
func (c *CommercePreorderDeposit) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// CreatePreorder registers a preorder awaiting its deposit.
func (c *CommercePreorderDeposit) CreatePreorder(spec PreorderSpec) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(spec.ID) || isBlank(spec.UserID) ||
		spec.DepositAmount <= 0 || spec.BalanceAmount <= 0 {
		return Preorder{}, ErrInvalidPreorder
	}
	if _, exists := c.preorders[spec.ID]; exists {
		return Preorder{}, ErrPreorderExists
	}
	userPreorders := 0
	for _, existing := range c.preorders {
		if existing.UserID == spec.UserID {
			userPreorders++
		}
	}
	if userPreorders >= c.cfg.MaxPerUser {
		return Preorder{}, ErrUserPreorderLimit
	}

	preorder := &Preorder{
		ID:            spec.ID,
		UserID:        spec.UserID,
		ProductID:     spec.ProductID,
		State:         PreorderStateAwaitingDeposit,
		DepositAmount: spec.DepositAmount,
		BalanceAmount: spec.BalanceAmount,
		Disposition:   DispositionNone,
	}
	c.preorders[spec.ID] = preorder
	return *preorder, nil
}

// PayDeposit records the deposit and opens the balance window.
func (c *CommercePreorderDeposit) PayDeposit(preorderID string, amount int64) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, ErrPreorderNotFound
	}
	if preorder.State != PreorderStateAwaitingDeposit {
		return Preorder{}, ErrStateConflict
	}
	if amount != preorder.DepositAmount {
		return Preorder{}, ErrAmountMismatch
	}

	now := c.now
	preorder.State = PreorderStateBalanceDue
	preorder.DepositPaidAt = now
	preorder.ExpiresAt = now.Add(c.cfg.BalanceWindow)
	return *preorder, nil
}

// BalanceDue returns the balance still owed on one preorder. The balance is
// independent of the deposit and is never offset against it.
func (c *CommercePreorderDeposit) BalanceDue(preorderID string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return 0, ErrPreorderNotFound
	}
	if preorder.State != PreorderStateBalanceDue {
		return 0, ErrBalanceNotDue
	}
	return preorder.BalanceAmount, nil
}

// PayBalance settles the balance and creates the formal order in one commit
// point.
func (c *CommercePreorderDeposit) PayBalance(preorderID string, amount int64) (BalanceSettlement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return BalanceSettlement{}, ErrPreorderNotFound
	}
	if preorder.State != PreorderStateBalanceDue {
		return BalanceSettlement{}, ErrStateConflict
	}
	now := c.now
	// The window is inclusive of the deadline for overdue settlement but
	// payment must happen strictly before the deadline.
	if !now.Before(preorder.ExpiresAt) {
		return BalanceSettlement{}, ErrWindowClosed
	}
	if amount != preorder.BalanceAmount {
		preorder.BalanceAttempts++
		if preorder.BalanceAttempts >= c.cfg.MaxBalanceRetries {
			return BalanceSettlement{}, ErrBalanceRetryLimit
		}
		return BalanceSettlement{}, ErrAmountMismatch
	}
	// Hard retry cap: once reached, even a correct amount is rejected and
	// the preorder stays balance_due until overdue settlement.
	if preorder.BalanceAttempts >= c.cfg.MaxBalanceRetries {
		return BalanceSettlement{}, ErrBalanceRetryLimit
	}

	orderID := formalOrderID(preorder.ID)
	order := FormalOrder{
		OrderID:    orderID,
		PreorderID: preorder.ID,
		UserID:     preorder.UserID,
		ProductID:  preorder.ProductID,
		Amount:     preorder.BalanceAmount,
		CreatedAt:  now,
	}

	// Single commit point: the formal order is stored and the preorder flips
	// to paid with its deposit disposition in the same locked section.
	c.orders[orderID] = order
	preorder.State = PreorderStatePaid
	preorder.BalancePaidAt = now
	preorder.OrderID = orderID
	preorder.Disposition = DispositionApplied
	preorder.DispositionAmount = preorder.DepositAmount
	preorder.DispositionAt = now

	return BalanceSettlement{Preorder: *preorder, Order: order}, nil
}

// CancelPreorder cancels a preorder inside its balance window.
func (c *CommercePreorderDeposit) CancelPreorder(preorderID, reason string) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, ErrPreorderNotFound
	}
	if preorder.State != PreorderStateBalanceDue {
		return Preorder{}, ErrStateConflict
	}
	if !c.now.Before(preorder.ExpiresAt) {
		return Preorder{}, ErrWindowClosed
	}

	preorder.State = PreorderStateCanceled
	preorder.CanceledAt = c.now
	preorder.CancelReason = reason
	return *preorder, nil
}

// SettleOverdue forfeits the deposit once the balance window has closed.
func (c *CommercePreorderDeposit) SettleOverdue(preorderID string) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, ErrPreorderNotFound
	}
	if preorder.State != PreorderStateBalanceDue {
		return Preorder{}, ErrStateConflict
	}
	if c.now.Before(preorder.ExpiresAt) {
		return Preorder{}, ErrWindowOpen
	}

	markForfeitedLocked(preorder, c.now)
	return *preorder, nil
}

// DepositDisposition returns the deposit disposition of one preorder.
func (c *CommercePreorderDeposit) DepositDisposition(preorderID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return "", ErrPreorderNotFound
	}
	return preorder.Disposition, nil
}

// ForfeitDeposit forfeits the deposit exactly once, from a balance-due or a
// canceled-but-undisposed preorder.
func (c *CommercePreorderDeposit) ForfeitDeposit(preorderID string) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, ErrPreorderNotFound
	}
	// A paid preorder already has its deposit applied to the order and must
	// never be forfeited.
	if preorder.State == PreorderStatePaid {
		return Preorder{}, ErrStateConflict
	}
	// The disposition is a single write-once record.
	if preorder.Disposition != DispositionNone {
		return Preorder{}, ErrDispositionDone
	}
	if preorder.State != PreorderStateBalanceDue && preorder.State != PreorderStateCanceled {
		return Preorder{}, ErrStateConflict
	}

	markForfeitedLocked(preorder, c.now)
	return *preorder, nil
}

// RefundDeposit refunds the deposit of a canceled, undisposed preorder once.
func (c *CommercePreorderDeposit) RefundDeposit(preorderID string) (Preorder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, ErrPreorderNotFound
	}
	// Refund is only reachable after a successful cancellation. A paid
	// preorder never reaches refund: its deposit is applied to the order.
	if preorder.State != PreorderStateCanceled {
		return Preorder{}, ErrStateConflict
	}
	if preorder.Disposition != DispositionNone {
		return Preorder{}, ErrDispositionDone
	}

	now := c.now
	preorder.Disposition = DispositionRefunded
	preorder.DispositionAmount = preorder.DepositAmount
	preorder.DispositionAt = now
	return *preorder, nil
}

// ConvertToOrder returns the formal order of a paid preorder. Repeated calls
// return the same order.
func (c *CommercePreorderDeposit) ConvertToOrder(preorderID string) (FormalOrder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return FormalOrder{}, ErrPreorderNotFound
	}
	switch preorder.State {
	case PreorderStatePaid:
		order, ok := c.orders[preorder.OrderID]
		if !ok {
			return FormalOrder{}, ErrStateConflict
		}
		return order, nil
	case PreorderStateBalanceDue, PreorderStateAwaitingDeposit:
		return FormalOrder{}, ErrOrderNotReady
	default: // canceled or forfeited
		return FormalOrder{}, ErrStateConflict
	}
}

// PreorderState returns a copy of one preorder.
func (c *CommercePreorderDeposit) PreorderState(preorderID string) (Preorder, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	preorder, ok := c.preorders[preorderID]
	if !ok {
		return Preorder{}, false
	}
	return *preorder, true
}

// Snapshot serialises preorders and formal orders as one atomic payload.
func (c *CommercePreorderDeposit) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := snapshotEnvelope{
		Version:   snapshotVersion,
		Preorders: make([]Preorder, 0, len(c.preorders)),
		Orders:    make([]FormalOrder, 0, len(c.orders)),
	}
	for _, preorder := range c.preorders {
		snapshot.Preorders = append(snapshot.Preorders, *preorder)
	}
	for _, order := range c.orders {
		snapshot.Orders = append(snapshot.Orders, order)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the ledger content with a snapshot payload. The payload is
// fully decoded and validated before any live state is touched, so a damaged
// snapshot leaves the existing ledger unchanged.
func (c *CommercePreorderDeposit) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	preorders := make(map[string]*Preorder, len(snapshot.Preorders))
	for i := range snapshot.Preorders {
		preorder := snapshot.Preorders[i]
		preorders[preorder.ID] = &preorder
	}
	orders := make(map[string]FormalOrder, len(snapshot.Orders))
	for _, order := range snapshot.Orders {
		orders[order.OrderID] = order
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.preorders = preorders
	c.orders = orders
	return nil
}

func markForfeitedLocked(preorder *Preorder, now time.Time) {
	preorder.State = PreorderStateForfeited
	preorder.Disposition = DispositionForfeited
	preorder.DispositionAmount = preorder.DepositAmount
	preorder.DispositionAt = now
}

func formalOrderID(preorderID string) string {
	return "ORD-" + preorderID
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validateSnapshot(snapshot *snapshotEnvelope) error {
	preorderByID := make(map[string]Preorder, len(snapshot.Preorders))
	for _, preorder := range snapshot.Preorders {
		if preorder.ID == "" {
			return fmt.Errorf("%w: preorder with empty id", ErrBadSnapshot)
		}
		if _, duplicate := preorderByID[preorder.ID]; duplicate {
			return fmt.Errorf("%w: duplicate preorder %q", ErrBadSnapshot, preorder.ID)
		}
		switch preorder.State {
		case PreorderStateAwaitingDeposit, PreorderStateBalanceDue,
			PreorderStatePaid, PreorderStateCanceled, PreorderStateForfeited:
		default:
			return fmt.Errorf("%w: unknown preorder state %q", ErrBadSnapshot, preorder.State)
		}
		switch preorder.Disposition {
		case DispositionNone, DispositionApplied, DispositionRefunded, DispositionForfeited:
		default:
			return fmt.Errorf("%w: unknown disposition %q", ErrBadSnapshot, preorder.Disposition)
		}
		preorderByID[preorder.ID] = preorder
	}

	orderByID := make(map[string]FormalOrder, len(snapshot.Orders))
	for _, order := range snapshot.Orders {
		if order.OrderID == "" || order.PreorderID == "" {
			return fmt.Errorf("%w: formal order missing identifiers", ErrBadSnapshot)
		}
		if _, duplicate := orderByID[order.OrderID]; duplicate {
			return fmt.Errorf("%w: duplicate order %q", ErrBadSnapshot, order.OrderID)
		}
		preorder, ok := preorderByID[order.PreorderID]
		if !ok {
			return fmt.Errorf("%w: order %q references missing preorder %q", ErrBadSnapshot, order.OrderID, order.PreorderID)
		}
		if preorder.OrderID != order.OrderID {
			return fmt.Errorf("%w: order %q does not match preorder %q order id %q", ErrBadSnapshot, order.OrderID, preorder.ID, preorder.OrderID)
		}
		orderByID[order.OrderID] = order
	}

	for _, preorder := range snapshot.Preorders {
		if preorder.OrderID == "" {
			if preorder.State == PreorderStatePaid {
				return fmt.Errorf("%w: paid preorder %q without order id", ErrBadSnapshot, preorder.ID)
			}
			continue
		}
		order, ok := orderByID[preorder.OrderID]
		if !ok {
			return fmt.Errorf("%w: preorder %q references missing order %q", ErrBadSnapshot, preorder.ID, preorder.OrderID)
		}
		if order.PreorderID != preorder.ID {
			return fmt.Errorf("%w: order %q belongs to another preorder", ErrBadSnapshot, preorder.OrderID)
		}
	}
	return nil
}
