package task

import (
	"errors"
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
	cfg       ScratchConfig
	now       time.Time
	jobs      map[string]*JobScratch
	artifacts map[string][]*ScratchArtifact
	promoted  map[string]string
}

// NewFileJobScratchQuota builds an empty scratch manager with the given budgets.
func NewFileJobScratchQuota(cfg ScratchConfig) *FileJobScratchQuota {
	return &FileJobScratchQuota{cfg: cfg}
}

// Config returns the budgets the manager was built with.
func (m *FileJobScratchQuota) Config() ScratchConfig {
	return m.cfg
}

// SetNow moves the manager clock used for orphan expiry.
func (m *FileJobScratchQuota) SetNow(now time.Time) {
}

// OpenScratch opens a scratch area for one job.
func (m *FileJobScratchQuota) OpenScratch(jobID string) (JobScratch, error) {
	return JobScratch{}, errNotImplemented
}

// RegisterArtifact records one artifact and consumes job quota.
func (m *FileJobScratchQuota) RegisterArtifact(jobID, name, role string, bytes int64) (ScratchArtifact, error) {
	return ScratchArtifact{}, errNotImplemented
}

// MarkRole changes the role of an already registered artifact.
func (m *FileJobScratchQuota) MarkRole(jobID, name, role string) (ScratchArtifact, error) {
	return ScratchArtifact{}, errNotImplemented
}

// PromoteOutputs promotes output artifacts into the release area.
func (m *FileJobScratchQuota) PromoteOutputs(jobID string) (CleanupReport, error) {
	return CleanupReport{}, errNotImplemented
}

// FinishScratch promotes outputs, deletes intermediates and bounds diagnostics.
func (m *FileJobScratchQuota) FinishScratch(jobID string) (CleanupReport, error) {
	return CleanupReport{}, errNotImplemented
}

// Quota returns the write quota of one job scratch.
func (m *FileJobScratchQuota) Quota(jobID string) (QuotaState, error) {
	return QuotaState{}, errNotImplemented
}

// Artifacts returns the artifacts of a job scratch in registration order.
func (m *FileJobScratchQuota) Artifacts(jobID string) []ScratchArtifact {
	return nil
}

// MarkOrphans marks scratch areas whose job has been idle past the limit.
func (m *FileJobScratchQuota) MarkOrphans() []JobScratch {
	return nil
}

// ClaimOrphan assigns an orphaned scratch area to a new claimant.
func (m *FileJobScratchQuota) ClaimOrphan(jobID, claimant string) (JobScratch, error) {
	return JobScratch{}, errNotImplemented
}

// ExpireOrphans clears orphaned scratch areas that nobody claimed.
func (m *FileJobScratchQuota) ExpireOrphans() []JobScratch {
	return nil
}

// Snapshot serialises the manager for recovery.
func (m *FileJobScratchQuota) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the manager content with a snapshot payload.
func (m *FileJobScratchQuota) Restore(data []byte) error {
	return errNotImplemented
}
