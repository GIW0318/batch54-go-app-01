package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	hardUnitLimit      = 32
	snapshotMagic      = "batch54-fulfill-split-planner"
	snapshotVersion    = 1
	lateReceiptReason  = "parent plan is canceled; receipt is pending cancellation"
	rejectApprovalText = "warehouse rejection requires warehouse-change approval"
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

type splitPlanRecord struct {
	plan SplitPlan

	nextSeq        int
	units          map[int]map[int]*FulfillUnit
	reason         string
	rebuildFrom    int
	rebuildTouched bool
}

// FulfillSplitPlanner owns order split plans and their generations.
type FulfillSplitPlanner struct {
	mu sync.Mutex

	cfg          FulfillConfig
	now          time.Time
	plans        map[string]*splitPlanRecord
	capacityUsed map[string]int
}

// NewFulfillSplitPlanner builds an empty planner with the given coverage limits.
func NewFulfillSplitPlanner(cfg FulfillConfig) *FulfillSplitPlanner {
	return &FulfillSplitPlanner{
		cfg:          cfg,
		plans:        make(map[string]*splitPlanRecord),
		capacityUsed: make(map[string]int),
	}
}

// Config returns the coverage limits the planner was built with.
func (p *FulfillSplitPlanner) Config() FulfillConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetNow moves the planner clock used for plan timestamps.
func (p *FulfillSplitPlanner) SetNow(now time.Time) {
	p.mu.Lock()
	p.now = now
	p.mu.Unlock()
}

// CreatePlan creates a draft split plan for one paid order.
func (p *FulfillSplitPlanner) CreatePlan(orderID string) (SplitPlan, error) {
	if strings.TrimSpace(orderID) == "" {
		return SplitPlan{}, ErrInvalidOrderID
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.plans == nil {
		p.plans = make(map[string]*splitPlanRecord)
	}
	if p.capacityUsed == nil {
		p.capacityUsed = make(map[string]int)
	}
	if _, ok := p.plans[orderID]; ok {
		return SplitPlan{}, ErrPlanExists
	}
	createdAt := p.clock()
	record := &splitPlanRecord{
		plan: SplitPlan{
			OrderID:     orderID,
			State:       PlanStateDraft,
			Generation:  1,
			ParentUnits: 0,
			CreatedAt:   createdAt,
		},
		nextSeq: 1,
		units:   make(map[int]map[int]*FulfillUnit),
	}
	record.units[1] = make(map[int]*FulfillUnit)
	p.plans[orderID] = record
	return record.plan, nil
}

// AddUnit adds one fulfillment unit and assigns the next unit sequence.
func (p *FulfillSplitPlanner) AddUnit(orderID, sku string, qty int, warehouse string) (FulfillUnit, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return FulfillUnit{}, err
	}
	if record.plan.State == PlanStateAborted {
		return FulfillUnit{}, ErrPlanAborted
	}
	if record.plan.State == PlanStateCompleted {
		return FulfillUnit{}, ErrPlanNotExecutable
	}
	if record.plan.State != PlanStateDraft || record.plan.Frozen {
		return FulfillUnit{}, ErrPlanFrozen
	}
	if _, ok := p.cfg.WarehouseDailyCapacity[warehouse]; !ok {
		return FulfillUnit{}, ErrWarehouseUnknown
	}
	if record.nextSeq-1 >= p.maxUnitsPerPlanLocked() {
		return FulfillUnit{}, ErrUnitLimit
	}

	seq := record.nextSeq
	generation := record.plan.Generation
	state := UnitStateWaiting
	if p.hasCapacityLocked(warehouse) {
		state = UnitStateAllocated
		p.capacityUsed[warehouse]++
	}
	unit := &FulfillUnit{
		OrderID:    orderID,
		Seq:        seq,
		SKU:        sku,
		Qty:        qty,
		Warehouse:  warehouse,
		Generation: generation,
		State:      state,
	}
	record.units[generation][seq] = unit
	record.nextSeq++
	record.plan.ParentUnits++
	return *unit, nil
}

// Freeze locks the current allocation and starts execution.
func (p *FulfillSplitPlanner) Freeze(orderID string) (SplitPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return SplitPlan{}, err
	}
	switch record.plan.State {
	case PlanStateDraft:
	case PlanStateAborted:
		return SplitPlan{}, ErrPlanAborted
	case PlanStateCompleted:
		return SplitPlan{}, ErrPlanNotExecutable
	default:
		return SplitPlan{}, ErrPlanFrozen
	}

	record.plan.State = PlanStateFrozen
	record.plan.Frozen = true
	record.plan.FrozenAt = p.clock()
	markGenerationReadOnly(record, record.plan.Generation)
	return record.plan, nil
}

