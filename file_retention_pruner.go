package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidFileID   = errors.New("invalid file id")
	ErrFileExists      = errors.New("file already exists")
	ErrFileNotFound    = errors.New("file not found")
	ErrInvalidContent  = errors.New("invalid version content")
	ErrVersionNotFound = errors.New("version not found")
	ErrVersionLimit    = errors.New("version limit reached")
	ErrInvalidPolicy   = errors.New("invalid retention policy")
	ErrNoPlan          = errors.New("no prune plan available")
	ErrVersionPruned   = errors.New("version already pruned")
	ErrAlreadyHeld     = errors.New("version already held")
	ErrNotHeld         = errors.New("version is not held")
	ErrInvalidReason   = errors.New("invalid hold reason")
	ErrBadSnapshot     = errors.New("malformed pruner snapshot")
)

// Version states maintained by the pruner.
const (
	VersionStateLive     = "live"
	VersionStatePrunable = "prunable"
	VersionStatePruned   = "pruned"
)

// RetentionConfig carries the hard budgets of the pruner.
type RetentionConfig struct {
	MaxVersionsPerFile int
	DefaultPolicy      RetentionPolicy
}

// RetentionPolicy protects versions by recency and by minimum age.
type RetentionPolicy struct {
	KeepRecent       int
	MinRetentionDays int
}

// FileVersion is one immutable content version of a file.
type FileVersion struct {
	FileID      string
	Version     int
	State       string
	Content     string
	Size        int
	CreatedAt   time.Time
	Held        bool
	HoldReason  string
	PrunedAt    time.Time
	DerivedFrom int
}

// FileRecord is the retention view of one file.
type FileRecord struct {
	FileID       string
	HeadVersion  int
	VersionCount int
	Policy       RetentionPolicy
}

// PrunePlan is the candidate list produced before one prune run.
type PrunePlan struct {
	FileID      string
	Policy      RetentionPolicy
	Candidates  []int
	Protected   []int
	GeneratedAt time.Time
}

// PruneSkip explains why one planned candidate was not pruned.
type PruneSkip struct {
	Version int
	Reason  string
}

// PruneResult is the outcome of one prune run.
type PruneResult struct {
	FileID     string
	Pruned     []int
	Skipped    []PruneSkip
	ExecutedAt time.Time
}

// RestoreRecord is a new version derived from a readable old version.
type RestoreRecord struct {
	FileID        string
	NewVersion    int
	SourceVersion int
	DerivedAt     time.Time
}

// FileRetentionPruner owns retention policies, prune plans and restores.
type FileRetentionPruner struct {
	cfg RetentionConfig
}

// NewFileRetentionPruner builds an empty pruner with the given budgets.
func NewFileRetentionPruner(cfg RetentionConfig) *FileRetentionPruner {
	return &FileRetentionPruner{cfg: cfg}
}

// Config returns the budgets the pruner was built with.
func (p *FileRetentionPruner) Config() RetentionConfig {
	return p.cfg
}

// SetNow moves the pruner clock used for age and restore timestamps.
func (p *FileRetentionPruner) SetNow(now time.Time) {
}

// CreateFile registers a file with the default retention policy.
func (p *FileRetentionPruner) CreateFile(fileID string) (FileRecord, error) {
	return FileRecord{}, errNotImplemented
}

// SetPolicy replaces the retention policy of one file.
func (p *FileRetentionPruner) SetPolicy(fileID string, policy RetentionPolicy) (FileRecord, error) {
	return FileRecord{}, errNotImplemented
}

// AddVersion appends a new live version and makes it the head.
func (p *FileRetentionPruner) AddVersion(fileID, content string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// HoldVersion protects one readable version from pruning.
func (p *FileRetentionPruner) HoldVersion(fileID string, version int, reason string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// ReleaseHold removes a retention hold from one version.
func (p *FileRetentionPruner) ReleaseHold(fileID string, version int) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// PlanPrune builds the candidate list for the current policy.
func (p *FileRetentionPruner) PlanPrune(fileID string) (PrunePlan, error) {
	return PrunePlan{}, errNotImplemented
}

// ExecutePrune rechecks and prunes the planned candidates.
func (p *FileRetentionPruner) ExecutePrune(fileID string) (PruneResult, error) {
	return PruneResult{}, errNotImplemented
}

// VersionState returns a copy of one version record.
func (p *FileRetentionPruner) VersionState(fileID string, version int) (FileVersion, bool) {
	return FileVersion{}, false
}

// Versions returns the versions of a file in ascending version order.
func (p *FileRetentionPruner) Versions(fileID string) []FileVersion {
	return nil
}

// RestoreVersion derives a new version from a readable old version.
func (p *FileRetentionPruner) RestoreVersion(fileID string, version int) (RestoreRecord, error) {
	return RestoreRecord{}, errNotImplemented
}

// RestoreSource reports the source version of a derived version.
func (p *FileRetentionPruner) RestoreSource(fileID string, newVersion int) (int, bool) {
	return 0, false
}

// FileState returns a copy of the file retention record.
func (p *FileRetentionPruner) FileState(fileID string) (FileRecord, bool) {
	return FileRecord{}, false
}

// Snapshot serialises the pruner content for recovery.
func (p *FileRetentionPruner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pruner content with a snapshot payload.
func (p *FileRetentionPruner) Restore(data []byte) error {
	return errNotImplemented
}
