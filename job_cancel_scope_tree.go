package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

const snapshotVersion = 1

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

// snapshotPayload is the versioned, self-contained serialisation of the tree.
type snapshotPayload struct {
	Version       int            `json:"version"`
	Config        CancelConfig   `json:"config"`
	NextFence     uint64         `json:"next_fence_number"`
	NextEffectSeq uint64         `json:"next_effect_seq"`
	Jobs          []JobNode      `json:"jobs"`
	Fences        []CancelFence  `json:"fences"`
	Steps         []StepState    `json:"steps"`
	Effects       []EffectRecord `json:"effects"`
}

// JobCancelScopeTree owns the job tree, cancel fences and effect ledger.
type JobCancelScopeTree struct {
	mu  sync.Mutex
	cfg CancelConfig

	// clock, when set by SetNow, pins the timestamp stamped on fences and receipts.
	clock func() time.Time

	// jobs is keyed by job identifier.
	jobs map[string]*JobNode

	// fences is keyed by root job identifier; a root cancel allocates exactly one.
	fences map[string]CancelFence

	// steps is keyed by the globally unique step identifier.
	steps map[string]*StepState

	// effectsByStep is the per-step ledger kept in recording order.
	effectsByStep map[string][]EffectRecord

	// effectLog is the append-only ledger of every recorded entry in tree order.
	effectLog []EffectRecord

	// nextFenceNumber is the monotonic fence allocator; used numbers are never recycled.
	nextFenceNumber uint64

	// nextEffectSeq is the monotonic ledger sequence allocator.
	nextEffectSeq uint64
}

// NewJobCancelScopeTree builds an empty tree with the given limits.
func NewJobCancelScopeTree(cfg CancelConfig) *JobCancelScopeTree {
	return &JobCancelScopeTree{
		cfg:           cfg,
		jobs:          make(map[string]*JobNode),
		fences:        make(map[string]CancelFence),
		steps:         make(map[string]*StepState),
		effectsByStep: make(map[string][]EffectRecord),
	}
}

// Config returns the limits the tree was built with.
func (t *JobCancelScopeTree) Config() CancelConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// SetNow pins the clock used when fences and receipts are stamped.
func (t *JobCancelScopeTree) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clock = func() time.Time { return now }
}

