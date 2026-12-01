package task

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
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
	mu   sync.Mutex
	cfg  AdmissionConfig
	now  time.Time
	jobs map[string]*admissionJobRecord
}

type admissionJobRecord struct {
	job        AdmissionJob
	entries    []AdmissionEntry
	entryIndex map[string]int
	pathIndex  map[string]int
	failures   map[string]struct{}
}

type jobSnapshot struct {
	Version int             `json:"version"`
	Job     AdmissionJob    `json:"job"`
	Entries []entrySnapshot `json:"entries"`
	Failure []string        `json:"failed_entries,omitempty"`
}

type entrySnapshot struct {
	AdmissionEntry
	FailureRecorded bool `json:"failure_recorded"`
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
	return &FileArchiveEntryAdmission{cfg: cfg, jobs: make(map[string]*admissionJobRecord)}
}

// Config returns the effective global caps.
func (f *FileArchiveEntryAdmission) Config() AdmissionConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// SetNow moves the clock used for job bookkeeping.
func (f *FileArchiveEntryAdmission) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

// CreateJob registers a planning job for one archive.
func (f *FileArchiveEntryAdmission) CreateJob(jobID, archiveName string, declaredEntries int) (AdmissionJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if strings.TrimSpace(jobID) == "" {
		return AdmissionJob{}, ErrInvalidJobID
	}
	if strings.TrimSpace(archiveName) == "" {
		return AdmissionJob{}, ErrInvalidArchive
	}
	f.ensureJobsLocked()
	if _, ok := f.jobs[jobID]; ok {
		return AdmissionJob{}, ErrJobExists
	}

	job := AdmissionJob{
		ID:              jobID,
		ArchiveName:     archiveName,
		State:           JobStatePlanning,
		DeclaredEntries: declaredEntries,
		CreatedAt:       f.nowLocked(),
	}
	f.jobs[jobID] = &admissionJobRecord{
		job:        job,
		entryIndex: make(map[string]int),
		pathIndex:  make(map[string]int),
		failures:   make(map[string]struct{}),
	}
	return job, nil
}

// DeclareBudget records the per-job budget and starts expansion.
func (f *FileArchiveEntryAdmission) DeclareBudget(jobID string, entries int, bytes int64, maxDepth int) (AdmissionJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionJob{}, err
	}
	if record.job.State != JobStatePlanning {
		return AdmissionJob{}, ErrJobState
	}
	if entries <= 0 || bytes <= 0 || maxDepth <= 0 {
		return AdmissionJob{}, ErrInvalidBudget
	}
	if entries > f.cfg.MaxJobEntries || bytes > f.cfg.MaxJobBytes || maxDepth > f.cfg.MaxPathDepth {
		return AdmissionJob{}, ErrBudgetExceedsLimit
	}

	record.job.Budget = Budget{Entries: entries, Bytes: bytes, MaxDepth: maxDepth}
	record.job.State = JobStateExpanding
	f.refreshCountersLocked(record)
	return record.job, nil
}

// AdmitEntry reserves budget for one entry before it is written.
func (f *FileArchiveEntryAdmission) AdmitEntry(jobID string, spec EntrySpec) (AdmissionEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.job.State != JobStateExpanding {
		return AdmissionEntry{}, ErrJobState
	}
	if strings.TrimSpace(spec.EntryID) == "" || strings.TrimSpace(spec.Path) == "" || spec.DeclaredBytes < 0 {
		return AdmissionEntry{}, ErrInvalidEntry
	}
	if _, ok := record.entryIndex[spec.EntryID]; ok {
		return AdmissionEntry{}, ErrEntryExists
	}

	normalizedPath := normalizeArchivePath(spec.Path)
	if _, ok := record.pathIndex[normalizedPath]; ok {
		entry := f.rejectEntryLocked(record, spec, ErrPathConflict.Error())
		return entry, ErrPathConflict
	}
	usage := f.usageLocked(record)
	if record.job.DeclaredEntries >= 0 && usage.ReservedEntries >= record.job.DeclaredEntries {
		entry := f.rejectEntryLocked(record, spec, ErrEntryBudget.Error())
		return entry, ErrEntryBudget
	}
	if archivePathDepth(normalizedPath) > record.job.Budget.MaxDepth {
		entry := f.rejectEntryLocked(record, spec, ErrDepthExceeded.Error())
		return entry, ErrDepthExceeded
	}

	if usage.ReservedEntries >= record.job.Budget.Entries || usage.ReservedEntries >= f.cfg.MaxJobEntries {
		entry := f.rejectEntryLocked(record, spec, ErrEntryBudget.Error())
		return entry, ErrEntryBudget
	}
	if spec.DeclaredBytes > record.job.Budget.Bytes-usage.ReservedBytes || usage.ReservedBytes+spec.DeclaredBytes > f.cfg.MaxJobBytes {
		entry := f.rejectEntryLocked(record, spec, ErrByteBudget.Error())
		return entry, ErrByteBudget
	}

	entry := AdmissionEntry{
		EntryID:       spec.EntryID,
		JobID:         record.job.ID,
		Path:          spec.Path,
		State:         EntryStateAdmitted,
		ReservedBytes: spec.DeclaredBytes,
		Visible:       false,
	}
	record.entryIndex[entry.EntryID] = len(record.entries)
	record.entries = append(record.entries, entry)
	record.pathIndex[normalizedPath] = record.entryIndex[entry.EntryID]
	f.refreshCountersLocked(record)
	return entry, nil
}

