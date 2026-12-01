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
	ErrInvalidTaskID   = errors.New("invalid task id")
	ErrInvalidPriority = errors.New("invalid priority")
	ErrTaskExists      = errors.New("task already exists")
	ErrTaskNotFound    = errors.New("task not found")
	ErrTaskLimit       = errors.New("task limit reached")
	ErrTaskBusy        = errors.New("task already holds a slot")
	ErrSlotNotFound    = errors.New("slot not found")
	ErrSlotBusy        = errors.New("slot already occupied")
	ErrSlotIdle        = errors.New("slot is idle")
	ErrWaitSelf        = errors.New("task cannot wait on itself")
	ErrEdgeExists      = errors.New("wait edge already exists")
	ErrEdgeLimit       = errors.New("wait edge limit reached")
	ErrWaitCycle       = errors.New("wait edge would create a cycle")
	ErrBadSnapshot     = errors.New("malformed donation graph")
)

// Task states reported while a task moves through the pool.
const (
	TaskStateQueued   = "queued"
	TaskStateRunning  = "running"
	TaskStateBlocked  = "blocked"
	TaskStateBoosted  = "boosted"
	TaskStateRestored = "restored"
	TaskStateDone     = "done"
	TaskStateCanceled = "canceled"
)

// Slot and wait edge states.
const (
	SlotStateIdle     = "idle"
	SlotStateOccupied = "occupied"

	EdgeStateActive = "active"
	EdgeStateUndone = "undone"
)

const (
	donationSnapshotSchemaV1 = 1
	donationSnapshotFormatV1 = "gsb/batch54-go-app-req-03/donation-graph/v1"

	defaultMaxTasks     = 128
	defaultMaxWaitEdges = 128
	defaultMaxPriority  = 10
)

// DonationConfig carries the hard caps of the pool.
type DonationConfig struct {
	MaxTasks     int
	MaxWaitEdges int
	MaxPriority  int
}

// DonationTask is one schedulable task with base and effective priority.
type DonationTask struct {
	ID                string
	BasePriority      int
	EffectivePriority int
	State             string
	SlotID            string
}

// DonationSlot is the scarce execution slot shared by tasks.
type DonationSlot struct {
	ID    string
	Owner string
	State string
}

// WaitEdge is one direct wait relation from a waiter to the slot holder.
type WaitEdge struct {
	Waiter          string
	Holder          string
	SlotID          string
	WaiterBase      int
	DonatedPriority int
	State           string
}

// WaitResult reports a registered edge and, on rejection, the tasks on the cycle.
type WaitResult struct {
	Edge  WaitEdge
	Cycle []string
}

// DonationResult summarises one donation, release or cancel operation.
type DonationResult struct {
	SlotID   string
	Holder   string
	Handoff  string
	Boosted  int
	Restored int
	Sources  []WaitEdge
}

type taskRecord struct {
	task DonationTask
}

type slotRecord struct {
	slot DonationSlot
}

type edgeRecord struct {
	id   string
	seq  int
	edge WaitEdge
}

// errWaitChainCycle guards WaitChain against a cyclic graph reachable only via a
// hand-crafted snapshot; normal registration rejects cycles up front.
var errWaitChainCycle = errors.New("wait chain traversal detected a cycle")

// ReqPriorityDonationPool owns slots, tasks and direct wait edges. Every public
// operation runs inside the same mutex critical section so slot ownership, wait
// edges and priority donations always move together.
type ReqPriorityDonationPool struct {
	mu        sync.Mutex
	cfg       DonationConfig
	now       time.Time
	tasks     map[string]*taskRecord
	slots     map[string]*slotRecord
	edges     map[string]*edgeRecord
	outgoing  map[string]string // active waiter task ID -> edge record ID
	slotEdges map[string][]string
	edgeOrder []string
	seq       int
}

// NewReqPriorityDonationPool builds an empty pool with the given caps.
func NewReqPriorityDonationPool(cfg DonationConfig) *ReqPriorityDonationPool {
	if cfg.MaxTasks <= 0 {
		cfg.MaxTasks = defaultMaxTasks
	}
	if cfg.MaxWaitEdges <= 0 {
		cfg.MaxWaitEdges = defaultMaxWaitEdges
	}
	if cfg.MaxPriority <= 0 {
		cfg.MaxPriority = defaultMaxPriority
	}
	return &ReqPriorityDonationPool{
		cfg:       cfg,
		tasks:     make(map[string]*taskRecord),
		slots:     make(map[string]*slotRecord),
		edges:     make(map[string]*edgeRecord),
		outgoing:  make(map[string]string),
		slotEdges: make(map[string][]string),
	}
}

