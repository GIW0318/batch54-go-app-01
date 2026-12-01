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
	ErrInvalidCategory   = errors.New("invalid category")
	ErrInvalidCapacity   = errors.New("invalid bulkhead capacity")
	ErrBulkheadExists    = errors.New("bulkhead already exists")
	ErrBulkheadLimit     = errors.New("bulkhead limit reached")
	ErrInvalidRequestID  = errors.New("invalid request id")
	ErrRequestExists     = errors.New("request already admitted or queued")
	ErrCategoryNotFound  = errors.New("category not found")
	ErrBulkheadFull      = errors.New("bulkhead full")
	ErrBulkheadDraining  = errors.New("bulkhead draining")
	ErrBulkheadRemoved   = errors.New("bulkhead removed")
	ErrQueueFull         = errors.New("bulkhead queue full")
	ErrRequestNotFound   = errors.New("request not found")
	ErrSlotNotHeld       = errors.New("request does not hold a slot")
	ErrInFlightRemaining = errors.New("bulkhead still has in-flight requests")
	ErrStateConflict     = errors.New("bulkhead state conflict")
	ErrCallerExists      = errors.New("caller already registered")
	ErrCallerNotFound    = errors.New("caller not registered")
	ErrInvalidCallerID   = errors.New("invalid caller id")
	ErrBadSnapshot       = errors.New("malformed bulkhead snapshot")
)

// Bulkhead states reported by the pool.
const (
	BulkheadStateActive     = "active"
	BulkheadStateSaturated  = "saturated"
	BulkheadStateDraining   = "draining"
	BulkheadStateRemoved    = "removed"
	SlotStateOccupied       = "occupied"
	QueuedStateWaiting      = "waiting"
	QueuedStateAdmitted     = "admitted"
	QueuedStateDrained      = "drained"
	CompleteReasonCompleted = "completed"
	CompleteReasonFailed    = "failed"
)

// Shrink receipt reasons record why a shrink attempt produced its receipt.
const (
	ShrinkReasonStarted = "shrink_started"
	ShrinkReasonWaiting = "waiting_in_flight"
	ShrinkReasonRemoved = "removed"
)

const bulkheadSnapshotVersion = 1

// BulkheadPoolConfig carries the hard limits of the pool.
type BulkheadPoolConfig struct {
	MaxBulkheads  int
	MaxQueueDepth int
}

// CallerProfile records the ordered categories a caller belongs to.
type CallerProfile struct {
	CallerID   string
	Categories []string
}

// RequestBulkhead is the fixed capacity of one caller category.
type RequestBulkhead struct {
	Category   string
	Generation int
	Capacity   int
	Occupied   int
	Queued     int
	State      string
	CreatedAt  time.Time
	DrainingAt time.Time
	RemovedAt  time.Time
}

// BulkheadSlot is one execution slot inside a bulkhead.
type BulkheadSlot struct {
	Category   string
	RequestID  string
	Generation int
	Index      int
	State      string
	AdmittedAt time.Time
	ReleasedAt time.Time
}

// QueuedRequest is one request waiting for a slot inside its own bulkhead.
type QueuedRequest struct {
	Category   string
	RequestID  string
	Generation int
	Position   int
	State      string
	EnqueuedAt time.Time
}

// CompletionResult reports the release of one request and the possible promotion
// of the head of the same bulkhead queue.
type CompletionResult struct {
	Category          string
	RequestID         string
	Generation        int
	Succeeded         bool
	Reason            string
	ReleasedIndex     int
	PromotedRequestID string
	PromotedSlotIndex int
	At                time.Time
}

// ShrinkReceipt is the audit record of a shrink or removal attempt.
type ShrinkReceipt struct {
	Category      string
	Generation    int
	Removed       bool
	Reason        string
	InFlight      int
	ReleasedSlots int
	At            time.Time
}

// PoolStats is a point-in-time summary of the pool.
type PoolStats struct {
	Bulkheads int
	Active    int
	Draining  int
	Removed   int
	Occupied  int
	Queued    int
}

