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
	mu           sync.Mutex
	cfg          CustodyConfig
	now          time.Time
	orders       map[string]*OrderCustody
	orderIDs     []string
	transfers    map[string]*CustodyTransfer
	transferIDs  []string
	operations   map[string]*InflightOperation
	operationIDs []string
}

// NewCoordOrderCustodyTransfer builds an empty custody ledger.
func NewCoordOrderCustodyTransfer(cfg CustodyConfig) *CoordOrderCustodyTransfer {
	return &CoordOrderCustodyTransfer{
		cfg:        cfg,
		orders:     make(map[string]*OrderCustody),
		transfers:  make(map[string]*CustodyTransfer),
		operations: make(map[string]*InflightOperation),
	}
}

// Config returns the limits the ledger was built with.
func (g *CoordOrderCustodyTransfer) Config() CustodyConfig {
	return g.cfg
}

// SetNow moves the ledger clock.
func (g *CoordOrderCustodyTransfer) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// CreateOrder registers an order under its first owner.
func (g *CoordOrderCustodyTransfer) CreateOrder(orderID, ownerID string) (OrderCustody, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if strings.TrimSpace(orderID) == "" || strings.TrimSpace(ownerID) == "" {
		return OrderCustody{}, ErrInvalidOrder
	}
	if _, ok := g.orders[orderID]; ok {
		return OrderCustody{}, ErrOrderExists
	}

	order := &OrderCustody{
		ID:        orderID,
		Owner:     ownerID,
		State:     OrderStateOwned,
		UpdatedAt: g.now,
	}
	g.orders[orderID] = order
	g.orderIDs = append(g.orderIDs, orderID)
	return *order, nil
}

// ProposeTransfer stages a handover without freezing the order.
func (g *CoordOrderCustodyTransfer) ProposeTransfer(spec TransferSpec) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if !nonBlank(spec.ID, spec.OrderID, spec.FromOwner, spec.ToOwner) || spec.FromOwner == spec.ToOwner {
		return CustodyTransfer{}, ErrInvalidTransfer
	}
	if _, ok := g.transfers[spec.ID]; ok {
		return CustodyTransfer{}, ErrTransferExists
	}

	order, ok := g.orders[spec.OrderID]
	if !ok {
		return CustodyTransfer{}, ErrOrderNotFound
	}
	if order.Owner != spec.FromOwner {
		return CustodyTransfer{}, ErrNotOwner
	}
	if g.cfg.MaxTransfersPerOrder <= 0 || g.transferCountLocked(spec.OrderID) >= g.cfg.MaxTransfersPerOrder {
		return CustodyTransfer{}, ErrTransferLimit
	}

	transfer := &CustodyTransfer{
		ID:        spec.ID,
		OrderID:   spec.OrderID,
		FromOwner: spec.FromOwner,
		ToOwner:   spec.ToOwner,
		State:     TransferStateDraft,
		Reason:    spec.Reason,
		CreatedAt: g.now,
	}
	g.transfers[transfer.ID] = transfer
	g.transferIDs = append(g.transferIDs, transfer.ID)
	return cloneTransfer(transfer), nil
}

// SubmitTransfer freezes the order and opens the acceptance window.
func (g *CoordOrderCustodyTransfer) SubmitTransfer(transferID string) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, ErrTransferNotFound
	}
	if transfer.State != TransferStateDraft {
		return CustodyTransfer{}, ErrTransferState
	}

	order, ok := g.orders[transfer.OrderID]
	if !ok {
		return CustodyTransfer{}, ErrOrderNotFound
	}
	if order.Owner != transfer.FromOwner {
		return CustodyTransfer{}, ErrNotOwner
	}
	if order.State != OrderStateOwned || order.TransferID != "" {
		return CustodyTransfer{}, ErrTransferState
	}

	inflightIDs := make([]string, 0)
	for _, operationID := range g.operationIDs {
		operation := g.operations[operationID]
		if operation.OrderID == transfer.OrderID && operation.State == OperationStateIssued {
			inflightIDs = append(inflightIDs, operation.ID)
		}
	}

	transfer.State = TransferStatePending
	transfer.SubmittedAt = g.now
	transfer.InflightIDs = inflightIDs
	order.State = OrderStateFrozen
	order.TransferID = transfer.ID
	order.FrozenAt = g.now
	order.UpdatedAt = g.now
	return cloneTransfer(transfer), nil
}