func (t *JobCancelScopeTree) currentTime() time.Time {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

// limitReached reports whether a positive cap has been exhausted. A zero cap
// means "unconfigured" and therefore unbounded.
func limitReached(limit, count int) bool {
	return limit > 0 && count >= limit
}

// rootJob walks parent links from jobID up to its root job. The caller must hold
// t.mu.
func (t *JobCancelScopeTree) rootJob(jobID string) (*JobNode, bool) {
	current, ok := t.jobs[jobID]
	if !ok {
		return nil, false
	}
	for current.ParentID != "" {
		parent, ok := t.jobs[current.ParentID]
		if !ok {
			return nil, false
		}
		current = parent
	}
	return current, true
}

// subtreeJobIDs returns every job identifier in the root's subtree, sorted.
// The caller must hold t.mu.
func (t *JobCancelScopeTree) subtreeJobIDs(rootJobID string) []string {
	ids := make([]string, 0)
	for jobID := range t.jobs {
		root, ok := t.rootJob(jobID)
		if ok && root.ID == rootJobID {
			ids = append(ids, jobID)
		}
	}
	sort.Strings(ids)
	return ids
}

// subtreeSteps returns every step belonging to the root's subtree, sorted by
// step identifier. The caller must hold t.mu.
func (t *JobCancelScopeTree) subtreeSteps(rootJobID string) []*StepState {
	belongs := make(map[string]bool)
	for _, jobID := range t.subtreeJobIDs(rootJobID) {
		belongs[jobID] = true
	}
	steps := make([]*StepState, 0)
	for _, step := range t.steps {
		if belongs[step.JobID] {
			steps = append(steps, step)
		}
	}
	sort.Slice(steps, func(i, j int) bool {
		return steps[i].StepID < steps[j].StepID
	})
	return steps
}

// RegisterJob adds one job below an existing parent job.
func (t *JobCancelScopeTree) RegisterJob(jobID, parentJobID string) (JobNode, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(jobID) == "" {
		return JobNode{}, ErrInvalidJob
	}
	if _, exists := t.jobs[jobID]; exists {
		return JobNode{}, ErrJobExists
	}

	depth := 0
	if parentJobID != "" {
		parent, ok := t.jobs[parentJobID]
		if !ok {
			return JobNode{}, ErrJobNotFound
		}
		depth = parent.Depth + 1
	}

	if limitReached(t.cfg.MaxJobs, len(t.jobs)) {
		return JobNode{}, ErrJobLimit
	}
	if t.cfg.MaxDepth > 0 && depth > t.cfg.MaxDepth {
		return JobNode{}, ErrJobDepth
	}

	node := JobNode{
		ID:       jobID,
		ParentID: parentJobID,
		Depth:    depth,
		State:    JobRunning,
	}
	// A job attached inside an already fenced scope inherits the shared fence
	// number for bookkeeping; fence visibility itself is resolved via the root.
	if parentJobID != "" {
		if root, ok := t.rootJob(parentJobID); ok {
			if fence, fenced := t.fences[root.ID]; fenced {
				node.FenceNumber = fence.Number
			}
		}
	}

	t.jobs[jobID] = &node
	return node, nil
}

// Job returns one job by identifier.
func (t *JobCancelScopeTree) Job(jobID string) (JobNode, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.jobs[jobID]
	if !ok {
		return JobNode{}, false
	}
	return *node, true
}

// RegisterStep adds one step to an existing job.
func (t *JobCancelScopeTree) RegisterStep(jobID, stepID string) (StepState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(stepID) == "" {
		return StepState{}, ErrInvalidStep
	}
	if _, ok := t.jobs[jobID]; !ok {
		return StepState{}, ErrJobNotFound
	}

	root, _ := t.rootJob(jobID)
	if _, fenced := t.fences[root.ID]; fenced {
		return StepState{}, ErrFenceActive
	}
	if _, exists := t.steps[stepID]; exists {
		return StepState{}, ErrStepExists
	}
	if limitReached(t.cfg.MaxSteps, len(t.steps)) {
		return StepState{}, ErrStepLimit
	}

	step := &StepState{
		JobID:  jobID,
		StepID: stepID,
		State:  StepNotStarted,
	}
	t.steps[stepID] = step
	return *step, nil
}

// StartStep moves a registered step into the running state.
func (t *JobCancelScopeTree) StartStep(jobID, stepID string) (StepState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	step, ok := t.steps[stepID]
	if !ok || step.JobID != jobID {
		return StepState{}, ErrStepNotFound
	}

	root, _ := t.rootJob(jobID)
	if _, fenced := t.fences[root.ID]; fenced && step.State == StepNotStarted {
		return StepState{}, ErrFenceActive
	}
	if step.State != StepNotStarted {
		return StepState{}, ErrStepState
	}

	step.State = StepRunning
	return *step, nil
}

// BeginCancel allocates the single fence of a root job cancel.
func (t *JobCancelScopeTree) BeginCancel(rootJobID, reason string) (CancelFence, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	job, ok := t.jobs[rootJobID]
	if !ok {
		return CancelFence{}, ErrJobNotFound
	}
	if job.ParentID != "" {
		return CancelFence{}, ErrNotRootJob
	}
	if _, exists := t.fences[rootJobID]; exists {
		return CancelFence{}, ErrAlreadyCanceling
	}

	t.nextFenceNumber++
	fence := CancelFence{
		RootJobID: rootJobID,
		Number:    t.nextFenceNumber,
		Reason:    reason,
		IssuedAt:  t.currentTime(),
	}
	t.fences[rootJobID] = fence

	job.State = JobCanceling
	job.FenceNumber = fence.Number
	for _, jobID := range t.subtreeJobIDs(rootJobID) {
		t.jobs[jobID].FenceNumber = fence.Number
	}

	return fence, nil
}

// Fence returns the fence visible from the given job: every job in a root
// subtree sees that root's single allocated fence.
func (t *JobCancelScopeTree) Fence(jobID string) (CancelFence, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	root, ok := t.rootJob(jobID)
	if !ok {
		return CancelFence{}, false
	}
	fence, ok := t.fences[root.ID]
	if !ok {
		return CancelFence{}, false
	}
	return fence, true
}

// Propagate hands the root fence down to every running step of the tree.
func (t *JobCancelScopeTree) Propagate(rootJobID string) ([]StepState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, ok := t.jobs[rootJobID]; !ok {
		return nil, ErrJobNotFound
	}
	fence, ok := t.fences[rootJobID]
	if !ok {
		return nil, ErrNotCanceling
	}

	steps := t.subtreeSteps(rootJobID)
	result := make([]StepState, 0, len(steps))
	for _, step := range steps {
		if step.State == StepRunning {
			step.State = StepFenceSeen
			step.FenceNumber = fence.Number
		}
		result = append(result, *step)
	}
	return result, nil
}

// RecordEffect registers one downstream write against a step. A write after the
// root fence is always rejected and booked as a rejected_late ledger entry.
func (t *JobCancelScopeTree) RecordEffect(stepID, effectID string) (EffectRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	step, ok := t.steps[stepID]
	if !ok {
		return EffectRecord{}, ErrStepNotFound
	}

	root, _ := t.rootJob(step.JobID)
	fence, fenced := t.fences[root.ID]

	if fenced {
		// The fence boundary is authoritative: post-fence writes are rejected
		// without exception and kept in the separate late ledger stream.
		t.nextEffectSeq++
		record := EffectRecord{
			EffectID:    effectID,
			StepID:      stepID,
			FenceNumber: fence.Number,
			State:       EffectRejectedLate,
			Seq:         t.nextEffectSeq,
		}
		t.effectLog = append(t.effectLog, record)
		t.effectsByStep[stepID] = append(t.effectsByStep[stepID], record)
		return record, ErrEffectRejectedLate
	}

	for _, existing := range t.effectsByStep[stepID] {
		if existing.EffectID == effectID {
			return EffectRecord{}, ErrEffectExists
		}
	}
	if limitReached(t.cfg.MaxEffects, len(t.effectsByStep[stepID])) {
		return EffectRecord{}, ErrEffectLimit
	}

	t.nextEffectSeq++
	record := EffectRecord{
		EffectID:    effectID,
		StepID:      stepID,
		FenceNumber: 0,
		State:       EffectCommitted,
		Seq:         t.nextEffectSeq,
	}
	t.effectLog = append(t.effectLog, record)
	t.effectsByStep[stepID] = append(t.effectsByStep[stepID], record)
	return record, nil
}

// SettleStep records the settlement receipt of one step.
func (t *JobCancelScopeTree) SettleStep(stepID, outcome string) (StepState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	step, ok := t.steps[stepID]
	if !ok {
		return StepState{}, ErrStepNotFound
	}
	if outcome != OutcomeCommitted && outcome != OutcomeAborted {
		return StepState{}, ErrInvalidOutcome
	}
	if step.State == StepSettledCommit || step.State == StepSettledAborted || step.State == StepLost {
		return StepState{}, ErrStepSettled
	}

	if outcome == OutcomeCommitted {
		step.State = StepSettledCommit
	} else {
		step.State = StepSettledAborted
	}
	step.Outcome = outcome
	step.SettledAt = t.currentTime()
	return *step, nil
}

// MarkLost marks one step as unreachable for settlement purposes.
func (t *JobCancelScopeTree) MarkLost(stepID string) (StepState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	step, ok := t.steps[stepID]
	if !ok {
		return StepState{}, ErrStepNotFound
	}
	if step.State == StepLost {
		return *step, nil
	}
	if step.State == StepSettledCommit || step.State == StepSettledAborted {
		return StepState{}, ErrStepSettled
	}

	step.State = StepLost
	step.SettledAt = t.currentTime()
	return *step, nil
}

// CompleteCancel closes a cancel once every step has a receipt or is lost.
func (t *JobCancelScopeTree) CompleteCancel(rootJobID string) (CancelReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	root, ok := t.jobs[rootJobID]
	if !ok {
		return CancelReport{}, ErrJobNotFound
	}
	fence, ok := t.fences[rootJobID]
	if !ok {
		return CancelReport{}, ErrNotCanceling
	}

	steps := t.subtreeSteps(rootJobID)

	var committed, aborted, settled int
	lost := make([]string, 0)
	for _, step := range steps {
		switch step.State {
		case StepSettledCommit:
			committed++
			settled++
		case StepSettledAborted:
			aborted++
			settled++
		case StepLost:
			lost = append(lost, step.StepID)
		default:
			return CancelReport{}, ErrSettlementIncomplete
		}
	}
	sort.Strings(lost)

	state := JobCanceled
	if committed > 0 || len(lost) > 0 {
		state = JobPartialCancel
	}

	// The root only reaches a terminal state after every step is accounted for.
	root.State = state

	lateEffects := 0
	for _, record := range t.effectLog {
		if record.State == EffectRejectedLate && record.FenceNumber == fence.Number {
			lateEffects++
		}
	}

	return CancelReport{
		RootJobID:   rootJobID,
		State:       state,
		FenceNumber: fence.Number,
		Settled:     settled,
		Committed:   committed,
		Aborted:     aborted,
		Lost:        lost,
		LateEffects: lateEffects,
	}, nil
}

// Effects returns the ledger entries of one step in recording order.
func (t *JobCancelScopeTree) Effects(stepID string) []EffectRecord {
	t.mu.Lock()
	defer t.mu.Unlock()

	rows := t.effectsByStep[stepID]
	result := make([]EffectRecord, len(rows))
	copy(result, rows)
	return result
}

// LateEffects returns the rejected-after-fence entries attributed to one root
// cancel, in tree-wide recording order.
func (t *JobCancelScopeTree) LateEffects(rootJobID string) []EffectRecord {
	t.mu.Lock()
	defer t.mu.Unlock()

	fence, ok := t.fences[rootJobID]
	if !ok {
		return []EffectRecord{}
	}
	belongs := make(map[string]bool)
	for _, jobID := range t.subtreeJobIDs(rootJobID) {
		belongs[jobID] = true
	}

	result := make([]EffectRecord, 0)
	for _, record := range t.effectLog {
		step, ok := t.steps[record.StepID]
		if !ok || !belongs[step.JobID] {
			continue
		}
		if record.State == EffectRejectedLate && record.FenceNumber == fence.Number {
			result = append(result, record)
		}
	}
	return result
}

// Snapshot serialises the tree, fences and ledger into one consistent payload.
func (t *JobCancelScopeTree) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	payload := snapshotPayload{
		Version:       snapshotVersion,
		Config:        t.cfg,
		NextFence:     t.nextFenceNumber,
		NextEffectSeq: t.nextEffectSeq,
		Jobs:          make([]JobNode, 0, len(t.jobs)),
		Fences:        make([]CancelFence, 0, len(t.fences)),
		Steps:         make([]StepState, 0, len(t.steps)),
		Effects:       append([]EffectRecord(nil), t.effectLog...),
	}
	for _, node := range t.jobs {
		payload.Jobs = append(payload.Jobs, *node)
	}
	for _, fence := range t.fences {
		payload.Fences = append(payload.Fences, fence)
	}
	for _, step := range t.steps {
		payload.Steps = append(payload.Steps, *step)
	}

	return json.Marshal(payload)
}