// ApplyReceipt lands one warehouse or carrier callback against a generation and unit.
func (p *FulfillSplitPlanner) ApplyReceipt(orderID string, generation, seq int, receipt Receipt) (ReceiptResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return ReceiptResult{}, err
	}
	if generation != record.plan.Generation {
		return ReceiptResult{}, ErrStaleGeneration
	}
	unit, ok := record.units[generation][seq]
	if !ok {
		return ReceiptResult{}, ErrUnitNotFound
	}

	if record.plan.State == PlanStateAborted {
		unit.State = UnitStateCancelPending
		unit.ReadOnly = true
		record.rebuildTouched = true
		return ReceiptResult{
			Unit:    *unit,
			Applied: false,
			Reason:  lateReceiptReason,
		}, nil
	}
	if record.plan.State != PlanStateFrozen && record.plan.State != PlanStateExecuting {
		return ReceiptResult{}, ErrPlanNotExecutable
	}

	switch receipt.Kind {
	case ReceiptKindConfirm:
		if unit.State != UnitStateAllocated {
			return ReceiptResult{}, ErrUnitState
		}
		unit.State = UnitStateConfirmed
		unit.ReadOnly = true
		unit.Carrier = receipt.Carrier
		unit.TrackingNo = receipt.TrackingNo
		record.plan.State = PlanStateExecuting
		record.rebuildTouched = true
		return ReceiptResult{Unit: *unit, Applied: true}, nil

	case ReceiptKindDispatch:
		if unit.State != UnitStateConfirmed {
			return ReceiptResult{}, ErrUnitState
		}
		unit.Carrier = receipt.Carrier
		unit.TrackingNo = receipt.TrackingNo
		record.plan.State = PlanStateExecuting
		record.rebuildTouched = true
		return ReceiptResult{Unit: *unit, Applied: true}, nil

	case ReceiptKindReject:
		if unit.State != UnitStateConfirmed {
			return ReceiptResult{}, ErrUnitState
		}
		return ReceiptResult{
			Unit:    *unit,
			Applied: false,
			Reason:  rejectApprovalText,
		}, nil

	default:
		return ReceiptResult{}, ErrUnitState
	}
}

// CancelUnit cancels one unconfirmed unit of the current generation.
func (p *FulfillSplitPlanner) CancelUnit(orderID string, seq int, reason string) (FulfillUnit, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return FulfillUnit{}, err
	}
	if record.plan.State == PlanStateAborted {
		return FulfillUnit{}, ErrPlanAborted
	}
	if record.plan.State == PlanStateCompleted {
		return FulfillUnit{}, ErrPlanNotExecutable
	}
	unit, ok := record.units[record.plan.Generation][seq]
	if !ok {
		return FulfillUnit{}, ErrUnitNotFound
	}
	if unit.State == UnitStateConfirmed {
		return FulfillUnit{}, ErrUnitConfirmed
	}
	if unit.State == UnitStateCanceled || unit.State == UnitStateCancelPending {
		return FulfillUnit{}, ErrUnitState
	}

	p.cancelUnitLocked(unit)
	record.reason = reason
	record.rebuildTouched = true
	return *unit, nil
}

// CancelPlan aborts the parent order and propagates cancellation to unconfirmed units.
func (p *FulfillSplitPlanner) CancelPlan(orderID, reason string) (SplitPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return SplitPlan{}, err
	}
	if record.plan.State == PlanStateAborted {
		return record.plan, nil
	}
	if record.plan.State == PlanStateCompleted {
		return SplitPlan{}, ErrPlanNotExecutable
	}

	record.plan.State = PlanStateAborted
	record.plan.Frozen = true
	record.reason = reason
	record.rebuildTouched = true
	for _, unit := range record.units[record.plan.Generation] {
		switch unit.State {
		case UnitStateConfirmed:
			unit.ReadOnly = true
		case UnitStateCanceled, UnitStateCancelPending:
			unit.ReadOnly = true
		default:
			p.cancelUnitLocked(unit)
		}
	}
	markGenerationReadOnly(record, record.plan.Generation)
	return record.plan, nil
}

