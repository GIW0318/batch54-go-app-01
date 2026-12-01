package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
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

const reworkSnapshotVersion = 1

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

type batchRecord struct {
	id              string
	state           string
	totalRows       int
	rejectIDs       []string
	rowToRejectID   map[int]string
	completedStatus *BatchStatus
}

type rejectRecord struct {
	RejectCase
	sequence int64
}

// ImportExportReworkLedger tracks rejected import rows through rework rounds.
type ImportExportReworkLedger struct {
	mu        sync.RWMutex
	cfg       ReworkConfig
	now       time.Time
	nextSeq   int64
	batches   map[string]*batchRecord
	rejects   map[string]*rejectRecord
	registers []string
}

// NewImportExportReworkLedger builds an empty rework ledger.
func NewImportExportReworkLedger(cfg ReworkConfig) *ImportExportReworkLedger {
	return &ImportExportReworkLedger{
		cfg:     cfg,
		batches: make(map[string]*batchRecord),
		rejects: make(map[string]*rejectRecord),
	}
}

// Config returns the limits the ledger was built with.
func (g *ImportExportReworkLedger) Config() ReworkConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// SetNow moves the ledger clock.
func (g *ImportExportReworkLedger) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// OpenBatch registers an import batch with its total row count.
func (g *ImportExportReworkLedger) OpenBatch(batchID string, totalRows int) (BatchStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	batchID = strings.TrimSpace(batchID)
	if batchID == "" || totalRows <= 0 {
		return BatchStatus{}, ErrInvalidBatch
	}
	if _, exists := g.batches[batchID]; exists {
		return BatchStatus{}, ErrBatchExists
	}

	batch := &batchRecord{
		id:            batchID,
		state:         BatchStateInProgress,
		totalRows:     totalRows,
		rowToRejectID: make(map[int]string),
	}
	g.batches[batchID] = batch
	return g.statusLocked(batch), nil
}

// RegisterRejects records the rejected rows of one batch.
func (g *ImportExportReworkLedger) RegisterRejects(batchID string, rows []RejectInput) ([]RejectCase, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return nil, ErrBatchNotFound
	}

	type pendingRegister struct {
		input RejectInput
		reuse *rejectRecord
	}
	prepared := make([]pendingRegister, len(rows))
	seenRows := make(map[int]bool, len(rows))
	for i, row := range rows {
		row.Reason = strings.TrimSpace(row.Reason)
		if row.RowNumber <= 0 || row.Reason == "" {
			return nil, ErrInvalidReject
		}
		if seenRows[row.RowNumber] {
			return nil, ErrRejectExists
		}
		seenRows[row.RowNumber] = true

		if existingID, exists := batch.rowToRejectID[row.RowNumber]; exists {
			existing := g.rejects[existingID]
			if existing != nil && existing.State == RejectStateExempted {
				prepared[i] = pendingRegister{input: row, reuse: existing}
				continue
			}
			return nil, ErrRejectExists
		}
		prepared[i] = pendingRegister{input: row}
	}

	hasNewReject := false
	out := make([]RejectCase, 0, len(rows))
	for _, item := range prepared {
		if item.reuse != nil {
			out = append(out, item.reuse.RejectCase)
			continue
		}
		hasNewReject = true

		g.nextSeq++
		id := makeRejectID(batch.id, item.input.RowNumber, g.nextSeq)
		rec := &rejectRecord{
			RejectCase: RejectCase{
				ID:        id,
				BatchID:   batch.id,
				RowNumber: item.input.RowNumber,
				Reason:    item.input.Reason,
				Round:     1,
				State:     RejectStateRejected,
				CreatedAt: g.now,
				UpdatedAt: g.now,
			},
			sequence: g.nextSeq,
		}
		g.rejects[id] = rec
		batch.rowToRejectID[item.input.RowNumber] = id
		batch.rejectIDs = append(batch.rejectIDs, id)
		g.registers = append(g.registers, id)
		out = append(out, rec.RejectCase)
	}

	if hasNewReject && batch.state == BatchStateCompleted {
		batch.state = BatchStateInProgress
		batch.completedStatus = nil
	}
	g.syncBatchStateLocked(batch)
	return out, nil
}

