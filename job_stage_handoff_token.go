package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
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
	mu sync.Mutex

	cfg JobConfig

	now            time.Time
	generation     int
	stages         map[string]*Stage
	stageOrder     []string
	proofs         map[string]*StageHandoffProof
	proofOrder     []string
	runningStageID string
	nextProofSeq   int
}

// NewJobStageHandoffToken builds an empty stage table at run generation one.
func NewJobStageHandoffToken(cfg JobConfig) *JobStageHandoffToken {
	return &JobStageHandoffToken{
		cfg:          cfg,
		now:          time.Time{},
		generation:   1,
		stages:       make(map[string]*Stage),
		proofs:       make(map[string]*StageHandoffProof),
		nextProofSeq: 0,
	}
}

// Config returns the limits the token was built with.
func (j *JobStageHandoffToken) Config() JobConfig {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cfg
}

// SetNow moves the token clock.
func (j *JobStageHandoffToken) SetNow(now time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.now = now
}

// RegisterStage adds a stage in waiting or ready state.
func (j *JobStageHandoffToken) RegisterStage(spec StageSpec) (Stage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" || strings.TrimSpace(spec.Name) == "" {
		return Stage{}, ErrInvalidStageID
	}
	if _, exists := j.stages[spec.ID]; exists {
		return Stage{}, ErrStageExists
	}
	if j.cfg.MaxStages > 0 && len(j.stages) >= j.cfg.MaxStages {
		return Stage{}, ErrStageLimit
	}

	deps := make([]string, 0, len(spec.DependsOn))
	seen := make(map[string]struct{}, len(spec.DependsOn))
	for _, dep := range spec.DependsOn {
		if dep == spec.ID {
			return Stage{}, ErrInvalidDependency
		}
		if _, duplicate := seen[dep]; duplicate {
			return Stage{}, ErrDependencyExists
		}
		if _, exists := j.stages[dep]; !exists {
			return Stage{}, ErrStageNotFound
		}
		seen[dep] = struct{}{}
		deps = append(deps, dep)
	}

	state := StageStateReady
	if len(deps) > 0 {
		state = StageStateWaiting
	}
	stage := &Stage{
		ID:         spec.ID,
		Name:       spec.Name,
		State:      state,
		Generation: j.generation,
		DependsOn:  append([]string(nil), deps...),
	}
	j.stages[stage.ID] = stage
	j.stageOrder = append(j.stageOrder, stage.ID)
	j.refreshStageReadinessLocked(stage)
	return copyStage(stage), nil
}

// AddDependency declares one direct predecessor edge.
func (j *JobStageHandoffToken) AddDependency(stageID, predecessorID string) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	stage, ok := j.stages[stageID]
	if !ok {
		return ErrStageNotFound
	}
	predecessor, ok := j.stages[predecessorID]
	if !ok {
		return ErrStageNotFound
	}
	if stageID == predecessorID {
		return ErrInvalidDependency
	}
	for _, dep := range stage.DependsOn {
		if dep == predecessorID {
			return ErrDependencyExists
		}
	}
	if j.wouldCreateCycleLocked(stageID, predecessorID) {
		return ErrDependencyCycle
	}
	_ = predecessor

	stage.DependsOn = append(stage.DependsOn, predecessorID)
	j.refreshStageReadinessLocked(stage)
	return nil
}

// CompleteStage marks a ready or running stage completed.
func (j *JobStageHandoffToken) CompleteStage(stageID string) (Stage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	stage, ok := j.stages[stageID]
	if !ok {
		return Stage{}, ErrStageNotFound
	}
	if stage.State != StageStateRunning {
		if stage.State != StageStateReady || len(stage.DependsOn) > 0 {
			return Stage{}, ErrStageState
		}
	}

	stage.State = StageStateCompleted
	stage.CompletedAt = j.now
	if j.runningStageID == stageID {
		j.runningStageID = ""
	}
	j.refreshAllReadinessLocked()
	return copyStage(stage), nil
}