// MarkWritten records that one admitted entry reached disk.
func (f *FileArchiveEntryAdmission) MarkWritten(jobID, entryID string, writtenBytes int64) (AdmissionEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.job.State != JobStateExpanding {
		return AdmissionEntry{}, ErrJobState
	}
	index, err := f.entryIndexLocked(record, entryID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.entries[index].State != EntryStateAdmitted {
		return AdmissionEntry{}, ErrEntryState
	}
	if pathEscapesArchive(record.entries[index].Path) {
		f.markFailureLocked(record, entryID, ErrPathEscape.Error())
		f.refreshCountersLocked(record)
		return record.entries[index], ErrPathEscape
	}
	if writtenBytes < 0 {
		return record.entries[index], ErrInvalidEntry
	}
	if writtenBytes > record.entries[index].ReservedBytes {
		return record.entries[index], ErrByteBudget
	}

	record.entries[index].State = EntryStateWritten
	record.entries[index].WrittenBytes = writtenBytes
	record.entries[index].Visible = true
	record.entries[index].Reason = ""
	f.refreshCountersLocked(record)
	return record.entries[index], nil
}

// CommitEntry makes one written entry final.
func (f *FileArchiveEntryAdmission) CommitEntry(jobID, entryID string) (AdmissionEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.job.State != JobStateExpanding {
		return AdmissionEntry{}, ErrJobState
	}
	index, err := f.entryIndexLocked(record, entryID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.entries[index].State != EntryStateWritten {
		return AdmissionEntry{}, ErrEntryState
	}

	record.entries[index].State = EntryStateCommitted
	record.entries[index].Visible = true
	f.refreshCountersLocked(record)
	return record.entries[index], nil
}

// RollbackEntry discards one uncommitted entry and returns its budget.
func (f *FileArchiveEntryAdmission) RollbackEntry(jobID, entryID, reason string) (AdmissionEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	index, err := f.entryIndexLocked(record, entryID)
	if err != nil {
		return AdmissionEntry{}, err
	}
	if record.entries[index].State == EntryStateCommitted {
		return AdmissionEntry{}, ErrCommittedEntry
	}
	if record.entries[index].State != EntryStateAdmitted && record.entries[index].State != EntryStateWritten {
		return AdmissionEntry{}, ErrEntryState
	}
	if record.job.State != JobStateExpanding {
		return AdmissionEntry{}, ErrJobState
	}

	record.entries[index].State = EntryStateRolledBack
	record.entries[index].Visible = false
	if reason != "" {
		record.entries[index].Reason = reason
	}
	delete(record.pathIndex, normalizeArchivePath(record.entries[index].Path))
	f.markFailureLocked(record, entryID, reason)
	f.refreshCountersLocked(record)
	return record.entries[index], nil
}

// FinishJob closes a job as completed, partially completed or aborted.
func (f *FileArchiveEntryAdmission) FinishJob(jobID string, fatal bool) (AdmissionReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionReport{}, err
	}
	if record.job.State != JobStateExpanding {
		return AdmissionReport{}, ErrJobState
	}

	if fatal {
		for index := range record.entries {
			state := record.entries[index].State
			if state != EntryStateAdmitted && state != EntryStateWritten {
				continue
			}
			record.entries[index].State = EntryStateRolledBack
			record.entries[index].Visible = false
			record.entries[index].Reason = "job aborted"
			delete(record.pathIndex, normalizeArchivePath(record.entries[index].Path))
			f.markFailureLocked(record, record.entries[index].EntryID, "job aborted")
		}
		record.job.State = JobStateAborted
	} else if len(record.failures) > 0 {
		record.job.State = JobStatePartiallyCompleted
	} else {
		record.job.State = JobStateCompleted
	}
	f.refreshCountersLocked(record)
	return f.reportLocked(record), nil
}

// BudgetUsage returns the budget held by a job.
func (f *FileArchiveEntryAdmission) BudgetUsage(jobID string) (Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return Usage{}, err
	}
	f.refreshCountersLocked(record)
	return f.usageLocked(record), nil
}