// bulkheadRecord is the live, locked state of one category partition.
//
// slots is a fixed table of length Capacity: nil entries are free slot indices
// and non-nil entries are occupied slots. waiting is the per-category FIFO
// queue; drained retains the entries cleared when draining started.
type bulkheadRecord struct {
	info    RequestBulkhead
	slots   []*BulkheadSlot
	waiting []*QueuedRequest
	drained []*QueuedRequest
}

// ReqBulkheadPartitionPool owns fixed bulkheads partitioned by caller category.
//
// Every mutating operation takes the single pool mutex and commits the slot
// ledger and the queue ledger together, so admissions, promotions, drains and
// removals are serialised and no caller can ever observe a half-released
// bulkhead.
type ReqBulkheadPartitionPool struct {
	mu        sync.Mutex
	cfg       BulkheadPoolConfig
	clock     time.Time
	clockSet  bool
	callers   map[string]CallerProfile
	bulkheads map[string]*bulkheadRecord
	receipts  []ShrinkReceipt
}

// NewReqBulkheadPartitionPool builds an empty pool with the given limits.
func NewReqBulkheadPartitionPool(cfg BulkheadPoolConfig) *ReqBulkheadPartitionPool {
	return &ReqBulkheadPartitionPool{
		cfg:       cfg,
		callers:   make(map[string]CallerProfile),
		bulkheads: make(map[string]*bulkheadRecord),
	}
}

// Config returns the limits the pool was built with.
func (p *ReqBulkheadPartitionPool) Config() BulkheadPoolConfig {
	return p.cfg
}

// SetNow moves the pool clock used for audit timestamps.
func (p *ReqBulkheadPartitionPool) SetNow(now time.Time) {
	p.mu.Lock()
	p.clock = now
	p.clockSet = true
	p.mu.Unlock()
}

// nowLocked returns the injected clock or the current UTC time. The caller
// must hold p.mu.
func (p *ReqBulkheadPartitionPool) nowLocked() time.Time {
	if p.clockSet {
		return p.clock
	}
	return time.Now().UTC()
}

func validCategory(category string) bool {
	return strings.TrimSpace(category) != ""
}

func validRequestID(requestID string) bool {
	return strings.TrimSpace(requestID) != ""
}

func cloneCategories(categories []string) []string {
	if categories == nil {
		return nil
	}
	return append([]string(nil), categories...)
}

func cloneCallerProfile(profile CallerProfile) CallerProfile {
	profile.Categories = cloneCategories(profile.Categories)
	return profile
}

func newBulkheadRecord(category string, generation, capacity int, now time.Time) *bulkheadRecord {
	return &bulkheadRecord{
		info: RequestBulkhead{
			Category:   category,
			Generation: generation,
			Capacity:   capacity,
			State:      BulkheadStateActive,
			CreatedAt:  now,
		},
		slots:   make([]*BulkheadSlot, capacity),
		waiting: make([]*QueuedRequest, 0),
		drained: make([]*QueuedRequest, 0),
	}
}

func (r *bulkheadRecord) occupiedCount() int {
	count := 0
	for _, slot := range r.slots {
		if slot != nil {
			count++
		}
	}
	return count
}

// firstFreeIndex returns the lowest-indexed free slot, or -1 when full.
func (r *bulkheadRecord) firstFreeIndex() int {
	for index, slot := range r.slots {
		if slot == nil {
			return index
		}
	}
	return -1
}

func (r *bulkheadRecord) slotIndexOf(requestID string) int {
	for index, slot := range r.slots {
		if slot != nil && slot.RequestID == requestID {
			return index
		}
	}
	return -1
}

func (r *bulkheadRecord) waitingIndexOf(requestID string) int {
	for index, queued := range r.waiting {
		if queued.RequestID == requestID {
			return index
		}
	}
	return -1
}

// containsRequest reports whether the request is currently tracked as an
// occupied slot or a waiting queue entry inside this one category.
func (r *bulkheadRecord) containsRequest(requestID string) bool {
	return r.slotIndexOf(requestID) >= 0 || r.waitingIndexOf(requestID) >= 0
}

