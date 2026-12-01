package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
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
	MaxSlotsPerJob int `json:"max_slots_per_job"`
	MaxQuotaPerJob int `json:"max_quota_per_job"`
}

// ResourceHold is one execution slot or quota unit owned by a job.
type ResourceHold struct {
	JobID string `json:"job_id"`
	Ref   string `json:"ref"`
	Kind  string `json:"kind"`
	Units int    `json:"units"`
	State string `json:"state"`
}

// StepRecord is one step of a job with its commit watermark information.
type StepRecord struct {
	JobID       string    `json:"job_id"`
	StepID      string    `json:"step_id"`
	Seq         int       `json:"seq"`
	State       string    `json:"state"`
	CommittedAt time.Time `json:"committed_at"`
}

// PauseSession is the pause bookkeeping of one job.
type PauseSession struct {
	JobID      string         `json:"job_id"`
	State      string         `json:"state"`
	Barrier    bool           `json:"barrier"`
	Holds      []ResourceHold `json:"holds"`
	Released   int            `json:"released"`
	Watermark  int            `json:"watermark"`
	PausedAt   time.Time      `json:"paused_at"`
	LastReason string         `json:"last_reason"`
}

// JobRun is the observable state of one job.
type JobRun struct {
	JobID      string         `json:"job_id"`
	State      string         `json:"state"`
	Barrier    bool           `json:"barrier"`
	Watermark  int            `json:"watermark"`
	Holds      []ResourceHold `json:"holds"`
	Steps      []StepRecord   `json:"steps"`
	LastReason string         `json:"last_reason"`
}

type jobRecord struct {
	jobID        string
	state        string
	barrier      bool
	watermark    int
	holds        []ResourceHold
	steps        []StepRecord
	lastReason   string
	hasPause     bool
	released     int
	pausedAt     time.Time
	releaseOrder []string
}

// JobPauseResourceGate coordinates pause, resource release, reacquire and watermark.
type JobPauseResourceGate struct {
	mu   sync.Mutex
	cfg  GateConfig
	now  time.Time
	jobs map[string]*jobRecord
}

// NewJobPauseResourceGate builds an empty gate with the given ceilings.
func NewJobPauseResourceGate(cfg GateConfig) *JobPauseResourceGate {
	return &JobPauseResourceGate{
		cfg:  cfg,
		jobs: make(map[string]*jobRecord),
	}
}