// ExportReceipt builds the correction receipt for still open reject rows.
func (g *ImportExportReworkLedger) ExportReceipt(batchID string) (Receipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return Receipt{}, ErrBatchNotFound
	}

	eligible := make([]*rejectRecord, 0, len(batch.rejectIDs))
	for _, id := range batch.rejectIDs {
		rec := g.rejects[id]
		if rec == nil || rec.State == RejectStateClosed || g.isActiveExemptionLocked(rec) {
			continue
		}
		eligible = append(eligible, rec)
	}
	if g.cfg.MaxReceiptRows >= 0 && len(eligible) > g.cfg.MaxReceiptRows {
		return Receipt{}, ErrReceiptTooLarge
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		return eligible[i].RowNumber < eligible[j].RowNumber
	})
	rows := make([]ReceiptRow, 0, len(eligible))
	for _, rec := range eligible {
		rec.State = RejectStateExported
		rec.ExemptUntil = time.Time{}
		rec.UpdatedAt = g.now
		rows = append(rows, ReceiptRow{
			RejectID:  rec.ID,
			RowNumber: rec.RowNumber,
			Reason:    rec.Reason,
			Round:     rec.Round,
			State:     rec.State,
		})
	}
	g.syncBatchStateLocked(batch)
	return Receipt{
		BatchID:     batch.id,
		Columns:     []string{"reject_id", "row_number", "reason", "round", "state"},
		Rows:        rows,
		GeneratedAt: g.now,
	}, nil
}

// SubmitCorrection applies corrected rows by their stable reject ids.
func (g *ImportExportReworkLedger) SubmitCorrection(batchID string, corrections []CorrectionInput) ([]ReworkResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return nil, ErrBatchNotFound
	}

	targets := make([]*rejectRecord, len(corrections))
	for i, correction := range corrections {
		rec := g.rejects[correction.RejectID]
		if rec == nil || rec.BatchID != batch.id {
			return nil, ErrUnmatchedRow
		}
		if g.isActiveExemptionLocked(rec) {
			return nil, ErrExempted
		}
		targets[i] = rec
	}

	results := make([]ReworkResult, 0, len(corrections))
	for i, rec := range targets {
		if rec.State != RejectStateClosed {
			rec.State = RejectStateClosed
			rec.ClosedAt = g.now
			rec.ExemptUntil = time.Time{}
			rec.UpdatedAt = g.now
		}
		results = append(results, ReworkResult{
			RejectID: corrections[i].RejectID,
			Closed:   true,
			Round:    rec.Round,
			State:    rec.State,
		})
	}
	g.syncBatchStateLocked(batch)
	return results, nil
}

// ReopenReject returns a closed reject row to rework after another failure.
func (g *ImportExportReworkLedger) ReopenReject(rejectID, reason string) (RejectCase, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.rejects[rejectID]
	if !ok {
		return RejectCase{}, ErrRejectNotFound
	}
	if rec.State != RejectStateClosed {
		return RejectCase{}, ErrInvalidReject
	}
	if rec.Round >= g.cfg.MaxRounds {
		return RejectCase{}, ErrRoundLimit
	}

	rec.Round++
	rec.State = RejectStatePendingResubmit
	rec.ClosedAt = time.Time{}
	rec.ExemptUntil = time.Time{}
	reason = strings.TrimSpace(reason)
	if reason != "" {
		rec.Reason = reason
	}
	rec.UpdatedAt = g.now

	batch := g.batches[rec.BatchID]
	if batch != nil {
		batch.state = BatchStateInProgress
		batch.completedStatus = nil
		g.syncBatchStateLocked(batch)
	}
	return rec.RejectCase, nil
}