// renumberWaiting assigns dense 1-based positions after the queue shifts.
func (r *bulkheadRecord) renumberWaiting() {
	for index, queued := range r.waiting {
		queued.Position = index + 1
	}
}

// syncCounters derives the reported ledgers from the source tables so the
// slot and queue counters can never drift apart.
func (r *bulkheadRecord) syncCounters() {
	r.info.Occupied = r.occupiedCount()
	r.info.Queued = len(r.waiting)
}

// reconcileActiveState keeps active/saturated consistent with occupancy.
// Draining and removed records are never reopened by occupancy changes.
func (r *bulkheadRecord) reconcileActiveState() {
	switch r.info.State {
	case BulkheadStateActive, BulkheadStateSaturated:
		if r.info.Occupied >= r.info.Capacity {
			r.info.State = BulkheadStateSaturated
		} else {
			r.info.State = BulkheadStateActive
		}
	}
}

// beginDrain commits the active/saturated -> draining transition and moves the
// whole waiting queue into the drained history in the same critical section.
func (r *bulkheadRecord) beginDrain(now time.Time) {
	r.info.State = BulkheadStateDraining
	r.info.DrainingAt = now
	for _, queued := range r.waiting {
		queued.State = QueuedStateDrained
		r.drained = append(r.drained, queued)
	}
	r.waiting = make([]*QueuedRequest, 0)
	r.syncCounters()
}

// removeRecordLocked commits the draining + zero-in-flight -> removed
// transition, releases the fixed slot table and archives the receipt.
// The caller must hold p.mu and have verified the preconditions.
func (p *ReqBulkheadPartitionPool) removeRecordLocked(r *bulkheadRecord, now time.Time) ShrinkReceipt {
	releasedSlots := r.info.Capacity
	r.info.State = BulkheadStateRemoved
	r.info.RemovedAt = now
	r.info.Occupied = 0
	r.info.Queued = 0
	for index := range r.slots {
		r.slots[index] = nil
	}
	r.waiting = make([]*QueuedRequest, 0)

	receipt := ShrinkReceipt{
		Category:      r.info.Category,
		Generation:    r.info.Generation,
		Removed:       true,
		Reason:        ShrinkReasonRemoved,
		InFlight:      0,
		ReleasedSlots: releasedSlots,
		At:            now,
	}
	p.receipts = append(p.receipts, receipt)
	return receipt
}

func interimReceipt(r *bulkheadRecord, reason string, inFlight int, now time.Time) ShrinkReceipt {
	return ShrinkReceipt{
		Category:   r.info.Category,
		Generation: r.info.Generation,
		Removed:    false,
		Reason:     reason,
		InFlight:   inFlight,
		At:         now,
	}
}