// IssueHandoffProof issues a proof for one direct successor.
func (j *JobStageHandoffToken) IssueHandoffProof(predecessorID, successorID string) (StageHandoffProof, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	predecessor, ok := j.stages[predecessorID]
	if !ok {
		return StageHandoffProof{}, ErrStageNotFound
	}
	successor, ok := j.stages[successorID]
	if !ok {
		return StageHandoffProof{}, ErrStageNotFound
	}
	if predecessorID == successorID || !hasDependency(successor, predecessorID) {
		return StageHandoffProof{}, ErrInvalidDependency
	}
	if predecessor.Generation != j.generation || successor.Generation != j.generation {
		return StageHandoffProof{}, ErrStaleGeneration
	}
	if predecessor.State != StageStateCompleted {
		return StageHandoffProof{}, ErrProofNotIssuable
	}

	for _, proofID := range j.proofOrder {
		proof := j.proofs[proofID]
		if proof.PredecessorID == predecessorID &&
			proof.SuccessorID == successorID &&
			proof.Generation == j.generation &&
			proof.State == ProofStateIssued {
			return StageHandoffProof{}, ErrProofExists
		}
	}

	if j.cfg.MaxProofsPerPair > 0 {
		pairCount := 0
		for _, proofID := range j.proofOrder {
			proof := j.proofs[proofID]
			if proof.PredecessorID == predecessorID && proof.SuccessorID == successorID {
				pairCount++
			}
		}
		if pairCount >= j.cfg.MaxProofsPerPair {
			return StageHandoffProof{}, ErrProofNotIssuable
		}
	}

	proofID := j.nextProofIDLocked()
	proof := &StageHandoffProof{
		ID:            proofID,
		PredecessorID: predecessorID,
		SuccessorID:   successorID,
		Generation:    j.generation,
		State:         ProofStateIssued,
		IssuedAt:      j.now,
	}
	j.proofs[proofID] = proof
	j.proofOrder = append(j.proofOrder, proofID)
	return copyProof(proof), nil
}

// StartStage starts a ready stage with its handoff proof.
func (j *JobStageHandoffToken) StartStage(stageID, proofID string) (Stage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	stage, ok := j.stages[stageID]
	if !ok {
		return Stage{}, ErrStageNotFound
	}
	if stage.State != StageStateReady {
		return Stage{}, ErrStageState
	}
	if stage.Generation != j.generation {
		return Stage{}, ErrStaleGeneration
	}
	if !j.allPredecessorsCompletedLocked(stage) {
		return Stage{}, ErrStageState
	}
	if j.runningStageID != "" && j.runningStageID != stageID {
		return Stage{}, ErrStageBusy
	}

	var proof *StageHandoffProof
	if len(stage.DependsOn) == 0 {
		if proofID != "" {
			if _, exists := j.proofs[proofID]; !exists {
				return Stage{}, ErrProofNotFound
			}
			return Stage{}, ErrProofNotFound
		}
	} else {
		if proofID == "" {
			return Stage{}, ErrProofRequired
		}
		proof, ok = j.proofs[proofID]
		if !ok {
			return Stage{}, ErrProofNotFound
		}
		if proof.Generation != j.generation {
			return Stage{}, ErrStaleGeneration
		}
		switch proof.State {
		case ProofStateIssued:
		case ProofStateUsed:
			return Stage{}, ErrProofUsed
		case ProofStateExpired:
			return Stage{}, ErrProofExpired
		default:
			return Stage{}, ErrProofNotFound
		}
		if proof.SuccessorID != stageID {
			return Stage{}, ErrProofNotFound
		}
		if !hasDependency(stage, proof.PredecessorID) {
			return Stage{}, ErrProofNotFound
		}
	}

	stage.State = StageStateRunning
	stage.StartedAt = j.now
	j.runningStageID = stageID
	if proof != nil {
		proof.State = ProofStateUsed
		proof.UsedAt = j.now
	}
	return copyStage(stage), nil
}

// FinishStageRun records the outcome of a running stage.
func (j *JobStageHandoffToken) FinishStageRun(stageID string, succeeded bool) (Stage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	stage, ok := j.stages[stageID]
	if !ok {
		return Stage{}, ErrStageNotFound
	}
	if stage.State != StageStateRunning || j.runningStageID != stageID {
		return Stage{}, ErrStageState
	}

	j.runningStageID = ""
	if succeeded {
		stage.State = StageStateCompleted
		stage.CompletedAt = j.now
	} else {
		stage.State = StageStateReady
		stage.StartedAt = time.Time{}
		stage.CompletedAt = time.Time{}
		j.refreshStageReadinessLocked(stage)
	}
	j.refreshAllReadinessLocked()
	return copyStage(stage), nil
}

// ProofState returns a copy of one handoff proof.
func (j *JobStageHandoffToken) ProofState(proofID string) (StageHandoffProof, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	proof, ok := j.proofs[proofID]
	if !ok {
		return StageHandoffProof{}, false
	}
	return copyProof(proof), true
}

// StageState returns a copy of one stage.
func (j *JobStageHandoffToken) StageState(stageID string) (Stage, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	stage, ok := j.stages[stageID]
	if !ok {
		return Stage{}, false
	}
	return copyStage(stage), true
}

// StageTable returns every stage in registration order.
func (j *JobStageHandoffToken) StageTable() []Stage {
	j.mu.Lock()
	defer j.mu.Unlock()

	table := make([]Stage, 0, len(j.stageOrder))
	for _, stageID := range j.stageOrder {
		table = append(table, copyStage(j.stages[stageID]))
	}
	return table
}