// Rebuild derives a child generation from the current executing generation.
func (p *FulfillSplitPlanner) Rebuild(orderID string) (SplitPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return SplitPlan{}, err
	}
	if record.plan.State == PlanStateAborted {
		return SplitPlan{}, ErrPlanAborted
	}
	if record.plan.State != PlanStateExecuting {
		return SplitPlan{}, ErrPlanNotExecutable
	}
	if record.rebuildFrom > 0 && !record.rebuildTouched {
		return record.plan, nil
	}

	oldGeneration := record.plan.Generation
	newGeneration := oldGeneration + 1
	markGenerationReadOnly(record, oldGeneration)

	childUnits := make(map[int]*FulfillUnit, len(record.units[oldGeneration]))
	seqs := make([]int, 0, len(record.units[oldGeneration]))
	for seq := range record.units[oldGeneration] {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	for _, seq := range seqs {
		oldUnit := record.units[oldGeneration][seq]
		child := *oldUnit
		child.Generation = newGeneration
		switch oldUnit.State {
		case UnitStateConfirmed:
			child.State = UnitStateConfirmed
			child.ReadOnly = true
		case UnitStateCanceled, UnitStateCancelPending:
			child.State = oldUnit.State
			child.ReadOnly = true
		case UnitStateWaiting:
			child.ReadOnly = false
			if warehouse, ok := p.reallocateWaitingLocked(child.Warehouse); ok {
				child.State = UnitStateAllocated
				child.Warehouse = warehouse
			} else {
				child.State = UnitStateWaiting
			}
		default:
			child.State = UnitStateAllocated
			child.ReadOnly = false
		}
		childUnits[seq] = &child
	}
	record.units[newGeneration] = childUnits
	record.plan.Generation = newGeneration
	record.plan.State = PlanStateExecuting
	record.plan.Frozen = true
	record.rebuildFrom = oldGeneration
	record.rebuildTouched = false
	return record.plan, nil
}

// Reconcile returns the parent/child unit conservation report.
func (p *FulfillSplitPlanner) Reconcile(orderID string) (ReconcileReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return ReconcileReport{}, err
	}
	generations := make([]int, 0, len(record.units))
	for generation := range record.units {
		generations = append(generations, generation)
	}
	sort.Ints(generations)

	report := ReconcileReport{
		OrderID:     orderID,
		ParentUnits: record.plan.ParentUnits,
		Generations: make([]GenerationCount, 0, len(generations)),
	}
	for _, generation := range generations {
		count := GenerationCount{Generation: generation}
		for _, unit := range record.units[generation] {
			count.Total++
			switch unit.State {
			case UnitStateCanceled, UnitStateCancelPending:
				count.Aborted++
			default:
				count.Effective++
			}
		}
		report.Generations = append(report.Generations, count)
		if generation == record.plan.Generation {
			report.EffectiveTotal = count.Effective
			report.Aborted = count.Aborted
		}
	}
	report.Balanced = report.ParentUnits == report.EffectiveTotal+report.Aborted
	return report, nil
}

// PlanState returns a copy of the plan record.
func (p *FulfillSplitPlanner) PlanState(orderID string) (SplitPlan, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[orderID]
	if !ok {
		return SplitPlan{}, false
	}
	return record.plan, true
}

// Units returns the units of the current generation in sequence order.
func (p *FulfillSplitPlanner) Units(orderID string) []FulfillUnit {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[orderID]
	if !ok {
		return nil
	}
	return orderedUnitCopies(record.units[record.plan.Generation])
}

// UnitsByGeneration returns the units of one generation in sequence order.
func (p *FulfillSplitPlanner) UnitsByGeneration(orderID string, generation int) []FulfillUnit {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[orderID]
	if !ok {
		return nil
	}
	return orderedUnitCopies(record.units[generation])
}

// WaitingUnits returns the units queued because their warehouse is at capacity.
func (p *FulfillSplitPlanner) WaitingUnits(orderID string) []FulfillUnit {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[orderID]
	if !ok {
		return nil
	}
	waiting := make([]FulfillUnit, 0)
	for _, unit := range orderedUnitCopies(record.units[record.plan.Generation]) {
		if unit.State == UnitStateWaiting {
			waiting = append(waiting, unit)
		}
	}
	return waiting
}