// Config returns the effective caps of the pool.
func (p *ReqPriorityDonationPool) Config() DonationConfig {
	return p.cfg
}

// SetNow moves the clock used for snapshot bookkeeping.
func (p *ReqPriorityDonationPool) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

func (p *ReqPriorityDonationPool) currentTimeLocked() time.Time {
	if p.now.IsZero() {
		return time.Now()
	}
	return p.now
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

func validTaskState(state string) bool {
	switch state {
	case TaskStateQueued, TaskStateRunning, TaskStateBlocked, TaskStateBoosted,
		TaskStateRestored, TaskStateDone, TaskStateCanceled:
		return true
	default:
		return false
	}
}

func validEdgeState(state string) bool {
	return state == EdgeStateActive || state == EdgeStateUndone
}

// Submit registers a task with its base priority.
func (p *ReqPriorityDonationPool) Submit(taskID string, basePriority int) (DonationTask, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if isBlankID(taskID) {
		return DonationTask{}, ErrInvalidTaskID
	}
	if basePriority <= 0 || basePriority > p.cfg.MaxPriority {
		return DonationTask{}, ErrInvalidPriority
	}
	if _, exists := p.tasks[taskID]; exists {
		return DonationTask{}, ErrTaskExists
	}
	if len(p.tasks) >= p.cfg.MaxTasks {
		return DonationTask{}, ErrTaskLimit
	}

	record := &taskRecord{task: DonationTask{
		ID:                taskID,
		BasePriority:      basePriority,
		EffectivePriority: basePriority,
		State:             TaskStateQueued,
	}}
	p.tasks[taskID] = record
	return record.task, nil
}

// AcquireSlot makes a task the single holder of a slot.
func (p *ReqPriorityDonationPool) AcquireSlot(slotID, taskID string) (DonationSlot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	task, ok := p.tasks[taskID]
	if !ok {
		return DonationSlot{}, ErrTaskNotFound
	}
	if existing, ok := p.slots[slotID]; ok && existing.slot.State == SlotStateOccupied {
		return DonationSlot{}, ErrSlotBusy
	}
	if task.task.SlotID != "" {
		return DonationSlot{}, ErrTaskBusy
	}

	slot := &slotRecord{slot: DonationSlot{
		ID:    slotID,
		Owner: taskID,
		State: SlotStateOccupied,
	}}
	p.slots[slotID] = slot
	task.task.SlotID = slotID
	task.task.State = TaskStateRunning
	return slot.slot, nil
}

// Wait registers a direct wait edge from a waiter to the slot holder.
func (p *ReqPriorityDonationPool) Wait(slotID, waiterID string) (WaitResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	waiter, ok := p.tasks[waiterID]
	if !ok {
		return WaitResult{}, ErrTaskNotFound
	}
	slot, knownSlot := p.slots[slotID]
	if !knownSlot {
		// A wait probe against a never-registered slot is rejected on both
		// axes the contract exposes: the slot does not exist (ErrSlotNotFound)
		// and it cannot be occupied (ErrSlotIdle). errors.Is matches either.
		return WaitResult{}, fmt.Errorf("%w: slot %q has no record and is not occupied: %w",
			ErrSlotNotFound, slotID, ErrSlotIdle)
	}
	if slot.slot.State != SlotStateOccupied || slot.slot.Owner == "" {
		return WaitResult{}, ErrSlotIdle
	}
	holderID := slot.slot.Owner
	if waiterID == holderID {
		return WaitResult{}, ErrWaitSelf
	}
	// One active outgoing edge per waiter keeps WaitChain unambiguous.
	if _, busy := p.outgoing[waiterID]; busy {
		return WaitResult{}, ErrEdgeExists
	}
	if cycle := p.cycleNodesLocked(holderID, waiterID); cycle != nil {
		sort.Strings(cycle)
		return WaitResult{Cycle: cycle}, ErrWaitCycle
	}
	if len(p.outgoing) >= p.cfg.MaxWaitEdges {
		return WaitResult{}, ErrEdgeLimit
	}

	p.seq++
	edgeID := fmt.Sprintf("edge-%d", p.seq)
	edge := WaitEdge{
		Waiter:     waiterID,
		Holder:     holderID,
		SlotID:     slotID,
		WaiterBase: waiter.task.BasePriority,
		State:      EdgeStateActive,
	}
	p.edges[edgeID] = &edgeRecord{id: edgeID, seq: p.seq, edge: edge}
	p.outgoing[waiterID] = edgeID
	p.slotEdges[slotID] = append(p.slotEdges[slotID], edgeID)
	p.edgeOrder = append(p.edgeOrder, edgeID)

	// A pure queued waiter is blocked; a task that already holds another slot
	// keeps its running/boosted ownership state while its cross-slot edge is
	// tracked for cycle detection.
	if waiter.task.SlotID == "" {
		waiter.task.State = TaskStateBlocked
	}
	return WaitResult{Edge: edge}, nil
}

// cycleNodesLocked walks active edges from holderID toward the prospective new
// waiter newWaiter. The new edge newWaiter -> holderID closes a cycle iff the
// current graph already contains a path holderID ->* newWaiter. It returns the
// nodes on that cycle (unsorted) or nil when the edge is safe.
func (p *ReqPriorityDonationPool) cycleNodesLocked(holderID, newWaiter string) []string {
	seen := make(map[string]bool)
	path := make([]string, 0)
	cur := holderID
	for {
		if cur == newWaiter {
			nodes := make([]string, 0, len(path)+1)
			nodes = append(nodes, newWaiter)
			nodes = append(nodes, path...)
			return nodes
		}
		if seen[cur] {
			return nil
		}
		seen[cur] = true
		path = append(path, cur)

		edgeID, ok := p.outgoing[cur]
		if !ok {
			return nil
		}
		record := p.edges[edgeID]
		if record == nil || record.edge.State != EdgeStateActive {
			return nil
		}
		targetSlot := p.slots[record.edge.SlotID]
		if targetSlot == nil || targetSlot.slot.State != SlotStateOccupied || targetSlot.slot.Owner == "" {
			return nil
		}
		cur = targetSlot.slot.Owner
	}
}

// Donate lifts the holder effective priority along the slot's direct wait edges.
func (p *ReqPriorityDonationPool) Donate(slotID string) (DonationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	slot, ok := p.slots[slotID]
	if !ok {
		return DonationResult{}, ErrSlotNotFound
	}
	if slot.slot.State != SlotStateOccupied || slot.slot.Owner == "" {
		return DonationResult{}, ErrSlotIdle
	}
	holderID := slot.slot.Owner
	holder := p.tasks[holderID]

	sources := make([]WaitEdge, 0)
	highestWaiterBase := 0
	for _, edgeID := range p.slotEdges[slotID] {
		record := p.edges[edgeID]
		if record.edge.State != EdgeStateActive {
			continue
		}
		waiter := p.tasks[record.edge.Waiter]
		if waiter == nil {
			continue
		}
		base := waiter.task.BasePriority
		record.edge.WaiterBase = base
		record.edge.DonatedPriority = base
		sources = append(sources, record.edge)
		if base > highestWaiterBase {
			highestWaiterBase = base
		}
	}

	if len(sources) > 0 {
		// Priority inheritance: the holder takes the highest direct waiter
		// base, never dropping below its own base. Waiter effective values are
		// untouched and the donation does not traverse further edges.
		effective := holder.task.BasePriority
		if highestWaiterBase > effective {
			effective = highestWaiterBase
		}
		holder.task.EffectivePriority = effective
		holder.task.State = TaskStateBoosted
	}

	return DonationResult{
		SlotID:  slotID,
		Holder:  holderID,
		Boosted: len(sources),
		Sources: sources,
	}, nil
}

// ReleaseSlot restores the holder priority and hands the slot to the top waiter.
func (p *ReqPriorityDonationPool) ReleaseSlot(slotID string) (DonationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.releaseSlotLocked(slotID)
}

// releaseSlotLocked runs the release/handoff sequence. The caller holds p.mu.
func (p *ReqPriorityDonationPool) releaseSlotLocked(slotID string) (DonationResult, error) {
	slot, ok := p.slots[slotID]
	if !ok {
		return DonationResult{}, ErrSlotNotFound
	}
	if slot.slot.State != SlotStateOccupied || slot.slot.Owner == "" {
		return DonationResult{}, ErrSlotIdle
	}
	holderID := slot.slot.Owner
	holder := p.tasks[holderID]

	// 1) Restore the holder effective priority to its base value exactly once.
	holder.task.EffectivePriority = holder.task.BasePriority
	holder.task.State = TaskStateDone

	active := make([]*edgeRecord, 0)
	for _, edgeID := range p.slotEdges[slotID] {
		record := p.edges[edgeID]
		if record.edge.State == EdgeStateActive {
			active = append(active, record)
		}
	}

	// 2) The slot is taken by the active waiter with the highest base priority;
	//    ties resolve to the earliest registered edge for a stable order.
	var winner *edgeRecord
	for _, record := range active {
		waiter := p.tasks[record.edge.Waiter]
		if waiter == nil {
			continue
		}
		if winner == nil {
			winner = record
			continue
		}
		winnerBase := p.tasks[winner.edge.Waiter].task.BasePriority
		if waiter.task.BasePriority > winnerBase ||
			(waiter.task.BasePriority == winnerBase && record.seq < winner.seq) {
			winner = record
		}
	}

	// 3) Reverse-order edge cleanup. The winner's direct edge is consumed by the
	//    handoff (its waiter becomes the holder); surviving edges are re-pointed
	//    at the incoming holder and remain active on the same slot.
	revoked := make([]WaitEdge, 0)
	newOwner := ""
	if winner != nil {
		newOwner = winner.edge.Waiter
	}
	order := p.slotEdges[slotID]
	for i := len(order) - 1; i >= 0; i-- {
		record := p.edges[order[i]]
		if record.edge.State != EdgeStateActive {
			continue
		}
		if winner != nil && record.id == winner.id {
			record.edge.State = EdgeStateUndone
			delete(p.outgoing, record.edge.Waiter)
			revoked = append(revoked, record.edge)
			continue
		}
		if newOwner != "" {
			record.edge.Holder = newOwner
		}
	}

	// 4) Switch single-holder ownership. The incoming holder starts at its own
	//    base priority: the previous holder's boosted value never transfers.
	if newOwner != "" {
		newHolder := p.tasks[newOwner]
		slot.slot.Owner = newOwner
		slot.slot.State = SlotStateOccupied
		newHolder.task.SlotID = slotID
		newHolder.task.EffectivePriority = newHolder.task.BasePriority
		newHolder.task.State = TaskStateRunning
	} else {
		slot.slot.Owner = ""
		slot.slot.State = SlotStateIdle
	}
	holder.task.SlotID = ""

	return DonationResult{
		SlotID:   slotID,
		Holder:   holderID,
		Handoff:  newOwner,
		Restored: 1,
		Sources:  revoked,
	}, nil
}

// CancelTask cancels a queued, waiting or holding task.
func (p *ReqPriorityDonationPool) CancelTask(taskID string) (DonationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	task, ok := p.tasks[taskID]
	if !ok {
		return DonationResult{}, ErrTaskNotFound
	}
	if task.task.State == TaskStateCanceled {
		return DonationResult{}, nil
	}

	result := DonationResult{}
	haveResult := false

	// Role A: a holding task goes through the full release flow first, which
	// restores priority once, revokes edges in reverse order and hands off.
	heldSlots := make([]string, 0)
	for slotID, slot := range p.slots {
		if slot.slot.State == SlotStateOccupied && slot.slot.Owner == taskID {
			heldSlots = append(heldSlots, slotID)
		}
	}
	sort.Strings(heldSlots)
	for _, slotID := range heldSlots {
		releaseResult, err := p.releaseSlotLocked(slotID)
		if err != nil {
			return DonationResult{}, err
		}
		if !haveResult {
			result = releaseResult
			haveResult = true
			continue
		}
		result.Restored += releaseResult.Restored
		result.Sources = append(result.Sources, releaseResult.Sources...)
		if result.Handoff == "" {
			result.Handoff = releaseResult.Handoff
		}
	}

	// Role B: the task is itself a waiter on another slot. Cancel only its own
	// active edge; queued tasks without an edge do not touch any slot.
	if edgeID, active := p.outgoing[taskID]; active {
		record := p.edges[edgeID]
		record.edge.State = EdgeStateUndone
		delete(p.outgoing, taskID)
		if !haveResult {
			result.SlotID = record.edge.SlotID
			result.Holder = record.edge.Holder
			haveResult = true
		}
		result.Sources = append(result.Sources, record.edge)
	}

	// Terminal marking guarantees no donated/raised value survives on the task.
	task.task.EffectivePriority = task.task.BasePriority
	task.task.SlotID = ""
	task.task.State = TaskStateCanceled

	return result, nil
}

// EffectivePriority reports the current effective priority of a task.
func (p *ReqPriorityDonationPool) EffectivePriority(taskID string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	task, ok := p.tasks[taskID]
	if !ok {
		return 0, ErrTaskNotFound
	}
	return task.task.EffectivePriority, nil
}

// WaitChain returns waiter then holder then the next wait target, stopping at
// the first task without an active outgoing edge.
func (p *ReqPriorityDonationPool) WaitChain(taskID string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.tasks[taskID]; !ok {
		return nil, ErrTaskNotFound
	}

	chain := []string{taskID}
	visited := map[string]bool{taskID: true}
	cur := taskID
	for {
		edgeID, ok := p.outgoing[cur]
		if !ok {
			break
		}
		record := p.edges[edgeID]
		if record == nil || record.edge.State != EdgeStateActive {
			break
		}
		targetSlot := p.slots[record.edge.SlotID]
		if targetSlot == nil || targetSlot.slot.State != SlotStateOccupied || targetSlot.slot.Owner == "" {
			break
		}
		next := targetSlot.slot.Owner
		if visited[next] {
			return nil, errWaitChainCycle
		}
		visited[next] = true
		chain = append(chain, next)
		cur = next
	}
	return chain, nil
}

// SlotState returns a copy of a slot record.
func (p *ReqPriorityDonationPool) SlotState(slotID string) (DonationSlot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot, ok := p.slots[slotID]
	if !ok {
		return DonationSlot{}, false
	}
	return slot.slot, true
}

// TaskState returns a copy of a task record.
func (p *ReqPriorityDonationPool) TaskState(taskID string) (DonationTask, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	task, ok := p.tasks[taskID]
	if !ok {
		return DonationTask{}, false
	}
	return task.task, true
}

// Snapshot wire format (see docs/donation-pool-handoff.md):
//
//	{
//	  "schema": 1,
//	  "format": "gsb/batch54-go-app-req-03/donation-graph/v1",
//	  "exported_at": "2026-04-06T02:17:00Z",
//	  "config": {"MaxTasks":32,"MaxWaitEdges":32,"MaxPriority":10},
//	  "tasks": [{"id":"a","base_priority":2,"effective_priority":7,
//	             "state":"boosted","slot_id":"slot-1"}],
//	  "slots": [{"id":"slot-1","owner":"a","state":"occupied"}],
//	  "edges": [{"seq":1,"waiter":"b","holder":"a","slot_id":"slot-1",
//	             "waiter_base":7,"donated_priority":7,"state":"active"}]
//	}
type donationSnapshot struct {
	Schema     int               `json:"schema"`
	Format     string            `json:"format"`
	ExportedAt string            `json:"exported_at,omitempty"`
	Config     donationConfigDTO `json:"config"`
	Tasks      []donationTaskDTO `json:"tasks"`
	Slots      []donationSlotDTO `json:"slots"`
	Edges      []donationEdgeDTO `json:"edges"`
}

type donationConfigDTO struct {
	MaxTasks     int `json:"max_tasks"`
	MaxWaitEdges int `json:"max_wait_edges"`
	MaxPriority  int `json:"max_priority"`
}

type donationTaskDTO struct {
	ID                string `json:"id"`
	BasePriority      int    `json:"base_priority"`
	EffectivePriority int    `json:"effective_priority"`
	State             string `json:"state"`
	SlotID            string `json:"slot_id"`
}

type donationSlotDTO struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	State string `json:"state"`
}