// BeginRun advances the job to a strictly larger run generation.
func (j *JobStageHandoffToken) BeginRun(generation int) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if generation <= j.generation {
		return ErrInvalidGeneration
	}

	j.generation = generation
	j.runningStageID = ""
	for _, stageID := range j.stageOrder {
		stage := j.stages[stageID]
		stage.Generation = generation
		stage.StartedAt = time.Time{}
		stage.CompletedAt = time.Time{}
		if len(stage.DependsOn) == 0 {
			stage.State = StageStateReady
		} else {
			stage.State = StageStateWaiting
		}
	}
	for _, proofID := range j.proofOrder {
		proof := j.proofs[proofID]
		if proof.State == ProofStateIssued {
			proof.State = ProofStateExpired
		}
	}
	return nil
}

type jobStageSnapshot struct {
	Version        int                 `json:"version"`
	Generation     int                 `json:"generation"`
	Stages         []Stage             `json:"stages"`
	Proofs         []StageHandoffProof `json:"proofs"`
	RunningStageID string              `json:"running_stage_id,omitempty"`
	NextProofSeq   int                 `json:"next_proof_seq,omitempty"`
}

// Snapshot serialises the stage table and proofs.
func (j *JobStageHandoffToken) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	snap := jobStageSnapshot{
		Version:        1,
		Generation:     j.generation,
		Stages:         make([]Stage, 0, len(j.stageOrder)),
		Proofs:         make([]StageHandoffProof, 0, len(j.proofOrder)),
		RunningStageID: j.runningStageID,
		NextProofSeq:   j.nextProofSeq,
	}
	for _, stageID := range j.stageOrder {
		snap.Stages = append(snap.Stages, copyStage(j.stages[stageID]))
	}
	for _, proofID := range j.proofOrder {
		snap.Proofs = append(snap.Proofs, copyProof(j.proofs[proofID]))
	}
	return json.Marshal(snap)
}

