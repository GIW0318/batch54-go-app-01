package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

// pendingEntry is one queued row inside a reference key bucket.
type pendingEntry struct {
	RowID      string
	Seq        int64
	EnqueuedAt time.Time
}

// ImportExportPendingReference owns imported rows, their pending queues and compensations.
type ImportExportPendingReference struct {
	mu            sync.Mutex
	cfg           QueueConfig
	now           time.Time
	seq           int64
	rows          map[string]*RowRecord
	arrived       map[string]bool
	pending       map[string][]pendingEntry
	compensations map[string]CompensatedRow
}

// NewImportExportPendingReference builds an empty queue with the given limits.
func NewImportExportPendingReference(cfg QueueConfig) *ImportExportPendingReference {
	return &ImportExportPendingReference{
		cfg:           cfg,
		rows:          make(map[string]*RowRecord),
		arrived:       make(map[string]bool),
		pending:       make(map[string][]pendingEntry),
		compensations: make(map[string]CompensatedRow),
	}
}

// Config returns the limits the queue was built with.
func (q *ImportExportPendingReference) Config() QueueConfig {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// SetNow moves the queue clock used for pending timeouts.
func (q *ImportExportPendingReference) SetNow(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

func (q *ImportExportPendingReference) clock() time.Time {
	if q.now.IsZero() {
		return time.Now()
	}
	return q.now
}

// SubmitRow imports one row, committing it now or parking it as pending.
func (q *ImportExportPendingReference) SubmitRow(row Row) (RowResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if strings.TrimSpace(row.RowID) == "" {
		return RowResult{}, ErrInvalidRowID
	}
	if strings.TrimSpace(row.ObjectKey) == "" {
		return RowResult{}, ErrInvalidObjectKey
	}
	if row.ReferenceKey != "" && strings.TrimSpace(row.ReferenceKey) == "" {
		return RowResult{}, ErrInvalidReference
	}
	if _, exists := q.rows[row.RowID]; exists {
		return RowResult{}, ErrRowExists
	}

	waiting := row.ReferenceKey != "" && !q.arrived[row.ReferenceKey]
	if waiting && q.cfg.MaxPendingPerReference > 0 &&
		len(q.pending[row.ReferenceKey]) >= q.cfg.MaxPendingPerReference {
		return RowResult{}, ErrPendingLimit
	}

	q.seq++
	record := &RowRecord{
		RowID:        row.RowID,
		ObjectKey:    row.ObjectKey,
		ReferenceKey: row.ReferenceKey,
		Seq:          q.seq,
	}
	q.rows[record.RowID] = record

	if !waiting {
		q.commitLocked(record)
		return RowResult{RowID: record.RowID, State: RowStateCommitted, ReferenceKey: record.ReferenceKey, Seq: record.Seq}, nil
	}

	record.State = RowStatePending
	q.pending[record.ReferenceKey] = append(q.pending[record.ReferenceKey], pendingEntry{
		RowID:      record.RowID,
		Seq:        record.Seq,
		EnqueuedAt: q.clock(),
	})
	return RowResult{RowID: record.RowID, State: RowStatePending, ReferenceKey: record.ReferenceKey, Seq: record.Seq}, nil
}

// commitLocked marks one row committed, registers its object key and wakes
// the rows waiting on that key. It returns every row committed by the cascade.
func (q *ImportExportPendingReference) commitLocked(record *RowRecord) []string {
	record.State = RowStateCommitted
	q.arrived[record.ObjectKey] = true
	committed := []string{record.RowID}
	committed = append(committed, q.wakeLocked(record.ObjectKey)...)
	return committed
}

// wakeLocked commits the pending rows of one arrived key in enqueue order.
func (q *ImportExportPendingReference) wakeLocked(referenceKey string) []string {
	queue := q.pending[referenceKey]
	if len(queue) == 0 {
		return nil
	}
	delete(q.pending, referenceKey)
	sort.SliceStable(queue, func(i, j int) bool { return queue[i].Seq < queue[j].Seq })
	var committed []string
	for _, entry := range queue {
		record, ok := q.rows[entry.RowID]
		if !ok || record.State != RowStatePending {
			continue
		}
		committed = append(committed, q.commitLocked(record)...)
	}
	return committed
}

// SubmitBatch imports one batch of rows in file order.
func (q *ImportExportPendingReference) SubmitBatch(rows []Row) (BatchResult, error) {
	if len(rows) == 0 {
		return BatchResult{}, ErrEmptyBatch
	}
	if q.cfg.MaxBatchRows > 0 && len(rows) > q.cfg.MaxBatchRows {
		return BatchResult{}, ErrBatchLimit
	}
	result := BatchResult{}
	for _, row := range rows {
		rowResult, err := q.SubmitRow(row)
		if err != nil {
			return result, err
		}
		switch rowResult.State {
		case RowStateCommitted:
			result.Committed = append(result.Committed, rowResult.RowID)
		case RowStatePending:
			result.Pending = append(result.Pending, rowResult.RowID)
		default:
			result.Rejected = append(result.Rejected, rowResult.RowID)
		}
	}
	return result, nil
}

// PendingFor returns the pending rows of one reference key in arrival order.
func (q *ImportExportPendingReference) PendingFor(referenceKey string) ([]PendingReference, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	queue := q.pending[referenceKey]
	result := make([]PendingReference, 0, len(queue))
	for _, entry := range queue {
		result = append(result, PendingReference{
			RowID:        entry.RowID,
			ReferenceKey: referenceKey,
			Seq:          entry.Seq,
			EnqueuedAt:   entry.EnqueuedAt,
		})
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Seq < result[j].Seq })
	return result, nil
}

// NotifyParentArrived registers a parent object and wakes its pending rows.
func (q *ImportExportPendingReference) NotifyParentArrived(parentKey string) (WakeReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if strings.TrimSpace(parentKey) == "" {
		return WakeReport{}, ErrInvalidObjectKey
	}
	q.arrived[parentKey] = true
	committed := q.wakeLocked(parentKey)
	return WakeReport{
		ReferenceKey: parentKey,
		Committed:    committed,
		Remaining:    len(q.pending[parentKey]),
	}, nil
}

// WakePending wakes the pending rows of an already arrived parent object.
func (q *ImportExportPendingReference) WakePending(referenceKey string) (WakeReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.arrived[referenceKey] {
		return WakeReport{}, ErrParentNotArrived
	}
	committed := q.wakeLocked(referenceKey)
	return WakeReport{
		ReferenceKey: referenceKey,
		Committed:    committed,
		Remaining:    len(q.pending[referenceKey]),
	}, nil
}

// CleanupExpired rejects pending rows that waited longer than the configured timeout.
func (q *ImportExportPendingReference) CleanupExpired(now time.Time) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rejected := 0
	for referenceKey, queue := range q.pending {
		kept := make([]pendingEntry, 0, len(queue))
		for _, entry := range queue {
			record, ok := q.rows[entry.RowID]
			if ok && record.State == RowStatePending && now.Sub(entry.EnqueuedAt) > q.cfg.PendingTimeout {
				record.State = RowStateRejected
				record.Reason = RejectReasonTimeout
				rejected++
				continue
			}
			kept = append(kept, entry)
		}
		if len(kept) == 0 {
			delete(q.pending, referenceKey)
		} else {
			q.pending[referenceKey] = kept
		}
	}
	return rejected, nil
}

