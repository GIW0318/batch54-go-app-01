package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidJobID    = errors.New("invalid job id")
	ErrJobExists       = errors.New("job already exists")
	ErrJobNotFound     = errors.New("job not found")
	ErrInvalidResource = errors.New("invalid resource request")
	ErrHoldNotFound    = errors.New("resource hold not found")
	ErrHoldsRemaining  = errors.New("resource holds still held")
	ErrStateConflict   = errors.New("job state conflict")
	ErrPauseBarrier    = errors.New("pause barrier blocks new steps")
	ErrStepExists      = errors.New("step already exists")
	ErrStepNotFound    = errors.New("step not found")
	ErrStepState       = errors.New("step state conflict")
	ErrStepOrder       = errors.New("step sequence out of watermark order")
	ErrBadSnapshot     = errors.New("malformed pause session snapshot")
)

// Job states.
const (
	JobStateRunning  = "running"
	JobStatePausing  = "pausing"
	JobStatePaused   = "paused"
	JobStateResuming = "resuming"
	JobStateCanceled = "canceled"
)

// Resource hold states.
const (
	HoldStateHeld        = "held"
	HoldStateReleased    = "released"
	HoldStateReacquiring = "reacquiring"
	HoldStateReacquired  = "reacquired"
	HoldStateLost        = "lost"
)

// Resource kinds.
const (
	HoldKindSlot  = "slot"
	HoldKindQuota = "quota"
)

// Step states.
const (
	StepStatePending   = "pending"
	StepStateRunning   = "running"
	StepStateComputed  = "computed"
	StepStateCommitted = "committed"
)

// GateConfig carries the per-job resource ceilings.
type GateConfig struct {
	MaxSlotsPerJob int
	MaxQuotaPerJob int
}

// ResourceHold is one execution slot or quota unit owned by a job.
type ResourceHold struct {
	JobID string
	Ref   string
	Kind  string
	Units int
	State string
}

// StepRecord is one step of a job with its commit watermark information.
type StepRecord struct {
	JobID       string
	StepID      string
	Seq         int
	State       string
	CommittedAt time.Time
}

// PauseSession is the pause bookkeeping of one job.
type PauseSession struct {
	JobID      string
	State      string
	Barrier    bool
	Holds      []ResourceHold
	Released   int
	Watermark  int
	PausedAt   time.Time
	LastReason string
}

// JobRun is the observable state of one job.
type JobRun struct {
	JobID      string
	State      string
	Barrier    bool
	Watermark  int
	Holds      []ResourceHold
	Steps      []StepRecord
	LastReason string
}

// JobPauseResourceGate coordinates pause, resource release, reacquire and watermark.
type JobPauseResourceGate struct {
	cfg GateConfig
	now time.Time
}

// NewJobPauseResourceGate builds an empty gate with the given ceilings.
func NewJobPauseResourceGate(cfg GateConfig) *JobPauseResourceGate {
	return &JobPauseResourceGate{cfg: cfg}
}

// Config returns the ceilings the gate was built with.
func (g *JobPauseResourceGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the gate clock used for commit and pause timestamps.
func (g *JobPauseResourceGate) SetNow(now time.Time) {
}

// StartJob creates a running job and acquires its slots and quota units.
func (g *JobPauseResourceGate) StartJob(jobID string, slots, quotaUnits int) (JobRun, error) {
	return JobRun{}, errNotImplemented
}

// BeginPause raises the pause barrier and opens a pause session.
func (g *JobPauseResourceGate) BeginPause(jobID string) (PauseSession, error) {
	return PauseSession{}, errNotImplemented
}

// ReleaseHold releases one hold and records its confirmation.
func (g *JobPauseResourceGate) ReleaseHold(jobID, ref string) (ResourceHold, error) {
	return ResourceHold{}, errNotImplemented
}

// ConfirmPause moves a job to paused once every hold is released.
func (g *JobPauseResourceGate) ConfirmPause(jobID string) (PauseSession, error) {
	return PauseSession{}, errNotImplemented
}

// ResumeJob starts a batch reacquire of the resources released at pause time.
func (g *JobPauseResourceGate) ResumeJob(jobID string) (PauseSession, error) {
	return PauseSession{}, errNotImplemented
}

// ReacquireHold records one successfully reacquired hold.
func (g *JobPauseResourceGate) ReacquireHold(jobID, ref string) (ResourceHold, error) {
	return ResourceHold{}, errNotImplemented
}

// ReacquireUnavailable records an unobtainable hold and returns the job to paused.
func (g *JobPauseResourceGate) ReacquireUnavailable(jobID, ref, reason string) (PauseSession, error) {
	return PauseSession{}, errNotImplemented
}

// StartStep starts one step of a running job unless the pause barrier is up.
func (g *JobPauseResourceGate) StartStep(jobID, stepID string, seq int) (StepRecord, error) {
	return StepRecord{}, errNotImplemented
}

// CompleteStep marks a step as computed without moving the watermark.
func (g *JobPauseResourceGate) CompleteStep(jobID, stepID string) (StepRecord, error) {
	return StepRecord{}, errNotImplemented
}

// CommitStep records the external effect commit and advances the watermark.
func (g *JobPauseResourceGate) CommitStep(jobID, stepID string) (StepRecord, error) {
	return StepRecord{}, errNotImplemented
}

// Watermark returns the committed step watermark of a job.
func (g *JobPauseResourceGate) Watermark(jobID string) (int, error) {
	return 0, errNotImplemented
}

// JobState returns a copy of the job record.
func (g *JobPauseResourceGate) JobState(jobID string) (JobRun, bool) {
	return JobRun{}, false
}

// Holds returns the resource holds of a job in acquisition order.
func (g *JobPauseResourceGate) Holds(jobID string) []ResourceHold {
	return nil
}

// Steps returns the steps of a job in sequence order.
func (g *JobPauseResourceGate) Steps(jobID string) []StepRecord {
	return nil
}

// Session returns the current pause session of a job.
func (g *JobPauseResourceGate) Session(jobID string) (PauseSession, bool) {
	return PauseSession{}, false
}

// CancelJob cancels a job that is running, pausing, paused or resuming.
func (g *JobPauseResourceGate) CancelJob(jobID, reason string) (JobRun, error) {
	return JobRun{}, errNotImplemented
}

// Snapshot serialises every job, hold, step and pause session.
func (g *JobPauseResourceGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate content with a snapshot payload.
func (g *JobPauseResourceGate) Restore(data []byte) error {
	return errNotImplemented
}
