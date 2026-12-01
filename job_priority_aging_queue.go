package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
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

// jobRecord is the internal mutable form of an entry. The lifecycle field is
// empty while the job is still pending and holds a terminal-ish state
// (running, done, canceled) afterwards.
type jobRecord struct {
	jobID           string
	basePriority    int
	lifecycle       string
	enqueuedAt      time.Duration
	startedAt       time.Duration
	waited          time.Duration
	manualPromoted  bool
	promotionSource string
}

// JobPriorityAgingQueue keeps jobs ordered by effective priority.
type JobPriorityAgingQueue struct {
	mu         sync.Mutex
	cfg        AgingConfig
	clock      time.Duration
	records    map[string]*jobRecord
	order      []string
	manualUsed int
}

// NewJobPriorityAgingQueue builds an empty queue with the given limits.
func NewJobPriorityAgingQueue(cfg AgingConfig) *JobPriorityAgingQueue {
	return &JobPriorityAgingQueue{
		cfg:     cfg,
		records: make(map[string]*jobRecord),
	}
}

// Config returns the limits the queue was built with.
func (q *JobPriorityAgingQueue) Config() AgingConfig {
	return q.cfg
}

// Advance moves the monotonic aging clock forward by the given elapsed time.
func (q *JobPriorityAgingQueue) Advance(elapsed time.Duration) error {
	if elapsed < 0 {
		return ErrClockBackwards
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.clock += elapsed
	return nil
}

// Clock returns the elapsed time currently recorded by the aging clock.
func (q *JobPriorityAgingQueue) Clock() time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.clock
}

// Enqueue appends a job with the given base priority.
func (q *JobPriorityAgingQueue) Enqueue(jobID string, basePriority int) (AgingEntry, error) {
	if strings.TrimSpace(jobID) == "" {
		return AgingEntry{}, ErrInvalidJobID
	}
	if basePriority < 0 || basePriority > q.cfg.MaxPriority {
		return AgingEntry{}, ErrInvalidPriority
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, exists := q.records[jobID]; exists {
		return AgingEntry{}, ErrJobExists
	}
	if q.cfg.MaxJobs > 0 && len(q.records) >= q.cfg.MaxJobs {
		return AgingEntry{}, ErrJobLimit
	}
	rec := &jobRecord{
		jobID:        jobID,
		basePriority: basePriority,
		enqueuedAt:   q.clock,
	}
	q.records[jobID] = rec
	q.order = append(q.order, jobID)
	return q.view(rec), nil
}

// Head returns the queued job with the highest effective priority.
func (q *JobPriorityAgingQueue) Head() (AgingEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var best *jobRecord
	bestPriority := 0
	for _, jobID := range q.order {
		rec := q.records[jobID]
		if rec.lifecycle != "" {
			continue
		}
		priority := q.effectivePriority(rec, q.clock-rec.enqueuedAt)
		if best == nil || priority > bestPriority {
			best = rec
			bestPriority = priority
		}
	}
	if best == nil {
		return AgingEntry{}, ErrNoQueuedJob
	}
	return q.view(best), nil
}

// EffectivePriority reports the current effective priority of one job.
func (q *JobPriorityAgingQueue) EffectivePriority(jobID string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return 0, ErrJobNotFound
	}
	if rec.lifecycle != "" {
		return rec.basePriority, nil
	}
	return q.effectivePriority(rec, q.clock-rec.enqueuedAt), nil
}

// Promote raises one job to the top tier from the manual promotion quota.
func (q *JobPriorityAgingQueue) Promote(jobID string) (AgingEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return AgingEntry{}, ErrJobNotFound
	}
	if rec.lifecycle != "" {
		return AgingEntry{}, ErrJobState
	}
	if rec.manualPromoted {
		return q.view(rec), nil
	}
	if q.manualUsed >= q.cfg.MaxPromoted {
		return AgingEntry{}, ErrPromotionLimit
	}
	rec.manualPromoted = true
	rec.promotionSource = PromotionSourceManual
	q.manualUsed++
	return q.view(rec), nil
}

