package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidStageID    = errors.New("invalid stage id or name")
	ErrStageExists       = errors.New("stage already exists")
	ErrStageNotFound     = errors.New("stage not found")
	ErrStageLimit        = errors.New("stage limit reached")
	ErrInvalidDependency = errors.New("invalid stage dependency")
	ErrDependencyExists  = errors.New("stage dependency already exists")
	ErrDependencyCycle   = errors.New("stage dependency cycle")
	ErrStageState        = errors.New("stage state conflict")
	ErrStageBusy         = errors.New("another stage is running")
	ErrInvalidGeneration = errors.New("invalid run generation")
	ErrStaleGeneration   = errors.New("run generation is stale")
	ErrProofRequired     = errors.New("handoff proof required")
	ErrProofNotFound     = errors.New("handoff proof not found")
	ErrProofExists       = errors.New("unused handoff proof already exists")
	ErrProofUsed         = errors.New("handoff proof already used")
	ErrProofExpired      = errors.New("handoff proof expired")
	ErrProofNotIssuable  = errors.New("handoff proof cannot be issued")
	ErrBadSnapshot       = errors.New("malformed job stage snapshot")
)

// Stage lifecycle states.
const (
	StageStateWaiting   = "waiting_for_predecessor"
	StageStateReady     = "ready"
	StageStateRunning   = "running"
	StageStateCompleted = "completed"
	StageStateHandedOff = "handed_off"
)

// Handoff proof states.
const (
	ProofStateIssued  = "issued"
	ProofStateUsed    = "used"
	ProofStateExpired = "expired"
)

// JobConfig carries the hard limits of the stage table.
type JobConfig struct {
	MaxStages        int
	MaxProofsPerPair int
}

// StageSpec is the registration payload of one job stage.
type StageSpec struct {
	ID        string
	Name      string
	DependsOn []string
}

// StageDependency declares that a stage may only start after its predecessor.
type StageDependency struct {
	StageID     string
	Predecessor string
}

// Stage is the persisted state of one stage inside a job run.
type Stage struct {
	ID          string
	Name        string
	State       string
	Generation  int
	DependsOn   []string
	StartedAt   time.Time
	CompletedAt time.Time
}

// StageHandoffProof proves that one direct predecessor stage has completed.
type StageHandoffProof struct {
	ID            string
	PredecessorID string
	SuccessorID   string
	Generation    int
	State         string
	IssuedAt      time.Time
	UsedAt        time.Time
}

// JobStageHandoffToken owns the stage table and handoff proofs of one job.
type JobStageHandoffToken struct {
	cfg JobConfig
}

// NewJobStageHandoffToken builds an empty stage table at run generation one.
func NewJobStageHandoffToken(cfg JobConfig) *JobStageHandoffToken {
	return &JobStageHandoffToken{cfg: cfg}
}

// Config returns the limits the token was built with.
func (j *JobStageHandoffToken) Config() JobConfig {
	return j.cfg
}

// SetNow moves the token clock.
func (j *JobStageHandoffToken) SetNow(now time.Time) {
}

// RegisterStage adds a stage in waiting or ready state.
func (j *JobStageHandoffToken) RegisterStage(spec StageSpec) (Stage, error) {
	return Stage{}, errNotImplemented
}

// AddDependency declares one direct predecessor edge.
func (j *JobStageHandoffToken) AddDependency(stageID, predecessorID string) error {
	return errNotImplemented
}

// CompleteStage marks a ready or running stage completed.
func (j *JobStageHandoffToken) CompleteStage(stageID string) (Stage, error) {
	return Stage{}, errNotImplemented
}

// IssueHandoffProof issues a proof for one direct successor.
func (j *JobStageHandoffToken) IssueHandoffProof(predecessorID, successorID string) (StageHandoffProof, error) {
	return StageHandoffProof{}, errNotImplemented
}

// StartStage starts a ready stage with its handoff proof.
func (j *JobStageHandoffToken) StartStage(stageID, proofID string) (Stage, error) {
	return Stage{}, errNotImplemented
}

// FinishStageRun records the outcome of a running stage.
func (j *JobStageHandoffToken) FinishStageRun(stageID string, succeeded bool) (Stage, error) {
	return Stage{}, errNotImplemented
}

// ProofState returns a copy of one handoff proof.
func (j *JobStageHandoffToken) ProofState(proofID string) (StageHandoffProof, bool) {
	return StageHandoffProof{}, false
}

// StageState returns a copy of one stage.
func (j *JobStageHandoffToken) StageState(stageID string) (Stage, bool) {
	return Stage{}, false
}

// StageTable returns every stage in registration order.
func (j *JobStageHandoffToken) StageTable() []Stage {
	return nil
}

// BeginRun advances the job to a strictly larger run generation.
func (j *JobStageHandoffToken) BeginRun(generation int) error {
	return errNotImplemented
}

// Snapshot serialises the stage table and proofs.
func (j *JobStageHandoffToken) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the token content with a snapshot payload.
func (j *JobStageHandoffToken) Restore(data []byte) error {
	return errNotImplemented
}