// BeginAcceptance marks that the receiving owner started taking over.
func (g *CoordOrderCustodyTransfer) BeginAcceptance(transferID, actor string) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, ErrTransferNotFound
	}
	if actor != transfer.ToOwner {
		return CustodyTransfer{}, ErrNotAcceptor
	}
	if transfer.State != TransferStatePending {
		return CustodyTransfer{}, ErrTransferState
	}
	order, ok := g.orders[transfer.OrderID]
	if !ok || order.Owner != transfer.FromOwner || order.State != OrderStateFrozen || order.TransferID != transfer.ID {
		return CustodyTransfer{}, ErrTransferState
	}

	transfer.State = TransferStateInProgress
	transfer.BegunAt = g.now
	return cloneTransfer(transfer), nil
}

// AcceptTransfer switches ownership to the receiving owner.
func (g *CoordOrderCustodyTransfer) AcceptTransfer(transferID, actor string) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, ErrTransferNotFound
	}
	if actor != transfer.ToOwner {
		return CustodyTransfer{}, ErrNotAcceptor
	}
	if transfer.State != TransferStateInProgress {
		return CustodyTransfer{}, ErrTransferState
	}
	order, ok := g.orders[transfer.OrderID]
	if !ok || order.Owner != transfer.FromOwner || order.State != OrderStateFrozen || order.TransferID != transfer.ID {
		return CustodyTransfer{}, ErrTransferState
	}

	transfer.State = TransferStateEffective
	transfer.DecidedAt = g.now
	order.Owner = transfer.ToOwner
	order.State = OrderStateOwned
	order.TransferID = ""
	order.FrozenAt = time.Time{}
	order.HandoverCount++
	order.UpdatedAt = g.now
	return cloneTransfer(transfer), nil
}

// RejectTransfer returns the frozen order to its original owner.
func (g *CoordOrderCustodyTransfer) RejectTransfer(transferID, actor, reason string) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, ErrTransferNotFound
	}
	if actor != transfer.ToOwner {
		return CustodyTransfer{}, ErrNotAcceptor
	}
	if transfer.State != TransferStatePending && transfer.State != TransferStateInProgress {
		return CustodyTransfer{}, ErrTransferState
	}
	order, ok := g.orders[transfer.OrderID]
	if !ok || order.Owner != transfer.FromOwner || order.State != OrderStateFrozen || order.TransferID != transfer.ID {
		return CustodyTransfer{}, ErrTransferState
	}

	transfer.State = TransferStateRejected
	transfer.Reason = reason
	transfer.DecidedAt = g.now
	restoreOrderOwner(order, transfer, g.now)
	return cloneTransfer(transfer), nil
}

// WithdrawTransfer cancels a handover before it takes effect.
func (g *CoordOrderCustodyTransfer) WithdrawTransfer(transferID, actor string) (CustodyTransfer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, ErrTransferNotFound
	}
	if actor != transfer.FromOwner {
		return CustodyTransfer{}, ErrNotOwner
	}
	if transfer.State != TransferStateDraft && transfer.State != TransferStatePending && transfer.State != TransferStateInProgress {
		return CustodyTransfer{}, ErrTransferState
	}
	order, ok := g.orders[transfer.OrderID]
	if !ok || order.Owner != transfer.FromOwner {
		return CustodyTransfer{}, ErrTransferState
	}
	if transfer.State == TransferStateDraft {
		if order.TransferID != "" {
			return CustodyTransfer{}, ErrTransferState
		}
	} else if order.State != OrderStateFrozen || order.TransferID != transfer.ID {
		return CustodyTransfer{}, ErrTransferState
	}

	transfer.State = TransferStateWithdrawn
	transfer.DecidedAt = g.now
	restoreOrderOwner(order, transfer, g.now)
	return cloneTransfer(transfer), nil
}

