package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRowID      = errors.New("invalid row id")
	ErrInvalidObjectKey  = errors.New("invalid object key")
	ErrInvalidReference  = errors.New("invalid reference key")
	ErrRowExists         = errors.New("row already submitted")
	ErrRowNotFound       = errors.New("row not found")
	ErrParentNotArrived  = errors.New("parent object has not arrived")
	ErrPendingLimit      = errors.New("pending row limit reached for reference")
	ErrBatchLimit        = errors.New("batch row limit reached")
	ErrEmptyBatch        = errors.New("empty import batch")
	ErrCompensationLimit = errors.New("compensation list limit reached")
	ErrBadSnapshot       = errors.New("malformed queue snapshot")
)

// Import row states.
const (
	RowStatePending   = "pending"
	RowStateCommitted = "committed"
	RowStateRejected  = "rejected"
)

// RejectReasonTimeout is recorded when a pending row waits too long.
const RejectReasonTimeout = "timeout"

// QueueConfig carries the hard limits of the pending reference queue.
type QueueConfig struct {
	PendingTimeout         time.Duration
	MaxBatchRows           int
	MaxPendingPerReference int
	MaxCompensation        int
}

// Row is one imported row with its own object key and optional parent reference.
type Row struct {
	RowID        string
	ObjectKey    string
	ReferenceKey string
}

// RowRecord is the durable state of one imported row.
type RowRecord struct {
	RowID        string
	ObjectKey    string
	ReferenceKey string
	State        string
	Reason       string
	Seq          int64
}

// PendingReference is one row waiting for its parent object.
type PendingReference struct {
	RowID        string
	ReferenceKey string
	Seq          int64
	EnqueuedAt   time.Time
}

// RowResult is the outcome of submitting one row.
type RowResult struct {
	RowID        string
	State        string
	ReferenceKey string
	Seq          int64
}

// WakeReport is the outcome of one parent arrival or explicit wake call.
type WakeReport struct {
	ReferenceKey string
	Committed    []string
	Remaining    int
}

// CompensatedRow is one committed row that lost its parent.
type CompensatedRow struct {
	RowID         string
	ObjectKey     string
	ParentKey     string
	CompensatedAt time.Time
}

// CompensationReport lists the rows compensated by one parent revocation.
type CompensationReport struct {
	ParentKey   string
	Compensated []string
}

// BatchResult groups the row outcomes of one import batch.
type BatchResult struct {
	Committed []string
	Pending   []string
	Rejected  []string
}

// ImportExportPendingReference owns imported rows, their pending queues and compensations.
type ImportExportPendingReference struct {
	cfg QueueConfig
	now time.Time
}

// NewImportExportPendingReference builds an empty queue with the given limits.
func NewImportExportPendingReference(cfg QueueConfig) *ImportExportPendingReference {
	return &ImportExportPendingReference{cfg: cfg}
}

// Config returns the limits the queue was built with.
func (q *ImportExportPendingReference) Config() QueueConfig {
	return q.cfg
}

// SetNow moves the queue clock used for pending timeouts.
func (q *ImportExportPendingReference) SetNow(now time.Time) {
	q.now = now
}

// SubmitRow imports one row, committing it now or parking it as pending.
func (q *ImportExportPendingReference) SubmitRow(row Row) (RowResult, error) {
	return RowResult{}, errNotImplemented
}

// SubmitBatch imports one batch of rows in file order.
func (q *ImportExportPendingReference) SubmitBatch(rows []Row) (BatchResult, error) {
	return BatchResult{}, errNotImplemented
}

// PendingFor returns the pending rows of one reference key in arrival order.
func (q *ImportExportPendingReference) PendingFor(referenceKey string) ([]PendingReference, error) {
	return nil, errNotImplemented
}

// NotifyParentArrived registers a parent object and wakes its pending rows.
func (q *ImportExportPendingReference) NotifyParentArrived(parentKey string) (WakeReport, error) {
	return WakeReport{}, errNotImplemented
}

// WakePending wakes the pending rows of an already arrived parent object.
func (q *ImportExportPendingReference) WakePending(referenceKey string) (WakeReport, error) {
	return WakeReport{}, errNotImplemented
}

// CleanupExpired rejects pending rows that waited longer than the configured timeout.
func (q *ImportExportPendingReference) CleanupExpired(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// RevokeParent removes a parent object and compensates its committed children.
func (q *ImportExportPendingReference) RevokeParent(parentKey string) (CompensationReport, error) {
	return CompensationReport{}, errNotImplemented
}

// CompensationList returns every compensated row sorted by row identifier.
func (q *ImportExportPendingReference) CompensationList() ([]CompensatedRow, error) {
	return nil, errNotImplemented
}

// RowState returns the durable record of one row when it exists.
func (q *ImportExportPendingReference) RowState(rowID string) (RowRecord, bool) {
	return RowRecord{}, false
}

// Snapshot serialises rows, pending queues, arrived objects and compensations.
func (q *ImportExportPendingReference) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the queue content with a snapshot payload.
func (q *ImportExportPendingReference) Restore(data []byte) error {
	return errNotImplemented
}