// RegisterCaller records the ordered categories of one caller.
//
// The category slice is an ordered routing list: AdmitForCaller selects the
// first registered category that has a provisioned bulkhead and commits the
// admission to that partition (see AdmitForCaller for the routing rule).
func (p *ReqBulkheadPartitionPool) RegisterCaller(callerID string, categories []string) (CallerProfile, error) {
	if strings.TrimSpace(callerID) == "" {
		return CallerProfile{}, ErrInvalidCallerID
	}
	ordered := make([]string, 0, len(categories))
	seen := make(map[string]struct{}, len(categories))
	for _, category := range categories {
		if !validCategory(category) {
			return CallerProfile{}, ErrInvalidCategory
		}
		if _, duplicate := seen[category]; duplicate {
			continue
		}
		seen[category] = struct{}{}
		ordered = append(ordered, category)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.callers[callerID]; exists {
		return CallerProfile{}, ErrCallerExists
	}
	profile := CallerProfile{CallerID: callerID, Categories: ordered}
	p.callers[callerID] = profile
	return cloneCallerProfile(profile), nil
}

// CreateBulkhead creates a fixed-capacity bulkhead for one category.
//
// A category whose previous generation was removed may be rebuilt: the new
// bulkhead gets Generation+1 and a brand-new slot table, while the historical
// removal receipt is retained and old slots are never reused.
func (p *ReqBulkheadPartitionPool) CreateBulkhead(category string, capacity int) (RequestBulkhead, error) {
	if !validCategory(category) {
		return RequestBulkhead{}, ErrInvalidCategory
	}
	if capacity <= 0 {
		return RequestBulkhead{}, ErrInvalidCapacity
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.nowLocked()

	if existing, ok := p.bulkheads[category]; ok {
		if existing.info.State != BulkheadStateRemoved {
			return RequestBulkhead{}, ErrBulkheadExists
		}
		rebuilt := newBulkheadRecord(category, existing.info.Generation+1, capacity, now)
		p.bulkheads[category] = rebuilt
		return rebuilt.info, nil
	}

	if len(p.bulkheads) >= p.cfg.MaxBulkheads {
		return RequestBulkhead{}, ErrBulkheadLimit
	}

	created := newBulkheadRecord(category, 1, capacity, now)
	p.bulkheads[category] = created
	return created.info, nil
}

// admitLocked runs the admission commit for one record. The caller holds p.mu.
func (p *ReqBulkheadPartitionPool) admitLocked(r *bulkheadRecord, requestID string) (BulkheadSlot, error) {
	now := p.nowLocked()
	if !validRequestID(requestID) {
		return BulkheadSlot{}, ErrInvalidRequestID
	}
	switch r.info.State {
	case BulkheadStateDraining:
		return BulkheadSlot{}, ErrBulkheadDraining
	case BulkheadStateRemoved:
		return BulkheadSlot{}, ErrBulkheadRemoved
	}

	if r.containsRequest(requestID) {
		return BulkheadSlot{}, ErrRequestExists
	}

	index := r.firstFreeIndex()
	if index < 0 {
		return BulkheadSlot{}, ErrBulkheadFull
	}

	slot := BulkheadSlot{
		Category:   r.info.Category,
		RequestID:  requestID,
		Generation: r.info.Generation,
		Index:      index,
		State:      SlotStateOccupied,
		AdmittedAt: now,
	}
	r.slots[index] = &slot
	r.syncCounters()
	r.reconcileActiveState()
	return slot, nil
}

// Admit tries to take a slot in the named category without queueing.
func (p *ReqBulkheadPartitionPool) Admit(category, requestID string) (BulkheadSlot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return BulkheadSlot{}, ErrCategoryNotFound
	}
	return p.admitLocked(record, requestID)
}

// AdmitForCaller admits through the caller's registered category membership.
//
// Routing policy (documented decision): categories are selected in
// registration order. The first registered category that has a provisioned
// bulkhead is the routing target; categories without a bulkhead are skipped.
// Once the target is chosen its admission result is returned verbatim — a full
// or draining target never spills the request into a later category, because
// bulkheads never share or borrow capacity. This keeps routing deterministic
// and preserves the caller-category partition.
func (p *ReqBulkheadPartitionPool) AdmitForCaller(callerID, requestID string) (BulkheadSlot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	profile, ok := p.callers[callerID]
	if !ok {
		return BulkheadSlot{}, ErrCallerNotFound
	}
	if !validRequestID(requestID) {
		return BulkheadSlot{}, ErrInvalidRequestID
	}

	notProvisioned := false
	for _, category := range profile.Categories {
		record, exists := p.bulkheads[category]
		if !exists {
			notProvisioned = true
			continue
		}
		return p.admitLocked(record, requestID)
	}

	if notProvisioned {
		return BulkheadSlot{}, ErrCategoryNotFound
	}
	return BulkheadSlot{}, ErrCategoryNotFound
}

// Enqueue appends a request to its own category queue.
func (p *ReqBulkheadPartitionPool) Enqueue(category, requestID string) (QueuedRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.nowLocked()
	if !validRequestID(requestID) {
		return QueuedRequest{}, ErrInvalidRequestID
	}
	record, ok := p.bulkheads[category]
	if !ok {
		return QueuedRequest{}, ErrCategoryNotFound
	}
	switch record.info.State {
	case BulkheadStateDraining:
		return QueuedRequest{}, ErrBulkheadDraining
	case BulkheadStateRemoved:
		return QueuedRequest{}, ErrBulkheadRemoved
	}

	if record.containsRequest(requestID) {
		return QueuedRequest{}, ErrRequestExists
	}
	if len(record.waiting) >= p.cfg.MaxQueueDepth {
		return QueuedRequest{}, ErrQueueFull
	}

	queued := &QueuedRequest{
		Category:   category,
		RequestID:  requestID,
		Generation: record.info.Generation,
		Position:   len(record.waiting) + 1,
		State:      QueuedStateWaiting,
		EnqueuedAt: now,
	}
	record.waiting = append(record.waiting, queued)
	record.renumberWaiting()
	record.syncCounters()
	return *queued, nil
}

// Complete releases the slot held by a request and promotes the queue head.
//
// Release and promotion happen in one critical-section commit: the released
// slot is handed to the queue head at the same point, and the remaining queue
// shifts forward with dense positions. Success and failure both release the
// slot and produce a result receipt. While a bulkhead is draining the waiting
// queue has already been cleared, so the last in-flight completion (including
// a failed one) leaves the bulkhead draining with zero in-flight; the
// shrink/remove flow then decommissions it. Drain is a committed shutdown
// decision and is never rolled back to active by a failed completion.
func (p *ReqBulkheadPartitionPool) Complete(category, requestID string, succeeded bool) (CompletionResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.nowLocked()
	if !validRequestID(requestID) {
		return CompletionResult{}, ErrInvalidRequestID
	}
	record, ok := p.bulkheads[category]
	if !ok {
		return CompletionResult{}, ErrCategoryNotFound
	}

	index := record.slotIndexOf(requestID)
	if index < 0 {
		if record.waitingIndexOf(requestID) >= 0 {
			return CompletionResult{}, ErrSlotNotHeld
		}
		return CompletionResult{}, ErrRequestNotFound
	}

	generation := record.info.Generation
	reason := CompleteReasonCompleted
	if !succeeded {
		reason = CompleteReasonFailed
	}

	// Commit the release first in the same critical section.
	record.slots[index] = nil

	result := CompletionResult{
		Category:      category,
		RequestID:     requestID,
		Generation:    generation,
		Succeeded:     succeeded,
		Reason:        reason,
		ReleasedIndex: index,
		At:            now,
	}

	// The queue head occupies the just-released slot at this same commit.
	if len(record.waiting) > 0 {
		head := record.waiting[0]
		record.waiting = record.waiting[1:]

		promoted := BulkheadSlot{
			Category:   category,
			RequestID:  head.RequestID,
			Generation: generation,
			Index:      index,
			State:      SlotStateOccupied,
			AdmittedAt: now,
		}
		record.slots[index] = &promoted

		result.PromotedRequestID = head.RequestID
		result.PromotedSlotIndex = index

		record.renumberWaiting()
	}

	record.syncCounters()
	record.reconcileActiveState()
	return result, nil
}

// BeginDrain stops admissions and drains the waiting queue of one bulkhead.
func (p *ReqBulkheadPartitionPool) BeginDrain(category string) (RequestBulkhead, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return RequestBulkhead{}, ErrCategoryNotFound
	}
	now := p.nowLocked()

	switch record.info.State {
	case BulkheadStateDraining:
		record.syncCounters()
		return record.info, nil
	case BulkheadStateRemoved:
		return RequestBulkhead{}, ErrStateConflict
	default: // active or saturated
		record.beginDrain(now)
		return record.info, nil
	}
}