// ResumeJob rolls back uncommitted entries after an interruption.
func (f *FileArchiveEntryAdmission) ResumeJob(jobID string) (AdmissionJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return AdmissionJob{}, err
	}
	if record.job.State != JobStateExpanding {
		return AdmissionJob{}, ErrJobState
	}

	for index := range record.entries {
		state := record.entries[index].State
		if state != EntryStateAdmitted && state != EntryStateWritten {
			continue
		}
		record.entries[index].State = EntryStateRolledBack
		record.entries[index].Visible = false
		record.entries[index].Reason = "interrupted before commit"
		delete(record.pathIndex, normalizeArchivePath(record.entries[index].Path))
		f.markFailureLocked(record, record.entries[index].EntryID, "interrupted before commit")
	}
	record.job.State = JobStateExpanding
	f.refreshCountersLocked(record)
	return record.job, nil
}

// JobState returns a copy of a job record.
func (f *FileArchiveEntryAdmission) JobState(jobID string) (AdmissionJob, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, ok := f.jobs[jobID]
	if !ok {
		return AdmissionJob{}, false
	}
	f.refreshCountersLocked(record)
	return record.job, true
}

// ListEntries returns the entry records of a job in admission order.
func (f *FileArchiveEntryAdmission) ListEntries(jobID string) ([]AdmissionEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return nil, err
	}
	entries := make([]AdmissionEntry, len(record.entries))
	copy(entries, record.entries)
	return entries, nil
}

// ExportJob serialises one job with its entries and failures.
func (f *FileArchiveEntryAdmission) ExportJob(jobID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, err := f.recordLocked(jobID)
	if err != nil {
		return nil, err
	}
	f.refreshCountersLocked(record)

	snapshot := jobSnapshot{
		Version: 1,
		Job:     record.job,
		Entries: make([]entrySnapshot, 0, len(record.entries)),
		Failure: make([]string, 0, len(record.failures)),
	}
	for _, entry := range record.entries {
		_, failed := record.failures[entry.EntryID]
		snapshot.Entries = append(snapshot.Entries, entrySnapshot{
			AdmissionEntry:  entry,
			FailureRecorded: failed,
		})
		if failed {
			snapshot.Failure = append(snapshot.Failure, entry.EntryID)
		}
	}
	return json.Marshal(snapshot)
}

// RestoreJob loads one exported job payload.
func (f *FileArchiveEntryAdmission) RestoreJob(data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	var snapshot jobSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := f.validateSnapshotLocked(snapshot); err != nil {
		return err
	}

	f.ensureJobsLocked()
	if _, exists := f.jobs[snapshot.Job.ID]; exists {
		return ErrJobExists
	}
	f.jobs[snapshot.Job.ID] = buildRecord(snapshot)
	return nil
}

func (f *FileArchiveEntryAdmission) ensureJobsLocked() {
	if f.jobs == nil {
		f.jobs = make(map[string]*admissionJobRecord)
	}
}

func (f *FileArchiveEntryAdmission) nowLocked() time.Time {
	if f.now.IsZero() {
		return time.Now().UTC()
	}
	return f.now
}

func (f *FileArchiveEntryAdmission) recordLocked(jobID string) (*admissionJobRecord, error) {
	f.ensureJobsLocked()
	record, ok := f.jobs[jobID]
	if !ok {
		return nil, ErrJobNotFound
	}
	return record, nil
}

func (f *FileArchiveEntryAdmission) entryIndexLocked(record *admissionJobRecord, entryID string) (int, error) {
	index, ok := record.entryIndex[entryID]
	if !ok {
		return 0, ErrEntryNotFound
	}
	return index, nil
}

func (f *FileArchiveEntryAdmission) rejectEntryLocked(record *admissionJobRecord, spec EntrySpec, reason string) AdmissionEntry {
	entry := AdmissionEntry{
		EntryID: spec.EntryID,
		JobID:   record.job.ID,
		Path:    spec.Path,
		State:   EntryStateRejected,
		Visible: false,
		Reason:  reason,
	}
	record.entryIndex[entry.EntryID] = len(record.entries)
	record.entries = append(record.entries, entry)
	f.markFailureLocked(record, entry.EntryID, reason)
	f.refreshCountersLocked(record)
	return entry
}

