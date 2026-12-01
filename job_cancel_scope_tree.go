package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidJob           = errors.New("invalid job")
	ErrJobExists            = errors.New("job already registered")
	ErrJobNotFound          = errors.New("job not found")
	ErrJobLimit             = errors.New("job limit reached")
	ErrJobDepth             = errors.New("job tree depth limit reached")
	ErrInvalidStep          = errors.New("invalid step")
	ErrStepExists           = errors.New("step already registered")
	ErrStepNotFound         = errors.New("step not found")
	ErrStepLimit            = errors.New("step limit reached")
	ErrStepState            = errors.New("step state conflict")
	ErrNotRootJob           = errors.New("cancel must start at a root job")
	ErrAlreadyCanceling     = errors.New("job cancel already started")
	ErrNotCanceling         = errors.New("job is not canceling")
	ErrFenceActive          = errors.New("cancel fence is active")
	ErrEffectRejectedLate   = errors.New("effect rejected by cancel fence")
	ErrEffectExists         = errors.New("effect already recorded")
	ErrEffectLimit          = errors.New("effect limit reached")
	ErrInvalidOutcome       = errors.New("invalid settlement outcome")
	ErrStepSettled          = errors.New("step already settled")
	ErrSettlementIncomplete = errors.New("settlement receipts incomplete")
	ErrBadSnapshot          = errors.New("malformed cancel snapshot")
)

// Job states.
const (
	JobRunning       = "running"
	JobCanceling     = "canceling"
	JobSettling      = "settling"
	JobCanceled      = "canceled"
	JobPartialCancel = "partial_cancel"
)

// Step states.
const (
	StepNotStarted     = "not_started"
	StepRunning        = "running"
	StepFenceSeen      = "fence_seen"
	StepSettledAborted = "settled_aborted"
	StepSettledCommit  = "settled_committed"
	StepLost           = "lost"
)

// Settlement outcomes accepted by SettleStep.
const (
	OutcomeCommitted = "committed"
	OutcomeAborted   = "aborted"
)

// Effect states recorded by the effect ledger.
const (
	EffectCommitted    = "committed"
	EffectRejectedLate = "rejected_late"
)

// CancelConfig carries the hard limits of the scope tree.
type CancelConfig struct {
	MaxJobs    int
	MaxSteps   int
	MaxDepth   int
	MaxEffects int
}

// JobNode is one job in the scope tree.
type JobNode struct {
	ID          string
	ParentID    string
	Depth       int
	State       string
	FenceNumber uint64
}

// CancelFence is the single fence allocated for one root cancel.
type CancelFence struct {
	RootJobID string
	Number    uint64
	Reason    string
	IssuedAt  time.Time
}

// StepState is one executable step of a job.
type StepState struct {
	JobID       string
	StepID      string
	State       string
	FenceNumber uint64
	Outcome     string
	SettledAt   time.Time
}

// EffectRecord is one downstream write recorded against a step.
type EffectRecord struct {
	EffectID    string
	StepID      string
	FenceNumber uint64
	State       string
	Seq         uint64
}

// CancelReport is the settlement summary of one root cancel.
type CancelReport struct {
	RootJobID   string
	State       string
	FenceNumber uint64
	Settled     int
	Committed   int
	Aborted     int
	Lost        []string
	LateEffects int
}

// JobCancelScopeTree owns the job tree, cancel fences and effect ledger.
type JobCancelScopeTree struct {
	cfg CancelConfig
}

// NewJobCancelScopeTree builds an empty tree with the given limits.
func NewJobCancelScopeTree(cfg CancelConfig) *JobCancelScopeTree {
	return &JobCancelScopeTree{cfg: cfg}
}

// Config returns the limits the tree was built with.
func (t *JobCancelScopeTree) Config() CancelConfig {
	return t.cfg
}

// SetNow pins the clock used when fences are issued.
func (t *JobCancelScopeTree) SetNow(now time.Time) {
}

// RegisterJob adds one job below an existing parent job.
func (t *JobCancelScopeTree) RegisterJob(jobID, parentJobID string) (JobNode, error) {
	return JobNode{}, errNotImplemented
}

// Job returns one job by identifier.
func (t *JobCancelScopeTree) Job(jobID string) (JobNode, bool) {
	return JobNode{}, false
}

// RegisterStep adds one step to an existing job.
func (t *JobCancelScopeTree) RegisterStep(jobID, stepID string) (StepState, error) {
	return StepState{}, errNotImplemented
}

// StartStep moves a registered step into the running state.
func (t *JobCancelScopeTree) StartStep(jobID, stepID string) (StepState, error) {
	return StepState{}, errNotImplemented
}

// BeginCancel allocates the fence of a root job cancel.
func (t *JobCancelScopeTree) BeginCancel(rootJobID, reason string) (CancelFence, error) {
	return CancelFence{}, errNotImplemented
}

// Fence returns the fence visible from the given job.
func (t *JobCancelScopeTree) Fence(jobID string) (CancelFence, bool) {
	return CancelFence{}, false
}

// Propagate hands the root fence down to every running step of the tree.
func (t *JobCancelScopeTree) Propagate(rootJobID string) ([]StepState, error) {
	return nil, errNotImplemented
}

// RecordEffect registers one downstream write against a step.
func (t *JobCancelScopeTree) RecordEffect(stepID, effectID string) (EffectRecord, error) {
	return EffectRecord{}, errNotImplemented
}

// SettleStep records the settlement receipt of one step.
func (t *JobCancelScopeTree) SettleStep(stepID, outcome string) (StepState, error) {
	return StepState{}, errNotImplemented
}

// MarkLost marks one step as unreachable for settlement purposes.
func (t *JobCancelScopeTree) MarkLost(stepID string) (StepState, error) {
	return StepState{}, errNotImplemented
}

// CompleteCancel closes a cancel once every step has a receipt or is lost.
func (t *JobCancelScopeTree) CompleteCancel(rootJobID string) (CancelReport, error) {
	return CancelReport{}, errNotImplemented
}

// Effects returns the ledger entries of one step in recording order.
func (t *JobCancelScopeTree) Effects(stepID string) []EffectRecord {
	return nil
}

// LateEffects returns the rejected-after-fence entries of a root cancel.
func (t *JobCancelScopeTree) LateEffects(rootJobID string) []EffectRecord {
	return nil
}

// Snapshot serialises the tree, fences and ledger.
func (t *JobCancelScopeTree) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore reloads a snapshot produced by Snapshot.
func (t *JobCancelScopeTree) Restore(data []byte) error {
	return errNotImplemented
}
