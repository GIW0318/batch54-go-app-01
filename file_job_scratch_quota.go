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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidJobID      = errors.New("invalid job id")
	ErrInvalidClaimant   = errors.New("invalid claimant")
	ErrScratchExists     = errors.New("job scratch already exists")
	ErrScratchNotFound   = errors.New("job scratch not found")
	ErrScratchLimit      = errors.New("open scratch limit reached")
	ErrScratchState      = errors.New("job scratch state conflict")
	ErrScratchFinished   = errors.New("job scratch already finished")
	ErrQuotaExceeded     = errors.New("job artifact quota exceeded")
	ErrInvalidArtifact   = errors.New("invalid artifact")
	ErrInvalidRole       = errors.New("invalid artifact role")
	ErrArtifactExists    = errors.New("artifact already registered")
	ErrArtifactMissing   = errors.New("artifact not found")
	ErrPromotionConflict = errors.New("artifact name already promoted")
	ErrScratchNotOrphan  = errors.New("job scratch is not an orphan")
	ErrBadSnapshot       = errors.New("malformed scratch snapshot")
)

// Scratch area states.
const (
	ScratchStateOpen      = "open"
	ScratchStateFinishing = "finishing"
	ScratchStatePromoted  = "promoted"
	ScratchStateCleaned   = "cleaned"
	ScratchStateOrphaned  = "orphaned"
	ScratchStateExpired   = "expired"
)

// Artifact roles.
const (
	ArtifactRoleIntermediate = "intermediate"
	ArtifactRoleOutput       = "output"
	ArtifactRoleDiagnostic   = "diagnostic"
)

// Artifact states.
const (
	ArtifactStateWritten  = "written"
	ArtifactStatePromoted = "promoted"
	ArtifactStateDeleted  = "deleted"
	ArtifactStateRetained = "retained"
)

// ScratchConfig carries the scratch budgets.
type ScratchConfig struct {
	MaxJobs         int
	ArtifactQuota   int
	DiagnosticMax   int
	DiagnosticBytes int64
	OrphanAfter     time.Duration
}

// JobScratch is one job's scratch area.
type JobScratch struct {
	JobID      string
	State      string
	Used       int
	Claimant   string
	Orphaned   bool
	CreatedAt  time.Time
	FinishedAt time.Time
}

// ScratchArtifact is one artifact written into a scratch area.
type ScratchArtifact struct {
	JobID     string
	Name      string
	Role      string
	Bytes     int64
	State     string
	CreatedAt time.Time
}

// CleanupReport is the outcome of promotion and finish cleanup.
type CleanupReport struct {
	JobID    string
	State    string
	Promoted []string
	Deleted  []string
	Retained []string
	Released int
}

// QuotaState is the write quota of one job scratch.
type QuotaState struct {
	JobID     string
	State     string
	Limit     int
	Used      int
	Remaining int
}

type scratchSnapshot struct {
	Jobs      []JobScratch      `json:"jobs"`
	Artifacts []ScratchArtifact `json:"artifacts"`
	Promoted  map[string]string `json:"promoted"`
}

// FileJobScratchQuota owns scratch areas, artifact roles and cleanup.
type FileJobScratchQuota struct {
	mu        sync.Mutex
	cfg       ScratchConfig
	now       time.Time
	jobs      map[string]*JobScratch
	jobOrder  []string
	artifacts map[string][]*ScratchArtifact
	promoted  map[string]string
}

// NewFileJobScratchQuota builds an empty scratch manager with the given budgets.
func NewFileJobScratchQuota(cfg ScratchConfig) *FileJobScratchQuota {
	return &FileJobScratchQuota{
		cfg:       cfg,
		jobs:      make(map[string]*JobScratch),
		artifacts: make(map[string][]*ScratchArtifact),
		promoted:  make(map[string]string),
	}
}

// Config returns the budgets the manager was built with.
func (m *FileJobScratchQuota) Config() ScratchConfig {
	return m.cfg
}