func (f *FileArchiveEntryAdmission) markFailureLocked(record *admissionJobRecord, entryID, reason string) {
	if _, exists := record.failures[entryID]; !exists {
		record.failures[entryID] = struct{}{}
	}
	if reason == "" {
		return
	}
	if index, ok := record.entryIndex[entryID]; ok {
		record.entries[index].Reason = reason
	}
}

func (f *FileArchiveEntryAdmission) refreshCountersLocked(record *admissionJobRecord) {
	committed := 0
	for _, entry := range record.entries {
		if entry.State == EntryStateCommitted {
			committed++
		}
	}
	record.job.Entries = len(record.entries)
	record.job.Committed = committed
	record.job.Failed = len(record.failures)
}

func (f *FileArchiveEntryAdmission) usageLocked(record *admissionJobRecord) Usage {
	var usage Usage
	for _, entry := range record.entries {
		switch entry.State {
		case EntryStateAdmitted, EntryStateWritten, EntryStateCommitted:
			usage.ReservedEntries++
			usage.ReservedBytes += entry.ReservedBytes
		}
		if entry.State == EntryStateCommitted {
			usage.CommittedEntries++
			usage.CommittedBytes += entry.WrittenBytes
		}
	}
	usage.FailedEntries = len(record.failures)
	return usage
}

func (f *FileArchiveEntryAdmission) reportLocked(record *admissionJobRecord) AdmissionReport {
	report := AdmissionReport{
		JobID: record.job.ID,
		State: record.job.State,
		Usage: f.usageLocked(record),
	}
	for _, entry := range record.entries {
		if entry.Visible && !isFailedEntry(record, entry.EntryID) {
			report.Succeeded = append(report.Succeeded, entry.EntryID)
		}
		if isFailedEntry(record, entry.EntryID) {
			report.Failed = append(report.Failed, entry.EntryID)
		}
	}
	return report
}

func isFailedEntry(record *admissionJobRecord, entryID string) bool {
	_, failed := record.failures[entryID]
	return failed
}

func normalizeArchivePath(value string) string {
	normalized := strings.ReplaceAll(value, "\\", "/")
	return path.Clean(normalized)
}

func archivePathDepth(normalized string) int {
	trimmed := strings.Trim(normalized, "/")
	if trimmed == "" || trimmed == "." {
		return 0
	}
	depth := 0
	for _, segment := range strings.Split(trimmed, "/") {
		if segment != "" && segment != "." {
			depth++
		}
	}
	return depth
}