type donationEdgeDTO struct {
	Seq             int    `json:"seq"`
	Waiter          string `json:"waiter"`
	Holder          string `json:"holder"`
	SlotID          string `json:"slot_id"`
	WaiterBase      int    `json:"waiter_base"`
	DonatedPriority int    `json:"donated_priority"`
	State           string `json:"state"`
}

// ExportGraph serialises tasks (base/effective/state/slot), slots and the full
// ordered wait-edge provenance. The whole build and marshal happens under the
// pool mutex, so an export never observes a half-updated graph.
func (p *ReqPriorityDonationPool) ExportGraph() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	taskIDs := make([]string, 0, len(p.tasks))
	for id := range p.tasks {
		taskIDs = append(taskIDs, id)
	}
	sort.Strings(taskIDs)
	slotIDs := make([]string, 0, len(p.slots))
	for id := range p.slots {
		slotIDs = append(slotIDs, id)
	}
	sort.Strings(slotIDs)

	payload := donationSnapshot{
		Schema:     donationSnapshotSchemaV1,
		Format:     donationSnapshotFormatV1,
		ExportedAt: p.currentTimeLocked().UTC().Format(time.RFC3339),
		Config: donationConfigDTO{
			MaxTasks:     p.cfg.MaxTasks,
			MaxWaitEdges: p.cfg.MaxWaitEdges,
			MaxPriority:  p.cfg.MaxPriority,
		},
		Tasks: make([]donationTaskDTO, 0, len(taskIDs)),
		Slots: make([]donationSlotDTO, 0, len(slotIDs)),
		Edges: make([]donationEdgeDTO, 0, len(p.edgeOrder)),
	}
	for _, id := range taskIDs {
		task := p.tasks[id].task
		payload.Tasks = append(payload.Tasks, donationTaskDTO{
			ID:                task.ID,
			BasePriority:      task.BasePriority,
			EffectivePriority: task.EffectivePriority,
			State:             task.State,
			SlotID:            task.SlotID,
		})
	}
	for _, id := range slotIDs {
		slot := p.slots[id].slot
		payload.Slots = append(payload.Slots, donationSlotDTO{
			ID:    slot.ID,
			Owner: slot.Owner,
			State: slot.State,
		})
	}
	for _, edgeID := range p.edgeOrder {
		record := p.edges[edgeID]
		edge := record.edge
		payload.Edges = append(payload.Edges, donationEdgeDTO{
			Seq:             record.seq,
			Waiter:          edge.Waiter,
			Holder:          edge.Holder,
			SlotID:          edge.SlotID,
			WaiterBase:      edge.WaiterBase,
			DonatedPriority: edge.DonatedPriority,
			State:           edge.State,
		})
	}
	return json.MarshalIndent(payload, "", "  ")
}

