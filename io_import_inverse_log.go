package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidBatchID     = errors.New("invalid import batch id")
	ErrInvalidRowKey      = errors.New("invalid business row key")
	ErrInvalidOpKind      = errors.New("invalid imported row kind")
	ErrInvalidReferenceID = errors.New("invalid downstream reference id")
	ErrBatchExists        = errors.New("import batch already exists")
	ErrBatchNotFound      = errors.New("import batch not found")
	ErrEmptyBatch         = errors.New("import batch has no rows")
	ErrBatchTooLarge      = errors.New("import batch row limit reached")
	ErrRowExists          = errors.New("business row already exists")
	ErrRowNotFound        = errors.New("business row not found")
	ErrReferenceExists    = errors.New("downstream reference already recorded")
	ErrBadSnapshot        = errors.New("malformed inverse log snapshot")
)

// Imported row kinds.
const (
	RowKindInsert = "insert"
	RowKindUpdate = "update"
)

// Inverse operation kinds.
const (
	OpKindUndoInsert = "undo_insert"
	OpKindRestoreOld = "restore_old"
)

// Inverse operation states.
const (
	OpStatePending  = "pending"
	OpStateExecuted = "executed"
	OpStateConflict = "conflict"
)

// Batch states.
const (
	BatchStateImported = "imported"
	BatchStateRolling  = "rolling_back"
	BatchStateRolled   = "rolled_back"
	BatchStatePartial  = "partial"
)

const (
	defaultImportMaxRows   = 1000000
	defaultImportRetention = 180 * 24 * time.Hour
)

// ImportConfig carries the batch row ceiling and the log retention window.
type ImportConfig struct {
	MaxRows   int
	Retention time.Duration
}

// ImportedRow is one row admitted by an import batch.
type ImportedRow struct {
	RowKey        string
	Kind          string
	Value         string
	PreviousValue string
}

// BusinessRow is the current state of one imported business row.
type BusinessRow struct {
	RowKey  string
	Value   string
	Version int
	Refs    []string
}

// InverseOp is one append-only reverse operation written at import time.
type InverseOp struct {
	OpID          string
	BatchID       string
	RowKey        string
	Kind          string
	OldValue      string
	ImportVersion int
	State         string
}

// ImportBatch is the rollback progress of one import batch.
type ImportBatch struct {
	BatchID    string
	State      string
	Rows       int
	Executed   int
	Conflicts  int
	ImportedAt time.Time
}

// RollbackPlan is the precheck verdict of one batch.
type RollbackPlan struct {
	BatchID    string
	Rows       int
	Executable int
	Conflicts  int
}

// RollbackResult is the outcome of one rollback attempt.
type RollbackResult struct {
	BatchID   string
	Executed  int
	Conflicts int
	Skipped   int
}

// ImportExportInverseLog replays import-time inverse operations instead of
// rescanning business tables.
type ImportExportInverseLog struct {
	cfg ImportConfig
	now time.Time
}

// NewImportExportInverseLog builds an empty inverse operation log.
func NewImportExportInverseLog(cfg ImportConfig) *ImportExportInverseLog {
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = defaultImportMaxRows
	}
	if cfg.Retention <= 0 {
		cfg.Retention = defaultImportRetention
	}
	return &ImportExportInverseLog{cfg: cfg}
}

// Config returns the import budgets.
func (l *ImportExportInverseLog) Config() ImportConfig {
	return l.cfg
}

// SetNow moves the log clock.
func (l *ImportExportInverseLog) SetNow(now time.Time) {
	l.now = now
}

// LoadRow seeds an existing business row before an update import.
func (l *ImportExportInverseLog) LoadRow(rowKey, value string) error {
	return errNotImplemented
}

// RecordImport applies one batch and appends the inverse operation per row.
func (l *ImportExportInverseLog) RecordImport(batchID string, rows []ImportedRow) (ImportBatch, error) {
	return ImportBatch{}, errNotImplemented
}

// RollbackPrecheck reports which inverse operations could run right now.
func (l *ImportExportInverseLog) RollbackPrecheck(batchID string) (RollbackPlan, error) {
	return RollbackPlan{}, errNotImplemented
}

// ExecuteRollback runs inverse operations until the first conflict.
func (l *ImportExportInverseLog) ExecuteRollback(batchID string) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// RetryRollback continues a partial rollback with the still pending entries.
func (l *ImportExportInverseLog) RetryRollback(batchID string) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Conflicts returns the inverse operations parked for manual handling.
func (l *ImportExportInverseLog) Conflicts(batchID string) []InverseOp {
	return nil
}

// Ops returns every inverse operation of a batch in registration order.
func (l *ImportExportInverseLog) Ops(batchID string) []InverseOp {
	return nil
}

// BatchState returns the rollback progress of one batch.
func (l *ImportExportInverseLog) BatchState(batchID string) (ImportBatch, bool) {
	return ImportBatch{}, false
}

// CurrentRow returns the current business row.
func (l *ImportExportInverseLog) CurrentRow(rowKey string) (BusinessRow, bool) {
	return BusinessRow{}, false
}

// UpdateRow applies a later edit and advances the row version.
func (l *ImportExportInverseLog) UpdateRow(rowKey, value string) (BusinessRow, error) {
	return BusinessRow{}, errNotImplemented
}

// AddReference records a downstream reference that blocks later rollback.
func (l *ImportExportInverseLog) AddReference(rowKey, referenceID string) error {
	return errNotImplemented
}

// Snapshot serialises the log for recovery.
func (l *ImportExportInverseLog) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the log content with a snapshot payload.
func (l *ImportExportInverseLog) Restore(data []byte) error {
	return errNotImplemented
}