// GrantExemption exempts one reject row until an absolute deadline.
func (g *ImportExportReworkLedger) GrantExemption(rejectID string, until time.Time) (RejectCase, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.rejects[rejectID]
	if !ok {
		return RejectCase{}, ErrRejectNotFound
	}
	if rec.State == RejectStateClosed {
		return RejectCase{}, ErrInvalidReject
	}
	if until.Sub(g.now) > g.cfg.MaxExemption {
		return RejectCase{}, ErrExemptionTooLong
	}

	rec.State = RejectStateExempted
	rec.ExemptUntil = until
	rec.UpdatedAt = g.now
	if batch := g.batches[rec.BatchID]; batch != nil {
		g.syncBatchStateLocked(batch)
	}
	return rec.RejectCase, nil
}

// RevokeExemption cancels an exemption before it expires.
func (g *ImportExportReworkLedger) RevokeExemption(rejectID string) (RejectCase, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.rejects[rejectID]
	if !ok {
		return RejectCase{}, ErrRejectNotFound
	}
	if rec.State != RejectStateExempted {
		return RejectCase{}, ErrNotExempted
	}

	rec.State = RejectStatePendingResubmit
	rec.ExemptUntil = time.Time{}
	rec.UpdatedAt = g.now
	if batch := g.batches[rec.BatchID]; batch != nil {
		batch.state = BatchStateInProgress
		batch.completedStatus = nil
		g.syncBatchStateLocked(batch)
	}
	return rec.RejectCase, nil
}

// Advance expires exemptions whose absolute deadline has passed.
func (g *ImportExportReworkLedger) Advance(now time.Time) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.now = now
	expired := 0
	for _, rec := range g.rejects {
		if rec.State != RejectStateExempted || rec.ExemptUntil.After(now) {
			continue
		}
		rec.State = RejectStatePendingResubmit
		rec.ExemptUntil = time.Time{}
		rec.UpdatedAt = now
		expired++
	}

	for _, batch := range g.batches {
		if batch.state == BatchStateCompleted && g.openCountLocked(batch) > 0 {
			batch.state = BatchStateInProgress
			batch.completedStatus = nil
		}
		g.syncBatchStateLocked(batch)
	}
	return expired, nil
}

// CloseBatch completes a batch whose reject rows are closed or exempt.
func (g *ImportExportReworkLedger) CloseBatch(batchID string) (BatchStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return BatchStatus{}, ErrBatchNotFound
	}

	status := g.statusLocked(batch)
	if batch.state == BatchStateCompleted && status.Open == 0 {
		if batch.completedStatus != nil {
			return *batch.completedStatus, nil
		}
		batch.completedStatus = cloneStatus(status)
		return status, nil
	}
	if status.Open > 0 {
		if batch.state == BatchStateCompleted {
			batch.state = BatchStateInProgress
			batch.completedStatus = nil
		}
		status.State = BatchStateInProgress
		return status, fmt.Errorf("%w: %d open reject row(s)", ErrBatchOpen, status.Open)
	}

	status.State = BatchStateCompleted
	batch.state = BatchStateCompleted
	batch.completedStatus = cloneStatus(status)
	return status, nil
}

// Progress reports the closure counts of one batch.
func (g *ImportExportReworkLedger) Progress(batchID string) (BatchStatus, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return BatchStatus{}, ErrBatchNotFound
	}
	return g.statusLocked(batch), nil
}

// RejectState returns a copy of one reject case.
func (g *ImportExportReworkLedger) RejectState(rejectID string) (RejectCase, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	rec, ok := g.rejects[rejectID]
	if !ok {
		return RejectCase{}, false
	}
	return rec.RejectCase, true
}