// Restore reloads a snapshot produced by Snapshot. Any malformed or
// internally inconsistent payload yields ErrBadSnapshot and leaves the current
// tree untouched.
func (t *JobCancelScopeTree) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	jobs := make(map[string]*JobNode, len(payload.Jobs))
	for i := range payload.Jobs {
		node := payload.Jobs[i]
		if strings.TrimSpace(node.ID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := jobs[node.ID]; duplicate {
			return ErrBadSnapshot
		}
		copy := node
		jobs[node.ID] = &copy
	}
	for _, node := range payload.Jobs {
		if node.ParentID != "" {
			if _, ok := jobs[node.ParentID]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	fences := make(map[string]CancelFence, len(payload.Fences))
	for _, fence := range payload.Fences {
		root, ok := jobs[fence.RootJobID]
		if !ok || root.ParentID != "" || fence.Number == 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := fences[fence.RootJobID]; duplicate {
			return ErrBadSnapshot
		}
		fences[fence.RootJobID] = fence
	}

	steps := make(map[string]*StepState, len(payload.Steps))
	for i := range payload.Steps {
		step := payload.Steps[i]
		if strings.TrimSpace(step.StepID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := jobs[step.JobID]; !ok {
			return ErrBadSnapshot
		}
		if _, duplicate := steps[step.StepID]; duplicate {
			return ErrBadSnapshot
		}
		copy := step
		steps[step.StepID] = &copy
	}

	effectsByStep := make(map[string][]EffectRecord)
	for _, record := range payload.Effects {
		if _, ok := steps[record.StepID]; !ok {
			return ErrBadSnapshot
		}
		if record.State != EffectCommitted && record.State != EffectRejectedLate {
			return ErrBadSnapshot
		}
		effectsByStep[record.StepID] = append(effectsByStep[record.StepID], record)
	}

	nextFence := payload.NextFence
	for _, fence := range payload.Fences {
		if fence.Number > nextFence {
			nextFence = fence.Number
		}
	}
	nextEffectSeq := payload.NextEffectSeq
	for _, record := range payload.Effects {
		if record.Seq > nextEffectSeq {
			nextEffectSeq = record.Seq
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.jobs = jobs
	t.fences = fences
	t.steps = steps
	t.effectsByStep = effectsByStep
	t.effectLog = append([]EffectRecord(nil), payload.Effects...)
	t.nextFenceNumber = nextFence
	t.nextEffectSeq = nextEffectSeq
	return nil
}