// CompletePlan finishes an executing plan.
func (p *FulfillSplitPlanner) CompletePlan(orderID string) (SplitPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, err := p.recordLocked(orderID)
	if err != nil {
		return SplitPlan{}, err
	}
	if record.plan.State == PlanStateCompleted {
		return record.plan, nil
	}
	if record.plan.State == PlanStateAborted {
		return SplitPlan{}, ErrPlanAborted
	}
	if record.plan.State != PlanStateExecuting {
		return SplitPlan{}, ErrPlanNotExecutable
	}
	record.plan.State = PlanStateCompleted
	record.plan.Frozen = true
	markGenerationReadOnly(record, record.plan.Generation)
	return record.plan, nil
}

type plannerSnapshot struct {
	Magic        string                `json:"magic"`
	Version      int                   `json:"version"`
	Config       FulfillConfig         `json:"config"`
	Now          time.Time             `json:"now"`
	Plans        []plannerSnapshotPlan `json:"plans"`
	CapacityUsed map[string]int        `json:"capacity_used"`
}

type plannerSnapshotPlan struct {
	Plan           SplitPlan     `json:"plan"`
	NextSeq        int           `json:"next_seq"`
	Units          []FulfillUnit `json:"units"`
	Reason         string        `json:"reason,omitempty"`
	RebuildFrom    int           `json:"rebuild_from,omitempty"`
	RebuildTouched bool          `json:"rebuild_touched,omitempty"`
}