// ListRejects lists the reject cases of a batch in registration order.
func (g *ImportExportReworkLedger) ListRejects(batchID string) []RejectCase {
	g.mu.RLock()
	defer g.mu.RUnlock()

	batchID = strings.TrimSpace(batchID)
	batch, ok := g.batches[batchID]
	if !ok {
		return nil
	}
	out := make([]RejectCase, 0, len(batch.rejectIDs))
	for _, id := range batch.rejectIDs {
		if rec := g.rejects[id]; rec != nil {
			out = append(out, rec.RejectCase)
		}
	}
	return out
}

type snapshotBatch struct {
	ID              string       `json:"id"`
	State           string       `json:"state"`
	TotalRows       int          `json:"total_rows"`
	CompletedStatus *BatchStatus `json:"completed_status,omitempty"`
}

type snapshotReject struct {
	Case     RejectCase `json:"case"`
	Sequence int64      `json:"sequence"`
}

type ledgerSnapshot struct {
	Version      int              `json:"version"`
	Now          time.Time        `json:"now"`
	NextSequence int64            `json:"next_sequence"`
	Batches      []snapshotBatch  `json:"batches"`
	Rejects      []snapshotReject `json:"rejects"`
}

// Snapshot serialises batches, reject cases and rework rounds.
func (g *ImportExportReworkLedger) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	batchIDs := make([]string, 0, len(g.batches))
	for id := range g.batches {
		batchIDs = append(batchIDs, id)
	}
	sort.Strings(batchIDs)

	snap := ledgerSnapshot{
		Version:      reworkSnapshotVersion,
		Now:          g.now,
		NextSequence: g.nextSeq,
		Batches:      make([]snapshotBatch, 0, len(batchIDs)),
		Rejects:      make([]snapshotReject, 0, len(g.registers)),
	}
	for _, id := range batchIDs {
		batch := g.batches[id]
		item := snapshotBatch{
			ID:        batch.id,
			State:     batch.state,
			TotalRows: batch.totalRows,
		}
		if batch.completedStatus != nil {
			status := *batch.completedStatus
			item.CompletedStatus = &status
		}
		snap.Batches = append(snap.Batches, item)
	}
	for _, id := range g.registers {
		rec := g.rejects[id]
		if rec == nil {
			continue
		}
		snap.Rejects = append(snap.Rejects, snapshotReject{Case: rec.RejectCase, Sequence: rec.sequence})
	}
	return json.Marshal(snap)
}

