package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidOrderID    = errors.New("invalid order id")
	ErrPlanExists        = errors.New("split plan already exists")
	ErrPlanNotFound      = errors.New("split plan not found")
	ErrPlanFrozen        = errors.New("split plan is frozen")
	ErrPlanNotExecutable = errors.New("split plan is not executable")
	ErrPlanAborted       = errors.New("split plan is aborted")
	ErrUnitLimit         = errors.New("fulfillment unit limit reached")
	ErrUnitNotFound      = errors.New("fulfillment unit not found")
	ErrUnitState         = errors.New("fulfillment unit state conflict")
	ErrUnitConfirmed     = errors.New("fulfillment unit is already confirmed")
	ErrWarehouseUnknown  = errors.New("warehouse is not covered")
	ErrStaleGeneration   = errors.New("receipt generation is stale")
	ErrBadSnapshot       = errors.New("malformed planner snapshot")
)

// Plan lifecycle states.
const (
	PlanStateDraft     = "draft"
	PlanStateFrozen    = "frozen"
	PlanStateExecuting = "executing"
	PlanStateCompleted = "completed"
	PlanStateAborted   = "aborted"
)

// Unit states.
const (
	UnitStateWaiting       = "waiting"
	UnitStateAllocated     = "allocated"
	UnitStateConfirmed     = "confirmed"
	UnitStateCanceled      = "canceled"
	UnitStateCancelPending = "cancel_pending"
)

// Receipt kinds.
const (
	ReceiptKindConfirm  = "confirm"
	ReceiptKindDispatch = "dispatch"
	ReceiptKindReject   = "reject"
)

// FulfillConfig carries the coverage and capacity limits.
type FulfillConfig struct {
	MaxUnitsPerPlan        int
	WarehouseDailyCapacity map[string]int
}

// SplitPlan is the generation pointer and parent accounting of one order.
type SplitPlan struct {
	OrderID     string
	State       string
	Generation  int
	ParentUnits int
	Frozen      bool
	CreatedAt   time.Time
	FrozenAt    time.Time
}

// FulfillUnit is one unit of one generation.
type FulfillUnit struct {
	OrderID    string
	Seq        int
	SKU        string
	Qty        int
	Warehouse  string
	Generation int
	State      string
	ReadOnly   bool
	Carrier    string
	TrackingNo string
}

// Receipt is one warehouse or carrier callback.
type Receipt struct {
	Kind       string
	Carrier    string
	TrackingNo string
}

// ReceiptResult reports whether a receipt landed and on which unit.
type ReceiptResult struct {
	Unit    FulfillUnit
	Applied bool
	Reason  string
}

// GenerationCount is one generation line of the reconciliation report.
type GenerationCount struct {
	Generation int
	Total      int
	Effective  int
	Aborted    int
}

// ReconcileReport proves the parent/child unit conservation equation.
type ReconcileReport struct {
	OrderID        string
	ParentUnits    int
	Aborted        int
	EffectiveTotal int
	Generations    []GenerationCount
	Balanced       bool
}

// FulfillSplitPlanner owns order split plans and their generations.
type FulfillSplitPlanner struct {
	cfg FulfillConfig
}

// NewFulfillSplitPlanner builds an empty planner with the given coverage limits.
func NewFulfillSplitPlanner(cfg FulfillConfig) *FulfillSplitPlanner {
	return &FulfillSplitPlanner{cfg: cfg}
}

// Config returns the coverage limits the planner was built with.
func (p *FulfillSplitPlanner) Config() FulfillConfig {
	return p.cfg
}

// SetNow moves the planner clock used for plan timestamps.
func (p *FulfillSplitPlanner) SetNow(now time.Time) {
}

// CreatePlan creates a draft split plan for one paid order.
func (p *FulfillSplitPlanner) CreatePlan(orderID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// AddUnit adds one fulfillment unit and assigns the next unit sequence.
func (p *FulfillSplitPlanner) AddUnit(orderID, sku string, qty int, warehouse string) (FulfillUnit, error) {
	return FulfillUnit{}, errNotImplemented
}

// Freeze locks the current allocation and starts execution.
func (p *FulfillSplitPlanner) Freeze(orderID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// ApplyReceipt lands one warehouse or carrier callback against a generation and unit.
func (p *FulfillSplitPlanner) ApplyReceipt(orderID string, generation, seq int, receipt Receipt) (ReceiptResult, error) {
	return ReceiptResult{}, errNotImplemented
}

// CancelUnit cancels one unconfirmed unit of the current generation.
func (p *FulfillSplitPlanner) CancelUnit(orderID string, seq int, reason string) (FulfillUnit, error) {
	return FulfillUnit{}, errNotImplemented
}

// CancelPlan aborts the parent order and propagates cancellation to unconfirmed units.
func (p *FulfillSplitPlanner) CancelPlan(orderID, reason string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// Rebuild derives a child generation from the current executing generation.
func (p *FulfillSplitPlanner) Rebuild(orderID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// Reconcile returns the parent/child unit conservation report.
func (p *FulfillSplitPlanner) Reconcile(orderID string) (ReconcileReport, error) {
	return ReconcileReport{}, errNotImplemented
}

// PlanState returns a copy of the plan record.
func (p *FulfillSplitPlanner) PlanState(orderID string) (SplitPlan, bool) {
	return SplitPlan{}, false
}

// Units returns the units of the current generation in sequence order.
func (p *FulfillSplitPlanner) Units(orderID string) []FulfillUnit {
	return nil
}

// UnitsByGeneration returns the units of one generation in sequence order.
func (p *FulfillSplitPlanner) UnitsByGeneration(orderID string, generation int) []FulfillUnit {
	return nil
}

// WaitingUnits returns the units queued because their warehouse is at capacity.
func (p *FulfillSplitPlanner) WaitingUnits(orderID string) []FulfillUnit {
	return nil
}

// CompletePlan finishes an executing plan.
func (p *FulfillSplitPlanner) CompletePlan(orderID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// Snapshot serialises the planner for recovery.
func (p *FulfillSplitPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner content with a snapshot payload.
func (p *FulfillSplitPlanner) Restore(data []byte) error {
	return errNotImplemented
}