// RevokeParent removes a parent object and compensates its committed children.
func (q *ImportExportPendingReference) RevokeParent(parentKey string) (CompensationReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if strings.TrimSpace(parentKey) == "" {
		return CompensationReport{}, ErrInvalidObjectKey
	}

	// Collect the full cascade before mutating anything so the revocation
	// and its compensation list stay atomic.
	seen := make(map[string]bool)
	var targets []*RowRecord
	queue := []string{parentKey}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		for _, record := range q.rows {
			if record.State == RowStateCommitted && record.ReferenceKey == key && !seen[record.RowID] {
				seen[record.RowID] = true
				targets = append(targets, record)
				queue = append(queue, record.ObjectKey)
			}
		}
	}

	fresh := 0
	for _, record := range targets {
		if _, ok := q.compensations[record.RowID]; !ok {
			fresh++
		}
	}
	if q.cfg.MaxCompensation > 0 && len(q.compensations)+fresh > q.cfg.MaxCompensation {
		return CompensationReport{}, ErrCompensationLimit
	}

	delete(q.arrived, parentKey)
	now := q.clock()
	compensated := make([]string, 0, fresh)
	for _, record := range targets {
		delete(q.arrived, record.ObjectKey)
		if _, ok := q.compensations[record.RowID]; ok {
			continue
		}
		q.compensations[record.RowID] = CompensatedRow{
			RowID:         record.RowID,
			ObjectKey:     record.ObjectKey,
			ParentKey:     record.ReferenceKey,
			CompensatedAt: now,
		}
		compensated = append(compensated, record.RowID)
	}
	return CompensationReport{ParentKey: parentKey, Compensated: compensated}, nil
}