// Restore replaces the ledger content with a snapshot payload.
func (g *ImportExportReworkLedger) Restore(data []byte) error {
	var snap ledgerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != reworkSnapshotVersion || snap.NextSequence < 0 || snap.Batches == nil || snap.Rejects == nil {
		return ErrBadSnapshot
	}

	batches := make(map[string]*batchRecord, len(snap.Batches))
	for _, item := range snap.Batches {
		id := strings.TrimSpace(item.ID)
		if id == "" || item.TotalRows <= 0 || !validBatchState(item.State) {
			return ErrBadSnapshot
		}
		if _, exists := batches[id]; exists {
			return ErrBadSnapshot
		}
		batch := &batchRecord{
			id:            id,
			state:         item.State,
			totalRows:     item.TotalRows,
			rowToRejectID: make(map[int]string),
		}
		if item.CompletedStatus != nil {
			status := *item.CompletedStatus
			if item.State != BatchStateCompleted || status.BatchID != id ||
				status.State != BatchStateCompleted || status.TotalRows != item.TotalRows ||
				status.Closed < 0 || status.Exempt < 0 || status.Open != 0 {
				return ErrBadSnapshot
			}
			batch.completedStatus = &status
		}
		batches[id] = batch
	}

	rejects := make(map[string]*rejectRecord, len(snap.Rejects))
	registers := make([]string, 0, len(snap.Rejects))
	maxSequence := int64(0)
	sequences := make(map[int64]bool, len(snap.Rejects))
	for _, item := range snap.Rejects {
		recCase := item.Case
		if recCase.ID == "" || recCase.BatchID == "" || recCase.RowNumber <= 0 ||
			recCase.Reason == "" || recCase.Round < 1 || !validRejectState(recCase.State) {
			return ErrBadSnapshot
		}
		if recCase.State == RejectStateExempted && recCase.ExemptUntil.IsZero() {
			return ErrBadSnapshot
		}
		batch := batches[strings.TrimSpace(recCase.BatchID)]
		if batch == nil {
			return ErrBadSnapshot
		}
		recCase.BatchID = batch.id
		if _, exists := rejects[recCase.ID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := batch.rowToRejectID[recCase.RowNumber]; exists {
			return ErrBadSnapshot
		}
		if item.Sequence < 1 || sequences[item.Sequence] {
			return ErrBadSnapshot
		}
		sequences[item.Sequence] = true
		if item.Sequence > maxSequence {
			maxSequence = item.Sequence
		}
		rec := &rejectRecord{RejectCase: recCase, sequence: item.Sequence}
		rejects[recCase.ID] = rec
		registers = append(registers, recCase.ID)
		batch.rejectIDs = append(batch.rejectIDs, recCase.ID)
		batch.rowToRejectID[recCase.RowNumber] = recCase.ID
	}
	if snap.NextSequence < maxSequence {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.batches = batches
	g.rejects = rejects
	g.registers = registers
	g.nextSeq = snap.NextSequence
	if g.now.IsZero() {
		g.now = snap.Now
	}
	return nil
}

func makeRejectID(batchID string, rowNumber int, sequence int64) string {
	return "reject:" + batchID + ":" + strconv.Itoa(rowNumber) + ":" + strconv.FormatInt(sequence, 10)
}

func (g *ImportExportReworkLedger) isActiveExemptionLocked(rec *rejectRecord) bool {
	return rec.State == RejectStateExempted && rec.ExemptUntil.After(g.now)
}

func (g *ImportExportReworkLedger) openCountLocked(batch *batchRecord) int {
	open := 0
	for _, id := range batch.rejectIDs {
		rec := g.rejects[id]
		if rec == nil || rec.State == RejectStateClosed || g.isActiveExemptionLocked(rec) {
			continue
		}
		open++
	}
	return open
}

func (g *ImportExportReworkLedger) statusLocked(batch *batchRecord) BatchStatus {
	status := BatchStatus{
		BatchID:   batch.id,
		State:     batch.state,
		TotalRows: batch.totalRows,
	}
	for _, id := range batch.rejectIDs {
		rec := g.rejects[id]
		if rec == nil {
			continue
		}
		switch {
		case rec.State == RejectStateClosed:
			status.Closed++
		case g.isActiveExemptionLocked(rec):
			status.Exempt++
		default:
			status.Open++
		}
	}

	if batch.state != BatchStateCompleted {
		if status.Open == 0 && len(batch.rejectIDs) > 0 {
			status.State = BatchStatePendingClose
		} else {
			status.State = BatchStateInProgress
		}
	} else if status.Open > 0 {
		status.State = BatchStateInProgress
	} else {
		status.State = BatchStateCompleted
	}
	return status
}

func (g *ImportExportReworkLedger) syncBatchStateLocked(batch *batchRecord) {
	if batch == nil {
		return
	}
	status := g.statusLocked(batch)
	if batch.state == BatchStateCompleted {
		if status.Open > 0 {
			batch.state = BatchStateInProgress
			batch.completedStatus = nil
		}
		return
	}
	batch.state = status.State
}

func cloneStatus(status BatchStatus) *BatchStatus {
	copy := status
	return &copy
}

func validBatchState(state string) bool {
	switch state {
	case BatchStateInProgress, BatchStatePendingClose, BatchStateCompleted:
		return true
	default:
		return false
	}
}

func validRejectState(state string) bool {
	switch state {
	case RejectStateRejected, RejectStateExported, RejectStatePendingResubmit,
		RejectStateResubmitted, RejectStateClosed, RejectStateExempted:
		return true
	default:
		return false
	}
}
