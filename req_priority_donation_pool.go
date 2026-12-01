package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// ReqPriorityDonationPool owns slots, tasks and direct wait edges.
type ReqPriorityDonationPool struct {
	cfg DonationConfig
	now time.Time
}

// NewReqPriorityDonationPool builds an empty pool with the given caps.
func NewReqPriorityDonationPool(cfg DonationConfig) *ReqPriorityDonationPool {
	if cfg.MaxTasks == 0 {
		cfg.MaxTasks = 128
	}
	if cfg.MaxWaitEdges == 0 {
		cfg.MaxWaitEdges = 128
	}
	if cfg.MaxPriority == 0 {
		cfg.MaxPriority = 10
	}
	return &ReqPriorityDonationPool{cfg: cfg}
}

// Config returns the effective caps of the pool.
func (p *ReqPriorityDonationPool) Config() DonationConfig {
	return p.cfg
}

// SetNow moves the clock used for handoff bookkeeping.
func (p *ReqPriorityDonationPool) SetNow(now time.Time) {
	p.now = now
}

// Submit registers a task with its base priority.
func (p *ReqPriorityDonationPool) Submit(taskID string, basePriority int) (DonationTask, error) {
	return DonationTask{}, errNotImplemented
}

// AcquireSlot makes a task the single holder of a slot.
func (p *ReqPriorityDonationPool) AcquireSlot(slotID, taskID string) (DonationSlot, error) {
	return DonationSlot{}, errNotImplemented
}

// Wait registers a direct wait edge from a waiter to the slot holder.
func (p *ReqPriorityDonationPool) Wait(slotID, waiterID string) (WaitResult, error) {
	return WaitResult{}, errNotImplemented
}

// Donate lifts the holder effective priority along its direct wait edges.
func (p *ReqPriorityDonationPool) Donate(slotID string) (DonationResult, error) {
	return DonationResult{}, errNotImplemented
}

// ReleaseSlot restores the holder priority and hands the slot over.
func (p *ReqPriorityDonationPool) ReleaseSlot(slotID string) (DonationResult, error) {
	return DonationResult{}, errNotImplemented
}

// CancelTask cancels a queued, waiting or holding task.
func (p *ReqPriorityDonationPool) CancelTask(taskID string) (DonationResult, error) {
	return DonationResult{}, errNotImplemented
}

// EffectivePriority reports the current effective priority of a task.
func (p *ReqPriorityDonationPool) EffectivePriority(taskID string) (int, error) {
	return 0, errNotImplemented
}

// WaitChain returns waiter then holder then the holder wait target and so on.
func (p *ReqPriorityDonationPool) WaitChain(taskID string) ([]string, error) {
	return nil, errNotImplemented
}

// SlotState returns a copy of a slot record.
func (p *ReqPriorityDonationPool) SlotState(slotID string) (DonationSlot, bool) {
	return DonationSlot{}, false
}

// TaskState returns a copy of a task record.
func (p *ReqPriorityDonationPool) TaskState(taskID string) (DonationTask, bool) {
	return DonationTask{}, false
}

// ExportGraph serialises tasks, slots and wait edges.
func (p *ReqPriorityDonationPool) ExportGraph() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreGraph replaces the pool content with a graph payload.
func (p *ReqPriorityDonationPool) RestoreGraph(data []byte) error {
	return errNotImplemented
}