// Start removes the job from the queue, clears any temporary promotion and runs it.
func (q *JobPriorityAgingQueue) Start(jobID string) (AgingEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return AgingEntry{}, ErrJobNotFound
	}
	if rec.lifecycle != "" {
		return AgingEntry{}, ErrJobState
	}
	waited := q.clock - rec.enqueuedAt
	if rec.manualPromoted {
		rec.manualPromoted = false
		q.manualUsed--
	} else if q.starving(waited) {
		rec.promotionSource = PromotionSourceStarvation
	}
	rec.waited = waited
	rec.startedAt = q.clock
	rec.lifecycle = JobStateRunning
	return q.view(rec), nil
}

// Complete marks a running job as done.
func (q *JobPriorityAgingQueue) Complete(jobID string) (AgingEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return AgingEntry{}, ErrJobNotFound
	}
	if rec.lifecycle != JobStateRunning {
		return AgingEntry{}, ErrJobState
	}
	rec.lifecycle = JobStateDone
	return q.view(rec), nil
}

// Cancel removes a queued or running job from service.
func (q *JobPriorityAgingQueue) Cancel(jobID string) (AgingEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return AgingEntry{}, ErrJobNotFound
	}
	switch rec.lifecycle {
	case "":
		waited := q.clock - rec.enqueuedAt
		if rec.manualPromoted {
			rec.manualPromoted = false
			q.manualUsed--
		} else if q.starving(waited) {
			rec.promotionSource = PromotionSourceStarvation
		}
		rec.waited = waited
		rec.lifecycle = JobStateCanceled
	case JobStateRunning:
		rec.lifecycle = JobStateCanceled
	default:
		return AgingEntry{}, ErrJobState
	}
	return q.view(rec), nil
}

// EntryState returns a copy of one job record.
func (q *JobPriorityAgingQueue) EntryState(jobID string) (AgingEntry, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[jobID]
	if !ok {
		return AgingEntry{}, false
	}
	return q.view(rec), true
}

// Pending reports how many jobs are still queued.
func (q *JobPriorityAgingQueue) Pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	pending := 0
	for _, rec := range q.records {
		if rec.lifecycle == "" {
			pending++
		}
	}
	return pending
}

// Starving lists queued jobs that have passed the starvation limit.
func (q *JobPriorityAgingQueue) Starving() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var starving []string
	for _, jobID := range q.order {
		rec := q.records[jobID]
		if rec.lifecycle == "" && q.starving(q.clock-rec.enqueuedAt) {
			starving = append(starving, jobID)
		}
	}
	return starving
}

// QueueState reports the current queue pressure state.
func (q *JobPriorityAgingQueue) QueueState() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var longestWait time.Duration
	for _, rec := range q.records {
		if rec.lifecycle != "" {
			continue
		}
		waited := q.clock - rec.enqueuedAt
		if rec.manualPromoted || q.starving(waited) {
			return QueueStateForced
		}
		if waited > longestWait {
			longestWait = waited
		}
	}
	if q.cfg.StarvationLimit > 0 && longestWait >= q.cfg.StarvationLimit/2 {
		return QueueStateAtRisk
	}
	return QueueStateNormal
}

// snapshotEntry is the serialised form of one record.
type snapshotEntry struct {
	JobID           string `json:"job_id"`
	BasePriority    int    `json:"base_priority"`
	Lifecycle       string `json:"lifecycle"`
	EnqueuedAt      int64  `json:"enqueued_at"`
	StartedAt       int64  `json:"started_at"`
	Waited          int64  `json:"waited"`
	ManualPromoted  bool   `json:"manual_promoted"`
	PromotionSource string `json:"promotion_source"`
}

// snapshotPayload is the serialised form of the whole queue.
type snapshotPayload struct {
	Clock      int64           `json:"clock"`
	ManualUsed int             `json:"manual_used"`
	Entries    []snapshotEntry `json:"entries"`
}

