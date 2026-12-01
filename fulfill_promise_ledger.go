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

type lineKey struct {
	orderID string
	lineID  string
}

// FulfillPromiseLedger owns order line promises, batches and handover marks.
type FulfillPromiseLedger struct {
	mu sync.RWMutex

	cfg PromiseConfig
	now time.Time

	batches     map[string]*Batch
	promises    map[string]*Promise
	history     map[lineKey][]string
	handovers   map[lineKey]Handover
	activeLines map[lineKey]string

	nextBatchSeq   uint64
	nextPromiseSeq uint64
}

// NewFulfillPromiseLedger builds an empty ledger with the given limits.
func NewFulfillPromiseLedger(cfg PromiseConfig) *FulfillPromiseLedger {
	return &FulfillPromiseLedger{
		cfg:         cfg,
		now:         time.Now(),
		batches:     make(map[string]*Batch),
		promises:    make(map[string]*Promise),
		history:     make(map[lineKey][]string),
		handovers:   make(map[lineKey]Handover),
		activeLines: make(map[lineKey]string),
	}
}

// Config returns the limits the ledger was built with.
func (l *FulfillPromiseLedger) Config() PromiseConfig {
	return l.cfg
}

// SetNow moves the ledger clock.
func (l *FulfillPromiseLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// CreatePromise creates the first promise version of one order line.
func (l *FulfillPromiseLedger) CreatePromise(spec PromiseSpec) (Promise, error) {
	if strings.TrimSpace(spec.PromiseID) == "" ||
		strings.TrimSpace(spec.OrderID) == "" ||
		strings.TrimSpace(spec.LineID) == "" ||
		strings.TrimSpace(spec.WarehouseID) == "" ||
		strings.TrimSpace(spec.BatchID) == "" {
		return Promise{}, ErrInvalidPromise
	}
	if spec.PromisedAt.IsZero() {
		return Promise{}, ErrInvalidPromiseDate
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	if _, exists := l.promises[spec.PromiseID]; exists {
		return Promise{}, ErrPromiseExists
	}
	key := makeLineKey(spec.OrderID, spec.LineID)
	if len(l.history[key]) != 0 {
		return Promise{}, ErrPromiseExists
	}

	batch, exists := l.batches[spec.BatchID]
	if exists {
		if batch.WarehouseID != spec.WarehouseID {
			return Promise{}, ErrWarehouseMismatch
		}
		if batch.State != BatchStateDraft {
			return Promise{}, ErrStateConflict
		}
	}
	if l.exceedsPromiseLimit(1) {
		return Promise{}, ErrPromiseLimit
	}

	if !exists {
		batch = &Batch{
			BatchID:     spec.BatchID,
			WarehouseID: spec.WarehouseID,
			State:       BatchStateDraft,
		}
		l.batches[batch.BatchID] = batch
	}

	now := l.now
	promise := &Promise{
		PromiseID:   spec.PromiseID,
		OrderID:     spec.OrderID,
		LineID:      spec.LineID,
		WarehouseID: spec.WarehouseID,
		BatchID:     spec.BatchID,
		Version:     1,
		State:       PromiseStateDraft,
		PromisedAt:  spec.PromisedAt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	l.promises[promise.PromiseID] = promise
	l.history[key] = append(l.history[key], promise.PromiseID)
	batch.PromiseIDs = append(batch.PromiseIDs, promise.PromiseID)

	return copyPromise(promise), nil
}

// ActivateBatch makes every draft promise of a batch effective at once.
func (l *FulfillPromiseLedger) ActivateBatch(batchID string) (Batch, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	batch, ok := l.batches[batchID]
	if !ok {
		return Batch{}, ErrBatchNotFound
	}
	switch batch.State {
	case BatchStateActive:
		return Batch{}, ErrBatchActive
	case BatchStateDraft:
	case BatchStateSuperseded:
		return Batch{}, ErrStateConflict
	default:
		return Batch{}, ErrStateConflict
	}
	if len(batch.PromiseIDs) == 0 {
		return Batch{}, ErrEmptyBatch
	}
	if l.cfg.MaxBatchLines > 0 && len(batch.PromiseIDs) > l.cfg.MaxBatchLines {
		return Batch{}, ErrBatchLimit
	}

	seenLines := make(map[lineKey]struct{}, len(batch.PromiseIDs))
	for _, promiseID := range batch.PromiseIDs {
		promise, exists := l.promises[promiseID]
		if !exists {
			return Batch{}, ErrPromiseNotFound
		}
		if promise.State != PromiseStateDraft {
			return Batch{}, ErrStateConflict
		}
		key := makeLineKey(promise.OrderID, promise.LineID)
		if _, duplicate := seenLines[key]; duplicate {
			return Batch{}, ErrBatchConflict
		}
		seenLines[key] = struct{}{}
		if _, conflict := l.activeLines[key]; conflict {
			return Batch{}, ErrBatchConflict
		}
	}

	now := l.now
	batch.State = BatchStateActive
	batch.ActivatedAt = now
	for _, promiseID := range batch.PromiseIDs {
		promise := l.promises[promiseID]
		promise.State = PromiseStateActive
		promise.UpdatedAt = now
		l.activeLines[makeLineKey(promise.OrderID, promise.LineID)] = promise.PromiseID
	}

	return copyBatch(batch), nil
}

// RecordHandover writes the line handover watermark.
func (l *FulfillPromiseLedger) RecordHandover(orderID, lineID string, at time.Time) (Handover, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	key := makeLineKey(orderID, lineID)
	if len(l.history[key]) == 0 {
		return Handover{}, ErrLineNotFound
	}

	if current, ok := l.handovers[key]; ok {
		if !at.After(current.At) {
			return current, nil
		}
	}

	handover := Handover{OrderID: orderID, LineID: lineID, At: at}
	l.handovers[key] = handover
	return handover, nil
}

// Recalculate derives new draft batches for the lines that are not handed over.
func (l *FulfillPromiseLedger) Recalculate(batchID string) (Recalculation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	source, ok := l.batches[batchID]
	if !ok {
		return Recalculation{}, ErrBatchNotFound
	}

	switch source.State {
	case BatchStateActive, BatchStateSuperseded:
	case BatchStateDraft:
		if !(l.cfg.MaxBatchLines > 0 && len(source.PromiseIDs) > l.cfg.MaxBatchLines) {
			return Recalculation{}, ErrStateConflict
		}
	default:
		return Recalculation{}, ErrStateConflict
	}

	type candidate struct {
		source    *Promise
		version   int
		warehouse string
	}

	candidates := make([]candidate, 0, len(source.PromiseIDs))
	frozenLines := make([]string, 0)
	skipped := 0
	seenLines := make(map[lineKey]struct{}, len(source.PromiseIDs))
	for _, promiseID := range source.PromiseIDs {
		promise, exists := l.promises[promiseID]
		if !exists {
			return Recalculation{}, ErrPromiseNotFound
		}
		key := makeLineKey(promise.OrderID, promise.LineID)
		if _, duplicate := seenLines[key]; duplicate {
			continue
		}
		seenLines[key] = struct{}{}

		if _, handedOver := l.handovers[key]; handedOver {
			skipped++
			frozenLines = append(frozenLines, promise.LineID)
			continue
		}
		candidates = append(candidates, candidate{
			source:    promise,
			version:   l.latestVersion(key) + 1,
			warehouse: promise.WarehouseID,
		})
	}
	if l.exceedsPromiseLimit(len(candidates)) {
		return Recalculation{}, ErrPromiseLimit
	}

	groupOrder := make([]string, 0)
	groups := make(map[string][]candidate)
	for _, item := range candidates {
		if _, exists := groups[item.warehouse]; !exists {
			groupOrder = append(groupOrder, item.warehouse)
		}
		groups[item.warehouse] = append(groups[item.warehouse], item)
	}

	reservedBatches := make(map[string]struct{})
	reservedPromises := make(map[string]struct{})
	newBatchIDs := make([]string, 0)
	type generatedBatch struct {
		batch    *Batch
		promises []*Promise
	}
	generated := make([]generatedBatch, 0)
	now := l.now

	for _, warehouseID := range groupOrder {
		items := groups[warehouseID]
		chunkSize := len(items)
		if l.cfg.MaxBatchLines > 0 && chunkSize > l.cfg.MaxBatchLines {
			chunkSize = l.cfg.MaxBatchLines
		}
		for start := 0; start < len(items); start += chunkSize {
			end := start + chunkSize
			if end > len(items) {
				end = len(items)
			}

			newBatchID := l.nextGeneratedBatchID(reservedBatches)
			batch := &Batch{
				BatchID:       newBatchID,
				WarehouseID:   warehouseID,
				State:         BatchStateDraft,
				ParentBatchID: source.BatchID,
			}
			createdPromises := make([]*Promise, 0, end-start)
			for _, item := range items[start:end] {
				promiseID := l.nextGeneratedPromiseID(reservedPromises)
				promise := &Promise{
					PromiseID:   promiseID,
					OrderID:     item.source.OrderID,
					LineID:      item.source.LineID,
					WarehouseID: item.warehouse,
					BatchID:     newBatchID,
					Version:     item.version,
					State:       PromiseStateDraft,
					PromisedAt:  now.Add(l.cfg.LeadTime),
					CreatedAt:   now,
					UpdatedAt:   now,
				}
				batch.PromiseIDs = append(batch.PromiseIDs, promiseID)
				createdPromises = append(createdPromises, promise)
			}
			generated = append(generated, generatedBatch{batch: batch, promises: createdPromises})
			newBatchIDs = append(newBatchIDs, newBatchID)
		}
	}

	for _, item := range generated {
		l.batches[item.batch.BatchID] = item.batch
		for _, promise := range item.promises {
			l.promises[promise.PromiseID] = promise
			key := makeLineKey(promise.OrderID, promise.LineID)
			l.history[key] = append(l.history[key], promise.PromiseID)
		}
	}

	return Recalculation{
		SourceBatchID: source.BatchID,
		NewBatchIDs:   newBatchIDs,
		Created:       len(candidates),
		Skipped:       skipped,
		FrozenLines:   frozenLines,
	}, nil
}

// MarkAtRisk appends a risk note to a promise.
func (l *FulfillPromiseLedger) MarkAtRisk(promiseID, note string) (Promise, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	promise, ok := l.promises[promiseID]
	if !ok {
		return Promise{}, ErrPromiseNotFound
	}
	switch promise.State {
	case PromiseStateDraft, PromiseStateSuperseded:
		return Promise{}, ErrPromiseNotActive
	case PromiseStateActive:
		promise.State = PromiseStateAtRisk
	case PromiseStateAtRisk, PromiseStateFulfilled, PromiseStateBreached:
	default:
		return Promise{}, ErrStateConflict
	}

	promise.RiskNotes = append(promise.RiskNotes, note)
	promise.UpdatedAt = l.now
	return copyPromise(promise), nil
}

// MarkFulfilled closes a promise as fulfilled.
func (l *FulfillPromiseLedger) MarkFulfilled(promiseID string) (Promise, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	promise, ok := l.promises[promiseID]
	if !ok {
		return Promise{}, ErrPromiseNotFound
	}
	switch promise.State {
	case PromiseStateActive, PromiseStateAtRisk:
		promise.State = PromiseStateFulfilled
		promise.UpdatedAt = l.now
	case PromiseStateFulfilled:
		return copyPromise(promise), nil
	case PromiseStateBreached:
		return Promise{}, ErrStateConflict
	case PromiseStateDraft, PromiseStateSuperseded:
		return Promise{}, ErrPromiseNotActive
	default:
		return Promise{}, ErrStateConflict
	}
	return copyPromise(promise), nil
}

// MarkBreached closes a promise as breached.
func (l *FulfillPromiseLedger) MarkBreached(promiseID, reason string) (Promise, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	promise, ok := l.promises[promiseID]
	if !ok {
		return Promise{}, ErrPromiseNotFound
	}
	switch promise.State {
	case PromiseStateActive, PromiseStateAtRisk:
		promise.State = PromiseStateBreached
		promise.RiskNotes = append(promise.RiskNotes, reason)
		promise.UpdatedAt = l.now
	case PromiseStateBreached:
		return copyPromise(promise), nil
	case PromiseStateFulfilled:
		return Promise{}, ErrStateConflict
	case PromiseStateDraft, PromiseStateSuperseded:
		return Promise{}, ErrPromiseNotActive
	default:
		return Promise{}, ErrStateConflict
	}
	return copyPromise(promise), nil
}

// SupersedeBatch retires the active promises of one batch.
func (l *FulfillPromiseLedger) SupersedeBatch(batchID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	batch, ok := l.batches[batchID]
	if !ok {
		return 0, ErrBatchNotFound
	}
	switch batch.State {
	case BatchStateSuperseded:
		return 0, nil
	case BatchStateDraft:
		return 0, ErrStateConflict
	case BatchStateActive:
	default:
		return 0, ErrStateConflict
	}

	retired := 0
	now := l.now
	for _, promiseID := range batch.PromiseIDs {
		promise, exists := l.promises[promiseID]
		if !exists {
			continue
		}
		key := makeLineKey(promise.OrderID, promise.LineID)
		switch promise.State {
		case PromiseStateActive, PromiseStateAtRisk:
			promise.State = PromiseStateSuperseded
			promise.UpdatedAt = now
			retired++
		}
		if current, active := l.activeLines[key]; active && current == promise.PromiseID {
			delete(l.activeLines, key)
		}
	}
	batch.State = BatchStateSuperseded
	return retired, nil
}

// GetHistory returns every promise version of one order line.
func (l *FulfillPromiseLedger) GetHistory(orderID, lineID string) []Promise {
	l.mu.RLock()
	defer l.mu.RUnlock()

	ids := l.history[makeLineKey(orderID, lineID)]
	versions := make([]Promise, 0, len(ids))
	for _, promiseID := range ids {
		if promise, ok := l.promises[promiseID]; ok {
			versions = append(versions, copyPromise(promise))
		}
	}
	sort.Slice(versions, func(i, j int) bool {
		if versions[i].Version != versions[j].Version {
			return versions[i].Version < versions[j].Version
		}
		if !versions[i].CreatedAt.Equal(versions[j].CreatedAt) {
			return versions[i].CreatedAt.Before(versions[j].CreatedAt)
		}
		return versions[i].PromiseID < versions[j].PromiseID
	})
	return versions
}

// PromiseState returns a copy of one promise.
func (l *FulfillPromiseLedger) PromiseState(promiseID string) (Promise, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	promise, ok := l.promises[promiseID]
	if !ok {
		return Promise{}, false
	}
	return copyPromise(promise), true
}

// BatchState returns a copy of one batch.
func (l *FulfillPromiseLedger) BatchState(batchID string) (Batch, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	batch, ok := l.batches[batchID]
	if !ok {
		return Batch{}, false
	}
	return copyBatch(batch), true
}

// HandoverAt returns the handover watermark of one order line.
func (l *FulfillPromiseLedger) HandoverAt(orderID, lineID string) (time.Time, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	handover, ok := l.handovers[makeLineKey(orderID, lineID)]
	if !ok {
		return time.Time{}, false
	}
	return handover.At, true
}

type promiseLedgerSnapshot struct {
	Batches   []Batch    `json:"batches"`
	Promises  []Promise  `json:"promises"`
	Handovers []Handover `json:"handovers"`
	Now       time.Time  `json:"now"`
}

// Export serialises the ledger for recovery.
func (l *FulfillPromiseLedger) Export() ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	snapshot := promiseLedgerSnapshot{
		Batches:   make([]Batch, 0, len(l.batches)),
		Promises:  make([]Promise, 0, len(l.promises)),
		Handovers: make([]Handover, 0, len(l.handovers)),
		Now:       l.now,
	}
	for _, batch := range l.batches {
		snapshot.Batches = append(snapshot.Batches, copyBatch(batch))
	}
	for _, promise := range l.promises {
		snapshot.Promises = append(snapshot.Promises, copyPromise(promise))
	}
	for _, handover := range l.handovers {
		snapshot.Handovers = append(snapshot.Handovers, handover)
	}
	sort.Slice(snapshot.Batches, func(i, j int) bool {
		return snapshot.Batches[i].BatchID < snapshot.Batches[j].BatchID
	})
	sort.Slice(snapshot.Promises, func(i, j int) bool {
		a, b := snapshot.Promises[i], snapshot.Promises[j]
		if a.OrderID != b.OrderID {
			return a.OrderID < b.OrderID
		}
		if a.LineID != b.LineID {
			return a.LineID < b.LineID
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.PromiseID < b.PromiseID
	})
	sort.Slice(snapshot.Handovers, func(i, j int) bool {
		a, b := snapshot.Handovers[i], snapshot.Handovers[j]
		if a.OrderID != b.OrderID {
			return a.OrderID < b.OrderID
		}
		return a.LineID < b.LineID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the ledger content with an exported payload.
func (l *FulfillPromiseLedger) Restore(data []byte) error {
	var snapshot *promiseLedgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot == nil {
		return ErrBadSnapshot
	}

	batches := make(map[string]*Batch, len(snapshot.Batches))
	batchPromises := make(map[string]map[string]struct{}, len(snapshot.Batches))
	for _, batch := range snapshot.Batches {
		if strings.TrimSpace(batch.BatchID) == "" || strings.TrimSpace(batch.WarehouseID) == "" {
			return ErrBadSnapshot
		}
		if !validBatchState(batch.State) {
			return ErrBadSnapshot
		}
		if _, exists := batches[batch.BatchID]; exists {
			return ErrBadSnapshot
		}
		cloned := batch
		cloned.PromiseIDs = append([]string(nil), batch.PromiseIDs...)
		references := make(map[string]struct{}, len(cloned.PromiseIDs))
		for _, promiseID := range cloned.PromiseIDs {
			if promiseID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := references[promiseID]; duplicate {
				return ErrBadSnapshot
			}
			references[promiseID] = struct{}{}
		}
		batches[cloned.BatchID] = &cloned
		batchPromises[cloned.BatchID] = references
	}

	promises := make(map[string]*Promise, len(snapshot.Promises))
	history := make(map[lineKey][]string)
	versions := make(map[lineKey]map[int]struct{})
	listed := make(map[string]struct{}, len(snapshot.Promises))
	for _, promise := range snapshot.Promises {
		if strings.TrimSpace(promise.PromiseID) == "" ||
			strings.TrimSpace(promise.OrderID) == "" ||
			strings.TrimSpace(promise.LineID) == "" ||
			strings.TrimSpace(promise.WarehouseID) == "" ||
			strings.TrimSpace(promise.BatchID) == "" {
			return ErrBadSnapshot
		}
		if promise.Version < 1 || !validPromiseState(promise.State) || promise.PromisedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, exists := promises[promise.PromiseID]; exists {
			return ErrBadSnapshot
		}
		batch, exists := batches[promise.BatchID]
		if !exists || batch.WarehouseID != promise.WarehouseID {
			return ErrBadSnapshot
		}

		cloned := promise
		cloned.RiskNotes = append([]string(nil), promise.RiskNotes...)
		promises[cloned.PromiseID] = &cloned
		key := makeLineKey(cloned.OrderID, cloned.LineID)
		history[key] = append(history[key], cloned.PromiseID)
		if versions[key] == nil {
			versions[key] = make(map[int]struct{})
		}
		if _, duplicate := versions[key][cloned.Version]; duplicate {
			return ErrBadSnapshot
		}
		versions[key][cloned.Version] = struct{}{}
	}

	for promiseID := range promises {
		listed[promiseID] = struct{}{}
	}
	for batchID := range batches {
		references := batchPromises[batchID]
		seenLines := make(map[lineKey]struct{}, len(references))
		for promiseID := range references {
			promise, exists := promises[promiseID]
			if !exists || promise.BatchID != batchID {
				return ErrBadSnapshot
			}
			key := makeLineKey(promise.OrderID, promise.LineID)
			if _, duplicate := seenLines[key]; duplicate {
				return ErrBadSnapshot
			}
			seenLines[key] = struct{}{}
			delete(listed, promiseID)
		}
	}
	if len(listed) != 0 {
		return ErrBadSnapshot
	}

	activeLines := make(map[lineKey]string)
	for _, batch := range batches {
		if batch.State != BatchStateActive {
			continue
		}
		for promiseID := range batchPromises[batch.BatchID] {
			promise := promises[promiseID]
			key := makeLineKey(promise.OrderID, promise.LineID)
			if _, conflict := activeLines[key]; conflict {
				return ErrBadSnapshot
			}
			activeLines[key] = promise.PromiseID
		}
	}

	handovers := make(map[lineKey]Handover, len(snapshot.Handovers))
	for _, handover := range snapshot.Handovers {
		if strings.TrimSpace(handover.OrderID) == "" || strings.TrimSpace(handover.LineID) == "" {
			return ErrBadSnapshot
		}
		key := makeLineKey(handover.OrderID, handover.LineID)
		if len(history[key]) == 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := handovers[key]; duplicate {
			return ErrBadSnapshot
		}
		handovers[key] = handover
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.batches = batches
	l.promises = promises
	l.history = history
	l.handovers = handovers
	l.activeLines = activeLines
	l.nextBatchSeq = 0
	l.nextPromiseSeq = 0
	if !snapshot.Now.IsZero() {
		l.now = snapshot.Now
	}
	return nil
}

func (l *FulfillPromiseLedger) ensureLocked() {
	if l.batches == nil {
		l.batches = make(map[string]*Batch)
	}
	if l.promises == nil {
		l.promises = make(map[string]*Promise)
	}
	if l.history == nil {
		l.history = make(map[lineKey][]string)
	}
	if l.handovers == nil {
		l.handovers = make(map[lineKey]Handover)
	}
	if l.activeLines == nil {
		l.activeLines = make(map[lineKey]string)
	}
}

func (l *FulfillPromiseLedger) exceedsPromiseLimit(add int) bool {
	return l.cfg.MaxPromises > 0 && len(l.promises)+add > l.cfg.MaxPromises
}

func (l *FulfillPromiseLedger) latestVersion(key lineKey) int {
	latest := 0
	for _, promiseID := range l.history[key] {
		if promise, ok := l.promises[promiseID]; ok && promise.Version > latest {
			latest = promise.Version
		}
	}
	return latest
}

func (l *FulfillPromiseLedger) nextGeneratedBatchID(reserved map[string]struct{}) string {
	for {
		l.nextBatchSeq++
		batchID := fmt.Sprintf("recalc-batch-%d", l.nextBatchSeq)
		if _, exists := l.batches[batchID]; exists {
			continue
		}
		if _, exists := reserved[batchID]; exists {
			continue
		}
		reserved[batchID] = struct{}{}
		return batchID
	}
}

func (l *FulfillPromiseLedger) nextGeneratedPromiseID(reserved map[string]struct{}) string {
	for {
		l.nextPromiseSeq++
		promiseID := fmt.Sprintf("recalc-promise-%d", l.nextPromiseSeq)
		if _, exists := l.promises[promiseID]; exists {
			continue
		}
		if _, exists := reserved[promiseID]; exists {
			continue
		}
		reserved[promiseID] = struct{}{}
		return promiseID
	}
}

func makeLineKey(orderID, lineID string) lineKey {
	return lineKey{orderID: orderID, lineID: lineID}
}

func copyPromise(promise *Promise) Promise {
	cloned := *promise
	if promise.RiskNotes != nil {
		cloned.RiskNotes = append([]string{}, promise.RiskNotes...)
	}
	return cloned
}

func copyBatch(batch *Batch) Batch {
	cloned := *batch
	if batch.PromiseIDs != nil {
		cloned.PromiseIDs = append([]string{}, batch.PromiseIDs...)
	}
	return cloned
}

func validPromiseState(state string) bool {
	switch state {
	case PromiseStateDraft, PromiseStateActive, PromiseStateAtRisk,
		PromiseStateFulfilled, PromiseStateBreached, PromiseStateSuperseded:
		return true
	default:
		return false
	}
}

func validBatchState(state string) bool {
	switch state {
	case BatchStateDraft, BatchStateActive, BatchStateSuperseded:
		return true
	default:
		return false
	}
}