// IssueOperation records a new operation under the current owner.
func (g *CoordOrderCustodyTransfer) IssueOperation(orderID, operationID string) (InflightOperation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if strings.TrimSpace(orderID) == "" {
		return InflightOperation{}, ErrInvalidOrder
	}
	if strings.TrimSpace(operationID) == "" {
		return InflightOperation{}, ErrOperationState
	}
	order, ok := g.orders[orderID]
	if !ok {
		return InflightOperation{}, ErrOrderNotFound
	}
	if order.State == OrderStateFrozen {
		return InflightOperation{}, frozenOrderError(order)
	}
	if _, ok := g.operations[operationID]; ok {
		return InflightOperation{}, ErrOperationExists
	}
	if g.cfg.MaxInflightPerOrder <= 0 || g.inflightCountLocked(orderID) >= g.cfg.MaxInflightPerOrder {
		return InflightOperation{}, ErrInflightLimit
	}

	operation := &InflightOperation{
		ID:       operationID,
		OrderID:  orderID,
		Owner:    order.Owner,
		State:    OperationStateIssued,
		IssuedAt: g.now,
	}
	g.operations[operation.ID] = operation
	g.operationIDs = append(g.operationIDs, operation.ID)
	return *operation, nil
}

// RecordReceipt settles an inflight operation with its receipt.
func (g *CoordOrderCustodyTransfer) RecordReceipt(orderID, operationID string, succeeded bool) (InflightOperation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if strings.TrimSpace(orderID) == "" {
		return InflightOperation{}, ErrInvalidOrder
	}
	if _, ok := g.orders[orderID]; !ok {
		return InflightOperation{}, ErrOrderNotFound
	}
	operation, ok := g.operations[operationID]
	if !ok || operation.OrderID != orderID || operation.State != OperationStateIssued {
		return InflightOperation{}, ErrOperationState
	}

	operation.State = OperationStateSettled
	if succeeded {
		operation.Outcome = OperationOutcomeSucceeded
	} else {
		operation.Outcome = OperationOutcomeFailed
	}
	operation.SettledAt = g.now
	return *operation, nil
}

// WriteOrder applies an owner write to the order.
func (g *CoordOrderCustodyTransfer) WriteOrder(orderID, actor, payload string) (OrderCustody, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	order, ok := g.orders[orderID]
	if !ok {
		return OrderCustody{}, ErrOrderNotFound
	}
	if order.State == OrderStateFrozen {
		return OrderCustody{}, frozenOrderError(order)
	}
	if actor != order.Owner {
		return OrderCustody{}, ErrNotOwner
	}

	order.LastWriteBy = actor
	order.UpdatedAt = g.now
	return *order, nil
}

// TransferState returns a copy of one custody transfer.
func (g *CoordOrderCustodyTransfer) TransferState(transferID string) (CustodyTransfer, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	transfer, ok := g.transfers[transferID]
	if !ok {
		return CustodyTransfer{}, false
	}
	return cloneTransfer(transfer), true
}

// OrderState returns a copy of one order record.
func (g *CoordOrderCustodyTransfer) OrderState(orderID string) (OrderCustody, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	order, ok := g.orders[orderID]
	if !ok {
		return OrderCustody{}, false
	}
	return *order, true
}

// ListInflight returns the inflight operations of an order in issue order.
func (g *CoordOrderCustodyTransfer) ListInflight(orderID string) []InflightOperation {
	g.mu.Lock()
	defer g.mu.Unlock()

	var result []InflightOperation
	for _, operationID := range g.operationIDs {
		operation := g.operations[operationID]
		if operation.OrderID == orderID {
			result = append(result, *operation)
		}
	}
	return result
}