// Restore replaces the token content with a snapshot payload.
func (j *JobStageHandoffToken) Restore(data []byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	var snap jobStageSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Generation < 1 {
		return ErrBadSnapshot
	}
	if j.cfg.MaxStages > 0 && len(snap.Stages) > j.cfg.MaxStages {
		return ErrBadSnapshot
	}

	stageMap := make(map[string]*Stage, len(snap.Stages))
	stageOrder := make([]string, 0, len(snap.Stages))
	for i := range snap.Stages {
		stage := snap.Stages[i]
		if strings.TrimSpace(stage.ID) == "" || strings.TrimSpace(stage.Name) == "" {
			return ErrBadSnapshot
		}
		if _, exists := stageMap[stage.ID]; exists {
			return ErrBadSnapshot
		}
		if stage.Generation != snap.Generation {
			return ErrBadSnapshot
		}
		if !validStageState(stage.State) {
			return ErrBadSnapshot
		}
		seenDeps := make(map[string]struct{}, len(stage.DependsOn))
		for _, dep := range stage.DependsOn {
			if dep == stage.ID {
				return ErrBadSnapshot
			}
			if _, duplicate := seenDeps[dep]; duplicate {
				return ErrBadSnapshot
			}
			seenDeps[dep] = struct{}{}
		}
		clone := copyStage(&stage)
		stageMap[stage.ID] = &clone
		stageOrder = append(stageOrder, stage.ID)
	}

	for _, stageID := range stageOrder {
		stage := stageMap[stageID]
		for _, dep := range stage.DependsOn {
			if _, exists := stageMap[dep]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	if hasCycle(stageMap, stageOrder) {
		return ErrBadSnapshot
	}

	runningStageID := snap.RunningStageID
	runningCount := 0
	for _, stageID := range stageOrder {
		if stageMap[stageID].State == StageStateRunning {
			runningCount++
			if runningStageID == "" {
				runningStageID = stageID
			} else if runningStageID != stageID {
				return ErrBadSnapshot
			}
		}
	}
	if runningCount > 1 {
		return ErrBadSnapshot
	}
	if runningStageID != "" {
		stage, exists := stageMap[runningStageID]
		if !exists || stage.State != StageStateRunning {
			return ErrBadSnapshot
		}
	}

	proofMap := make(map[string]*StageHandoffProof, len(snap.Proofs))
	proofOrder := make([]string, 0, len(snap.Proofs))
	for i := range snap.Proofs {
		proof := snap.Proofs[i]
		if strings.TrimSpace(proof.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := proofMap[proof.ID]; exists {
			return ErrBadSnapshot
		}
		if proof.Generation < 1 || proof.Generation > snap.Generation {
			return ErrBadSnapshot
		}
		if !validProofState(proof.State) {
			return ErrBadSnapshot
		}
		predecessor, ok := stageMap[proof.PredecessorID]
		if !ok {
			return ErrBadSnapshot
		}
		successor, ok := stageMap[proof.SuccessorID]
		if !ok {
			return ErrBadSnapshot
		}
		_ = predecessor
		if proof.PredecessorID == proof.SuccessorID || !hasDependency(successor, proof.PredecessorID) {
			return ErrBadSnapshot
		}
		if proof.State == ProofStateIssued && proof.Generation != snap.Generation {
			return ErrBadSnapshot
		}
		clone := copyProof(&proof)
		proofMap[proof.ID] = &clone
		proofOrder = append(proofOrder, proof.ID)
	}

	if j.cfg.MaxProofsPerPair > 0 {
		counts := make(map[string]int)
		for _, proofID := range proofOrder {
			proof := proofMap[proofID]
			key := proof.PredecessorID + "\x00" + proof.SuccessorID
			counts[key]++
			if counts[key] > j.cfg.MaxProofsPerPair {
				return ErrBadSnapshot
			}
		}
	}

	nextProofSeq := snap.NextProofSeq
	if nextProofSeq < 0 {
		return ErrBadSnapshot
	}

	j.generation = snap.Generation
	j.stages = stageMap
	j.stageOrder = stageOrder
	j.proofs = proofMap
	j.proofOrder = proofOrder
	j.runningStageID = runningStageID
	j.nextProofSeq = nextProofSeq
	return nil
}

func (j *JobStageHandoffToken) allPredecessorsCompletedLocked(stage *Stage) bool {
	for _, dep := range stage.DependsOn {
		predecessor, ok := j.stages[dep]
		if !ok || predecessor.State != StageStateCompleted {
			return false
		}
	}
	return true
}

func (j *JobStageHandoffToken) refreshStageReadinessLocked(stage *Stage) {
	if stage.State != StageStateWaiting && stage.State != StageStateReady {
		return
	}
	if len(stage.DependsOn) == 0 || j.allPredecessorsCompletedLocked(stage) {
		stage.State = StageStateReady
	} else {
		stage.State = StageStateWaiting
	}
}

func (j *JobStageHandoffToken) refreshAllReadinessLocked() {
	for _, stageID := range j.stageOrder {
		j.refreshStageReadinessLocked(j.stages[stageID])
	}
}

func (j *JobStageHandoffToken) wouldCreateCycleLocked(stageID, predecessorID string) bool {
	seen := make(map[string]bool)
	var reachesStage func(string) bool
	reachesStage = func(id string) bool {
		if id == stageID {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		stage, ok := j.stages[id]
		if !ok {
			return false
		}
		for _, dep := range stage.DependsOn {
			if reachesStage(dep) {
				return true
			}
		}
		return false
	}
	return reachesStage(predecessorID)
}

func (j *JobStageHandoffToken) nextProofIDLocked() string {
	for {
		j.nextProofSeq++
		id := fmt.Sprintf("proof-%d", j.nextProofSeq)
		if _, exists := j.proofs[id]; !exists {
			return id
		}
	}
}

func hasDependency(stage *Stage, predecessorID string) bool {
	for _, dep := range stage.DependsOn {
		if dep == predecessorID {
			return true
		}
	}
	return false
}

func validStageState(state string) bool {
	switch state {
	case StageStateWaiting, StageStateReady, StageStateRunning, StageStateCompleted, StageStateHandedOff:
		return true
	default:
		return false
	}
}

func validProofState(state string) bool {
	switch state {
	case ProofStateIssued, ProofStateUsed, ProofStateExpired:
		return true
	default:
		return false
	}
}

func hasCycle(stages map[string]*Stage, order []string) bool {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	marks := make(map[string]int, len(order))
	var visit func(string) bool
	visit = func(id string) bool {
		switch marks[id] {
		case visiting:
			return true
		case visited:
			return false
		}
		marks[id] = visiting
		stage := stages[id]
		for _, dep := range stage.DependsOn {
			if visit(dep) {
				return true
			}
		}
		marks[id] = visited
		return false
	}
	for _, id := range order {
		if visit(id) {
			return true
		}
	}
	return false
}

func copyStage(stage *Stage) Stage {
	return Stage{
		ID:          stage.ID,
		Name:        stage.Name,
		State:       stage.State,
		Generation:  stage.Generation,
		DependsOn:   append([]string(nil), stage.DependsOn...),
		StartedAt:   stage.StartedAt,
		CompletedAt: stage.CompletedAt,
	}
}

func copyProof(proof *StageHandoffProof) StageHandoffProof {
	return *proof
}
