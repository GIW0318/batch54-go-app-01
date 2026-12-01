package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPromise     = errors.New("invalid delivery promise")
	ErrInvalidPromiseDate = errors.New("invalid promise date")
	ErrPromiseExists      = errors.New("delivery promise already exists")
	ErrPromiseNotFound    = errors.New("delivery promise not found")
	ErrPromiseLimit       = errors.New("promise limit reached")
	ErrPromiseNotActive   = errors.New("promise is not active")
	ErrBatchNotFound      = errors.New("promise batch not found")
	ErrBatchActive        = errors.New("promise batch already active")
	ErrEmptyBatch         = errors.New("promise batch is empty")
	ErrBatchConflict      = errors.New("another batch is already active for a line")
	ErrBatchLimit         = errors.New("batch line limit reached")
	ErrWarehouseMismatch  = errors.New("promise warehouse does not match the batch")
	ErrLineNotFound       = errors.New("order line not found")
	ErrStateConflict      = errors.New("promise state conflict")
	ErrBadSnapshot        = errors.New("malformed promise ledger snapshot")
)

// Promise lifecycle states.
const (
	PromiseStateDraft      = "draft"
	PromiseStateActive     = "active"
	PromiseStateAtRisk     = "at_risk"
	PromiseStateFulfilled  = "fulfilled"
	PromiseStateBreached   = "breached"
	PromiseStateSuperseded = "superseded"
)

// Batch lifecycle states.
const (
	BatchStateDraft      = "draft"
	BatchStateActive     = "active"
	BatchStateSuperseded = "superseded"
)

// PromiseConfig carries the batch capacity and recalculation lead time.
type PromiseConfig struct {
	MaxBatchLines int
	MaxPromises   int
	LeadTime      time.Duration
}

// PromiseSpec is the creation request of one order line promise.
type PromiseSpec struct {
	PromiseID   string
	OrderID     string
	LineID      string
	WarehouseID string
	BatchID     string
	PromisedAt  time.Time
}

// Promise is one version of an order line's delivery commitment.
type Promise struct {
	PromiseID   string
	OrderID     string
	LineID      string
	WarehouseID string
	BatchID     string
	Version     int
	State       string
	PromisedAt  time.Time
	RiskNotes   []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Batch groups the promises activated together.
type Batch struct {
	BatchID       string
	WarehouseID   string
	State         string
	ParentBatchID string
	PromiseIDs    []string
	ActivatedAt   time.Time
}

// Handover records the line-level handover watermark.
type Handover struct {
	OrderID string
	LineID  string
	At      time.Time
}

// Recalculation reports one batch recomputation.
type Recalculation struct {
	SourceBatchID string
	NewBatchIDs   []string
	Created       int
	Skipped       int
	FrozenLines   []string
}

// FulfillPromiseLedger owns order line promises, batches and handover marks.
type FulfillPromiseLedger struct {
	cfg PromiseConfig
}

// NewFulfillPromiseLedger builds an empty ledger with the given limits.
func NewFulfillPromiseLedger(cfg PromiseConfig) *FulfillPromiseLedger {
	return &FulfillPromiseLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *FulfillPromiseLedger) Config() PromiseConfig {
	return l.cfg
}

// SetNow moves the ledger clock.
func (l *FulfillPromiseLedger) SetNow(now time.Time) {
}

// CreatePromise creates the first promise version of one order line.
func (l *FulfillPromiseLedger) CreatePromise(spec PromiseSpec) (Promise, error) {
	return Promise{}, errNotImplemented
}

// ActivateBatch makes every draft promise of a batch effective at once.
func (l *FulfillPromiseLedger) ActivateBatch(batchID string) (Batch, error) {
	return Batch{}, errNotImplemented
}

// RecordHandover writes the line handover watermark.
func (l *FulfillPromiseLedger) RecordHandover(orderID, lineID string, at time.Time) (Handover, error) {
	return Handover{}, errNotImplemented
}

// Recalculate derives new draft batches for the lines that are not handed over.
func (l *FulfillPromiseLedger) Recalculate(batchID string) (Recalculation, error) {
	return Recalculation{}, errNotImplemented
}

// MarkAtRisk appends a risk note to a promise.
func (l *FulfillPromiseLedger) MarkAtRisk(promiseID, note string) (Promise, error) {
	return Promise{}, errNotImplemented
}

// MarkFulfilled closes a promise as fulfilled.
func (l *FulfillPromiseLedger) MarkFulfilled(promiseID string) (Promise, error) {
	return Promise{}, errNotImplemented
}

// MarkBreached closes a promise as breached.
func (l *FulfillPromiseLedger) MarkBreached(promiseID, reason string) (Promise, error) {
	return Promise{}, errNotImplemented
}

// SupersedeBatch retires the active promises of one batch.
func (l *FulfillPromiseLedger) SupersedeBatch(batchID string) (int, error) {
	return 0, errNotImplemented
}

// GetHistory returns every promise version of one order line.
func (l *FulfillPromiseLedger) GetHistory(orderID, lineID string) []Promise {
	return nil
}

// PromiseState returns a copy of one promise.
func (l *FulfillPromiseLedger) PromiseState(promiseID string) (Promise, bool) {
	return Promise{}, false
}

// BatchState returns a copy of one batch.
func (l *FulfillPromiseLedger) BatchState(batchID string) (Batch, bool) {
	return Batch{}, false
}

// HandoverAt returns the handover watermark of one order line.
func (l *FulfillPromiseLedger) HandoverAt(orderID, lineID string) (time.Time, bool) {
	return time.Time{}, false
}

// Export serialises the ledger for recovery.
func (l *FulfillPromiseLedger) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with an exported payload.
func (l *FulfillPromiseLedger) Restore(data []byte) error {
	return errNotImplemented
}
