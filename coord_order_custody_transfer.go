package task

import (
	"errors"
	"fmt"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidOrder     = errors.New("invalid order")
	ErrOrderExists      = errors.New("order already exists")
	ErrOrderNotFound    = errors.New("order not found")
	ErrInvalidTransfer  = errors.New("invalid custody transfer")
	ErrTransferExists   = errors.New("custody transfer already exists")
	ErrTransferNotFound = errors.New("custody transfer not found")
	ErrTransferState    = errors.New("custody transfer state conflict")
	ErrNotOwner         = errors.New("actor does not own the order")
	ErrNotAcceptor      = errors.New("actor is not the receiving owner")
	ErrOrderFrozen      = errors.New("order is frozen by a custody transfer")
	ErrInflightLimit    = errors.New("inflight operation limit reached")
	ErrTransferLimit    = errors.New("custody transfer limit reached")
	ErrOperationExists  = errors.New("inflight operation already exists")
	ErrOperationState   = errors.New("inflight operation state conflict")
	ErrBadSnapshot      = errors.New("malformed custody snapshot")
)

// Custody transfer states.
const (
	TransferStateDraft      = "draft"
	TransferStatePending    = "pending_acceptance"
	TransferStateInProgress = "in_progress"
	TransferStateEffective  = "effective"
	TransferStateRejected   = "rejected"
	TransferStateWithdrawn  = "withdrawn"
)

// Order custody states.
const (
	OrderStateOwned  = "owned"
	OrderStateFrozen = "frozen"
)

// Inflight operation states and outcomes.
const (
	OperationStateIssued  = "issued"
	OperationStateSettled = "settled"

	OperationOutcomeSucceeded = "succeeded"
	OperationOutcomeFailed    = "failed"
)

// CustodyConfig carries the hard limits of the custody ledger.
type CustodyConfig struct {
	MaxInflightPerOrder  int
	MaxTransfersPerOrder int
}

// TransferSpec is the payload used to propose a custody transfer.
type TransferSpec struct {
	ID        string
	OrderID   string
	FromOwner string
	ToOwner   string
	Reason    string
}

// CustodyTransfer is the handover ticket between two order owners.
type CustodyTransfer struct {
	ID          string
	OrderID     string
	FromOwner   string
	ToOwner     string
	State       string
	Reason      string
	InflightIDs []string
	CreatedAt   time.Time
	SubmittedAt time.Time
	BegunAt     time.Time
	DecidedAt   time.Time
}

// InflightOperation is an operation issued before the handover was frozen.
type InflightOperation struct {
	ID        string
	OrderID   string
	Owner     string
	State     string
	Outcome   string
	IssuedAt  time.Time
	SettledAt time.Time
}

// OrderCustody is the ownership record of one order.
type OrderCustody struct {
	ID            string
	Owner         string
	State         string
	TransferID    string
	HandoverCount int
	LastWriteBy   string
	FrozenAt      time.Time
	UpdatedAt     time.Time
}

// FrozenError reports which transfer froze the order.
type FrozenError struct {
	OrderID    string
	TransferID string
}

// Error renders the frozen order message.
func (e *FrozenError) Error() string {
	return fmt.Sprintf("order %s is frozen by transfer %s", e.OrderID, e.TransferID)
}

// Unwrap exposes the sentinel for errors.Is.
func (e *FrozenError) Unwrap() error { return ErrOrderFrozen }

// CoordOrderCustodyTransfer tracks order ownership handovers.
type CoordOrderCustodyTransfer struct {
	cfg CustodyConfig
}

// NewCoordOrderCustodyTransfer builds an empty custody ledger.
func NewCoordOrderCustodyTransfer(cfg CustodyConfig) *CoordOrderCustodyTransfer {
	return &CoordOrderCustodyTransfer{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (g *CoordOrderCustodyTransfer) Config() CustodyConfig {
	return g.cfg
}

// SetNow moves the ledger clock.
func (g *CoordOrderCustodyTransfer) SetNow(now time.Time) {
}

// CreateOrder registers an order under its first owner.
func (g *CoordOrderCustodyTransfer) CreateOrder(orderID, ownerID string) (OrderCustody, error) {
	return OrderCustody{}, errNotImplemented
}

// ProposeTransfer stages a handover without freezing the order.
func (g *CoordOrderCustodyTransfer) ProposeTransfer(spec TransferSpec) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// SubmitTransfer freezes the order and opens the acceptance window.
func (g *CoordOrderCustodyTransfer) SubmitTransfer(transferID string) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// BeginAcceptance marks that the receiving owner started taking over.
func (g *CoordOrderCustodyTransfer) BeginAcceptance(transferID, actor string) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// AcceptTransfer switches ownership to the receiving owner.
func (g *CoordOrderCustodyTransfer) AcceptTransfer(transferID, actor string) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// RejectTransfer returns the frozen order to its original owner.
func (g *CoordOrderCustodyTransfer) RejectTransfer(transferID, actor, reason string) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// WithdrawTransfer cancels a handover before it takes effect.
func (g *CoordOrderCustodyTransfer) WithdrawTransfer(transferID, actor string) (CustodyTransfer, error) {
	return CustodyTransfer{}, errNotImplemented
}

// IssueOperation records a new operation under the current owner.
func (g *CoordOrderCustodyTransfer) IssueOperation(orderID, operationID string) (InflightOperation, error) {
	return InflightOperation{}, errNotImplemented
}

// RecordReceipt settles an inflight operation with its receipt.
func (g *CoordOrderCustodyTransfer) RecordReceipt(orderID, operationID string, succeeded bool) (InflightOperation, error) {
	return InflightOperation{}, errNotImplemented
}

// WriteOrder applies an owner write to the order.
func (g *CoordOrderCustodyTransfer) WriteOrder(orderID, actor, payload string) (OrderCustody, error) {
	return OrderCustody{}, errNotImplemented
}

// TransferState returns a copy of one custody transfer.
func (g *CoordOrderCustodyTransfer) TransferState(transferID string) (CustodyTransfer, bool) {
	return CustodyTransfer{}, false
}

// OrderState returns a copy of one order record.
func (g *CoordOrderCustodyTransfer) OrderState(orderID string) (OrderCustody, bool) {
	return OrderCustody{}, false
}

// ListInflight returns the inflight operations of an order in issue order.
func (g *CoordOrderCustodyTransfer) ListInflight(orderID string) []InflightOperation {
	return nil
}

// ListTransfers returns the transfers proposed for an order in creation order.
func (g *CoordOrderCustodyTransfer) ListTransfers(orderID string) []CustodyTransfer {
	return nil
}

// Snapshot serialises the whole custody ledger.
func (g *CoordOrderCustodyTransfer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (g *CoordOrderCustodyTransfer) Restore(data []byte) error {
	return errNotImplemented
}