// ListTransfers returns the transfers proposed for an order in creation order.
func (g *CoordOrderCustodyTransfer) ListTransfers(orderID string) []CustodyTransfer {
	g.mu.Lock()
	defer g.mu.Unlock()

	var result []CustodyTransfer
	for _, transferID := range g.transferIDs {
		transfer := g.transfers[transferID]
		if transfer.OrderID == orderID {
			result = append(result, cloneTransfer(transfer))
		}
	}
	return result
}

// Snapshot serialises the whole custody ledger.
func (g *CoordOrderCustodyTransfer) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := custodySnapshot{
		Orders:     make([]OrderCustody, 0, len(g.orderIDs)),
		Transfers:  make([]CustodyTransfer, 0, len(g.transferIDs)),
		Operations: make([]InflightOperation, 0, len(g.operationIDs)),
	}
	for _, orderID := range g.orderIDs {
		snapshot.Orders = append(snapshot.Orders, *g.orders[orderID])
	}
	for _, transferID := range g.transferIDs {
		snapshot.Transfers = append(snapshot.Transfers, cloneTransfer(g.transfers[transferID]))
	}
	for _, operationID := range g.operationIDs {
		snapshot.Operations = append(snapshot.Operations, *g.operations[operationID])
	}
	return json.Marshal(snapshot)
}

// Restore replaces the ledger content with a snapshot payload.
func (g *CoordOrderCustodyTransfer) Restore(data []byte) error {
	state, err := decodeCustodySnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.orders = state.orders
	g.orderIDs = state.orderIDs
	g.transfers = state.transfers
	g.transferIDs = state.transferIDs
	g.operations = state.operations
	g.operationIDs = state.operationIDs
	return nil
}

type custodySnapshot struct {
	Orders     []OrderCustody      `json:"orders"`
	Transfers  []CustodyTransfer   `json:"transfers"`
	Operations []InflightOperation `json:"operations"`
}

type restoredCustodyState struct {
	orders       map[string]*OrderCustody
	orderIDs     []string
	transfers    map[string]*CustodyTransfer
	transferIDs  []string
	operations   map[string]*InflightOperation
	operationIDs []string
}

func (g *CoordOrderCustodyTransfer) ensureMapsLocked() {
	if g.orders == nil {
		g.orders = make(map[string]*OrderCustody)
	}
	if g.transfers == nil {
		g.transfers = make(map[string]*CustodyTransfer)
	}
	if g.operations == nil {
		g.operations = make(map[string]*InflightOperation)
	}
}