// RestoreGraph validates and builds a complete replacement graph before touching
// live state. Any malformed or internally inconsistent payload returns
// ErrBadSnapshot and leaves the existing graph untouched; a valid payload is
// swapped in one critical section (all-or-nothing).
func (p *ReqPriorityDonationPool) RestoreGraph(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var payload donationSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Schema != donationSnapshotSchemaV1 {
		return ErrBadSnapshot
	}
	if payload.Format != "" && payload.Format != donationSnapshotFormatV1 {
		return ErrBadSnapshot
	}

	maxPriority := p.cfg.MaxPriority
	if payload.Config.MaxPriority > maxPriority {
		maxPriority = payload.Config.MaxPriority
	}
	if maxPriority <= 0 {
		maxPriority = defaultMaxPriority
	}

	newTasks := make(map[string]*taskRecord, len(payload.Tasks))
	for _, dto := range payload.Tasks {
		if isBlankID(dto.ID) {
			return ErrBadSnapshot
		}
		if dto.BasePriority <= 0 || dto.BasePriority > maxPriority {
			return ErrBadSnapshot
		}
		if dto.EffectivePriority <= 0 || dto.EffectivePriority > maxPriority {
			return ErrBadSnapshot
		}
		if !validTaskState(dto.State) {
			return ErrBadSnapshot
		}
		if _, exists := newTasks[dto.ID]; exists {
			return ErrBadSnapshot
		}
		newTasks[dto.ID] = &taskRecord{task: DonationTask{
			ID:                dto.ID,
			BasePriority:      dto.BasePriority,
			EffectivePriority: dto.EffectivePriority,
			State:             dto.State,
			SlotID:            dto.SlotID,
		}}
	}

	newSlots := make(map[string]*slotRecord, len(payload.Slots))
	for _, dto := range payload.Slots {
		if isBlankID(dto.ID) {
			return ErrBadSnapshot
		}
		if dto.State != SlotStateIdle && dto.State != SlotStateOccupied {
			return ErrBadSnapshot
		}
		if dto.State == SlotStateOccupied {
			if dto.Owner == "" {
				return ErrBadSnapshot
			}
			if _, ok := newTasks[dto.Owner]; !ok {
				return ErrBadSnapshot
			}
		} else if dto.Owner != "" {
			return ErrBadSnapshot
		}
		if _, exists := newSlots[dto.ID]; exists {
			return ErrBadSnapshot
		}
		newSlots[dto.ID] = &slotRecord{slot: DonationSlot{
			ID:    dto.ID,
			Owner: dto.Owner,
			State: dto.State,
		}}
	}

	// Task.SlotID and slot.Owner must agree in both directions.
	for _, record := range newTasks {
		if record.task.SlotID == "" {
			continue
		}
		slot, ok := newSlots[record.task.SlotID]
		if !ok || slot.slot.State != SlotStateOccupied || slot.slot.Owner != record.task.ID {
			return ErrBadSnapshot
		}
	}
	for _, slot := range newSlots {
		if slot.slot.State != SlotStateOccupied {
			continue
		}
		owner := newTasks[slot.slot.Owner]
		if owner == nil || owner.task.SlotID != slot.slot.ID {
			return ErrBadSnapshot
		}
	}

	newEdges := make(map[string]*edgeRecord, len(payload.Edges))
	newOutgoing := make(map[string]string, len(payload.Edges))
	newSlotEdges := make(map[string][]string)
	newEdgeOrder := make([]string, 0, len(payload.Edges))
	for index, dto := range payload.Edges {
		if isBlankID(dto.Waiter) || isBlankID(dto.Holder) || isBlankID(dto.SlotID) {
			return ErrBadSnapshot
		}
		if !validEdgeState(dto.State) {
			return ErrBadSnapshot
		}
		if _, ok := newTasks[dto.Waiter]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := newTasks[dto.Holder]; !ok {
			return ErrBadSnapshot
		}
		slot, ok := newSlots[dto.SlotID]
		if !ok {
			return ErrBadSnapshot
		}
		if dto.WaiterBase <= 0 || dto.WaiterBase > maxPriority {
			return ErrBadSnapshot
		}
		if dto.DonatedPriority < 0 || dto.DonatedPriority > maxPriority {
			return ErrBadSnapshot
		}
		if dto.State == EdgeStateActive {
			if slot.slot.State != SlotStateOccupied || slot.slot.Owner == "" {
				return ErrBadSnapshot
			}
			if dto.Holder != slot.slot.Owner {
				return ErrBadSnapshot
			}
			if _, duplicate := newOutgoing[dto.Waiter]; duplicate {
				return ErrBadSnapshot
			}
		}

		edgeID := fmt.Sprintf("restored-edge-%d", index)
		seq := dto.Seq
		if seq <= 0 {
			seq = index + 1
		}
		newEdges[edgeID] = &edgeRecord{
			id:  edgeID,
			seq: seq,
			edge: WaitEdge{
				Waiter:          dto.Waiter,
				Holder:          dto.Holder,
				SlotID:          dto.SlotID,
				WaiterBase:      dto.WaiterBase,
				DonatedPriority: dto.DonatedPriority,
				State:           dto.State,
			},
		}
		if dto.State == EdgeStateActive {
			newOutgoing[dto.Waiter] = edgeID
		}
		newSlotEdges[dto.SlotID] = append(newSlotEdges[dto.SlotID], edgeID)
		newEdgeOrder = append(newEdgeOrder, edgeID)
	}

	if snapshotGraphHasCycle(newOutgoing, newEdges, newSlots) {
		return ErrBadSnapshot
	}

	// Swap the fully validated graph in one critical section.
	p.tasks = newTasks
	p.slots = newSlots
	p.edges = newEdges
	p.outgoing = newOutgoing
	p.slotEdges = newSlotEdges
	p.edgeOrder = newEdgeOrder
	p.seq = len(payload.Edges)
	return nil
}

// snapshotGraphHasCycle reports whether the rebuilt active graph contains a
// wait cycle. Registration already prevents cycles; this guards restored bytes.
func snapshotGraphHasCycle(outgoing map[string]string, edges map[string]*edgeRecord, slots map[string]*slotRecord) bool {
	for start := range outgoing {
		seen := make(map[string]bool)
		cur := start
		for {
			if seen[cur] {
				return true
			}
			seen[cur] = true
			edgeID, ok := outgoing[cur]
			if !ok {
				break
			}
			record := edges[edgeID]
			if record == nil {
				return true
			}
			slot := slots[record.edge.SlotID]
			if slot == nil || slot.slot.Owner == "" {
				break
			}
			cur = slot.slot.Owner
		}
	}
	return false
}