// Shrink starts or advances the shrink of one bulkhead.
//
// The first call on an active/saturated bulkhead commits the drain transition
// and returns a non-removed receipt carrying the in-flight count. While
// draining with in-flight requests it returns a waiting receipt. Once
// in-flight reaches zero the same call removes the bulkhead and archives the
// removal receipt.
func (p *ReqBulkheadPartitionPool) Shrink(category string) (ShrinkReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return ShrinkReceipt{}, ErrCategoryNotFound
	}
	now := p.nowLocked()

	switch record.info.State {
	case BulkheadStateActive, BulkheadStateSaturated:
		record.beginDrain(now)
		return interimReceipt(record, ShrinkReasonStarted, record.info.Occupied, now), nil
	case BulkheadStateDraining:
		inFlight := record.occupiedCount()
		if inFlight > 0 {
			return interimReceipt(record, ShrinkReasonWaiting, inFlight, now), nil
		}
		return p.removeRecordLocked(record, now), nil
	case BulkheadStateRemoved:
		return ShrinkReceipt{}, ErrStateConflict
	default:
		return ShrinkReceipt{}, ErrStateConflict
	}
}

// Remove deletes a drained bulkhead and keeps a removal receipt.
//
// Only a bulkhead in the draining state with zero in-flight requests is
// removable. Any other live state returns ErrStateConflict; a draining
// bulkhead that still holds slots returns ErrInFlightRemaining.
func (p *ReqBulkheadPartitionPool) Remove(category string) (ShrinkReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return ShrinkReceipt{}, ErrCategoryNotFound
	}
	if record.info.State != BulkheadStateDraining {
		return ShrinkReceipt{}, ErrStateConflict
	}
	if record.occupiedCount() > 0 {
		return ShrinkReceipt{}, ErrInFlightRemaining
	}

	now := p.nowLocked()
	return p.removeRecordLocked(record, now), nil
}