// SetNow moves the manager clock used for orphan expiry.
func (m *FileJobScratchQuota) SetNow(now time.Time) {
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

// clockLocked returns the injected clock, falling back to wall clock when no
// deterministic clock has been set. Callers must hold m.mu.
func (m *FileJobScratchQuota) clockLocked() time.Time {
	if m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

func validArtifactRole(role string) bool {
	switch role {
	case ArtifactRoleIntermediate, ArtifactRoleOutput, ArtifactRoleDiagnostic:
		return true
	default:
		return false
	}
}

func isFinishedScratchState(state string) bool {
	switch state {
	case ScratchStatePromoted, ScratchStateCleaned, ScratchStateExpired:
		return true
	default:
		return false
	}
}

// OpenScratch opens a scratch area for one job.
func (m *FileJobScratchQuota) OpenScratch(jobID string) (JobScratch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(jobID) == "" {
		return JobScratch{}, ErrInvalidJobID
	}
	if _, exists := m.jobs[jobID]; exists {
		return JobScratch{}, ErrScratchExists
	}

	openJobs := 0
	for _, job := range m.jobs {
		if job.State == ScratchStateOpen {
			openJobs++
		}
	}
	if openJobs >= m.cfg.MaxJobs {
		return JobScratch{}, ErrScratchLimit
	}

	job := &JobScratch{
		JobID:     jobID,
		State:     ScratchStateOpen,
		Used:      0,
		CreatedAt: m.clockLocked(),
	}
	m.jobs[jobID] = job
	m.jobOrder = append(m.jobOrder, jobID)
	m.artifacts[jobID] = nil
	return *job, nil
}

// RegisterArtifact records one artifact and consumes job quota.
func (m *FileJobScratchQuota) RegisterArtifact(jobID, name, role string, bytes int64) (ScratchArtifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	job := m.jobs[jobID]
	if job == nil {
		return ScratchArtifact{}, ErrScratchNotFound
	}
	if !validArtifactRole(role) {
		return ScratchArtifact{}, ErrInvalidRole
	}
	if strings.TrimSpace(name) == "" {
		return ScratchArtifact{}, ErrInvalidArtifact
	}
	if bytes < 0 {
		return ScratchArtifact{}, ErrInvalidArtifact
	}
	if job.State != ScratchStateOpen {
		if isFinishedScratchState(job.State) {
			return ScratchArtifact{}, ErrScratchFinished
		}
		return ScratchArtifact{}, ErrScratchState
	}

	list := m.artifacts[jobID]
	for _, existing := range list {
		if existing.Name == name {
			return ScratchArtifact{}, ErrArtifactExists
		}
	}
	if job.Used >= m.cfg.ArtifactQuota {
		return ScratchArtifact{}, ErrQuotaExceeded
	}

	artifact := &ScratchArtifact{
		JobID:     jobID,
		Name:      name,
		Role:      role,
		Bytes:     bytes,
		State:     ArtifactStateWritten,
		CreatedAt: m.clockLocked(),
	}
	m.artifacts[jobID] = append(list, artifact)
	job.Used++
	return *artifact, nil
}

// MarkRole changes the role of an already registered artifact.
func (m *FileJobScratchQuota) MarkRole(jobID, name, role string) (ScratchArtifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.jobs[jobID] == nil {
		return ScratchArtifact{}, ErrScratchNotFound
	}

	var target *ScratchArtifact
	for _, artifact := range m.artifacts[jobID] {
		if artifact.Name == name {
			target = artifact
			break
		}
	}
	if target == nil {
		return ScratchArtifact{}, ErrArtifactMissing
	}
	if !validArtifactRole(role) {
		return ScratchArtifact{}, ErrInvalidRole
	}
	if target.State == ArtifactStateWritten {
		target.Role = role
	}
	return *target, nil
}

// promoteOutputsLocked promotes every written output artifact of the job.
// Candidate names are sorted ascending and formal-area occupation is checked
// for the whole batch before any state change, so a same-name conflict aborts
// the batch atomically and no artifact is promoted twice. The caller holds
// m.mu.
func (m *FileJobScratchQuota) promoteOutputsLocked(jobID string) ([]string, error) {
	candidates := make([]*ScratchArtifact, 0)
	for _, artifact := range m.artifacts[jobID] {
		if artifact.Role == ArtifactRoleOutput && artifact.State == ArtifactStateWritten {
			candidates = append(candidates, artifact)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Name < candidates[j].Name
	})

	names := make([]string, 0, len(candidates))
	for _, artifact := range candidates {
		if owner, occupied := m.promoted[artifact.Name]; occupied && owner != jobID {
			return nil, ErrPromotionConflict
		}
		names = append(names, artifact.Name)
	}

	for _, artifact := range candidates {
		artifact.State = ArtifactStatePromoted
		m.promoted[artifact.Name] = jobID
	}
	return names, nil
}

// PromoteOutputs promotes output artifacts into the release area.
func (m *FileJobScratchQuota) PromoteOutputs(jobID string) (CleanupReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	job := m.jobs[jobID]
	if job == nil {
		return CleanupReport{}, ErrScratchNotFound
	}

	promoted, err := m.promoteOutputsLocked(jobID)
	if err != nil {
		return CleanupReport{JobID: jobID, State: job.State}, err
	}
	return CleanupReport{JobID: jobID, State: job.State, Promoted: promoted}, nil
}

// FinishScratch promotes outputs, deletes intermediates and bounds diagnostics.
func (m *FileJobScratchQuota) FinishScratch(jobID string) (CleanupReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	job := m.jobs[jobID]
	if job == nil {
		return CleanupReport{}, ErrScratchNotFound
	}
	if isFinishedScratchState(job.State) {
		return CleanupReport{}, ErrScratchFinished
	}
	if job.State != ScratchStateOpen {
		return CleanupReport{}, ErrScratchState
	}

	job.State = ScratchStateFinishing

	promotedNames, err := m.promoteOutputsLocked(jobID)
	if err != nil {
		// The promotion batch aborted before any mutation; restore the open
		// state so the job remains retryable and intermediates are untouched.
		job.State = ScratchStateOpen
		return CleanupReport{JobID: jobID, State: ScratchStateOpen}, err
	}

	artifacts := m.artifacts[jobID]

	for _, artifact := range artifacts {
		if artifact.Role == ArtifactRoleIntermediate && artifact.State == ArtifactStateWritten {
			artifact.State = ArtifactStateDeleted
		}
	}

	// Diagnostics are retained from newest registration to oldest, bounded by
	// both the diagnostic count and the total diagnostic bytes hard caps;
	// excess diagnostics are deleted and retained ones marked retained.
	retainedCount := 0
	retainedBytes := int64(0)
	for i := len(artifacts) - 1; i >= 0; i-- {
		artifact := artifacts[i]
		if artifact.Role != ArtifactRoleDiagnostic {
			continue
		}
		if retainedCount >= m.cfg.DiagnosticMax || retainedBytes+artifact.Bytes > m.cfg.DiagnosticBytes {
			artifact.State = ArtifactStateDeleted
			continue
		}
		artifact.State = ArtifactStateRetained
		retainedCount++
		retainedBytes += artifact.Bytes
	}

	released := job.Used
	job.Used = 0
	job.FinishedAt = m.clockLocked()

	hasOutput := false
	deleted := make([]string, 0)
	retainedNames := make([]string, 0)
	for _, artifact := range artifacts {
		switch artifact.State {
		case ArtifactStatePromoted:
			if artifact.Role == ArtifactRoleOutput {
				hasOutput = true
			}
		case ArtifactStateDeleted:
			deleted = append(deleted, artifact.Name)
		case ArtifactStateRetained:
			retainedNames = append(retainedNames, artifact.Name)
		}
	}

	if hasOutput {
		job.State = ScratchStatePromoted
	} else {
		job.State = ScratchStateCleaned
	}

	return CleanupReport{
		JobID:    jobID,
		State:    job.State,
		Promoted: promotedNames,
		Deleted:  deleted,
		Retained: retainedNames,
		Released: released,
	}, nil
}

// Quota returns the write quota of one job scratch.
func (m *FileJobScratchQuota) Quota(jobID string) (QuotaState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	job := m.jobs[jobID]
	if job == nil {
		return QuotaState{}, ErrScratchNotFound
	}
	remaining := m.cfg.ArtifactQuota - job.Used
	if remaining < 0 {
		remaining = 0
	}
	return QuotaState{
		JobID:     jobID,
		State:     job.State,
		Limit:     m.cfg.ArtifactQuota,
		Used:      job.Used,
		Remaining: remaining,
	}, nil
}

// Artifacts returns the artifacts of a job scratch in registration order.
func (m *FileJobScratchQuota) Artifacts(jobID string) []ScratchArtifact {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := m.artifacts[jobID]
	if len(list) == 0 {
		return nil
	}
	result := make([]ScratchArtifact, len(list))
	for i, artifact := range list {
		result[i] = *artifact
	}
	return result
}

// MarkOrphans marks scratch areas whose job has been idle past the limit.
func (m *FileJobScratchQuota) MarkOrphans() []JobScratch {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.clockLocked()
	orphans := make([]JobScratch, 0)
	for _, jobID := range m.jobOrder {
		job := m.jobs[jobID]
		// Claimed areas are back in open state with a claimant and must not
		// be swept as orphans again.
		if job.State != ScratchStateOpen || job.Claimant != "" {
			continue
		}
		if now.Sub(job.CreatedAt) <= m.cfg.OrphanAfter {
			continue
		}
		job.State = ScratchStateOrphaned
		job.Orphaned = true
		orphans = append(orphans, *job)
	}
	return orphans
}

// ClaimOrphan assigns an orphaned scratch area to a new claimant.
func (m *FileJobScratchQuota) ClaimOrphan(jobID, claimant string) (JobScratch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(claimant) == "" {
		return JobScratch{}, ErrInvalidClaimant
	}
	job := m.jobs[jobID]
	if job == nil {
		return JobScratch{}, ErrScratchNotFound
	}

	switch job.State {
	case ScratchStateOrphaned:
		job.State = ScratchStateOpen
		job.Orphaned = false
		job.Claimant = claimant
		return *job, nil
	case ScratchStateExpired, ScratchStatePromoted, ScratchStateCleaned:
		return JobScratch{}, ErrScratchFinished
	default:
		return JobScratch{}, ErrScratchNotOrphan
	}
}

// ExpireOrphans clears orphaned scratch areas that nobody claimed.
func (m *FileJobScratchQuota) ExpireOrphans() []JobScratch {
	m.mu.Lock()
	defer m.mu.Unlock()

	expired := make([]JobScratch, 0)
	for _, jobID := range m.jobOrder {
		job := m.jobs[jobID]
		if job.State != ScratchStateOrphaned {
			continue
		}
		for _, artifact := range m.artifacts[jobID] {
			// Outputs already promoted into the formal area stay promoted;
			// every remaining temp artifact is deleted.
			if artifact.State != ArtifactStatePromoted {
				artifact.State = ArtifactStateDeleted
			}
		}
		job.Used = 0
		job.State = ScratchStateExpired
		job.Orphaned = false
		expired = append(expired, *job)
	}
	return expired
}

// Snapshot serialises the manager for recovery.
func (m *FileJobScratchQuota) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := scratchSnapshot{
		Jobs:      make([]JobScratch, 0, len(m.jobOrder)),
		Artifacts: make([]ScratchArtifact, 0),
		Promoted:  make(map[string]string, len(m.promoted)),
	}
	for _, jobID := range m.jobOrder {
		job := m.jobs[jobID]
		snapshot.Jobs = append(snapshot.Jobs, *job)
		for _, artifact := range m.artifacts[jobID] {
			snapshot.Artifacts = append(snapshot.Artifacts, *artifact)
		}
	}
	for name, owner := range m.promoted {
		snapshot.Promoted[name] = owner
	}
	return json.Marshal(snapshot)
}

var (
	validSnapshotStates = map[string]bool{
		ScratchStateOpen: true, ScratchStateFinishing: true,
		ScratchStatePromoted: true, ScratchStateCleaned: true,
		ScratchStateOrphaned: true, ScratchStateExpired: true,
	}
	validSnapshotRoles = map[string]bool{
		ArtifactRoleIntermediate: true, ArtifactRoleOutput: true, ArtifactRoleDiagnostic: true,
	}
	validSnapshotArtifactStates = map[string]bool{
		ArtifactStateWritten: true, ArtifactStatePromoted: true,
		ArtifactStateDeleted: true, ArtifactStateRetained: true,
	}
)

func validateSnapshot(snapshot *scratchSnapshot) bool {
	seenJobs := make(map[string]bool, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		if strings.TrimSpace(job.JobID) == "" || !validSnapshotStates[job.State] || job.Used < 0 {
			return false
		}
		if seenJobs[job.JobID] {
			return false
		}
		seenJobs[job.JobID] = true
	}
	seenArtifacts := make(map[string]bool)
	for _, artifact := range snapshot.Artifacts {
		if strings.TrimSpace(artifact.Name) == "" || artifact.Bytes < 0 {
			return false
		}
		if !seenJobs[artifact.JobID] || !validSnapshotRoles[artifact.Role] || !validSnapshotArtifactStates[artifact.State] {
			return false
		}
		key := artifact.JobID + "\x00" + artifact.Name
		if seenArtifacts[key] {
			return false
		}
		seenArtifacts[key] = true
	}
	for name, owner := range snapshot.Promoted {
		if strings.TrimSpace(name) == "" {
			return false
		}
		if owner != "" && !seenJobs[owner] {
			return false
		}
	}
	return true
}

// Restore replaces the manager content with a snapshot payload.
func (m *FileJobScratchQuota) Restore(data []byte) error {
	var snapshot scratchSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validateSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	jobs := make(map[string]*JobScratch, len(snapshot.Jobs))
	order := make([]string, 0, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		jobCopy := job
		jobs[jobCopy.JobID] = &jobCopy
		order = append(order, jobCopy.JobID)
	}

	artifacts := make(map[string][]*ScratchArtifact, len(jobs))
	for _, artifact := range snapshot.Artifacts {
		artifactCopy := artifact
		artifacts[artifactCopy.JobID] = append(artifacts[artifactCopy.JobID], &artifactCopy)
	}

	promoted := make(map[string]string, len(snapshot.Promoted))
	for name, owner := range snapshot.Promoted {
		promoted[name] = owner
	}

	m.jobs = jobs
	m.jobOrder = order
	m.artifacts = artifacts
	m.promoted = promoted
	return nil
}