// Config returns the ceilings the gate was built with.
func (g *JobPauseResourceGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the gate clock used for commit and pause timestamps.
func (g *JobPauseResourceGate) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// StartJob creates a running job and acquires its slots and quota units.
func (g *JobPauseResourceGate) StartJob(jobID string, slots, quotaUnits int) (JobRun, error) {
	if isBlank(jobID) {
		return JobRun{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.jobs[jobID]; ok {
		return JobRun{}, ErrJobExists
	}
	if slots <= 0 || quotaUnits <= 0 ||
		slots > g.cfg.MaxSlotsPerJob || quotaUnits > g.cfg.MaxQuotaPerJob {
		return JobRun{}, ErrInvalidResource
	}

	job := &jobRecord{
		jobID: jobID,
		state: JobStateRunning,
		holds: make([]ResourceHold, 0, slots+quotaUnits),
		steps: make([]StepRecord, 0),
	}
	for i := 1; i <= slots; i++ {
		job.holds = append(job.holds, ResourceHold{
			JobID: jobID,
			Ref:   "slot-" + strconv.Itoa(i),
			Kind:  HoldKindSlot,
			Units: 1,
			State: HoldStateHeld,
		})
	}
	for i := 1; i <= quotaUnits; i++ {
		job.holds = append(job.holds, ResourceHold{
			JobID: jobID,
			Ref:   "quota-" + strconv.Itoa(i),
			Kind:  HoldKindQuota,
			Units: 1,
			State: HoldStateHeld,
		})
	}
	g.jobs[jobID] = job
	return g.jobRun(job), nil
}

// BeginPause raises the pause barrier and opens a pause session.
func (g *JobPauseResourceGate) BeginPause(jobID string) (PauseSession, error) {
	if isBlank(jobID) {
		return PauseSession{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return PauseSession{}, ErrJobNotFound
	}
	if job.state != JobStateRunning {
		return PauseSession{}, ErrStateConflict
	}

	job.state = JobStatePausing
	job.barrier = true
	job.hasPause = true
	job.released = 0
	job.pausedAt = time.Time{}
	job.releaseOrder = nil
	job.lastReason = ""
	return g.pauseSession(job), nil
}

// ReleaseHold releases one hold and records its confirmation.
func (g *JobPauseResourceGate) ReleaseHold(jobID, ref string) (ResourceHold, error) {
	if isBlank(jobID) {
		return ResourceHold{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return ResourceHold{}, ErrJobNotFound
	}
	if job.state != JobStatePausing {
		return ResourceHold{}, ErrStateConflict
	}

	hold := findHold(job, ref)
	if hold == nil {
		return ResourceHold{}, ErrHoldNotFound
	}
	if hold.State != HoldStateHeld && hold.State != HoldStateReacquired {
		return ResourceHold{}, ErrStateConflict
	}

	hold.State = HoldStateReleased
	job.releaseOrder = append(job.releaseOrder, ref)
	job.released = countHoldsInState(job, HoldStateReleased)
	return *hold, nil
}

// ConfirmPause moves a job to paused once every hold is released.
func (g *JobPauseResourceGate) ConfirmPause(jobID string) (PauseSession, error) {
	if isBlank(jobID) {
		return PauseSession{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return PauseSession{}, ErrJobNotFound
	}
	if job.state != JobStatePausing {
		return PauseSession{}, ErrStateConflict
	}
	for i := range job.holds {
		if job.holds[i].State != HoldStateReleased {
			return PauseSession{}, ErrHoldsRemaining
		}
	}

	job.state = JobStatePaused
	job.barrier = true
	job.released = len(job.holds)
	job.pausedAt = g.now
	return g.pauseSession(job), nil
}

// ResumeJob starts a batch reacquire of the resources released at pause time.
func (g *JobPauseResourceGate) ResumeJob(jobID string) (PauseSession, error) {
	if isBlank(jobID) {
		return PauseSession{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return PauseSession{}, ErrJobNotFound
	}
	if job.state != JobStatePaused {
		return PauseSession{}, ErrStateConflict
	}
	for i := range job.holds {
		if job.holds[i].State != HoldStateReleased {
			return PauseSession{}, ErrStateConflict
		}
	}

	if len(job.holds) == 0 {
		job.state = JobStateRunning
		job.barrier = false
	} else {
		job.state = JobStateResuming
		job.barrier = true
		for i := range job.holds {
			job.holds[i].State = HoldStateReacquiring
		}
	}
	return g.pauseSession(job), nil
}

// ReacquireHold records one successfully reacquired hold.
func (g *JobPauseResourceGate) ReacquireHold(jobID, ref string) (ResourceHold, error) {
	if isBlank(jobID) {
		return ResourceHold{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return ResourceHold{}, ErrJobNotFound
	}
	if job.state != JobStateResuming {
		return ResourceHold{}, ErrStateConflict
	}

	hold := findHold(job, ref)
	if hold == nil {
		return ResourceHold{}, ErrHoldNotFound
	}
	if hold.State != HoldStateReacquiring {
		return ResourceHold{}, ErrStateConflict
	}

	hold.State = HoldStateReacquired
	if allHoldsInState(job, HoldStateReacquired) {
		job.state = JobStateRunning
		job.barrier = false
		job.lastReason = ""
	}
	return *hold, nil
}

// ReacquireUnavailable records an unobtainable hold and returns the job to paused.
func (g *JobPauseResourceGate) ReacquireUnavailable(jobID, ref, reason string) (PauseSession, error) {
	if isBlank(jobID) {
		return PauseSession{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return PauseSession{}, ErrJobNotFound
	}
	if job.state != JobStateResuming {
		return PauseSession{}, ErrStateConflict
	}

	hold := findHold(job, ref)
	if hold == nil {
		return PauseSession{}, ErrHoldNotFound
	}
	if hold.State != HoldStateReacquiring {
		return PauseSession{}, ErrStateConflict
	}

	released := make(map[string]bool, len(job.holds))
	for _, releasedRef := range job.releaseOrder {
		if h := findHold(job, releasedRef); h != nil && h.State != HoldStateReleased {
			h.State = HoldStateReleased
			released[releasedRef] = true
		}
	}
	for i := range job.holds {
		if job.holds[i].State != HoldStateReleased {
			job.holds[i].State = HoldStateReleased
			if !released[job.holds[i].Ref] {
				job.releaseOrder = append(job.releaseOrder, job.holds[i].Ref)
			}
		}
	}
	job.state = JobStatePaused
	job.barrier = true
	job.released = len(job.holds)
	job.lastReason = reason
	return g.pauseSession(job), nil
}

// StartStep starts one step of a running job unless the pause barrier is up.
func (g *JobPauseResourceGate) StartStep(jobID, stepID string, seq int) (StepRecord, error) {
	if isBlank(jobID) {
		return StepRecord{}, ErrInvalidJobID
	}
	if isBlank(stepID) {
		return StepRecord{}, ErrStepNotFound
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return StepRecord{}, ErrJobNotFound
	}
	if job.barrier || job.state == JobStatePausing ||
		job.state == JobStatePaused || job.state == JobStateResuming {
		return StepRecord{}, ErrPauseBarrier
	}
	if job.state != JobStateRunning {
		return StepRecord{}, ErrStateConflict
	}

	if existing := findStep(job, stepID); existing != nil {
		if existing.State == StepStatePending && seq > 0 &&
			seq == existing.Seq && seq == job.watermark+1 {
			existing.State = StepStateRunning
			existing.CommittedAt = time.Time{}
			return *existing, nil
		}
		return StepRecord{}, ErrStepExists
	}
	if seq <= 0 || job.watermark < 0 || seq != job.watermark+1 {
		return StepRecord{}, ErrStepOrder
	}
	for i := range job.steps {
		if job.steps[i].Seq == seq {
			return StepRecord{}, ErrStepOrder
		}
	}

	step := StepRecord{
		JobID:  jobID,
		StepID: stepID,
		Seq:    seq,
		State:  StepStateRunning,
	}
	job.steps = append(job.steps, step)
	return step, nil
}

// CompleteStep marks a step as computed without moving the watermark.
func (g *JobPauseResourceGate) CompleteStep(jobID, stepID string) (StepRecord, error) {
	if isBlank(jobID) {
		return StepRecord{}, ErrInvalidJobID
	}
	if isBlank(stepID) {
		return StepRecord{}, ErrStepNotFound
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return StepRecord{}, ErrJobNotFound
	}
	step := findStep(job, stepID)
	if step == nil {
		return StepRecord{}, ErrStepNotFound
	}
	if step.State != StepStateRunning {
		return StepRecord{}, ErrStepState
	}

	step.State = StepStateComputed
	return *step, nil
}

// CommitStep records the external effect commit and advances the watermark.
func (g *JobPauseResourceGate) CommitStep(jobID, stepID string) (StepRecord, error) {
	if isBlank(jobID) {
		return StepRecord{}, ErrInvalidJobID
	}
	if isBlank(stepID) {
		return StepRecord{}, ErrStepNotFound
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return StepRecord{}, ErrJobNotFound
	}
	step := findStep(job, stepID)
	if step == nil {
		return StepRecord{}, ErrStepNotFound
	}
	if step.State != StepStateComputed {
		return StepRecord{}, ErrStepState
	}

	step.State = StepStateCommitted
	step.CommittedAt = g.now
	if step.Seq > job.watermark {
		job.watermark = step.Seq
	}
	return *step, nil
}

// Watermark returns the committed step watermark of a job.
func (g *JobPauseResourceGate) Watermark(jobID string) (int, error) {
	if isBlank(jobID) {
		return 0, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return 0, ErrJobNotFound
	}
	return job.watermark, nil
}

// JobState returns a copy of the job record.
func (g *JobPauseResourceGate) JobState(jobID string) (JobRun, bool) {
	if isBlank(jobID) {
		return JobRun{}, false
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return JobRun{}, false
	}
	return g.jobRun(job), true
}

// Holds returns the resource holds of a job in acquisition order.
func (g *JobPauseResourceGate) Holds(jobID string) []ResourceHold {
	if isBlank(jobID) {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return nil
	}
	return copyHolds(job.holds)
}

// Steps returns the steps of a job in sequence order.
func (g *JobPauseResourceGate) Steps(jobID string) []StepRecord {
	if isBlank(jobID) {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return nil
	}
	return copySteps(job.steps)
}

// Session returns the current pause session of a job.
func (g *JobPauseResourceGate) Session(jobID string) (PauseSession, bool) {
	if isBlank(jobID) {
		return PauseSession{}, false
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok || !job.hasPause {
		return PauseSession{}, false
	}
	return g.pauseSession(job), true
}

// CancelJob cancels a job that is running, pausing, paused or resuming.
func (g *JobPauseResourceGate) CancelJob(jobID, reason string) (JobRun, error) {
	if isBlank(jobID) {
		return JobRun{}, ErrInvalidJobID
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	job, ok := g.jobs[jobID]
	if !ok {
		return JobRun{}, ErrJobNotFound
	}
	switch job.state {
	case JobStateRunning, JobStatePausing, JobStatePaused, JobStateResuming:
	default:
		return JobRun{}, ErrStateConflict
	}

	released := make(map[string]bool, len(job.holds))
	for _, ref := range job.releaseOrder {
		if hold := findHold(job, ref); hold != nil && hold.State != HoldStateReleased {
			hold.State = HoldStateReleased
			released[ref] = true
		}
	}
	for i := range job.holds {
		if job.holds[i].State != HoldStateReleased {
			job.holds[i].State = HoldStateReleased
			if !released[job.holds[i].Ref] {
				job.releaseOrder = append(job.releaseOrder, job.holds[i].Ref)
			}
		}
	}
	job.state = JobStateCanceled
	job.barrier = false
	job.released = len(job.holds)
	job.lastReason = reason
	return g.jobRun(job), nil
}

const snapshotVersion = 1

type gateSnapshot struct {
	Version int           `json:"version"`
	Config  GateConfig    `json:"config"`
	Jobs    []jobSnapshot `json:"jobs"`
}

type jobSnapshot struct {
	JobID        string         `json:"job_id"`
	State        string         `json:"state"`
	Barrier      bool           `json:"barrier"`
	Watermark    int            `json:"watermark"`
	Holds        []ResourceHold `json:"holds"`
	Steps        []StepRecord   `json:"steps"`
	HasPause     bool           `json:"has_pause"`
	Released     int            `json:"released"`
	PausedAt     time.Time      `json:"paused_at"`
	LastReason   string         `json:"last_reason"`
	ReleaseOrder []string       `json:"release_order"`
}

// Snapshot serialises every job, hold, step and pause session.
func (g *JobPauseResourceGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.jobs))
	for jobID := range g.jobs {
		ids = append(ids, jobID)
	}
	sort.Strings(ids)

	snap := gateSnapshot{
		Version: snapshotVersion,
		Config:  g.cfg,
		Jobs:    make([]jobSnapshot, 0, len(ids)),
	}
	for _, jobID := range ids {
		job := g.jobs[jobID]
		snap.Jobs = append(snap.Jobs, jobSnapshot{
			JobID:        job.jobID,
			State:        job.state,
			Barrier:      job.barrier,
			Watermark:    job.watermark,
			Holds:        copyHolds(job.holds),
			Steps:        copySteps(job.steps),
			HasPause:     job.hasPause,
			Released:     job.released,
			PausedAt:     job.pausedAt,
			LastReason:   job.lastReason,
			ReleaseOrder: append([]string(nil), job.releaseOrder...),
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the gate content with a snapshot payload.
func (g *JobPauseResourceGate) Restore(data []byte) error {
	raw := bytes.TrimSpace(data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ErrBadSnapshot
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ErrBadSnapshot
	}
	jobsField, ok := fields["jobs"]
	if !ok || bytes.Equal(bytes.TrimSpace(jobsField), []byte("null")) {
		return ErrBadSnapshot
	}

	var snap gateSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 0 && snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ceiling := g.cfg
	if _, hasConfig := fields["config"]; hasConfig {
		if snap.Config.MaxSlotsPerJob < 0 || snap.Config.MaxQuotaPerJob < 0 {
			return ErrBadSnapshot
		}
		if snap.Config.MaxSlotsPerJob < ceiling.MaxSlotsPerJob {
			ceiling.MaxSlotsPerJob = snap.Config.MaxSlotsPerJob
		}
		if snap.Config.MaxQuotaPerJob < ceiling.MaxQuotaPerJob {
			ceiling.MaxQuotaPerJob = snap.Config.MaxQuotaPerJob
		}
	}
	jobs, err := buildRestoredJobs(snap, ceiling)
	if err != nil {
		return ErrBadSnapshot
	}
	g.jobs = jobs
	return nil
}

func buildRestoredJobs(snap gateSnapshot, cfg GateConfig) (map[string]*jobRecord, error) {
	jobs := make(map[string]*jobRecord, len(snap.Jobs))
	for _, saved := range snap.Jobs {
		if isBlank(saved.JobID) || saved.Watermark < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := jobs[saved.JobID]; exists {
			return nil, ErrBadSnapshot
		}
		if !validJobState(saved.State) || !barrierMatchesState(saved.State, saved.Barrier) {
			return nil, ErrBadSnapshot
		}

		holds := copyHolds(saved.Holds)
		if err := validateRestoredHolds(saved.JobID, saved.State, holds, cfg); err != nil {
			return nil, err
		}

		releaseOrder, err := validateReleaseOrder(saved.ReleaseOrder, holds)
		if err != nil {
			return nil, err
		}
		hasPause := saved.HasPause || saved.State == JobStatePausing ||
			saved.State == JobStatePaused || saved.State == JobStateResuming
		if saved.State == JobStateRunning && saved.Released > 0 {
			hasPause = true
		}

		expectedReleased := 0
		switch saved.State {
		case JobStatePausing:
			expectedReleased = countHoldsState(holds, HoldStateReleased)
		case JobStatePaused, JobStateResuming:
			expectedReleased = len(holds)
		case JobStateRunning:
			if hasPause {
				expectedReleased = len(holds)
			}
		case JobStateCanceled:
			expectedReleased = len(holds)
		}
		if saved.Released != expectedReleased || saved.Released < 0 || saved.Released > len(holds) {
			return nil, ErrBadSnapshot
		}
		for _, ref := range releaseOrder {
			if hold := findHoldRef(holds, ref); hold != nil && hold.State == HoldStateHeld {
				return nil, ErrBadSnapshot
			}
		}

		steps := copySteps(saved.Steps)
		if err := normalizeRestoredSteps(saved.JobID, saved.Watermark, steps); err != nil {
			return nil, err
		}
		for i := range holds {
			if hasPause && holds[i].State != HoldStateHeld {
				if !containsString(releaseOrder, holds[i].Ref) {
					releaseOrder = append(releaseOrder, holds[i].Ref)
				}
			}
		}

		jobs[saved.JobID] = &jobRecord{
			jobID:        saved.JobID,
			state:        saved.State,
			barrier:      saved.Barrier,
			watermark:    saved.Watermark,
			holds:        holds,
			steps:        steps,
			lastReason:   saved.LastReason,
			hasPause:     hasPause,
			released:     saved.Released,
			pausedAt:     saved.PausedAt,
			releaseOrder: releaseOrder,
		}
	}
	return jobs, nil
}

func validateRestoredHolds(jobID, jobState string, holds []ResourceHold, cfg GateConfig) error {
	refs := make(map[string]bool, len(holds))
	slotNumbers := make(map[int]bool)
	quotaNumbers := make(map[int]bool)
	for _, hold := range holds {
		if hold.JobID != jobID || isBlank(hold.Ref) || refs[hold.Ref] || hold.Units != 1 {
			return ErrBadSnapshot
		}
		refs[hold.Ref] = true

		switch hold.Kind {
		case HoldKindSlot:
			number, ok := holdNumber(hold.Ref, "slot-")
			if !ok || number > cfg.MaxSlotsPerJob || slotNumbers[number] {
				return ErrBadSnapshot
			}
			slotNumbers[number] = true
		case HoldKindQuota:
			number, ok := holdNumber(hold.Ref, "quota-")
			if !ok || number > cfg.MaxQuotaPerJob || quotaNumbers[number] {
				return ErrBadSnapshot
			}
			quotaNumbers[number] = true
		default:
			return ErrBadSnapshot
		}

		if !validHoldState(hold.State) || !holdStateAllowedForJob(hold.State, jobState) {
			return ErrBadSnapshot
		}
	}
	if len(holds) != len(slotNumbers)+len(quotaNumbers) {
		return ErrBadSnapshot
	}
	for i := 1; i <= len(slotNumbers); i++ {
		if !slotNumbers[i] {
			return ErrBadSnapshot
		}
	}
	for i := 1; i <= len(quotaNumbers); i++ {
		if !quotaNumbers[i] {
			return ErrBadSnapshot
		}
	}
	return nil
}

func normalizeRestoredSteps(jobID string, watermark int, steps []StepRecord) error {
	if watermark > len(steps) {
		return ErrBadSnapshot
	}
	ids := make(map[string]bool, len(steps))
	seqs := make(map[int]bool, len(steps))
	committed := make(map[int]bool, watermark)
	uncommitted := 0
	for i := range steps {
		step := &steps[i]
		if step.JobID != jobID || isBlank(step.StepID) || step.Seq <= 0 ||
			ids[step.StepID] || seqs[step.Seq] {
			return ErrBadSnapshot
		}
		ids[step.StepID] = true
		seqs[step.Seq] = true

		switch step.State {
		case StepStateCommitted:
			if step.Seq > watermark {
				return ErrBadSnapshot
			}
			committed[step.Seq] = true
		case StepStatePending, StepStateRunning, StepStateComputed:
			if step.Seq != watermark+1 {
				return ErrBadSnapshot
			}
			uncommitted++
			step.State = StepStatePending
			step.CommittedAt = time.Time{}
		default:
			return ErrBadSnapshot
		}
	}
	if uncommitted > 1 {
		return ErrBadSnapshot
	}
	for seq := 1; seq <= watermark; seq++ {
		if !committed[seq] {
			return ErrBadSnapshot
		}
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Seq < steps[j].Seq })
	return nil
}

func validateReleaseOrder(order []string, holds []ResourceHold) ([]string, error) {
	refs := make(map[string]bool, len(holds))
	for _, hold := range holds {
		refs[hold.Ref] = true
	}
	seen := make(map[string]bool, len(order))
	result := make([]string, 0, len(order))
	for _, ref := range order {
		if !refs[ref] || seen[ref] {
			return nil, ErrBadSnapshot
		}
		seen[ref] = true
		result = append(result, ref)
	}
	return result, nil
}

func (g *JobPauseResourceGate) jobRun(job *jobRecord) JobRun {
	return JobRun{
		JobID:      job.jobID,
		State:      job.state,
		Barrier:    job.barrier,
		Watermark:  job.watermark,
		Holds:      copyHolds(job.holds),
		Steps:      copySteps(job.steps),
		LastReason: job.lastReason,
	}
}

func (g *JobPauseResourceGate) pauseSession(job *jobRecord) PauseSession {
	return PauseSession{
		JobID:      job.jobID,
		State:      job.state,
		Barrier:    job.barrier,
		Holds:      copyHolds(job.holds),
		Released:   job.released,
		Watermark:  job.watermark,
		PausedAt:   job.pausedAt,
		LastReason: job.lastReason,
	}
}

func findHold(job *jobRecord, ref string) *ResourceHold {
	return findHoldRef(job.holds, ref)
}

func findHoldRef(holds []ResourceHold, ref string) *ResourceHold {
	for i := range holds {
		if holds[i].Ref == ref {
			return &holds[i]
		}
	}
	return nil
}

func findStep(job *jobRecord, stepID string) *StepRecord {
	for i := range job.steps {
		if job.steps[i].StepID == stepID {
			return &job.steps[i]
		}
	}
	return nil
}

func allHoldsInState(job *jobRecord, state string) bool {
	for i := range job.holds {
		if job.holds[i].State != state {
			return false
		}
	}
	return true
}

func countHoldsInState(job *jobRecord, state string) int {
	return countHoldsState(job.holds, state)
}

func countHoldsState(holds []ResourceHold, state string) int {
	count := 0
	for i := range holds {
		if holds[i].State == state {
			count++
		}
	}
	return count
}

func copyHolds(holds []ResourceHold) []ResourceHold {
	if holds == nil {
		return nil
	}
	out := make([]ResourceHold, len(holds))
	copy(out, holds)
	return out
}

func copySteps(steps []StepRecord) []StepRecord {
	if steps == nil {
		return nil
	}
	out := make([]StepRecord, len(steps))
	copy(out, steps)
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func holdNumber(ref, prefix string) (int, bool) {
	if !strings.HasPrefix(ref, prefix) {
		return 0, false
	}
	number, err := strconv.Atoi(strings.TrimPrefix(ref, prefix))
	if err != nil || number <= 0 {
		return 0, false
	}
	return number, true
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validJobState(state string) bool {
	switch state {
	case JobStateRunning, JobStatePausing, JobStatePaused, JobStateResuming, JobStateCanceled:
		return true
	default:
		return false
	}
}

func validHoldState(state string) bool {
	switch state {
	case HoldStateHeld, HoldStateReleased, HoldStateReacquiring, HoldStateReacquired, HoldStateLost:
		return true
	default:
		return false
	}
}

func barrierMatchesState(state string, barrier bool) bool {
	switch state {
	case JobStateRunning, JobStateCanceled:
		return !barrier
	case JobStatePausing, JobStatePaused, JobStateResuming:
		return barrier
	default:
		return false
	}
}

func holdStateAllowedForJob(holdState, jobState string) bool {
	switch jobState {
	case JobStateRunning:
		return holdState == HoldStateHeld || holdState == HoldStateReacquired
	case JobStatePausing:
		return holdState == HoldStateHeld || holdState == HoldStateReleased ||
			holdState == HoldStateReacquired
	case JobStatePaused, JobStateCanceled:
		return holdState == HoldStateReleased
	case JobStateResuming:
		return holdState == HoldStateReleased || holdState == HoldStateReacquiring ||
			holdState == HoldStateReacquired
	default:
		return false
	}
}