func nonBlank(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func cloneTransfer(transfer *CustodyTransfer) CustodyTransfer {
	clone := *transfer
	if transfer.InflightIDs != nil {
		clone.InflightIDs = append([]string(nil), transfer.InflightIDs...)
	}
	return clone
}

func frozenOrderError(order *OrderCustody) error {
	return &FrozenError{OrderID: order.ID, TransferID: order.TransferID}
}

func restoreOrderOwner(order *OrderCustody, transfer *CustodyTransfer, now time.Time) {
	order.Owner = transfer.FromOwner
	order.State = OrderStateOwned
	order.TransferID = ""
	order.FrozenAt = time.Time{}
	order.UpdatedAt = now
}

func (g *CoordOrderCustodyTransfer) transferCountLocked(orderID string) int {
	count := 0
	for _, transferID := range g.transferIDs {
		if g.transfers[transferID].OrderID == orderID {
			count++
		}
	}
	return count
}

func (g *CoordOrderCustodyTransfer) inflightCountLocked(orderID string) int {
	count := 0
	for _, operationID := range g.operationIDs {
		if g.operations[operationID].OrderID == orderID {
			count++
		}
	}
	return count
}

func validOrderState(state string) bool {
	return state == OrderStateOwned || state == OrderStateFrozen
}

func validTransferState(state string) bool {
	switch state {
	case TransferStateDraft, TransferStatePending, TransferStateInProgress,
		TransferStateEffective, TransferStateRejected, TransferStateWithdrawn:
		return true
	default:
		return false
	}
}

func activeTransferState(state string) bool {
	return state == TransferStatePending || state == TransferStateInProgress
}

func validOperationState(state string) bool {
	return state == OperationStateIssued || state == OperationStateSettled
}

func decodeCustodySnapshot(data []byte) (*restoredCustodyState, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return nil, ErrBadSnapshot
	}
	for _, key := range []string{"orders", "transfers", "operations"} {
		raw, ok := fields[key]
		if !ok || strings.TrimSpace(string(raw)) == "null" {
			return nil, ErrBadSnapshot
		}
	}

	var snapshot custodySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, ErrBadSnapshot
	}

	state := &restoredCustodyState{
		orders:       make(map[string]*OrderCustody, len(snapshot.Orders)),
		orderIDs:     make([]string, 0, len(snapshot.Orders)),
		transfers:    make(map[string]*CustodyTransfer, len(snapshot.Transfers)),
		transferIDs:  make([]string, 0, len(snapshot.Transfers)),
		operations:   make(map[string]*InflightOperation, len(snapshot.Operations)),
		operationIDs: make([]string, 0, len(snapshot.Operations)),
	}

	for _, value := range snapshot.Orders {
		if !nonBlank(value.ID, value.Owner) || !validOrderState(value.State) || value.HandoverCount < 0 {
			return nil, ErrBadSnapshot
		}
		if value.State == OrderStateOwned && value.TransferID != "" {
			return nil, ErrBadSnapshot
		}
		if value.State == OrderStateFrozen && strings.TrimSpace(value.TransferID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.orders[value.ID]; ok {
			return nil, ErrBadSnapshot
		}
		order := value
		state.orders[order.ID] = &order
		state.orderIDs = append(state.orderIDs, order.ID)
	}

	for _, value := range snapshot.Operations {
		if !nonBlank(value.ID, value.OrderID, value.Owner) || !validOperationState(value.State) {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.orders[value.OrderID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.operations[value.ID]; ok {
			return nil, ErrBadSnapshot
		}
		switch value.State {
		case OperationStateIssued:
			if value.Outcome != "" || !value.SettledAt.IsZero() {
				return nil, ErrBadSnapshot
			}
		case OperationStateSettled:
			if value.Outcome != OperationOutcomeSucceeded && value.Outcome != OperationOutcomeFailed {
				return nil, ErrBadSnapshot
			}
		}
		operation := value
		state.operations[operation.ID] = &operation
		state.operationIDs = append(state.operationIDs, operation.ID)
	}

	for _, value := range snapshot.Transfers {
		if !nonBlank(value.ID, value.OrderID, value.FromOwner, value.ToOwner) ||
			value.FromOwner == value.ToOwner || !validTransferState(value.State) {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.orders[value.OrderID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.transfers[value.ID]; ok {
			return nil, ErrBadSnapshot
		}

		order := state.orders[value.OrderID]
		if activeTransferState(value.State) {
			if order.State != OrderStateFrozen || order.TransferID != value.ID || order.Owner != value.FromOwner {
				return nil, ErrBadSnapshot
			}
		} else if order.TransferID == value.ID {
			return nil, ErrBadSnapshot
		}

		seenInflight := make(map[string]bool, len(value.InflightIDs))
		for _, operationID := range value.InflightIDs {
			if strings.TrimSpace(operationID) == "" || seenInflight[operationID] {
				return nil, ErrBadSnapshot
			}
			operation, ok := state.operations[operationID]
			if !ok || operation.OrderID != value.OrderID {
				return nil, ErrBadSnapshot
			}
			seenInflight[operationID] = true
		}

		transfer := value
		transfer.InflightIDs = append([]string(nil), value.InflightIDs...)
		state.transfers[transfer.ID] = &transfer
		state.transferIDs = append(state.transferIDs, transfer.ID)
	}

	for _, order := range state.orders {
		if order.State != OrderStateFrozen {
			continue
		}
		transfer, ok := state.transfers[order.TransferID]
		if !ok || !activeTransferState(transfer.State) || transfer.OrderID != order.ID || transfer.FromOwner != order.Owner {
			return nil, ErrBadSnapshot
		}
	}

	return state, nil
}