// BulkheadState returns a copy of the bulkhead record.
func (p *ReqBulkheadPartitionPool) BulkheadState(category string) (RequestBulkhead, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return RequestBulkhead{}, false
	}
	record.syncCounters()
	return record.info, true
}

// Slots returns the occupied slots of a bulkhead ordered by slot index.
func (p *ReqBulkheadPartitionPool) Slots(category string) []BulkheadSlot {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return nil
	}
	slots := make([]BulkheadSlot, 0, record.occupiedCount())
	for _, slot := range record.slots {
		if slot != nil {
			slots = append(slots, *slot)
		}
	}
	return slots
}

// Pending returns the waiting queue of a bulkhead ordered by current position.
func (p *ReqBulkheadPartitionPool) Pending(category string) []QueuedRequest {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return nil
	}
	pending := make([]QueuedRequest, 0, len(record.waiting))
	for index, queued := range record.waiting {
		copy := *queued
		copy.Position = index + 1
		pending = append(pending, copy)
	}
	return pending
}

// DrainedRequests returns the queue entries cleared by draining.
func (p *ReqBulkheadPartitionPool) DrainedRequests(category string) []QueuedRequest {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.bulkheads[category]
	if !ok {
		return nil
	}
	drained := make([]QueuedRequest, 0, len(record.drained))
	for _, queued := range record.drained {
		drained = append(drained, *queued)
	}
	return drained
}

// RemovedReceipts returns the receipts of removed bulkheads in removal order.
func (p *ReqBulkheadPartitionPool) RemovedReceipts() []ShrinkReceipt {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.receipts) == 0 {
		return nil
	}
	return append([]ShrinkReceipt(nil), p.receipts...)
}

// PoolStats summarises the current pool.
func (p *ReqBulkheadPartitionPool) PoolStats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PoolStats{}
	for _, record := range p.bulkheads {
		stats.Bulkheads++
		switch record.info.State {
		case BulkheadStateActive, BulkheadStateSaturated:
			stats.Active++
		case BulkheadStateDraining:
			stats.Draining++
		case BulkheadStateRemoved:
			stats.Removed++
		}
		stats.Occupied += record.occupiedCount()
		stats.Queued += len(record.waiting)
	}
	return stats
}

// snapshotEnvelope is the versioned, self-contained recovery payload.
type snapshotEnvelope struct {
	Version   int                `json:"version"`
	Config    BulkheadPoolConfig `json:"config"`
	Callers   []CallerProfile    `json:"callers"`
	Bulkheads []snapshotBulkhead `json:"bulkheads"`
	Receipts  []ShrinkReceipt    `json:"receipts"`
}

