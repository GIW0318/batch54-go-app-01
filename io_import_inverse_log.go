package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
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

// snapshotEnvelope is the durable payload of the whole inverse log.
type snapshotEnvelope struct {
	Format  string                 `json:"format"`
	Version int                    `json:"version"`
	OpSeq   int                    `json:"op_seq"`
	Rows    []BusinessRow          `json:"rows"`
	Batches []ImportBatch          `json:"batches"`
	Ops     map[string][]InverseOp `json:"ops"`
}

const (
	snapshotFormat  = "gsb-batch54-go-app-io-04-inverse-log"
	snapshotVersion = 1
)

// ImportExportInverseLog replays import-time inverse operations instead of
// rescanning business tables.
type ImportExportInverseLog struct {
	cfg ImportConfig
	now time.Time

	mu      sync.Mutex
	rows    map[string]*BusinessRow
	batches map[string]*ImportBatch
	ops     map[string][]*InverseOp
	opSeq   int
}

// NewImportExportInverseLog builds an empty inverse operation log.
func NewImportExportInverseLog(cfg ImportConfig) *ImportExportInverseLog {
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = defaultImportMaxRows
	}
	if cfg.Retention <= 0 {
		cfg.Retention = defaultImportRetention
	}
	return &ImportExportInverseLog{
		cfg:     cfg,
		rows:    make(map[string]*BusinessRow),
		batches: make(map[string]*ImportBatch),
		ops:     make(map[string][]*InverseOp),
	}
}

// Config returns the import budgets.
func (l *ImportExportInverseLog) Config() ImportConfig {
	return l.cfg
}

// SetNow moves the log clock.
func (l *ImportExportInverseLog) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

func (l *ImportExportInverseLog) clockNow() time.Time {
	if l.now.IsZero() {
		return time.Now().UTC()
	}
	return l.now
}

// LoadRow seeds an existing business row before an update import.
func (l *ImportExportInverseLog) LoadRow(rowKey, value string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if strings.TrimSpace(rowKey) == "" {
		return ErrInvalidRowKey
	}
	if _, exists := l.rows[rowKey]; exists {
		return ErrRowExists
	}
	l.rows[rowKey] = &BusinessRow{
		RowKey:  rowKey,
		Value:   value,
		Version: 1,
		Refs:    []string{},
	}
	return nil
}

// RecordImport applies one batch and appends the inverse operation per row.
// Validation is completed before any state is published, so a rejected batch
// lands neither business rows nor log entries.
func (l *ImportExportInverseLog) RecordImport(batchID string, rows []ImportedRow) (ImportBatch, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if strings.TrimSpace(batchID) == "" {
		return ImportBatch{}, ErrInvalidBatchID
	}
	if len(rows) == 0 {
		return ImportBatch{}, ErrEmptyBatch
	}
	if len(rows) > l.cfg.MaxRows {
		return ImportBatch{}, ErrBatchTooLarge
	}
	if _, exists := l.batches[batchID]; exists {
		return ImportBatch{}, ErrBatchExists
	}

	seenKeys := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.RowKey) == "" {
			return ImportBatch{}, ErrInvalidRowKey
		}
		if row.Kind != RowKindInsert && row.Kind != RowKindUpdate {
			return ImportBatch{}, ErrInvalidOpKind
		}
		if _, duplicate := seenKeys[row.RowKey]; duplicate {
			return ImportBatch{}, ErrRowExists
		}
		seenKeys[row.RowKey] = struct{}{}
	}

	for _, row := range rows {
		_, exists := l.rows[row.RowKey]
		switch row.Kind {
		case RowKindInsert:
			if exists {
				return ImportBatch{}, ErrRowExists
			}
		case RowKindUpdate:
			if !exists {
				return ImportBatch{}, ErrRowNotFound
			}
		}
	}

	batch := &ImportBatch{
		BatchID:    batchID,
		State:      BatchStateImported,
		Rows:       len(rows),
		ImportedAt: l.clockNow(),
	}
	ops := make([]*InverseOp, 0, len(rows))

	for _, row := range rows {
		l.opSeq++
		op := &InverseOp{
			OpID:    fmt.Sprintf("io-op-%d", l.opSeq),
			BatchID: batchID,
			RowKey:  row.RowKey,
			State:   OpStatePending,
		}

		if row.Kind == RowKindInsert {
			l.rows[row.RowKey] = &BusinessRow{
				RowKey:  row.RowKey,
				Value:   row.Value,
				Version: 1,
				Refs:    []string{},
			}
			op.Kind = OpKindUndoInsert
			op.ImportVersion = 1
		} else {
			current := l.rows[row.RowKey]
			op.Kind = OpKindRestoreOld
			op.OldValue = current.Value
			current.Value = row.Value
			current.Version++
			op.ImportVersion = current.Version
		}

		ops = append(ops, op)
	}

	l.batches[batchID] = batch
	l.ops[batchID] = ops

	return *batch, nil
}

