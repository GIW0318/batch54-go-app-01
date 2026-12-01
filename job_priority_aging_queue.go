package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidJobID    = errors.New("invalid job id")
	ErrJobExists       = errors.New("job already enqueued")
	ErrJobNotFound     = errors.New("job not found")
	ErrInvalidPriority = errors.New("invalid base priority")
	ErrJobLimit        = errors.New("job limit reached")
	ErrClockBackwards  = errors.New("aging clock cannot move backwards")
	ErrPromotionLimit  = errors.New("manual promotion limit reached")
	ErrJobState        = errors.New("job state conflict")
	ErrNoQueuedJob     = errors.New("no queued job")
	ErrBadSnapshot     = errors.New("malformed queue snapshot")
)

// Entry lifecycle states.
const (
	JobStateQueued   = "queued"
	JobStateAging    = "aging"
	JobStatePromoted = "promoted"
	JobStateRunning  = "running"
	JobStateDone     = "done"
	JobStateCanceled = "canceled"
)

// Queue pressure states.
const (
	QueueStateNormal = "normal"
	QueueStateAtRisk = "at_risk"
	QueueStateForced = "forced"
)

// Promotion sources recorded on an entry.
const (
	PromotionSourceNone       = ""
	PromotionSourceStarvation = "starvation"
	PromotionSourceManual     = "manual"
)

// AgingConfig carries the hard limits of the queue.
type AgingConfig struct {
	TierSize        time.Duration
	StarvationLimit time.Duration
	MaxPriority     int
	MaxPromoted     int
	MaxJobs         int
}

// AgingEntry is one queued job together with its aging bookkeeping.
type AgingEntry struct {
	JobID             string
	BasePriority      int
	EffectivePriority int
	State             string
	Promoted          bool
	PromotionSource   string
	EnqueuedAt        time.Duration
	StartedAt         time.Duration
	Waited            time.Duration
}

// JobPriorityAgingQueue keeps jobs ordered by effective priority.
type JobPriorityAgingQueue struct {
	cfg AgingConfig
}

// NewJobPriorityAgingQueue builds an empty queue with the given limits.
func NewJobPriorityAgingQueue(cfg AgingConfig) *JobPriorityAgingQueue {
	return &JobPriorityAgingQueue{cfg: cfg}
}

// Config returns the limits the queue was built with.
func (q *JobPriorityAgingQueue) Config() AgingConfig {
	return q.cfg
}

// Advance moves the monotonic aging clock forward by the given elapsed time.
func (q *JobPriorityAgingQueue) Advance(elapsed time.Duration) error {
	return errNotImplemented
}

// Clock returns the elapsed time currently recorded by the aging clock.
func (q *JobPriorityAgingQueue) Clock() time.Duration {
	return 0
}

// Enqueue appends a job with the given base priority.
func (q *JobPriorityAgingQueue) Enqueue(jobID string, basePriority int) (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// Head returns the queued job with the highest effective priority.
func (q *JobPriorityAgingQueue) Head() (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// EffectivePriority reports the current effective priority of one job.
func (q *JobPriorityAgingQueue) EffectivePriority(jobID string) (int, error) {
	return 0, errNotImplemented
}

// Promote raises one job to the top tier from the manual promotion quota.
func (q *JobPriorityAgingQueue) Promote(jobID string) (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// Start removes the job from the queue, clears any temporary promotion and runs it.
func (q *JobPriorityAgingQueue) Start(jobID string) (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// Complete marks a running job as done.
func (q *JobPriorityAgingQueue) Complete(jobID string) (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// Cancel removes a queued or running job from service.
func (q *JobPriorityAgingQueue) Cancel(jobID string) (AgingEntry, error) {
	return AgingEntry{}, errNotImplemented
}

// EntryState returns a copy of one job record.
func (q *JobPriorityAgingQueue) EntryState(jobID string) (AgingEntry, bool) {
	return AgingEntry{}, false
}

// Pending reports how many jobs are still queued.
func (q *JobPriorityAgingQueue) Pending() int {
	return 0
}

// Starving lists queued jobs that have passed the starvation limit.
func (q *JobPriorityAgingQueue) Starving() []string {
	return nil
}

// QueueState reports the current queue pressure state.
func (q *JobPriorityAgingQueue) QueueState() string {
	return ""
}

// Snapshot serialises the queue for recovery.
func (q *JobPriorityAgingQueue) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the queue content with a snapshot payload.
func (q *JobPriorityAgingQueue) Restore(data []byte) error {
	return errNotImplemented
}