func pathEscapesArchive(value string) bool {
	normalized := strings.ReplaceAll(value, "\\", "/")
	if strings.HasPrefix(normalized, "/") {
		return true
	}
	if len(normalized) >= 2 && normalized[1] == ':' {
		first := normalized[0]
		if (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') {
			return true
		}
	}
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

func validJobState(state string) bool {
	switch state {
	case JobStatePlanning, JobStateExpanding, JobStateCompleted, JobStatePartiallyCompleted, JobStateAborted:
		return true
	default:
		return false
	}
}

func validEntryState(state string) bool {
	switch state {
	case EntryStateDiscovered, EntryStateAdmitted, EntryStateWritten, EntryStateCommitted, EntryStateRolledBack, EntryStateRejected:
		return true
	default:
		return false
	}
}

func reservingEntryState(state string) bool {
	return state == EntryStateAdmitted || state == EntryStateWritten || state == EntryStateCommitted
}

func (f *FileArchiveEntryAdmission) validateSnapshotLocked(snapshot jobSnapshot) error {
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	job := snapshot.Job
	if strings.TrimSpace(job.ID) == "" || strings.TrimSpace(job.ArchiveName) == "" || !validJobState(job.State) {
		return ErrBadSnapshot
	}
	if job.State == JobStatePlanning {
		if job.Budget != (Budget{}) || len(snapshot.Entries) != 0 {
			return ErrBadSnapshot
		}
	} else {
		if job.Budget.Entries <= 0 || job.Budget.Bytes <= 0 || job.Budget.MaxDepth <= 0 {
			return ErrBadSnapshot
		}
		if job.Budget.Entries > f.cfg.MaxJobEntries || job.Budget.Bytes > f.cfg.MaxJobBytes || job.Budget.MaxDepth > f.cfg.MaxPathDepth {
			return ErrBadSnapshot
		}
	}

	entryIndex := make(map[string]int, len(snapshot.Entries))
	pathIndex := make(map[string]struct{})
	failures := make(map[string]struct{})
	reservedEntries := 0
	var reservedBytes int64
	committed := 0

	for _, wrapped := range snapshot.Entries {
		entry := wrapped.AdmissionEntry
		if strings.TrimSpace(entry.EntryID) == "" || entry.JobID != job.ID || strings.TrimSpace(entry.Path) == "" || !validEntryState(entry.State) {
			return ErrBadSnapshot
		}
		if _, exists := entryIndex[entry.EntryID]; exists {
			return ErrBadSnapshot
		}
		if entry.ReservedBytes < 0 || entry.WrittenBytes < 0 || entry.WrittenBytes > entry.ReservedBytes {
			return ErrBadSnapshot
		}
		if job.State != JobStatePlanning && entry.ReservedBytes > job.Budget.Bytes {
			return ErrBadSnapshot
		}
		switch entry.State {
		case EntryStateAdmitted:
			if entry.Visible || entry.WrittenBytes != 0 {
				return ErrBadSnapshot
			}
		case EntryStateWritten, EntryStateCommitted:
			if !entry.Visible {
				return ErrBadSnapshot
			}
		case EntryStateRolledBack:
			if entry.Visible {
				return ErrBadSnapshot
			}
		case EntryStateRejected:
			if entry.Visible || entry.ReservedBytes != 0 || entry.WrittenBytes != 0 {
				return ErrBadSnapshot
			}
		case EntryStateDiscovered:
			if entry.Visible || entry.ReservedBytes != 0 || entry.WrittenBytes != 0 {
				return ErrBadSnapshot
			}
		}
		if wrapped.FailureRecorded {
			if entry.State == EntryStateCommitted || entry.State == EntryStateWritten || entry.State == EntryStateDiscovered {
				return ErrBadSnapshot
			}
			failures[entry.EntryID] = struct{}{}
		}
		if entry.State == EntryStateRejected || entry.State == EntryStateRolledBack {
			if !wrapped.FailureRecorded {
				return ErrBadSnapshot
			}
		}
		if reservingEntryState(entry.State) {
			normalized := normalizeArchivePath(entry.Path)
			if _, exists := pathIndex[normalized]; exists {
				return ErrBadSnapshot
			}
			pathIndex[normalized] = struct{}{}
			reservedEntries++
			reservedBytes += entry.ReservedBytes
		}
		if entry.State == EntryStateCommitted {
			committed++
		}
		entryIndex[entry.EntryID] = len(entryIndex)
	}

	if job.State != JobStatePlanning {
		if reservedEntries > job.Budget.Entries || reservedBytes > job.Budget.Bytes {
			return ErrBadSnapshot
		}
	}
	if job.State == JobStateAborted {
		for _, wrapped := range snapshot.Entries {
			if wrapped.State == EntryStateAdmitted || wrapped.State == EntryStateWritten {
				return ErrBadSnapshot
			}
		}
	}
	if job.State == JobStateCompleted && len(failures) != 0 {
		return ErrBadSnapshot
	}
	if job.State == JobStatePartiallyCompleted && len(failures) == 0 {
		return ErrBadSnapshot
	}
	if reservedEntries > f.cfg.MaxJobEntries || reservedBytes > f.cfg.MaxJobBytes {
		return ErrBadSnapshot
	}
	if job.Entries != len(snapshot.Entries) || job.Committed != committed || job.Failed != len(failures) {
		return ErrBadSnapshot
	}
	declaredFailures := make(map[string]struct{}, len(snapshot.Failure))
	for _, entryID := range snapshot.Failure {
		if _, exists := entryIndex[entryID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := declaredFailures[entryID]; exists {
			return ErrBadSnapshot
		}
		declaredFailures[entryID] = struct{}{}
	}
	if len(declaredFailures) != len(failures) {
		return ErrBadSnapshot
	}
	for entryID := range failures {
		if _, exists := declaredFailures[entryID]; !exists {
			return ErrBadSnapshot
		}
	}
	return nil
}

func buildRecord(snapshot jobSnapshot) *admissionJobRecord {
	record := &admissionJobRecord{
		job:        snapshot.Job,
		entries:    make([]AdmissionEntry, 0, len(snapshot.Entries)),
		entryIndex: make(map[string]int, len(snapshot.Entries)),
		pathIndex:  make(map[string]int),
		failures:   make(map[string]struct{}, len(snapshot.Failure)),
	}
	for _, wrapped := range snapshot.Entries {
		entry := wrapped.AdmissionEntry
		record.entryIndex[entry.EntryID] = len(record.entries)
		record.entries = append(record.entries, entry)
		if reservingEntryState(entry.State) {
			record.pathIndex[normalizeArchivePath(entry.Path)] = record.entryIndex[entry.EntryID]
		}
		if wrapped.FailureRecorded {
			record.failures[entry.EntryID] = struct{}{}
		}
	}
	return record
}