// opBlocked performs the execution-time second check for one entry: the row
// must still exist, its version must equal the import-written version, and it
// must carry no downstream references.
func (l *ImportExportInverseLog) opBlocked(op *InverseOp) bool {
	row, exists := l.rows[op.RowKey]
	if !exists {
		return true
	}
	if row.Version != op.ImportVersion {
		return true
	}
	return len(row.Refs) > 0
}

// RollbackPrecheck reports which inverse operations could run right now. It is
// strictly read-only: it never changes entry or batch state.
func (l *ImportExportInverseLog) RollbackPrecheck(batchID string) (RollbackPlan, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.batches[batchID]; !ok {
		return RollbackPlan{}, ErrBatchNotFound
	}

	plan := RollbackPlan{BatchID: batchID, Rows: len(l.ops[batchID])}
	for _, op := range l.ops[batchID] {
		if l.opBlocked(op) {
			plan.Conflicts++
		} else {
			plan.Executable++
		}
	}
	return plan, nil
}

// ExecuteRollback runs inverse operations in log order until the first
// conflict. Already terminal entries are skipped and never re-executed.
func (l *ImportExportInverseLog) ExecuteRollback(batchID string) (RollbackResult, error) {
	return l.runRollback(batchID)
}

// RetryRollback continues a partial rollback, processing only entries that are
// still pending.
func (l *ImportExportInverseLog) RetryRollback(batchID string) (RollbackResult, error) {
	return l.runRollback(batchID)
}

func (l *ImportExportInverseLog) runRollback(batchID string) (RollbackResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	batch, ok := l.batches[batchID]
	if !ok {
		return RollbackResult{}, ErrBatchNotFound
	}
	ops := l.ops[batchID]
	result := RollbackResult{BatchID: batchID}

	for _, op := range ops {
		if op.State == OpStateExecuted || op.State == OpStateConflict {
			result.Skipped++
			continue
		}

		if l.opBlocked(op) {
			op.State = OpStateConflict
			batch.Conflicts++
			batch.State = BatchStatePartial
			break
		}

		if op.Kind == OpKindUndoInsert {
			delete(l.rows, op.RowKey)
		} else {
			row := l.rows[op.RowKey]
			row.Value = op.OldValue
		}

		op.State = OpStateExecuted
		batch.Executed++
		result.Executed++
	}

	if batch.Conflicts > 0 {
		batch.State = BatchStatePartial
	} else {
		batch.State = BatchStateRolled
	}
	result.Conflicts = batch.Conflicts
	return result, nil
}

// Conflicts returns the inverse operations parked for manual handling, in
// registration order.
func (l *ImportExportInverseLog) Conflicts(batchID string) []InverseOp {
	l.mu.Lock()
	defer l.mu.Unlock()

	conflicts := make([]InverseOp, 0)
	for _, op := range l.ops[batchID] {
		if op.State == OpStateConflict {
			conflicts = append(conflicts, *op)
		}
	}
	return conflicts
}

// Ops returns every inverse operation of a batch in registration order.
func (l *ImportExportInverseLog) Ops(batchID string) []InverseOp {
	l.mu.Lock()
	defer l.mu.Unlock()

	ops := l.ops[batchID]
	result := make([]InverseOp, 0, len(ops))
	for _, op := range ops {
		result = append(result, *op)
	}
	return result
}

// BatchState returns the rollback progress of one batch.
func (l *ImportExportInverseLog) BatchState(batchID string) (ImportBatch, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	batch, ok := l.batches[batchID]
	if !ok {
		return ImportBatch{}, false
	}
	return *batch, true
}

// CurrentRow returns the current business row.
func (l *ImportExportInverseLog) CurrentRow(rowKey string) (BusinessRow, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	row, ok := l.rows[rowKey]
	if !ok {
		return BusinessRow{}, false
	}
	copied := *row
	copied.Refs = append([]string(nil), row.Refs...)
	return copied, true
}

// UpdateRow applies a later edit and advances the row version.
func (l *ImportExportInverseLog) UpdateRow(rowKey, value string) (BusinessRow, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	row, ok := l.rows[rowKey]
	if !ok {
		return BusinessRow{}, ErrRowNotFound
	}
	row.Value = value
	row.Version++

	copied := *row
	copied.Refs = append([]string(nil), row.Refs...)
	return copied, nil
}