// Snapshot serialises the queue for recovery.
func (q *JobPriorityAgingQueue) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	payload := snapshotPayload{
		Clock:      int64(q.clock),
		ManualUsed: q.manualUsed,
		Entries:    make([]snapshotEntry, 0, len(q.order)),
	}
	for _, jobID := range q.order {
		rec := q.records[jobID]
		entry := snapshotEntry{
			JobID:           rec.jobID,
			BasePriority:    rec.basePriority,
			Lifecycle:       rec.lifecycle,
			EnqueuedAt:      int64(rec.enqueuedAt),
			StartedAt:       int64(rec.startedAt),
			Waited:          int64(rec.waited),
			ManualPromoted:  rec.manualPromoted,
			PromotionSource: rec.promotionSource,
		}
		if rec.lifecycle == "" {
			entry.Waited = int64(q.clock - rec.enqueuedAt)
		}
		payload.Entries = append(payload.Entries, entry)
	}
	return json.Marshal(payload)
}

// Restore replaces the queue content with a snapshot payload.
func (q *JobPriorityAgingQueue) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Clock < 0 || payload.ManualUsed < 0 {
		return ErrBadSnapshot
	}
	records := make(map[string]*jobRecord, len(payload.Entries))
	order := make([]string, 0, len(payload.Entries))
	for _, entry := range payload.Entries {
		if strings.TrimSpace(entry.JobID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := records[entry.JobID]; exists {
			return ErrBadSnapshot
		}
		switch entry.Lifecycle {
		case "", JobStateRunning, JobStateDone, JobStateCanceled:
		default:
			return ErrBadSnapshot
		}
		if entry.EnqueuedAt < 0 || entry.EnqueuedAt > payload.Clock ||
			entry.StartedAt < 0 || entry.StartedAt > payload.Clock || entry.Waited < 0 {
			return ErrBadSnapshot
		}
		records[entry.JobID] = &jobRecord{
			jobID:           entry.JobID,
			basePriority:    entry.BasePriority,
			lifecycle:       entry.Lifecycle,
			enqueuedAt:      time.Duration(entry.EnqueuedAt),
			startedAt:       time.Duration(entry.StartedAt),
			waited:          time.Duration(entry.Waited),
			manualPromoted:  entry.ManualPromoted,
			promotionSource: entry.PromotionSource,
		}
		order = append(order, entry.JobID)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.clock = time.Duration(payload.Clock)
	q.records = records
	q.order = order
	q.manualUsed = payload.ManualUsed
	return nil
}

// starving reports whether a pending job waiting for the given duration has
// passed the starvation limit.
func (q *JobPriorityAgingQueue) starving(waited time.Duration) bool {
	return q.cfg.StarvationLimit > 0 && waited >= q.cfg.StarvationLimit
}

// effectivePriority computes the effective priority of a pending job from its
// wait time. It never mutates any state.
func (q *JobPriorityAgingQueue) effectivePriority(rec *jobRecord, waited time.Duration) int {
	if rec.manualPromoted || q.starving(waited) {
		return q.cfg.MaxPriority
	}
	priority := rec.basePriority
	if q.cfg.TierSize > 0 {
		priority += int(waited / q.cfg.TierSize)
	}
	if priority > q.cfg.MaxPriority {
		priority = q.cfg.MaxPriority
	}
	return priority
}

// view derives a detached AgingEntry copy from a record. Callers must hold
// the queue lock; the result never shares mutable state with the queue.
func (q *JobPriorityAgingQueue) view(rec *jobRecord) AgingEntry {
	entry := AgingEntry{
		JobID:             rec.jobID,
		BasePriority:      rec.basePriority,
		PromotionSource:   rec.promotionSource,
		EnqueuedAt:        rec.enqueuedAt,
		StartedAt:         rec.startedAt,
		EffectivePriority: rec.basePriority,
	}
	if rec.lifecycle != "" {
		entry.State = rec.lifecycle
		entry.Waited = rec.waited
		return entry
	}
	waited := q.clock - rec.enqueuedAt
	entry.Waited = waited
	entry.EffectivePriority = q.effectivePriority(rec, waited)
	switch {
	case rec.manualPromoted:
		entry.Promoted = true
		entry.PromotionSource = PromotionSourceManual
		entry.State = JobStatePromoted
	case q.starving(waited):
		entry.Promoted = true
		entry.PromotionSource = PromotionSourceStarvation
		entry.State = JobStatePromoted
	case q.cfg.TierSize > 0 && waited >= q.cfg.TierSize:
		entry.State = JobStateAging
	default:
		entry.State = JobStateQueued
	}
	return entry
}
