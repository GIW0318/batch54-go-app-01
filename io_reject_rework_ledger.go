package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidBatch     = errors.New("invalid import batch")
	ErrBatchExists      = errors.New("import batch already exists")
	ErrBatchNotFound    = errors.New("import batch not found")
	ErrInvalidReject    = errors.New("invalid reject row")
	ErrRejectExists     = errors.New("reject row already registered")
	ErrRejectNotFound   = errors.New("reject row not found")
	ErrUnmatchedRow     = errors.New("correction does not match a reject row")
	ErrExempted         = errors.New("reject row is exempted")
	ErrRoundLimit       = errors.New("rework round limit reached")
	ErrExemptionTooLong = errors.New("exemption exceeds the maximum window")
	ErrNotExempted      = errors.New("reject row is not exempted")
	ErrBatchOpen        = errors.New("batch still has open reject rows")
	ErrReceiptTooLarge  = errors.New("receipt exceeds the row limit")
	ErrBadSnapshot      = errors.New("malformed rework ledger snapshot")
)

// Reject row states.
const (
	RejectStateRejected        = "rejected"
	RejectStateExported        = "exported"
	RejectStatePendingResubmit = "pending_resubmit"
	RejectStateResubmitted     = "resubmitted"
	RejectStateClosed          = "closed"
	RejectStateExempted        = "exempted"
)

// Batch states.
const (
	BatchStateInProgress   = "in_progress"
	BatchStatePendingClose = "pending_close"
	BatchStateCompleted    = "completed"
)

// ReworkConfig carries the hard limits of the rework ledger.
type ReworkConfig struct {
	MaxRounds      int
	MaxExemption   time.Duration
	MaxReceiptRows int
}

// RejectInput is one rejected row reported by the import run.
type RejectInput struct {
	RowNumber int
	Reason    string
}

// RejectCase is the stable rework record of one rejected row.
type RejectCase struct {
	ID          string
	BatchID     string
	RowNumber   int
	Reason      string
	Round       int
	State       string
	ExemptUntil time.Time
	CreatedAt   time.Time
	ClosedAt    time.Time
	UpdatedAt   time.Time
}

// Receipt is the correction worksheet exported for a batch.
type Receipt struct {
	BatchID     string
	Columns     []string
	Rows        []ReceiptRow
	GeneratedAt time.Time
}

// ReceiptRow is one line of the correction receipt.
type ReceiptRow struct {
	RejectID  string
	RowNumber int
	Reason    string
	Round     int
	State     string
}

// CorrectionInput is one corrected row keyed by its stable reject id.
type CorrectionInput struct {
	RejectID string
	Columns  map[string]string
}

// ReworkResult reports what happened to one submitted correction.
type ReworkResult struct {
	RejectID string
	Closed   bool
	Round    int
	State    string
}

// BatchStatus is the closure progress of one import batch.
type BatchStatus struct {
	BatchID   string
	State     string
	TotalRows int
	Closed    int
	Exempt    int
	Open      int
}

// ImportExportReworkLedger tracks rejected import rows through rework rounds.
type ImportExportReworkLedger struct {
	cfg ReworkConfig
}

// NewImportExportReworkLedger builds an empty rework ledger.
func NewImportExportReworkLedger(cfg ReworkConfig) *ImportExportReworkLedger {
	return &ImportExportReworkLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (g *ImportExportReworkLedger) Config() ReworkConfig {
	return g.cfg
}

// SetNow moves the ledger clock.
func (g *ImportExportReworkLedger) SetNow(now time.Time) {
}

// OpenBatch registers an import batch with its total row count.
func (g *ImportExportReworkLedger) OpenBatch(batchID string, totalRows int) (BatchStatus, error) {
	return BatchStatus{}, errNotImplemented
}

// RegisterRejects records the rejected rows of one batch.
func (g *ImportExportReworkLedger) RegisterRejects(batchID string, rows []RejectInput) ([]RejectCase, error) {
	return nil, errNotImplemented
}

// ExportReceipt builds the correction receipt for still open reject rows.
func (g *ImportExportReworkLedger) ExportReceipt(batchID string) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// SubmitCorrection applies corrected rows by their stable reject ids.
func (g *ImportExportReworkLedger) SubmitCorrection(batchID string, corrections []CorrectionInput) ([]ReworkResult, error) {
	return nil, errNotImplemented
}

// ReopenReject returns a closed reject row to rework after another failure.
func (g *ImportExportReworkLedger) ReopenReject(rejectID, reason string) (RejectCase, error) {
	return RejectCase{}, errNotImplemented
}

// GrantExemption exempts one reject row until an absolute deadline.
func (g *ImportExportReworkLedger) GrantExemption(rejectID string, until time.Time) (RejectCase, error) {
	return RejectCase{}, errNotImplemented
}

// RevokeExemption cancels an exemption before it expires.
func (g *ImportExportReworkLedger) RevokeExemption(rejectID string) (RejectCase, error) {
	return RejectCase{}, errNotImplemented
}

// Advance expires exemptions whose absolute deadline has passed.
func (g *ImportExportReworkLedger) Advance(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// CloseBatch completes a batch whose reject rows are closed or exempt.
func (g *ImportExportReworkLedger) CloseBatch(batchID string) (BatchStatus, error) {
	return BatchStatus{}, errNotImplemented
}

// Progress reports the closure counts of one batch.
func (g *ImportExportReworkLedger) Progress(batchID string) (BatchStatus, error) {
	return BatchStatus{}, errNotImplemented
}

// RejectState returns a copy of one reject case.
func (g *ImportExportReworkLedger) RejectState(rejectID string) (RejectCase, bool) {
	return RejectCase{}, false
}

// ListRejects lists the reject cases of a batch in registration order.
func (g *ImportExportReworkLedger) ListRejects(batchID string) []RejectCase {
	return nil
}

// Snapshot serialises batches, reject cases and rework rounds.
func (g *ImportExportReworkLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (g *ImportExportReworkLedger) Restore(data []byte) error {
	return errNotImplemented
}