// AddReference records a downstream reference that blocks later rollback.
func (l *ImportExportInverseLog) AddReference(rowKey, referenceID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if strings.TrimSpace(referenceID) == "" {
		return ErrInvalidReferenceID
	}
	row, ok := l.rows[rowKey]
	if !ok {
		return ErrRowNotFound
	}
	for _, existing := range row.Refs {
		if existing == referenceID {
			return ErrReferenceExists
		}
	}
	row.Refs = append(row.Refs, referenceID)
	return nil
}

// Snapshot serialises the log for recovery.
func (l *ImportExportInverseLog) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snap := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		OpSeq:   l.opSeq,
		Rows:    make([]BusinessRow, 0, len(l.rows)),
		Batches: make([]ImportBatch, 0, len(l.batches)),
		Ops:     make(map[string][]InverseOp, len(l.ops)),
	}

	rowKeys := make([]string, 0, len(l.rows))
	for key := range l.rows {
		rowKeys = append(rowKeys, key)
	}
	sort.Strings(rowKeys)
	for _, key := range rowKeys {
		row := l.rows[key]
		copied := *row
		copied.Refs = append([]string(nil), row.Refs...)
		snap.Rows = append(snap.Rows, copied)
	}

	batchIDs := make([]string, 0, len(l.batches))
	for id := range l.batches {
		batchIDs = append(batchIDs, id)
	}
	sort.Strings(batchIDs)
	for _, id := range batchIDs {
		snap.Batches = append(snap.Batches, *l.batches[id])
		ops := l.ops[id]
		copiedOps := make([]InverseOp, 0, len(ops))
		for _, op := range ops {
			copiedOps = append(copiedOps, *op)
		}
		snap.Ops[id] = copiedOps
	}

	return json.Marshal(snap)
}

// Restore replaces the log content with a snapshot payload. Any malformed or
// inconsistent payload is rejected with ErrBadSnapshot and leaves the current
// content untouched.
func (l *ImportExportInverseLog) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var snap snapshotEnvelope
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return ErrBadSnapshot
	}

	rows := make(map[string]*BusinessRow, len(snap.Rows))
	for i := range snap.Rows {
		row := snap.Rows[i]
		row.Refs = append([]string(nil), row.Refs...)
		rows[row.RowKey] = &row
	}

	batches := make(map[string]*ImportBatch, len(snap.Batches))
	for i := range snap.Batches {
		batch := snap.Batches[i]
		batches[batch.BatchID] = &batch
	}

	ops := make(map[string][]*InverseOp, len(snap.Ops))
	for batchID, list := range snap.Ops {
		entries := make([]*InverseOp, 0, len(list))
		for i := range list {
			op := list[i]
			entries = append(entries, &op)
		}
		ops[batchID] = entries
	}

	l.rows = rows
	l.batches = batches
	l.ops = ops
	l.opSeq = snap.OpSeq
	return nil
}

func validateSnapshot(snap snapshotEnvelope) error {
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return errors.New("unsupported inverse log snapshot envelope")
	}

	for _, row := range snap.Rows {
		if strings.TrimSpace(row.RowKey) == "" {
			return errors.New("snapshot business row without key")
		}
	}

	batchIDs := make(map[string]struct{}, len(snap.Batches))
	for _, batch := range snap.Batches {
		if strings.TrimSpace(batch.BatchID) == "" {
			return errors.New("snapshot batch without id")
		}
		batchIDs[batch.BatchID] = struct{}{}
		switch batch.State {
		case BatchStateImported, BatchStateRolling, BatchStateRolled, BatchStatePartial:
		default:
			return errors.New("snapshot batch with unknown state")
		}
		if _, ok := snap.Ops[batch.BatchID]; !ok {
			return errors.New("snapshot batch without inverse operations")
		}
	}

	for batchID, list := range snap.Ops {
		if strings.TrimSpace(batchID) == "" {
			return errors.New("snapshot operations without batch id")
		}
		if _, ok := batchIDs[batchID]; !ok {
			return errors.New("snapshot operations without batch")
		}
		for _, op := range list {
			if op.BatchID != batchID || strings.TrimSpace(op.RowKey) == "" {
				return errors.New("snapshot inverse op with bad identity")
			}
			switch op.Kind {
			case OpKindUndoInsert, OpKindRestoreOld:
			default:
				return errors.New("snapshot inverse op with unknown kind")
			}
			switch op.State {
			case OpStatePending, OpStateExecuted, OpStateConflict:
			default:
				return errors.New("snapshot inverse op with unknown state")
			}
		}
	}
	return nil
}
