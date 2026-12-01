package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidJobID       = errors.New("invalid job id")
	ErrInvalidArchive     = errors.New("invalid archive name")
	ErrJobExists          = errors.New("job already exists")
	ErrJobNotFound        = errors.New("job not found")
	ErrJobState           = errors.New("job state conflict")
	ErrInvalidBudget      = errors.New("invalid budget")
	ErrBudgetExceedsLimit = errors.New("budget exceeds hard limit")
	ErrInvalidEntry       = errors.New("invalid entry")
	ErrEntryExists        = errors.New("entry already exists")
	ErrEntryNotFound      = errors.New("entry not found")
	ErrEntryState         = errors.New("entry state conflict")
	ErrPathEscape         = errors.New("entry path escapes the archive root")
	ErrPathConflict       = errors.New("entry path conflicts with an existing entry")
	ErrDepthExceeded      = errors.New("entry path depth exceeded")
	ErrEntryBudget        = errors.New("entry budget exhausted")
	ErrByteBudget         = errors.New("byte budget exhausted")
	ErrCommittedEntry     = errors.New("committed entry cannot be rolled back")
	ErrBadSnapshot        = errors.New("malformed job snapshot")
)

// Entry states while one archive entry moves through admission.
const (
	EntryStateDiscovered = "discovered"
	EntryStateAdmitted   = "admitted"
	EntryStateWritten    = "written"
	EntryStateCommitted  = "committed"
	EntryStateRolledBack = "rolled_back"
	EntryStateRejected   = "rejected"
)

// Job states of one archive expansion job.
const (
	JobStatePlanning           = "planning"
	JobStateExpanding          = "expanding"
	JobStateCompleted          = "completed"
	JobStatePartiallyCompleted = "partially_completed"
	JobStateAborted            = "aborted"
)

// AdmissionConfig carries the global hard caps.
type AdmissionConfig struct {
	MaxJobEntries int
	MaxJobBytes   int64
	MaxPathDepth  int
}

// Budget is the per-job budget declared before expansion.
type Budget struct {
	Entries  int
	Bytes    int64
	MaxDepth int
}

// EntrySpec is one archive entry offered for admission.
type EntrySpec struct {
	EntryID       string
	Path          string
	DeclaredBytes int64
}

// AdmissionEntry is the record of one archive entry.
type AdmissionEntry struct {
	EntryID       string
	JobID         string
	Path          string
	State         string
	ReservedBytes int64
	WrittenBytes  int64
	Visible       bool
	Reason        string
}

// AdmissionJob is the record of one expansion job.
type AdmissionJob struct {
	ID              string
	ArchiveName     string
	State           string
	DeclaredEntries int
	Budget          Budget
	Entries         int
	Committed       int
	Failed          int
	CreatedAt       time.Time
}

// Usage reports the budget currently held by a job.
type Usage struct {
	ReservedEntries  int
	ReservedBytes    int64
	CommittedEntries int
	CommittedBytes   int64
	FailedEntries    int
}

// AdmissionReport lists the successful and failed entries of a job.
type AdmissionReport struct {
	JobID     string
	State     string
	Succeeded []string
	Failed    []string
	Usage     Usage
}

// FileArchiveEntryAdmission owns archive expansion jobs and entry budgets.
type FileArchiveEntryAdmission struct {
	cfg AdmissionConfig
	now time.Time
}

// NewFileArchiveEntryAdmission builds an empty admission service.
func NewFileArchiveEntryAdmission(cfg AdmissionConfig) *FileArchiveEntryAdmission {
	if cfg.MaxJobEntries == 0 {
		cfg.MaxJobEntries = 4096
	}
	if cfg.MaxJobBytes == 0 {
		cfg.MaxJobBytes = 1 << 30
	}
	if cfg.MaxPathDepth == 0 {
		cfg.MaxPathDepth = 8
	}
	return &FileArchiveEntryAdmission{cfg: cfg}
}

// Config returns the effective global caps.
func (f *FileArchiveEntryAdmission) Config() AdmissionConfig {
	return f.cfg
}

// SetNow moves the clock used for job bookkeeping.
func (f *FileArchiveEntryAdmission) SetNow(now time.Time) {
	f.now = now
}

// CreateJob registers a planning job for one archive.
func (f *FileArchiveEntryAdmission) CreateJob(jobID, archiveName string, declaredEntries int) (AdmissionJob, error) {
	return AdmissionJob{}, errNotImplemented
}

// DeclareBudget records the per-job budget and starts expansion.
func (f *FileArchiveEntryAdmission) DeclareBudget(jobID string, entries int, bytes int64, maxDepth int) (AdmissionJob, error) {
	return AdmissionJob{}, errNotImplemented
}

// AdmitEntry reserves budget for one entry before it is written.
func (f *FileArchiveEntryAdmission) AdmitEntry(jobID string, spec EntrySpec) (AdmissionEntry, error) {
	return AdmissionEntry{}, errNotImplemented
}

// MarkWritten records that one admitted entry reached disk.
func (f *FileArchiveEntryAdmission) MarkWritten(jobID, entryID string, writtenBytes int64) (AdmissionEntry, error) {
	return AdmissionEntry{}, errNotImplemented
}

// CommitEntry makes one written entry final.
func (f *FileArchiveEntryAdmission) CommitEntry(jobID, entryID string) (AdmissionEntry, error) {
	return AdmissionEntry{}, errNotImplemented
}

// RollbackEntry discards one uncommitted entry and returns its budget.
func (f *FileArchiveEntryAdmission) RollbackEntry(jobID, entryID, reason string) (AdmissionEntry, error) {
	return AdmissionEntry{}, errNotImplemented
}

// FinishJob closes a job as completed, partially completed or aborted.
func (f *FileArchiveEntryAdmission) FinishJob(jobID string, fatal bool) (AdmissionReport, error) {
	return AdmissionReport{}, errNotImplemented
}

// BudgetUsage returns the budget held by a job.
func (f *FileArchiveEntryAdmission) BudgetUsage(jobID string) (Usage, error) {
	return Usage{}, errNotImplemented
}

// ResumeJob rolls back uncommitted entries after an interruption.
func (f *FileArchiveEntryAdmission) ResumeJob(jobID string) (AdmissionJob, error) {
	return AdmissionJob{}, errNotImplemented
}

// JobState returns a copy of a job record.
func (f *FileArchiveEntryAdmission) JobState(jobID string) (AdmissionJob, bool) {
	return AdmissionJob{}, false
}

// ListEntries returns the entry records of a job in admission order.
func (f *FileArchiveEntryAdmission) ListEntries(jobID string) ([]AdmissionEntry, error) {
	return nil, errNotImplemented
}

// ExportJob serialises one job with its entries and failures.
func (f *FileArchiveEntryAdmission) ExportJob(jobID string) ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreJob loads one exported job payload.
func (f *FileArchiveEntryAdmission) RestoreJob(data []byte) error {
	return errNotImplemented
}