// Snapshot serialises the planner for recovery.
func (p *FulfillSplitPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := plannerSnapshot{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       p.cfg,
		Now:          p.now,
		Plans:        make([]plannerSnapshotPlan, 0, len(p.plans)),
		CapacityUsed: cloneIntMap(p.capacityUsed),
	}
	orderIDs := make([]string, 0, len(p.plans))
	for orderID := range p.plans {
		orderIDs = append(orderIDs, orderID)
	}
	sort.Strings(orderIDs)
	for _, orderID := range orderIDs {
		record := p.plans[orderID]
		generations := make([]int, 0, len(record.units))
		for generation := range record.units {
			generations = append(generations, generation)
		}
		sort.Ints(generations)
		units := make([]FulfillUnit, 0)
		for _, generation := range generations {
			units = append(units, orderedUnitCopies(record.units[generation])...)
		}
		snapshot.Plans = append(snapshot.Plans, plannerSnapshotPlan{
			Plan:           record.plan,
			NextSeq:        record.nextSeq,
			Units:          units,
			Reason:         record.reason,
			RebuildFrom:    record.rebuildFrom,
			RebuildTouched: record.rebuildTouched,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the planner content with a snapshot payload.
func (p *FulfillSplitPlanner) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}
	var snapshot plannerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion || snapshot.Plans == nil || snapshot.CapacityUsed == nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	for warehouse, used := range snapshot.CapacityUsed {
		if strings.TrimSpace(warehouse) == "" || used < 0 {
			return ErrBadSnapshot
		}
	}

	restoredPlans := make(map[string]*splitPlanRecord, len(snapshot.Plans))
	for _, item := range snapshot.Plans {
		record, err := restorePlan(item)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := restoredPlans[record.plan.OrderID]; exists {
			return ErrBadSnapshot
		}
		restoredPlans[record.plan.OrderID] = record
	}
	if len(restoredPlans) != len(snapshot.Plans) {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snapshot.Config
	p.now = snapshot.Now
	p.plans = restoredPlans
	p.capacityUsed = snapshot.CapacityUsed
	return nil
}

func (p *FulfillSplitPlanner) recordLocked(orderID string) (*splitPlanRecord, error) {
	if strings.TrimSpace(orderID) == "" {
		return nil, ErrInvalidOrderID
	}
	record, ok := p.plans[orderID]
	if !ok {
		return nil, ErrPlanNotFound
	}
	return record, nil
}

func (p *FulfillSplitPlanner) clock() time.Time {
	if p.now.IsZero() {
		return time.Now()
	}
	return p.now
}

func (p *FulfillSplitPlanner) maxUnitsPerPlanLocked() int {
	if p.cfg.MaxUnitsPerPlan <= 0 || p.cfg.MaxUnitsPerPlan > hardUnitLimit {
		return hardUnitLimit
	}
	return p.cfg.MaxUnitsPerPlan
}

func (p *FulfillSplitPlanner) hasCapacityLocked(warehouse string) bool {
	capacity, ok := p.cfg.WarehouseDailyCapacity[warehouse]
	if !ok || capacity <= 0 {
		return false
	}
	return p.capacityUsed[warehouse] < capacity
}

func (p *FulfillSplitPlanner) reallocateWaitingLocked(preferred string) (string, bool) {
	if p.hasCapacityLocked(preferred) {
		p.capacityUsed[preferred]++
		return preferred, true
	}
	warehouses := make([]string, 0, len(p.cfg.WarehouseDailyCapacity))
	for warehouse := range p.cfg.WarehouseDailyCapacity {
		if warehouse != preferred {
			warehouses = append(warehouses, warehouse)
		}
	}
	sort.Strings(warehouses)
	for _, warehouse := range warehouses {
		if p.hasCapacityLocked(warehouse) {
			p.capacityUsed[warehouse]++
			return warehouse, true
		}
	}
	return preferred, false
}

func (p *FulfillSplitPlanner) cancelUnitLocked(unit *FulfillUnit) {
	unit.State = UnitStateCanceled
	unit.ReadOnly = true
}

func markGenerationReadOnly(record *splitPlanRecord, generation int) {
	for _, unit := range record.units[generation] {
		unit.ReadOnly = true
	}
}

func orderedUnitCopies(units map[int]*FulfillUnit) []FulfillUnit {
	if len(units) == 0 {
		return nil
	}
	seqs := make([]int, 0, len(units))
	for seq := range units {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	copies := make([]FulfillUnit, 0, len(seqs))
	for _, seq := range seqs {
		copies = append(copies, *units[seq])
	}
	return copies
}

func cloneIntMap(source map[string]int) map[string]int {
	cloned := make(map[string]int, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func restorePlan(item plannerSnapshotPlan) (*splitPlanRecord, error) {
	plan := item.Plan
	if strings.TrimSpace(plan.OrderID) == "" || plan.Generation < 1 || plan.ParentUnits < 0 || item.NextSeq < 1 {
		return nil, fmt.Errorf("%w: invalid plan header", ErrBadSnapshot)
	}
	if plan.ParentUnits != item.NextSeq-1 {
		return nil, fmt.Errorf("%w: inconsistent sequence", ErrBadSnapshot)
	}
	if item.RebuildFrom < 0 || item.RebuildFrom > plan.Generation {
		return nil, fmt.Errorf("%w: invalid rebuild pointer", ErrBadSnapshot)
	}
	switch plan.State {
	case PlanStateDraft, PlanStateFrozen, PlanStateExecuting, PlanStateCompleted, PlanStateAborted:
	default:
		return nil, fmt.Errorf("%w: invalid plan state", ErrBadSnapshot)
	}

	record := &splitPlanRecord{
		plan:           plan,
		nextSeq:        item.NextSeq,
		units:          make(map[int]map[int]*FulfillUnit),
		reason:         item.Reason,
		rebuildFrom:    item.RebuildFrom,
		rebuildTouched: item.RebuildTouched,
	}
	maxSeq := 0
	for _, saved := range item.Units {
		if saved.OrderID != plan.OrderID || saved.Generation < 1 || saved.Generation > plan.Generation || saved.Seq < 1 {
			return nil, fmt.Errorf("%w: invalid unit header", ErrBadSnapshot)
		}
		if saved.Seq > maxSeq {
			maxSeq = saved.Seq
		}
		if saved.Generation < plan.Generation && !saved.ReadOnly {
			return nil, fmt.Errorf("%w: old generation is writable", ErrBadSnapshot)
		}
		switch saved.State {
		case UnitStateWaiting, UnitStateAllocated, UnitStateConfirmed, UnitStateCanceled, UnitStateCancelPending:
		default:
			return nil, fmt.Errorf("%w: invalid unit state", ErrBadSnapshot)
		}
		if saved.State == UnitStateConfirmed && !saved.ReadOnly {
			return nil, fmt.Errorf("%w: confirmed unit is writable", ErrBadSnapshot)
		}
		if record.units[saved.Generation] == nil {
			record.units[saved.Generation] = make(map[int]*FulfillUnit)
		}
		if _, exists := record.units[saved.Generation][saved.Seq]; exists {
			return nil, fmt.Errorf("%w: duplicate unit", ErrBadSnapshot)
		}
		unit := saved
		record.units[saved.Generation][saved.Seq] = &unit
	}
	if maxSeq > plan.ParentUnits {
		return nil, fmt.Errorf("%w: parent unit undercount", ErrBadSnapshot)
	}
	if record.units[plan.Generation] == nil {
		record.units[plan.Generation] = make(map[int]*FulfillUnit)
	}
	return record, nil
}