// snapshotBulkhead persists one generation of a category partition.
type snapshotBulkhead struct {
	Category   string          `json:"category"`
	Generation int             `json:"generation"`
	Capacity   int             `json:"capacity"`
	State      string          `json:"state"`
	CreatedAt  time.Time       `json:"createdAt"`
	DrainingAt time.Time       `json:"drainingAt"`
	RemovedAt  time.Time       `json:"removedAt"`
	Slots      []BulkheadSlot  `json:"slots"`
	Waiting    []QueuedRequest `json:"waiting"`
	Drained    []QueuedRequest `json:"drained"`
}

// Snapshot serialises the pool for recovery. It captures generations, states,
// slot tables, waiting and drained queues, caller routing and removal receipts
// in one consistent critical-section point.
func (p *ReqBulkheadPartitionPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:   bulkheadSnapshotVersion,
		Config:    p.cfg,
		Callers:   make([]CallerProfile, 0, len(p.callers)),
		Bulkheads: make([]snapshotBulkhead, 0, len(p.bulkheads)),
		Receipts:  append([]ShrinkReceipt(nil), p.receipts...),
	}

	callerIDs := make([]string, 0, len(p.callers))
	for callerID := range p.callers {
		callerIDs = append(callerIDs, callerID)
	}
	sort.Strings(callerIDs)
	for _, callerID := range callerIDs {
		envelope.Callers = append(envelope.Callers, cloneCallerProfile(p.callers[callerID]))
	}

	categories := make([]string, 0, len(p.bulkheads))
	for category := range p.bulkheads {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	for _, category := range categories {
		record := p.bulkheads[category]
		bulkhead := snapshotBulkhead{
			Category:   record.info.Category,
			Generation: record.info.Generation,
			Capacity:   record.info.Capacity,
			State:      record.info.State,
			CreatedAt:  record.info.CreatedAt,
			DrainingAt: record.info.DrainingAt,
			RemovedAt:  record.info.RemovedAt,
			Slots:      make([]BulkheadSlot, 0, record.occupiedCount()),
			Waiting:    make([]QueuedRequest, 0, len(record.waiting)),
			Drained:    make([]QueuedRequest, 0, len(record.drained)),
		}
		for _, slot := range record.slots {
			if slot != nil {
				bulkhead.Slots = append(bulkhead.Slots, *slot)
			}
		}
		for _, queued := range record.waiting {
			bulkhead.Waiting = append(bulkhead.Waiting, *queued)
		}
		for _, queued := range record.drained {
			bulkhead.Drained = append(bulkhead.Drained, *queued)
		}
		envelope.Bulkheads = append(envelope.Bulkheads, bulkhead)
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// decodeBulkheadSnapshot parses and version-checks a payload without touching
// the live pool.
func decodeBulkheadSnapshot(data []byte) (snapshotEnvelope, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return snapshotEnvelope{}, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Version != bulkheadSnapshotVersion {
		return snapshotEnvelope{}, fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, envelope.Version)
	}
	return envelope, nil
}

func validSnapshotState(state string) bool {
	switch state {
	case BulkheadStateActive, BulkheadStateSaturated, BulkheadStateDraining, BulkheadStateRemoved:
		return true
	default:
		return false
	}
}

// Restore replaces the pool content with a snapshot payload.
//
// The payload is fully decoded and validated and the replacement state is
// built locally before the pool is swapped, so a corrupt payload returns
// ErrBadSnapshot and leaves the running pool unchanged (all-or-nothing).
// Removed generations are carried in the retained removed records and
// receipts, so a restart can never roll a generation back to one.
func (p *ReqBulkheadPartitionPool) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope, err := decodeBulkheadSnapshot(data)
	if err != nil {
		return err
	}

	callers := make(map[string]CallerProfile, len(envelope.Callers))
	for _, profile := range envelope.Callers {
		if strings.TrimSpace(profile.CallerID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := callers[profile.CallerID]; exists {
			return ErrBadSnapshot
		}
		categories := cloneCategories(profile.Categories)
		for _, category := range categories {
			if !validCategory(category) {
				return ErrBadSnapshot
			}
		}
		callers[profile.CallerID] = CallerProfile{CallerID: profile.CallerID, Categories: categories}
	}

	bulkheads := make(map[string]*bulkheadRecord, len(envelope.Bulkheads))
	for _, saved := range envelope.Bulkheads {
		if !validCategory(saved.Category) || saved.Generation < 1 || saved.Capacity <= 0 {
			return ErrBadSnapshot
		}
		if !validSnapshotState(saved.State) {
			return ErrBadSnapshot
		}
		if _, exists := bulkheads[saved.Category]; exists {
			return ErrBadSnapshot
		}

		record := &bulkheadRecord{
			info: RequestBulkhead{
				Category:   saved.Category,
				Generation: saved.Generation,
				Capacity:   saved.Capacity,
				State:      saved.State,
				CreatedAt:  saved.CreatedAt,
				DrainingAt: saved.DrainingAt,
				RemovedAt:  saved.RemovedAt,
			},
			slots:   make([]*BulkheadSlot, saved.Capacity),
			waiting: make([]*QueuedRequest, 0, len(saved.Waiting)),
			drained: make([]*QueuedRequest, 0, len(saved.Drained)),
		}

		usedIndexes := make(map[int]struct{}, len(saved.Slots))
		knownRequests := make(map[string]struct{}, len(saved.Slots)+len(saved.Waiting))
		for _, savedSlot := range saved.Slots {
			if savedSlot.Index < 0 || savedSlot.Index >= saved.Capacity {
				return ErrBadSnapshot
			}
			if _, used := usedIndexes[savedSlot.Index]; used {
				return ErrBadSnapshot
			}
			if !validRequestID(savedSlot.RequestID) || savedSlot.Category != saved.Category || savedSlot.Generation != saved.Generation {
				return ErrBadSnapshot
			}
			if _, known := knownRequests[savedSlot.RequestID]; known {
				return ErrBadSnapshot
			}
			usedIndexes[savedSlot.Index] = struct{}{}
			knownRequests[savedSlot.RequestID] = struct{}{}
			slot := savedSlot
			if slot.State == "" {
				slot.State = SlotStateOccupied
			}
			record.slots[savedSlot.Index] = &slot
		}

		for index, savedQueued := range saved.Waiting {
			if !validRequestID(savedQueued.RequestID) || savedQueued.Category != saved.Category || savedQueued.Generation != saved.Generation {
				return ErrBadSnapshot
			}
			if _, known := knownRequests[savedQueued.RequestID]; known {
				return ErrBadSnapshot
			}
			knownRequests[savedQueued.RequestID] = struct{}{}
			queued := savedQueued
			queued.Position = index + 1
			if queued.State == "" {
				queued.State = QueuedStateWaiting
			}
			record.waiting = append(record.waiting, &queued)
		}

		for _, savedDrained := range saved.Drained {
			if !validRequestID(savedDrained.RequestID) || savedDrained.Category != saved.Category || savedDrained.Generation != saved.Generation {
				return ErrBadSnapshot
			}
			drained := savedDrained
			if drained.State == "" {
				drained.State = QueuedStateDrained
			}
			record.drained = append(record.drained, &drained)
		}

		record.syncCounters()
		switch record.info.State {
		case BulkheadStateActive, BulkheadStateSaturated:
			record.reconcileActiveState()
		case BulkheadStateDraining, BulkheadStateRemoved:
			// Terminal/transition states are restored exactly as saved.
		}

		bulkheads[saved.Category] = record
	}

	receipts := make([]ShrinkReceipt, 0, len(envelope.Receipts))
	seenReceipt := make(map[string]struct{}, len(envelope.Receipts))
	for _, receipt := range envelope.Receipts {
		if !validCategory(receipt.Category) || receipt.Generation < 1 {
			return ErrBadSnapshot
		}
		key := fmt.Sprintf("%s\x00%d", receipt.Category, receipt.Generation)
		if _, seen := seenReceipt[key]; seen {
			return ErrBadSnapshot
		}
		seenReceipt[key] = struct{}{}
		receipts = append(receipts, receipt)
	}

	// All validation passed: commit the replacement atomically. The running
	// instance keeps its construction config and injected clock.
	p.callers = callers
	p.bulkheads = bulkheads
	p.receipts = receipts
	return nil
}