// CompensationList returns every compensated row sorted by row identifier.
func (q *ImportExportPendingReference) CompensationList() ([]CompensatedRow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make([]CompensatedRow, 0, len(q.compensations))
	for _, compensated := range q.compensations {
		result = append(result, compensated)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].RowID < result[j].RowID })
	return result, nil
}

// RowState returns the durable record of one row when it exists.
func (q *ImportExportPendingReference) RowState(rowID string) (RowRecord, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	record, ok := q.rows[rowID]
	if !ok {
		return RowRecord{}, false
	}
	return *record, true
}

// snapshotPayload is the serialised form of the whole queue.
type snapshotPayload struct {
	Rows          []RowRecord               `json:"rows"`
	Pending       map[string][]pendingEntry `json:"pending"`
	Arrived       []string                  `json:"arrived"`
	Compensations []CompensatedRow          `json:"compensations"`
	Seq           int64                     `json:"seq"`
	Now           time.Time                 `json:"now"`
}

// Snapshot serialises rows, pending queues, arrived objects and compensations.
func (q *ImportExportPendingReference) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	payload := snapshotPayload{
		Rows:          make([]RowRecord, 0, len(q.rows)),
		Pending:       make(map[string][]pendingEntry, len(q.pending)),
		Arrived:       make([]string, 0, len(q.arrived)),
		Compensations: make([]CompensatedRow, 0, len(q.compensations)),
		Seq:           q.seq,
		Now:           q.now,
	}
	for _, record := range q.rows {
		payload.Rows = append(payload.Rows, *record)
	}
	sort.Slice(payload.Rows, func(i, j int) bool { return payload.Rows[i].Seq < payload.Rows[j].Seq })
	for referenceKey, queue := range q.pending {
		ordered := append([]pendingEntry(nil), queue...)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Seq < ordered[j].Seq })
		payload.Pending[referenceKey] = ordered
	}
	for key := range q.arrived {
		payload.Arrived = append(payload.Arrived, key)
	}
	sort.Strings(payload.Arrived)
	for _, compensated := range q.compensations {
		payload.Compensations = append(payload.Compensations, compensated)
	}
	sort.Slice(payload.Compensations, func(i, j int) bool {
		return payload.Compensations[i].RowID < payload.Compensations[j].RowID
	})
	return json.Marshal(payload)
}

// Restore replaces the queue content with a snapshot payload.
func (q *ImportExportPendingReference) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	rows := make(map[string]*RowRecord, len(payload.Rows))
	var maxSeq int64
	for _, record := range payload.Rows {
		if record.RowID == "" {
			return ErrBadSnapshot
		}
		copied := record
		rows[copied.RowID] = &copied
		if copied.Seq > maxSeq {
			maxSeq = copied.Seq
		}
	}
	pending := make(map[string][]pendingEntry, len(payload.Pending))
	for referenceKey, queue := range payload.Pending {
		ordered := append([]pendingEntry(nil), queue...)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Seq < ordered[j].Seq })
		for _, entry := range ordered {
			record, ok := rows[entry.RowID]
			if !ok || record.State != RowStatePending {
				return ErrBadSnapshot
			}
		}
		pending[referenceKey] = ordered
	}
	arrived := make(map[string]bool, len(payload.Arrived))
	for _, key := range payload.Arrived {
		arrived[key] = true
	}
	compensations := make(map[string]CompensatedRow, len(payload.Compensations))
	for _, compensated := range payload.Compensations {
		compensations[compensated.RowID] = compensated
	}
	seq := payload.Seq
	if maxSeq > seq {
		seq = maxSeq
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.rows = rows
	q.pending = pending
	q.arrived = arrived
	q.compensations = compensations
	q.seq = seq
	q.now = payload.Now
	return nil
}
